package cloud

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// A guest asks to cancel from their receipt (T84). The page shows what the
// hotel's own rule gives back today. Nothing is cancelled here: the hotel
// decides, staff cancel at the front desk, and until then the room is held.

type cancelAsk struct {
	Can            bool // still to come, and not asked yet
	Asked          string
	Free           bool
	Paid, Back     int64
	FreeUntilWords string
}

func (s *Server) cancelAsk(ctx context.Context, rc receipt) (a cancelAsk) {
	s.control.db.QueryRowContext(ctx, `SELECT cancel_asked_at FROM receipts WHERE token=?`, rc.Token).Scan(&a.Asked)
	if a.Asked != "" {
		a.Asked = lagosTime(a.Asked)
	}
	if rc.Booking.Status != "confirmed" || rc.Booking.CheckIn < lagosDate(s.now()) {
		return a
	}
	h, err := s.hotelDB(rc.Tenant)
	if err != nil {
		return a
	}
	q, err := h.StayCancelQuote(ctx, rc.Booking.Ref)
	if err != nil {
		return a
	}
	a.Can, a.Free, a.Paid, a.Back = a.Asked == "", q.Free, q.PaidKobo, q.RefundKobo
	return a
}

func (s *Server) askCancel(w http.ResponseWriter, r *http.Request) {
	// The address itself is the guest's key, so another site can't send this.
	if !s.limiter.allow("lead|" + s.clientIP(r)) {
		http.Error(w, "Too many requests. Please wait a minute.", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	token, ctx := r.PathValue("token"), r.Context()
	why := clip(strings.Join(strings.Fields(r.PostFormValue("why")), " "), 300)
	rc, err := s.receipt(ctx, token)
	if err != nil {
		s.receiptPage(w, r, token, false) // says it isn't there
		return
	}
	if s.cancelAsk(ctx, rc).Can {
		res, err := s.control.db.ExecContext(ctx, `UPDATE receipts SET cancel_asked_at=?,cancel_why=? WHERE token=? AND cancel_asked_at=''`, stamp(s.now()), why, token)
		if err != nil {
			s.writeErr(w, err)
			return
		}
		if n, _ := res.RowsAffected(); n == 1 { // two taps tell the hotel once
			b := rc.Booking
			text := fmt.Sprintf("%s asks to cancel booking %s (%s, %s to %s).", b.Guest.Name, b.Ref, b.RoomType, prettyDate(b.CheckIn), prettyDate(b.CheckOut))
			if why != "" {
				text += " Reason: " + why
			}
			text += " The room is still theirs: cancel it at the front desk if you agree, then tell the guest."
			if b.Guest.Phone != "" {
				text += " Phone: " + b.Guest.Phone
			}
			s.alertKind(rc.Tenant, "cancel_request", text)
			s.tellOwner(rc.Tenant, "Booking "+b.Ref+": the guest asks to cancel", text)
		}
	}
	http.Redirect(w, r, "/r/"+token, http.StatusSeeOther)
}

// tellOwner emails a hotel's owner in the background.
func (s *Server) tellOwner(t Tenant, subject, text string) {
	mail := s.emailProvider()
	email, _ := s.control.OwnerEmail(context.Background(), t.ID)
	if !mail.enabled() || !strings.Contains(email, "@") {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := mail.Send(ctx, email, Brand(), t.Name+": "+subject, t.Name+"\n\n"+text); err != nil {
			s.log.Error("owner email", "hotel", t.Slug, "why", mailWhy(err))
		}
	}()
}

type cancelRequest struct {
	Ref      string `json:"ref"`
	Guest    string `json:"guest"`
	Phone    string `json:"phone"`
	Room     string `json:"room"`
	CheckIn  string `json:"check_in"`
	CheckOut string `json:"check_out"`
	Why      string `json:"why"`
	AskedAt  string `json:"asked_at"`
	Paid     int64  `json:"paid_kobo"`
	Back     int64  `json:"back_kobo"`
}

// cancelRequests are those still waiting: not answered, and the booking not
// cancelled meanwhile.
func (s *Server) cancelRequests(ctx context.Context, t Tenant) ([]cancelRequest, error) {
	rows, err := s.control.db.QueryContext(ctx, `SELECT booking_ref,cancel_why,cancel_asked_at FROM receipts WHERE tenant_id=? AND cancel_asked_at!='' AND cancel_seen_at='' ORDER BY cancel_asked_at LIMIT 100`, t.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []cancelRequest{}
	for rows.Next() {
		var c cancelRequest
		if err := rows.Scan(&c.Ref, &c.Why, &c.AskedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	h, err := s.hotelDB(t)
	if err != nil {
		return nil, err
	}
	open := out[:0]
	for _, c := range out {
		b, err := h.Stay(ctx, c.Ref)
		if err != nil || b.Status != "confirmed" {
			continue
		}
		if q, err := h.StayCancelQuote(ctx, c.Ref); err == nil {
			c.Paid, c.Back = q.PaidKobo, q.RefundKobo
		}
		c.Guest, c.Phone, c.Room, c.CheckIn, c.CheckOut = b.Guest.Name, b.Guest.Phone, b.RoomType, b.CheckIn, b.CheckOut
		open = append(open, c)
	}
	return open, nil
}

func (s *Server) ownerCancelRequests(w http.ResponseWriter, r *http.Request, t Tenant) {
	if r.Method == http.MethodPost {
		var in struct {
			Ref string `json:"ref"`
		}
		if err := readJSON(w, r, &in, 4096); err != nil {
			s.writeErr(w, err)
			return
		}
		if _, err := s.control.db.ExecContext(r.Context(), `UPDATE receipts SET cancel_seen_at=? WHERE tenant_id=? AND booking_ref=? AND cancel_asked_at!='' AND cancel_seen_at=''`, stamp(s.now()), t.ID, in.Ref); err != nil {
			s.writeErr(w, err)
			return
		}
	}
	list, err := s.cancelRequests(r.Context(), t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}
