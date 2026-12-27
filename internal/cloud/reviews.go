package cloud

import (
	"context"
	"fmt"
	"hms/internal/auth"
	"hms/internal/hotel"
	"net/http"
	"strconv"
	"strings"
)

type stayReview struct {
	ID             int64
	Slug           string
	Rating         int
	Comment, Reply string
}

func (s *Server) reviewRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /review/{token}", s.guestReview)
	m.HandleFunc("POST /review/{token}", s.guestReview)
	for _, method := range []string{"GET", "POST"} {
		m.HandleFunc(method+" /owner/api/reviews", s.ownerAuth(s.ownerReviews))
		m.HandleFunc(method+" /admin/api/reviews", s.adminMay("support", s.adminReviews))
	}
}
func (s *Server) inviteReview(ctx context.Context, t Tenant, h *hotel.Hotel, ref string) {
	if t.Suspended || billingSuspended(t) || !t.NotifyGuests || !s.emailProvider().enabled() && !s.smsProvider().enabled() {
		return
	}
	ref = h.StayRef(ctx, ref) // rooms booked together: one invitation, when the last has left
	b, e := h.Stay(ctx, ref)
	if e != nil || b.Status != "checked_out" {
		return
	}
	var sms bool
	if s.control.db.QueryRowContext(ctx, "SELECT review_sms FROM listings WHERE tenant_id=?", t.ID).Scan(&sms) != nil {
		return
	}
	sms = sms && s.smsProvider().enabled() && mobile(b.Guest.Phone) != ""
	email := s.emailProvider().enabled() && strings.Contains(b.Guest.Email, "@")
	if !sms && !email {
		return
	}
	token := auth.RandomToken(24)
	res, e := s.control.db.ExecContext(ctx, `INSERT OR IGNORE INTO stay_reviews(tenant_id,booking_ref,token_hash,created_at) VALUES(?,?,?,?)`, t.ID, ref, auth.HashToken(token), stamp(s.now()))
	if e != nil {
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return
	}
	link := s.cfg.PublicURL + "/review/" + token
	job := guestJob{tenant: t.ID, purpose: "review", booking: ref, dedupe: fmt.Sprintf("booking|%d|%s|review", t.ID, ref), Hotel: t.Name, Subject: "How was your stay?"}
	if email {
		job.Email = b.Guest.Email
		job.Mail = "Thank you for staying at " + t.Name + ". Share a review of your stay using this private, single-use link:\n" + link
	}
	if sms && len(link) <= 120 {
		job.Phone = b.Guest.Phone
		job.SMS = Brand() + " - Rate your stay: " + link
	}
	s.guests.add(job)
}
func (s *Server) guestReview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex")
	hash := auth.HashToken(r.PathValue("token"))
	ctx := r.Context()
	var name string
	if s.control.db.QueryRowContext(ctx, `SELECT t.name FROM tenants t JOIN stay_reviews v ON v.tenant_id=t.id WHERE token_hash=? AND rating IS NULL`, hash).Scan(&name) != nil {
		http.Error(w, "Invalid or already used review link", 410)
		return
	}
	if r.Method == "GET" {
		s.page(w, 200, "review", name)
		return
	}
	if !httpSize(w, r) {
		http.Error(w, "Invalid form", 400)
		return
	}
	rating, _ := strconv.Atoi(r.PostForm.Get("rating"))
	msg := strings.TrimSpace(r.PostForm.Get("comment"))
	if rating < 1 || rating > 5 || msg == "" || len([]rune(msg)) > 1000 {
		http.Error(w, "Choose 1–5 and add a comment up to 1,000 characters.", 400)
		return
	}
	res, e := s.control.db.ExecContext(ctx, `UPDATE stay_reviews SET rating=?,comment=?,submitted_at=?,token_hash=NULL WHERE token_hash=? AND rating IS NULL`, rating, msg, stamp(s.now()), hash)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		http.Error(w, "Link already used", 410)
		return
	}
	s.page(w, 200, "message", map[string]any{"Title": "Thank you", "Text": "Your review has been posted."})
}
func (s *Server) readReviews(ctx context.Context, tid int64, limit int) ([]stayReview, error) {
	rows, e := s.control.db.QueryContext(ctx, `SELECT v.id,t.slug,v.rating,v.comment,v.reply FROM stay_reviews v JOIN tenants t ON v.tenant_id=t.id WHERE v.removed=0 AND v.rating IS NOT NULL AND (?=0 OR v.tenant_id=?) ORDER BY submitted_at DESC LIMIT ?`, tid, tid, limit)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []stayReview{}
	for rows.Next() {
		var v stayReview
		if e = rows.Scan(&v.ID, &v.Slug, &v.Rating, &v.Comment, &v.Reply); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *Server) ownerReviews(w http.ResponseWriter, r *http.Request, t Tenant) {
	ctx := r.Context()
	if r.Method == "POST" {
		var in struct {
			SMS   *bool
			ID    int64
			Reply string
		}
		if e := readJSON(w, r, &in, 8192); e != nil {
			s.writeErr(w, e)
			return
		}
		if in.SMS != nil {
			if _, e := s.control.db.ExecContext(ctx, `UPDATE listings SET review_sms=? WHERE tenant_id=?`, *in.SMS, t.ID); e != nil {
				s.writeErr(w, e)
				return
			}
		} else {
			if len([]rune(in.Reply)) > 1000 {
				s.writeErr(w, bad("Reply too long"))
				return
			}
			res, e := s.control.db.ExecContext(ctx, `UPDATE stay_reviews SET reply=? WHERE tenant_id=? AND id=? AND rating IS NOT NULL AND removed=0`, strings.TrimSpace(in.Reply), t.ID, in.ID)
			if e != nil {
				s.writeErr(w, e)
				return
			}
			if n, _ := res.RowsAffected(); n != 1 {
				http.Error(w, "Missing review", 404)
				return
			}
		}
	}
	var sms bool
	if e := s.control.db.QueryRowContext(ctx, "SELECT review_sms FROM listings WHERE tenant_id=?", t.ID).Scan(&sms); e != nil {
		s.writeErr(w, e)
		return
	}
	list, e := s.readReviews(ctx, t.ID, 100)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	writeJSON(w, 200, map[string]any{"items": list, "sms": sms})
}
func (s *Server) adminReviews(w http.ResponseWriter, r *http.Request, a Admin) {
	ctx := r.Context()
	if r.Method == "POST" {
		var in struct {
			ID     int64
			Reason string
		}
		if readJSON(w, r, &in, 4096) != nil || strings.TrimSpace(in.Reason) == "" {
			s.writeErr(w, bad("Give a reason"))
			return
		}
		tx, e := s.control.db.BeginTx(ctx, nil)
		if e != nil {
			s.writeErr(w, e)
			return
		}
		defer tx.Rollback()
		var tid int64
		if tx.QueryRow(`SELECT tenant_id FROM stay_reviews WHERE id=? AND rating IS NOT NULL AND removed=0`, in.ID).Scan(&tid) != nil {
			http.NotFound(w, r)
			return
		}
		_, e = tx.Exec("UPDATE stay_reviews SET removed=1 WHERE id=?", in.ID)
		if e == nil {
			_, e = tx.Exec(`INSERT INTO admin_audit(admin_id,admin_email,action,tenant_id,details,created_at) VALUES(?,?,'remove_review',?,?,?)`, a.ID, a.Email, tid, strconv.FormatInt(in.ID, 10)+" "+in.Reason, stamp(s.now()))
		}
		if e == nil {
			e = tx.Commit()
		}
		if e != nil {
			s.writeErr(w, e)
			return
		}
	}
	list, e := s.readReviews(ctx, 0, 100)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	writeJSON(w, 200, list)
}
