package cloud

// The front desk's way to the guests' requests for help (T190): directly for
// a hotel with no hotel PC, over /edge/v1/help for one with. Both use what
// the owner's dashboard uses, so the rules are the same everywhere.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"hms/internal/hotel"
	"hms/internal/staffapi"
)

type staffHelp struct {
	s  *Server
	id int64
}

var _ staffapi.GuestHelp = staffHelp{}

func (c staffHelp) with(ctx context.Context, do func(Tenant) (map[string]any, error)) (json.RawMessage, error) {
	t, err := c.s.control.TenantByID(ctx, c.id)
	if err != nil {
		return nil, err
	}
	v, err := do(t)
	if err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

func (c staffHelp) List(ctx context.Context, show string, page int) (json.RawMessage, error) {
	return c.with(ctx, func(t Tenant) (map[string]any, error) { return c.s.hotelHelpList(ctx, t, show, page) })
}

func (c staffHelp) Open(ctx context.Context, id, before int64) (json.RawMessage, error) {
	return c.with(ctx, func(t Tenant) (map[string]any, error) { return c.s.hotelHelp(ctx, t, id, nil, before) })
}

func (c staffHelp) Answer(ctx context.Context, id int64, a staffapi.HelpAnswer) (json.RawMessage, error) {
	return c.with(ctx, func(t Tenant) (map[string]any, error) {
		return c.s.hotelHelp(ctx, t, id, &helpMove{Rev: a.Rev, Do: a.Do, Words: a.Words, Once: a.Once, who: "hotel", by: clip(a.By, 80)}, 0)
	})
}

func (c staffHelp) NewLink(ctx context.Context, ref, by string) (json.RawMessage, error) {
	return c.with(ctx, func(t Tenant) (map[string]any, error) { return c.s.newGuestLink(ctx, t, ref) })
}

func (s *Server) edgeHelpRoutes(m *http.ServeMux) {
	raw := func(w http.ResponseWriter, v json.RawMessage, err error) { s.reply(w, v, err) }
	m.HandleFunc("GET /edge/v1/help", s.edgeAuth(func(w http.ResponseWriter, r *http.Request, t Tenant) {
		v, err := staffHelp{s, t.ID}.List(r.Context(), r.URL.Query().Get("show"), helpPageNo(r))
		raw(w, v, err)
	}))
	m.HandleFunc("GET /edge/v1/help/waiting", s.edgeAuth(func(w http.ResponseWriter, r *http.Request, t Tenant) {
		writeJSON(w, http.StatusOK, map[string]int{"waiting": s.helpToAnswer(r.Context(), t.ID)})
	}))
	m.HandleFunc("GET /edge/v1/help/{id}", s.edgeAuth(func(w http.ResponseWriter, r *http.Request, t Tenant) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		v, err := staffHelp{s, t.ID}.Open(r.Context(), id, helpBefore(r))
		raw(w, v, err)
	}))
	m.HandleFunc("POST /edge/v1/help/{id}", s.edgeAuth(func(w http.ResponseWriter, r *http.Request, t Tenant) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		var a staffapi.HelpAnswer
		if err := readJSON(w, r, &a, 16<<10); err != nil {
			s.writeErr(w, err)
			return
		}
		v, err := staffHelp{s, t.ID}.Answer(r.Context(), id, a)
		raw(w, v, err)
	}))
	m.HandleFunc("POST /edge/v1/help/new-link", s.edgeAuth(func(w http.ResponseWriter, r *http.Request, t Tenant) {
		var in struct{ Ref string }
		if err := readJSON(w, r, &in, 1<<10); err != nil {
			s.writeErr(w, err)
			return
		}
		v, err := staffHelp{s, t.ID}.NewLink(r.Context(), in.Ref, "")
		raw(w, v, err)
	}))
}

// newLinksADay is how often one booking's link can be replaced: each one is
// an SMS the hotel pays for.
const newLinksADay = 3

// newGuestLink ends a booking's private link and sends the guest another, for
// a guest whose link went to the wrong person. The old address says the
// booking isn't there. Only the phone and email on the booking are told.
func (s *Server) newGuestLink(ctx context.Context, t Tenant, ref string) (map[string]any, error) {
	ref = strings.ToUpper(strings.Join(strings.Fields(ref), ""))
	if len(ref) == 6 {
		ref = "BK-" + ref
	}
	h, err := s.hotelDB(t)
	if err != nil {
		return nil, err
	}
	b, err := h.Stay(ctx, ref)
	if err != nil {
		if hotel.CodeOf(err) == "not_found" {
			return nil, bad("no booking has the code %s. Check it and try again", clip(ref, 20))
		}
		return nil, err
	}
	ref = h.StayRef(ctx, b.Ref)
	tell := s.canTell(t) && (s.smsProvider().enabled() && NigerianNumber(b.Guest.Phone) != "" || s.emailProvider().enabled() && strings.Contains(b.Guest.Email, "@"))
	token := shortToken()
	err = s.inControl(ctx, func(tx *sql.Tx) error {
		// The write comes first, so two at once wait for each other.
		res, err := tx.ExecContext(ctx, `UPDATE receipts SET token=?,replaced_at=?,until=CASE WHEN days>0 THEN max(until,?) ELSE until END WHERE tenant_id=? AND booking_ref=?`,
			token, stamp(s.now()), s.linkUntil(), t.ID, ref)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return bad("this booking has no link yet, so there is nothing to replace")
		}
		// Their page about the bank transfer went to the same place. It ends
		// too, unless the guest is still to pay on it.
		if _, err := tx.ExecContext(ctx, `UPDATE transfers SET token=? WHERE payment_id=(SELECT id FROM payments WHERE reference=?) AND (closed_at IS NOT NULL OR (SELECT status FROM payments WHERE id=payment_id)!='pending')`, shortToken(), payReference(t.ID, ref)); err != nil {
			return err
		}
		var today int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM guest_outbox WHERE tenant_id=? AND booking_ref=? AND purpose='new_link' AND created_at>?`, t.ID, ref, stamp(s.now().AddDate(0, 0, -1))).Scan(&today); err != nil {
			return err
		}
		if today >= newLinksADay {
			return bad("this link was replaced %d times today. Try again tomorrow", newLinksADay)
		}
		if !tell {
			return nil
		}
		link := s.cfg.PublicURL + "/r/" + token
		return s.guests.put(ctx, tx, guestJob{tenant: t.ID, purpose: "new_link", booking: ref, dedupe: fmt.Sprintf("newlink|%d|%s", t.ID, token), Phone: b.Guest.Phone, Email: b.Guest.Email, Hotel: t.Name,
			Subject: "A new link to your booking " + ref,
			SMS:     fitBest(t.Name, "{hotel}: new link to your booking "+ref+": "+link+" The old one no longer works.", "{hotel}: new link to booking "+ref+": "+link),
			Mail:    fmt.Sprintf("Dear %s,\n\nHere is a new private link to your booking %s at %s. The old one no longer works.\n\n%s\n", b.Guest.Name, ref, t.Name, link)})
	})
	if err != nil {
		return nil, err
	}
	if tell {
		s.guests.nudge()
	}
	return map[string]any{"ref": ref, "guest": b.Guest.Name, "told": tell}, nil
}

func (s *Server) inControl(ctx context.Context, do func(*sql.Tx) error) error {
	tx, err := s.control.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := do(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Server) ownerNewLink(w http.ResponseWriter, r *http.Request, t Tenant) {
	var in struct{ Ref string }
	if err := readJSON(w, r, &in, 1<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	v, err := s.newGuestLink(r.Context(), t, in.Ref)
	s.reply(w, v, err)
}
