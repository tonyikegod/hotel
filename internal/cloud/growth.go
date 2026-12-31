package cloud

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type metric struct {
	ID          int64
	Day, Action string
}
type activity struct {
	sync.Mutex
	counts map[metric]int
}

func (s *Server) countTap(id int64, action string) {
	a := &s.metrics
	a.Lock()
	defer a.Unlock()
	if a.counts == nil {
		a.counts = make(map[metric]int)
	}
	a.counts[metric{id, s.now().In(lagos()).Format("2006-01-02"), action}]++
}
func (s *Server) flushMetrics(ctx context.Context) {
	a := &s.metrics
	a.Lock()
	counts := a.counts
	a.counts = nil
	a.Unlock()
	if len(counts) == 0 {
		return
	}
	tx, e := s.control.db.BeginTx(ctx, nil)
	if e == nil {
		defer tx.Rollback()
		for k, n := range counts {
			if _, e = tx.Exec(`INSERT INTO listing_stats VALUES(?,?,?,?) ON CONFLICT(tenant_id,day,action) DO UPDATE SET total=total+excluded.total`, k.ID, k.Day, k.Action, n); e != nil {
				break
			}
		}
		if e == nil {
			e = tx.Commit()
		}
	}
	if e != nil {
		a.Lock()
		if a.counts == nil {
			a.counts = map[metric]int{}
		}
		for k, n := range counts {
			a.counts[k] += n
		}
		a.Unlock()
	}
}
func (s *Server) growthRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /api/tap/{slug}/{kind}", func(w http.ResponseWriter, r *http.Request) {
		action := r.PathValue("kind")
		switch action {
		case "card", "call", "whatsapp", "directions":
		default:
			http.NotFound(w, r)
			return
		}
		if !s.limiter.allow("tap|" + s.clientIP(r)) {
			w.WriteHeader(429)
			return
		}
		s.directory.RLock()
		list := s.directory.list
		s.directory.RUnlock()
		for _, h := range list {
			if h.Slug == r.PathValue("slug") {
				s.countTap(h.ID, action)
				break
			}
		}
		w.WriteHeader(204)
	})
	m.HandleFunc("POST /demo", s.enquiry)
	m.HandleFunc("POST /report/{slug}", s.enquiry)
	m.HandleFunc("POST /report", s.enquiry) // the hotel is chosen in the form
	m.HandleFunc("GET /owner/api/traffic", s.ownerAuth(s.traffic))
	m.HandleFunc("GET /admin/api/directory", s.adminMay("support", s.moderation))
	m.HandleFunc("POST /admin/api/directory", s.adminAuth(s.moderation))
}
func (s *Server) traffic(w http.ResponseWriter, r *http.Request, t Tenant) {
	rows, e := s.control.db.QueryContext(r.Context(), `SELECT day,action,total FROM listing_stats WHERE tenant_id=? AND day>=? ORDER BY day DESC,action`, t.ID, s.now().In(lagos()).AddDate(0, 0, -29).Format("2006-01-02"))
	if e != nil {
		s.writeErr(w, e)
		return
	}
	defer rows.Close()
	var days int
	out := []string{}
	for rows.Next() {
		var day, kind string
		var n int
		if e = rows.Scan(&day, &kind, &n); e != nil {
			s.writeErr(w, e)
			return
		}
		out = append(out, fmt.Sprintf("%s · %s · %d", day, kind, n))
	}
	rows.Close()
	if e = s.control.db.QueryRow("SELECT referral_days FROM billing_settings").Scan(&days); e != nil {
		s.writeErr(w, e)
		return
	}
	writeJSON(w, 200, map[string]any{"counts": out, "days": days, "link": s.cfg.PublicURL + "/signup?ref=" + t.Slug})
}
func (s *Server) enquiry(w http.ResponseWriter, r *http.Request) {
	if !s.limiter.allow("lead|"+s.clientIP(r)) || !httpSize(w, r) {
		http.Error(w, "Try later", 429)
		return
	}
	v := r.PostForm.Get
	slug := r.PathValue("slug")
	if r.URL.Path == "/report" {
		if slug = v("slug"); slug == "" {
			slug = "-" // no hotel chosen: refused below, never taken for a demo
		}
	}
	kind, details := "report", strings.TrimSpace(v("problem"))
	if slug == "" && v("kind") == "contact" { // T70: the Contact page
		kind = "contact"
		name, reach, msg := strings.TrimSpace(v("name")), strings.TrimSpace(v("reach")), strings.TrimSpace(v("message"))
		if name == "" || len(name) > 100 || reach == "" || len(reach) > 160 || msg == "" {
			http.Error(w, "Enter your name, a mobile number or email we can reply to, and your message.", 400)
			return
		}
		// Older enquiry forms did not distinguish hotel searches from messages.
		// A direct message explicitly addressed to the team is always delivered.
		if v("route") != "team" && len(msg) <= 500 && classifyConcierge(msg).Role == "guest" {
			c := conciergeView{Question: msg, Role: "guest", Message: "We can help you find a hotel. Choose your location below, or send your message directly to the team."}
			s.renderConcierge(w, r, c)
			return
		}
		details = name + " · " + reach + ": " + msg
	} else if slug == "" {
		kind = "demo"
		phone := mobile(v("phone"))
		rooms, _ := strconv.Atoi(v("rooms"))
		if phone == "" || rooms <= 0 || rooms > 100000 || strings.TrimSpace(v("name")) == "" || strings.TrimSpace(v("city")) == "" {
			http.Error(w, "Check your name, Nigerian mobile, city and room count.", 400)
			return
		}
		details = fmt.Sprintf("%s · %s · %s · %d rooms", v("name"), phone, v("city"), rooms)
	} else if !slugRe.MatchString(slug) {
		http.NotFound(w, r)
		return
	}
	if details == "" || len(details) > 1000 {
		http.Error(w, "Enter a brief message.", 400)
		return
	}
	_, e := s.control.db.ExecContext(r.Context(), `INSERT INTO enquiries(kind,slug,details,created_at) VALUES(?,?,?,?)`, kind, slug, details, stamp(s.now()))
	if e != nil {
		s.writeErr(w, e)
		return
	}
	s.notifyPlatform(r.Context(), "New "+kind+" "+slug+" on "+Brand()+". See Admin → Directory.")
	s.page(w, 200, "message", map[string]any{"Title": "Thank you", "Text": "Your message has reached the " + Brand() + " team."})
}
func (s *Server) moderation(w http.ResponseWriter, r *http.Request, a Admin) {
	ctx := r.Context()
	db := s.control.db
	if r.Method == "GET" {
		var days int
		if e := db.QueryRowContext(ctx, "SELECT referral_days FROM billing_settings").Scan(&days); e != nil {
			s.writeErr(w, e)
			return
		}
		rows, e := db.QueryContext(ctx, `SELECT id,created_at,kind,slug,details,done_at,done_by,note FROM enquiries ORDER BY done_at!='',id DESC LIMIT 200`)
		if e != nil {
			s.writeErr(w, e)
			return
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id int64
			var at, k, slug, msg, done, by, note string
			if rows.Scan(&id, &at, &k, &slug, &msg, &done, &by, &note) == nil {
				items = append(items, map[string]any{"id": id, "at": at, "kind": k, "slug": slug, "text": msg, "done": done, "by": by, "note": note})
			}
		}
		writeJSON(w, 200, map[string]any{"items": items, "days": days})
		return
	}
	var in struct {
		Action, Slug, Reason string
		Days                 int
		ID                   int64
	}
	if e := readJSON(w, r, &in, 4096); e != nil {
		s.writeErr(w, e)
		return
	}
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	defer tx.Rollback()
	var id int64
	if in.Action != "reward" && in.Action != "done" && tx.QueryRow("SELECT id FROM tenants WHERE slug=?", in.Slug).Scan(&id) != nil {
		s.writeErr(w, bad("Unknown hotel"))
		return
	}
	switch in.Action {
	case "reward":
		if in.Days < 0 || in.Days > 365 {
			e = bad("Choose 0 to 365 days")
			break
		}
		_, e = tx.Exec("UPDATE billing_settings SET referral_days=?", in.Days)
	case "done":
		note := strings.TrimSpace(in.Reason)
		if len(note) < 5 || len(note) > 300 {
			e = bad("Write what you did, so the next person knows")
			break
		}
		var res sql.Result
		if res, e = tx.Exec("UPDATE enquiries SET done_at=?,done_by=?,note=? WHERE id=? AND done_at=''", stamp(s.now()), a.Email, note, in.ID); e == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				e = bad("Somebody has already dealt with this one")
			}
		}
	case "verify", "unverify":
		_, e = tx.Exec("UPDATE listings SET verified=?,dirty=dirty+1 WHERE tenant_id=?", in.Action == "verify", id)
	case "hide", "show":
		if in.Action == "show" {
			in.Reason = ""
		} else if strings.TrimSpace(in.Reason) == "" || len(in.Reason) > 300 {
			e = bad("Give a short reason")
			break
		}
		_, e = tx.Exec("UPDATE listings SET hidden_reason=?,dirty=dirty+1 WHERE tenant_id=?", in.Reason, id)
	default:
		e = bad("Unknown action")
	}
	if e == nil {
		_, e = tx.Exec(`INSERT INTO admin_audit(admin_id,admin_email,action,tenant_id,details,created_at) VALUES(?,?,?,?,?,?)`, a.ID, a.Email, "directory_"+in.Action, id, fmt.Sprint(in), stamp(s.now()))
	}
	if e == nil {
		e = tx.Commit()
	}
	if e != nil {
		s.writeErr(w, e)
		return
	}
	writeJSON(w, 200, true)
}

