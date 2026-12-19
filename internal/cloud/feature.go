package cloud

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"hms/internal/auth"
	"net/http"
	"strings"
	"time"
)

type placement struct {
	ID                                       int64
	Hotel, State, Start, End, Source, Status string
	Flag                                     bool
}
type offer struct {
	Week, Month          int64
	Slots                int
	State, Next7, Next30 string
	Ready                bool
	Items                []placement
}
type window struct {
	start, end string
	id         int64
}

func (s *Server) featureRoutes(m *http.ServeMux) {
	for _, method := range []string{"GET", "POST"} {
		m.HandleFunc(method+" /admin/api/featured", s.adminMay("marketing", s.adminFeature))
		m.HandleFunc(method+" /owner/api/featured", s.ownerAuth(s.ownerFeature))
	}
}
func featureOffer(tx *sql.Tx, id int64) (offer, error) {
	var o offer
	e := tx.QueryRow(`SELECT week_kobo,month_kobo,slots FROM billing_settings WHERE id=1`).Scan(&o.Week, &o.Month, &o.Slots)
	if e == nil && id != 0 {
		e = tx.QueryRow(`SELECT state,ready AND hidden_reason='' AND NOT suspended AND billing_state!='suspended' FROM tenants JOIN listings ON tenant_id=tenants.id WHERE tenants.id=?`, id).Scan(&o.State, &o.Ready)
	}
	return o, e
}

