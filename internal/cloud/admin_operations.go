package cloud

import (
	"database/sql"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type operationHotel struct {
	adminHotel
	State, Area, Address, Reason                                     string
	Pin, Listed, Verified, PhoneVerified, Notify, WhatsApp, Featured bool
	Lat, Lng                                                         int64
	SMS, SMSFailed, Email, WA, Failed, Tasks                         int
	LastSend                                                         string
}
type dailyUsage struct {
	Day                            string
	Joined, SMS, Email, WA, Failed int
}
type counters struct{ Accepted, Failed int }
type taskRow struct {
	ID, Hotel                                           int64
	Subject, Priority, Due, Author, Created, Closed, By string
}
type paymentRow struct {
	Hotel, Amount                       int64
	Reference, Booking, Status, Updated string
}

func (s *Server) adminOperations(w http.ResponseWriter, r *http.Request, a Admin) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days != 7 && days != 90 {
		days = 30
	}
	now := s.now()
	last := lagosDate(now)
	start, _ := time.ParseInLocation("2006-01-02", last, lagos())
	first := start.AddDate(0, 0, 1-days)
	from := lagosDate(first)
	ctx := r.Context()
	list, _, e := s.allRows(r)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	daily := make([]dailyUsage, days)
	index := map[string]*dailyUsage{}
	for i := range daily {
		d := lagosDate(first.AddDate(0, 0, i))
		daily[i].Day = d
		index[d] = &daily[i]
	}
	hotels := make([]operationHotel, len(list))
	ids := map[int64]*operationHotel{}
	for i, h := range list {
		hotels[i].adminHotel = h
		ids[h.ID] = &hotels[i]
		if v, e := time.Parse(time.RFC3339, h.CreatedAt); e == nil {
			if d := index[lagosDate(v)]; d != nil {
				d.Joined++
			}
		}
	}
	db := s.control.db
	query := func(q string, scan func(*sql.Rows) error, args ...any) error {
		rows, e := db.QueryContext(ctx, q, args...)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			if e = scan(rows); e != nil {
				return e
			}
		}
		return rows.Err()
	}
	e = query(`SELECT t.id,t.state,t.area,t.address,t.lat_e6 IS NOT NULL AND t.lng_e6 IS NOT NULL,
 coalesce(t.lat_e6,0),coalesce(t.lng_e6,0),coalesce(l.ready,0) AND l.hidden_reason='' AND NOT t.suspended AND t.billing_state!='suspended',
 coalesce(l.verified,0),coalesce(nullif(l.hidden_reason,''),l.why_not,''),t.notify_guests,t.whatsapp,
 EXISTS(SELECT 1 FROM owners WHERE tenant_id=t.id AND phone_verified_at IS NOT NULL),
 EXISTS(SELECT 1 FROM featured WHERE tenant_id=t.id AND status='active' AND starts_at<=? AND ends_at>?),
 (SELECT count(*) FROM support_tasks WHERE tenant_id=t.id AND closed_at IS NULL)
 FROM tenants t LEFT JOIN listings l ON l.tenant_id=t.id`, func(rows *sql.Rows) error {
		var id int64
		var h operationHotel
		if e := rows.Scan(&id, &h.State, &h.Area, &h.Address, &h.Pin, &h.Lat, &h.Lng, &h.Listed, &h.Verified, &h.Reason, &h.Notify, &h.WhatsApp, &h.PhoneVerified, &h.Featured, &h.Tasks); e != nil {
			return e
		}
		if p := ids[id]; p != nil {
			h.adminHotel = p.adminHotel
			*p = h
		}
		return nil
	}, stamp(now), stamp(now))
	if e != nil {
		s.writeErr(w, e)
		return
	}
	purpose := map[string]counters{}
	platform := operationHotel{}
	ids[0] = &platform
	e = query(`SELECT day,tenant_id,channel,purpose,accepted,failed,last_at FROM message_usage WHERE day BETWEEN ? AND ?`, func(rows *sql.Rows) error {
		var day, ch, p, lastAt string
		var id int64
		var ok, fail int
		if e := rows.Scan(&day, &id, &ch, &p, &ok, &fail, &lastAt); e != nil {
			return e
		}
		d, h := index[day], ids[id]
		if d == nil || h == nil {
			return nil
		}
		switch ch {
		case "sms":
			h.SMS += ok
			h.SMSFailed += fail
			d.SMS += ok
		case "email":
			h.Email += ok
			d.Email += ok
		case "whatsapp":
			h.WA += ok
			d.WA += ok
		}
		h.Failed += fail
		d.Failed += fail
		if lastAt > h.LastSend {
			h.LastSend = lastAt
		}
		key := ch + " · " + p
		n := purpose[key]
		n.Accepted += ok
		n.Failed += fail
		purpose[key] = n
		return nil
	}, from, last)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	stages := map[string]int{"code": 0, "hotel": 0, "location": 0, "review": 0}
	// Count a phone once at its most advanced active step. The smaller T70
	// steps count with the old stage they belong to (hotel details, location). Never count
	// completed owners, reset attempts, or earlier replaced sessions.
	e = query(`SELECT stage,count(*) FROM (SELECT MAX(CASE step WHEN 'review' THEN 3 WHEN 'location' THEN 2 WHEN 'address' THEN 2 WHEN 'hotel' THEN 1 WHEN 'owner' THEN 1 WHEN 'plan' THEN 1 ELSE 0 END) stage
 FROM signups s WHERE purpose='signup' AND tenant_id IS NULL AND step IN ('code','hotel','owner','plan','location','address','review')
 AND ((verified_at IS NOT NULL AND updated_at>=?) OR (verified_at IS NULL AND code_expires_at>? AND code_hash!='' AND code_tries<5))
 AND NOT EXISTS(SELECT 1 FROM owners o WHERE o.phone=s.phone) GROUP BY phone) GROUP BY stage`, func(rows *sql.Rows) error {
		var n, k int
		if e := rows.Scan(&k, &n); e != nil {
			return e
		}
		stages[[]string{"code", "hotel", "location", "review"}[k]] = n
		return nil
	}, stamp(now.AddDate(0, 0, -30)), stamp(now))
	if e != nil {
		s.writeErr(w, e)
		return
	}
	var since string
	var used int
	e = db.QueryRowContext(ctx, "SELECT started,(SELECT count(*) FROM signups WHERE created_at>?) FROM usage_start WHERE id=1", stamp(now.Add(-24*time.Hour))).Scan(&since, &used)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	payments := []paymentRow{}
	e = query(`SELECT tenant_id,amount_kobo,reference,booking_ref,status,updated_at FROM payments WHERE updated_at>=? OR status IN ('paid','refund_needed') ORDER BY status='refund_needed' DESC,status='paid' DESC,updated_at DESC LIMIT 100`, func(rows *sql.Rows) error {
		var p paymentRow
		if e := rows.Scan(&p.Hotel, &p.Amount, &p.Reference, &p.Booking, &p.Status, &p.Updated); e != nil {
			return e
		}
		payments = append(payments, p)
		return nil
	}, stamp(first))
	if e != nil {
		s.writeErr(w, e)
		return
	}
	// Return bounded hotel pages even if the installation grows beyond 200 hotels.
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	pages := max(1, (len(hotels)+199)/200)
	page = min(pages, max(1, page))
	writeJSON(w, 200, map[string]any{"hotels": hotels[(page-1)*200 : min(page*200, len(hotels))], "pages": pages, "daily": daily, "platform": platform, "purpose": purpose, "stages": stages, "start": since, "used": used, "cap": otpLimit(), "payments": payments, "today": last, "at": stamp(now)})
}