// Apply both T04 extensions inside the first paid invoice transaction.
func (c *Control) rewardReferral(tx *sql.Tx, id int64) error {
	var ref int64
	var days int
	e := tx.QueryRow(`SELECT referrer,days FROM referrals WHERE tenant_id=? AND rewarded_at IS NULL AND days>0 AND (SELECT count(*) FROM billing_invoices WHERE tenant_id=? AND status='paid' AND amount_kobo>0)=1`, id, id).Scan(&ref, &days)
	if e == sql.ErrNoRows {
		return nil
	}
	if e != nil {
		return e
	}
	for _, tid := range []int64{id, ref} {
		var old string
		if e = tx.QueryRow("SELECT due_date FROM subscriptions WHERE tenant_id=?", tid).Scan(&old); e != nil {
			return e
		}
		d, e := time.Parse("2006-01-02", old)
		if e != nil {
			return e
		}
		newDue := d.AddDate(0, 0, days).Format("2006-01-02")
		if _, e = tx.Exec("UPDATE subscriptions SET due_date=?,anchor_day=?,updated_at=? WHERE tenant_id=?", newDue, dayOf(newDue), c.ts(), tid); e != nil {
			return e
		}
		if _, e = tx.Exec("UPDATE billing_invoices SET status='void' WHERE tenant_id=? AND period_start=? AND status='open'", tid, old); e != nil {
			return e
		}
	}
	_, e = tx.Exec("UPDATE referrals SET rewarded_at=? WHERE tenant_id=?", c.ts(), id)
	return e
}
