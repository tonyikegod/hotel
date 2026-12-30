package cloud

import (
	"context"
	"database/sql"
	"errors"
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
	Stayed         string // "December 2026"; empty for reviews from before T189
	Parts          string // "Cleanliness 4 · Staff 5"
	Sent           string // when it was posted
	Reported       bool   // someone at ghms.ng is to look at it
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
	month := ""
	if len(b.CheckOut) >= 7 {
		month = b.CheckOut[:7]
	}
	// The invitation and its message are saved together: the link is only
	// ever in the message, so one without the other could never be used, and
	// the guest would never be asked again.
	tx, e := s.control.db.BeginTx(ctx, nil)
	if e != nil {
		return
	}
	defer tx.Rollback()
	res, e := tx.ExecContext(ctx, `INSERT OR IGNORE INTO stay_reviews(tenant_id,booking_ref,token_hash,created_at,stayed) VALUES(?,?,?,?,?)`, t.ID, ref, auth.HashToken(token), stamp(s.now()), month)
	if e != nil {
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return
	}
	if s.guests.put(ctx, tx, job) != nil || tx.Commit() != nil {
		return
	}
	s.guests.nudge()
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
	type part struct {
		reviewPart
		Got int
	}
	show := func(status int, msg string) {
		got, open := []part{}, false
		for _, p := range reviewParts {
			n, _ := strconv.Atoi(r.PostForm.Get(p.Key))
			got, open = append(got, part{p, n}), open || n > 0
		}
		rating, _ := strconv.Atoi(r.PostForm.Get("rating"))
		s.page(w, status, "review", map[string]any{"Hotel": name, "Error": msg, "Rating": rating, "Comment": r.PostForm.Get("comment"), "Parts": got, "Open": open, "Five": []int{1, 2, 3, 4, 5}})
	}
	if r.Method == "GET" {
		show(200, "")
		return
	}
	if !httpSize(w, r) {
		http.Error(w, "Invalid form", 400)
		return
	}
	rating, _ := strconv.Atoi(r.PostForm.Get("rating"))
	msg := strings.TrimSpace(r.PostForm.Get("comment"))
	if rating < 1 || rating > 5 || msg == "" || len([]rune(msg)) > 1000 {
		show(400, "Choose 1 to 5 and write a comment of up to 1,000 letters.")
		return
	}
	msg = hideCards(msg)
	set, args := "rating=?,comment=?,submitted_at=?,token_hash=NULL", []any{rating, msg, stamp(s.now())}
	for _, p := range reviewParts {
		v := r.PostForm.Get(p.Key)
		n, e := strconv.Atoi(v)
		if v != "" && (e != nil || n < 1 || n > 5) {
			show(400, "Rate each part from 1 to 5, or leave it as Not rated.")
			return
		}
		set, args = set+","+p.Key+"=?", append(args, n)
	}
	res, e := s.control.db.ExecContext(ctx, `UPDATE stay_reviews SET `+set+` WHERE token_hash=? AND rating IS NULL`, append(args, hash)...)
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
	return s.someReviews(ctx, tid, 0, limit, 0)
}

const reviewCols = `SELECT v.id,t.slug,v.rating,v.comment,v.reply,v.stayed,v.clean,v.staff,v.comfort,v.place,v.facilities,v.value,v.submitted_at,EXISTS(SELECT 1 FROM review_reports x WHERE x.review_id=v.id AND x.decided='')
	FROM stay_reviews v JOIN tenants t ON v.tenant_id=t.id WHERE v.removed=0 AND v.rating IS NOT NULL AND `

func scanReview(row interface{ Scan(...any) error }) (v stayReview, err error) {
	got, month := make([]int, len(reviewParts)), ""
	err = row.Scan(&v.ID, &v.Slug, &v.Rating, &v.Comment, &v.Reply, &month, &got[0], &got[1], &got[2], &got[3], &got[4], &got[5], &v.Sent, &v.Reported)
	v.Stayed, v.Parts = stayedIn(month), partsLine(got)
	return v, err
}

func (s *Server) oneReview(ctx context.Context, tid, id int64) (stayReview, error) {
	return scanReview(s.control.db.QueryRowContext(ctx, reviewCols+`v.tenant_id=? AND v.id=?`, tid, id))
}

// someReviews lists newest first; tid 0 is every hotel, stars 0 every rating.
func (s *Server) someReviews(ctx context.Context, tid int64, stars, limit, skip int) ([]stayReview, error) {
	where, args := `1`, []any{}
	if tid != 0 {
		where, args = where+` AND v.tenant_id=?`, append(args, tid)
	}
	if stars != 0 {
		where, args = where+` AND v.rating=?`, append(args, stars)
	}
	rows, e := s.control.db.QueryContext(ctx, reviewCols+where+` ORDER BY v.submitted_at DESC,v.id DESC LIMIT ? OFFSET ?`, append(args, limit, skip)...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []stayReview{}
	for rows.Next() {
		v, e := scanReview(rows)
		if e != nil {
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
			SMS    *bool
			ID     int64
			Reply  string
			Report string // what is wrong, one of reviewWhy; Words says more
			Words  string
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
		} else if in.Report != "" {
			_, e := s.oneReview(ctx, t.ID, in.ID)
			if errors.Is(e, sql.ErrNoRows) {
				http.Error(w, "Missing review", 404)
				return
			}
			if e == nil {
				e = s.fileReport(ctx, in.ID, in.Report, in.Words, true)
			}
			if e != nil {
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
	spread, e := s.reviewSpread(ctx, t.ID)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	writeJSON(w, 200, map[string]any{"items": list, "sms": sms, "spread": spread})
}
func (s *Server) adminReviews(w http.ResponseWriter, r *http.Request, a Admin) {
	ctx := r.Context()
	if r.Method == "POST" {
		var in struct {
			ID     int64
			Reason string
			Keep   bool // the report was looked at and the review stays
			// About a removed review (T195): "back" or "stays_off".
			Removed string
		}
		if readJSON(w, r, &in, 4096) != nil || strings.TrimSpace(in.Reason) == "" {
			s.writeErr(w, bad("Give a reason"))
			return
		}
		if in.Removed != "" {
			if in.Removed != "back" && in.Removed != "stays_off" {
				s.writeErr(w, bad("choose what to do"))
				return
			}
			s.reply(w, map[string]bool{"ok": true}, s.decideRemoved(ctx, a, in.ID, in.Removed == "back", in.Reason))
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
		how, act := "removed", "remove_review"
		if in.Keep {
			how, act = "kept", "keep_review"
		}
		open, e := decideReport(tx, in.ID, how, a.Email, stamp(s.now()))
		if e == nil && in.Keep && !open {
			s.writeErr(w, bad("someone has already decided on this report"))
			return
		}
		if e == nil && !in.Keep {
			_, e = tx.Exec("UPDATE stay_reviews SET removed=1 WHERE id=?", in.ID)
		}
		if e == nil {
			_, e = tx.Exec(`INSERT INTO admin_audit(admin_id,admin_email,action,tenant_id,details,created_at) VALUES(?,?,?,?,?,?)`, a.ID, a.Email, act, tid, strconv.FormatInt(in.ID, 10)+" "+in.Reason, stamp(s.now()))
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