// A proposed interval must fit both at its start and at every later start.
// Endpoints are exclusive. Another placement for the same hotel also blocks it.
func nextSlot(tx *sql.Tx, o offer, id int64, start time.Time, duration time.Duration) (time.Time, error) {
	rows, e := tx.Query(`SELECT starts_at,ends_at,tenant_id FROM featured WHERE state=? AND status='active' AND ends_at>? ORDER BY starts_at`, o.State, stamp(start))
	if e != nil {
		return start, e
	}
	defer rows.Close()
	var all []window
	for rows.Next() {
		var w window
		if e = rows.Scan(&w.start, &w.end, &w.id); e != nil {
			return start, e
		}
		all = append(all, w)
	}
	if e = rows.Err(); e != nil {
		return start, e
	}
	for {
		a, b := stamp(start), stamp(start.Add(duration))
		advance := ""
		for _, p := range all {
			if p.start >= b || p.end <= a {
				continue
			}
			point := max(a, p.start)
			count := 0
			end := p.end
			for _, x := range all {
				if x.start <= point && point < x.end {
					count++
					end = min(end, x.end)
				}
			}
			if p.id == id {
				advance = p.end
				break
			}
			if count >= o.Slots {
				advance = end
				break
			}
		}
		if advance == "" {
			return start, nil
		}
		start, e = time.Parse(time.RFC3339, advance)
		if e != nil {
			return start, e
		}
	}
}
func (s *Server) adminFeature(w http.ResponseWriter, r *http.Request, a Admin) {
	ctx := r.Context()
	tx, e := s.control.db.BeginTx(ctx, nil)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	defer tx.Rollback()
	if r.Method == "POST" {
		var in struct {
			Action, Slug, Start, End string
			Week, Month, ID          int64
			Slots                    int
		}
		if e = readJSON(w, r, &in, 4096); e != nil {
			s.writeErr(w, e)
			return
		}
		var id int64
		switch in.Action {
		case "settings":
			if in.Week < 0 || in.Month < 0 || in.Week > 1000000000 || in.Month > 1000000000 || in.Slots < 1 || in.Slots > 100 {
				e = bad("Check prices and capacity")
				break
			}
			_, e = tx.Exec(`UPDATE billing_settings SET week_kobo=?,month_kobo=?,slots=? WHERE id=1`, in.Week, in.Month, in.Slots)
		case "grant":
			start, x := time.ParseInLocation("2006-01-02", in.Start, lagos())
			end, y := time.ParseInLocation("2006-01-02", in.End, lagos())
			if x != nil || y != nil || !start.Before(end) || !end.After(s.now()) {
				e = bad("Choose valid dates, ending in the future")
				break
			}
			if tx.QueryRow("SELECT id FROM tenants WHERE slug=?", in.Slug).Scan(&id) != nil {
				e = bad("Unknown hotel")
				break
			}
			o, err := featureOffer(tx, id)
			if err != nil || !o.Ready {
				e = bad("Hotel must be listed")
				break
			}
			next, err := nextSlot(tx, o, id, start, end.Sub(start))
			if err != nil || !next.Equal(start) {
				e = bad("Dates unavailable")
				break
			}
			_, e = tx.Exec(`INSERT INTO featured(tenant_id,state,starts_at,ends_at,source,amount_kobo,created_at,created_by,status) VALUES(?,?,?,?,'admin',0,?,?,'active')`, id, o.State, stamp(start), stamp(end), stamp(s.now()), a.Email)
		case "stop":
			if tx.QueryRow("SELECT tenant_id FROM featured WHERE id=? AND status='active'", in.ID).Scan(&id) != nil {
				e = bad("No active placement")
				break
			}
			_, e = tx.Exec("UPDATE featured SET status='stopped' WHERE id=?", in.ID)
		default:
			e = bad("Unknown action")
		}
		if e == nil {
			_, e = tx.Exec(`INSERT INTO admin_audit(admin_id,admin_email,action,tenant_id,details,created_at) VALUES(?,?,?,?,?,?)`, a.ID, a.Email, "featured_"+in.Action, id, fmt.Sprint(in), stamp(s.now()))
		}
		if e == nil {
			e = tx.Commit()
		}
		if e != nil {
			s.writeErr(w, e)
			return
		}
		writeJSON(w, 200, true)
		return
	}
	o, e := featureOffer(tx, 0)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	rows, e := tx.Query(`SELECT f.id,t.name,f.state,starts_at,ends_at,source,status,t.suspended OR t.billing_state='suspended' OR f.state!=t.state FROM featured f JOIN tenants t ON t.id=f.tenant_id WHERE (ends_at>? AND status='active') OR status='review' ORDER BY f.id DESC LIMIT 200`, stamp(s.now()))
	if e != nil {
		s.writeErr(w, e)
		return
	}
	defer rows.Close()
	o.Items = []placement{}
	for rows.Next() {
		var p placement
		if e = rows.Scan(&p.ID, &p.Hotel, &p.State, &p.Start, &p.End, &p.Source, &p.Status, &p.Flag); e != nil {
			s.writeErr(w, e)
			return
		}
		o.Items = append(o.Items, p)
	}
	writeJSON(w, 200, o)
}
func (s *Server) ownerFeature(w http.ResponseWriter, r *http.Request, t Tenant) {
	ctx := r.Context()
	tx, e := s.control.db.BeginTx(ctx, nil)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	defer tx.Rollback()
	o, e := featureOffer(tx, t.ID)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	now := s.now().UTC().Truncate(time.Second)
	week, e := nextSlot(tx, o, t.ID, now, 7*24*time.Hour)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	month, e := nextSlot(tx, o, t.ID, now, 30*24*time.Hour)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	o.Next7 = stamp(week)
	o.Next30 = stamp(month)
	if r.Method == "GET" {
		writeJSON(w, 200, o)
		return
	}
	var in struct {
		Days   int
		Amount int64
	}
	if e = readJSON(w, r, &in, 4096); e != nil {
		s.writeErr(w, e)
		return
	}
	price, next := o.Week, week
	if in.Days == 30 {
		price, next = o.Month, month
	}
	if !o.Ready || !s.cfg.Paystack.enabled() || price == 0 || price != in.Amount || in.Days != 7 && in.Days != 30 || next.After(now) {
		s.writeErr(w, bad("Placement unavailable. Check current price and dates."))
		return
	}
	ref := "feat-" + strings.ReplaceAll(auth.RandomToken(16), "_", "-")
	_, e = tx.Exec(`INSERT INTO featured(tenant_id,state,starts_at,ends_at,source,amount_kobo,paystack_ref,created_at,created_by,status,days) VALUES(?,?,?,?,'paid',?,?,?,?,'pending',?)`, t.ID, o.State, stamp(now), stamp(now.AddDate(0, 0, in.Days)), price, ref, stamp(now), t.Slug, in.Days)
	if e == nil {
		e = tx.Commit()
	}
	if e != nil {
		s.writeErr(w, e)
		return
	}
	email, e := s.checkoutEmail(ctx, t.ID)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	u, e := s.cfg.Paystack.Initialize(ctx, email, price, ref, s.cfg.PublicURL+"/owner/", "", map[string]any{"kind": "featured", "tenant_id": t.ID})
	if e != nil {
		s.writeErr(w, e)
		return
	}
	writeJSON(w, 200, map[string]string{"url": u})
}
func (s *Server) checkoutEmail(ctx context.Context, id int64) (string, error) {
	email, e := s.control.OwnerEmail(ctx, id)
	if email == "" {
		// Paystack needs an email; receipts for owners without one go to the
		// platform. Saved cards keep the email they were saved with.
		email = fmt.Sprintf("billing+%d@%s", id, Brand())
	}
	return email, e
}
func (s *Server) featurePaid(ctx context.Context, ref string, amount int64) error {
	tx, e := s.control.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var id, price int64
	var state string
	var days int
	e = tx.QueryRow(`SELECT tenant_id,amount_kobo,state,days FROM featured WHERE paystack_ref=? AND status='pending'`, ref).Scan(&id, &price, &state, &days)
	if errors.Is(e, sql.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	o, e := featureOffer(tx, id)
	if e != nil {
		return e
	}
	now := s.now().UTC().Truncate(time.Second)
	duration := time.Duration(days) * 24 * time.Hour
	next, e := nextSlot(tx, o, id, now, duration)
	if e != nil {
		return e
	}
	status := "active"
	if price != amount || !o.Ready || state != o.State || !next.Equal(now) {
		status = "review"
	}
	_, e = tx.Exec("UPDATE featured SET status=?,starts_at=?,ends_at=? WHERE paystack_ref=?", status, stamp(now), stamp(now.Add(duration)), ref)
	if e != nil {
		return e
	}
	return tx.Commit()
}