func (s *Server) adminTasks(w http.ResponseWriter, r *http.Request, a Admin) {
	ctx := r.Context()
	if r.Method == "POST" {
		var in struct {
			ID, Hotel                      int64
			Subject, Priority, Due, Action string
		}
		if e := readJSON(w, r, &in, 4096); e != nil {
			s.writeErr(w, e)
			return
		}
		tx, e := s.control.db.BeginTx(ctx, nil)
		if e != nil {
			s.writeErr(w, e)
			return
		}
		defer tx.Rollback()
		var res sql.Result
		now := stamp(s.now())
		switch in.Action {
		case "create":
			in.Subject = strings.TrimSpace(in.Subject)
			_, err := time.Parse("2006-01-02", in.Due)
			if err != nil || len(in.Subject) < 2 || len(in.Subject) > 220 || (in.Priority != "normal" && in.Priority != "urgent") {
				s.writeErr(w, bad("choose a priority, due date and short task"))
				return
			}
			res, e = tx.Exec(`INSERT INTO support_tasks(tenant_id,subject,priority,due,author,created_at) SELECT id,?,?,?,?,? FROM tenants WHERE id=?`, in.Subject, in.Priority, in.Due, a.Email, now, in.Hotel)
			if e == nil {
				in.ID, e = res.LastInsertId()
			}
		case "close", "reopen":
			if in.Action == "close" {
				res, e = tx.Exec("UPDATE support_tasks SET closed_at=?,closed_by=? WHERE id=? AND tenant_id=? AND closed_at IS NULL", now, a.Email, in.ID, in.Hotel)
			} else {
				res, e = tx.Exec("UPDATE support_tasks SET closed_at=NULL,closed_by=NULL WHERE id=? AND tenant_id=? AND closed_at IS NOT NULL", in.ID, in.Hotel)
			}
		default:
			s.writeErr(w, bad("invalid task action"))
			return
		}
		if e != nil {
			s.writeErr(w, e)
			return
		}
		if n, _ := res.RowsAffected(); n != 1 {
			s.writeErr(w, bad("refresh and check this task"))
			return
		}
		_, e = tx.Exec("INSERT INTO admin_audit(admin_id,admin_email,tenant_id,action,details,created_at) VALUES(?,?,?,?,?,?)", a.ID, a.Email, in.Hotel, "task_"+in.Action, strconv.FormatInt(in.ID, 10), now)
		if e == nil {
			e = tx.Commit()
		}
		if e != nil {
			s.writeErr(w, e)
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	closed := r.URL.Query().Get("closed") == "1"
	rows, e := s.control.db.QueryContext(ctx, `SELECT id,tenant_id,subject,priority,due,author,created_at,coalesce(closed_at,''),coalesce(closed_by,'') FROM support_tasks WHERE (closed_at IS NOT NULL)=? AND (?=0 OR id<?) ORDER BY id DESC LIMIT 100`, closed, before, before)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	defer rows.Close()
	out := []taskRow{}
	for rows.Next() {
		var t taskRow
		if e := rows.Scan(&t.ID, &t.Hotel, &t.Subject, &t.Priority, &t.Due, &t.Author, &t.Created, &t.Closed, &t.By); e != nil {
			s.writeErr(w, e)
			return
		}
		out = append(out, t)
	}
	if e = rows.Err(); e != nil {
		s.writeErr(w, e)
		return
	}
	writeJSON(w, 200, out)
}
