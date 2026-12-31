package cloud

import (
	"context"
	"database/sql"
	"encoding/csv"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// The overview's numbers, and the console's other lists: payments,
// subscription bills and files to download (T88).

type dailyUsage struct {
	Day                            string
	Joined, SMS, Email, WA, Failed int
}
type counters struct{ Accepted, Failed int }

// adminSummary is everything the overview needs about registered hotels, in
// one small answer. It never lists them.
func (s *Server) adminSummary(w http.ResponseWriter, r *http.Request, a Admin) {
	v := r.URL.Query()
	at := s.lookAtFigures(r.Context(), v.Get("fresh") == "1")
	days, _ := strconv.Atoi(v.Get("days"))
	out, err := s.summary(r.Context(), s.ask(days))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	out["figures"] = at
	if !a.may("money") {
		delete(out, "money")
	}
	writeJSON(w, http.StatusOK, out)
}

// adminOperations is the summary with a page of hotels.
func (s *Server) adminOperations(w http.ResponseWriter, r *http.Request, a Admin) {
	v := r.URL.Query()
	s.lookAtFigures(r.Context(), v.Get("fresh") == "1")
	days, _ := strconv.Atoi(v.Get("days"))
	out, err := s.summary(r.Context(), s.ask(days))
	if err == nil {
		var list map[string]any
		if list, err = s.listHotels(r.Context(), v); err == nil {
			for k, x := range list {
				out[k] = x
			}
		}
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) summary(ctx context.Context, q hotelAsk) (map[string]any, error) {
	counts, err := s.hotelCounts(ctx, q)
	if err != nil {
		return nil, err
	}
	money, err := s.moneyTotals(ctx)
	if err != nil {
		return nil, err
	}
	days := int(parseDay(q.today).Sub(parseDay(q.from)).Hours()/24) + 1
	daily := make([]dailyUsage, days)
	index := map[string]*dailyUsage{}
	for i := range daily {
		daily[i].Day = addDays(q.from, i)
		index[daily[i].Day] = &daily[i]
	}
	each := func(query string, scan func(*sql.Rows) error, args ...any) error {
		rows, err := s.control.db.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := scan(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	// Lagos is one hour ahead of UTC all year.
	err = each(`SELECT substr(datetime(created_at,'+1 hour'),1,10),count(*) FROM tenants WHERE created_at>=? GROUP BY 1`, func(rows *sql.Rows) error {
		var day string
		var n int
		err := rows.Scan(&day, &n)
		if d := index[day]; d != nil {
			d.Joined = n
		}
		return err
	}, stamp(q.since))
	if err != nil {
		return nil, err
	}
	purpose := map[string]counters{}
	err = each(`SELECT day,channel,purpose,sum(accepted),sum(failed) FROM message_usage WHERE day BETWEEN ? AND ? GROUP BY 1,2,3`, func(rows *sql.Rows) error {
		var day, ch, p string
		var ok, fail int
		if err := rows.Scan(&day, &ch, &p, &ok, &fail); err != nil {
			return err
		}
		if d := index[day]; d != nil {
			switch ch {
			case "sms":
				d.SMS += ok
			case "email":
				d.Email += ok
			case "whatsapp":
				d.WA += ok
			}
			d.Failed += fail
		}
		n := purpose[ch+" · "+p]
		purpose[ch+" · "+p] = counters{n.Accepted + ok, n.Failed + fail}
		return nil
	}, q.from, q.today)
	if err != nil {
		return nil, err
	}
	platform := adminHotel{}
	channels := map[string]map[string]any{}
	err = each(`SELECT tenant_id=0,channel,sum(accepted),sum(failed),max(last_at),coalesce(max(CASE WHEN accepted>0 THEN last_at END),''),coalesce(max(CASE WHEN failed>0 THEN last_at END),'') FROM message_usage WHERE day BETWEEN ? AND ? GROUP BY 1,2`, func(rows *sql.Rows) error {
		var ours bool
		var ch, last, good, bad string
		var ok, fail int
		if err := rows.Scan(&ours, &ch, &ok, &fail, &last, &good, &bad); err != nil {
			return err
		}
		if ours {
			platform.add(ch, ok, fail, last)
		}
		c := channels[ch]
		if c == nil {
			c = map[string]any{"accepted": 0, "failed": 0, "last_ok": "", "last_failed": ""}
			channels[ch] = c
		}
		c["accepted"], c["failed"] = c["accepted"].(int)+ok, c["failed"].(int)+fail
		c["last_ok"], c["last_failed"] = max(c["last_ok"].(string), good), max(c["last_failed"].(string), bad)
		return nil
	}, q.from, q.today)
	if err != nil {
		return nil, err
	}
	stages, err := s.signupStages(ctx, q.now)
	if err != nil {
		return nil, err
	}
	var since string
	var used, tasks, late, enquiries, help, reported int
	err = s.control.db.QueryRowContext(ctx, `SELECT started,(SELECT count(*) FROM signups WHERE created_at>?),(SELECT count(*) FROM support_tasks WHERE closed_at IS NULL),
 (SELECT count(*) FROM support_tasks WHERE closed_at IS NULL AND due<?),(SELECT count(*) FROM enquiries WHERE done_at=''),(SELECT count(*) FROM guest_help WHERE platform=1 AND status IN ('waiting_hotel','looking')),(SELECT count(*) FROM review_reports WHERE decided='')+(SELECT count(*) FROM review_appeals WHERE decided='') FROM usage_start WHERE id=1`,
		stamp(q.now.Add(-24*time.Hour)), q.today).Scan(&since, &used, &tasks, &late, &enquiries, &help, &reported)
	if err != nil {
		return nil, err
	}
	return map[string]any{"counts": counts, "money": money, "daily": daily, "platform": platform, "purpose": purpose, "channels": channels, "stages": stages,
		"start": since, "used": used, "cap": otpLimit(), "tasks": tasks, "tasks_late": late, "enquiries": enquiries, "guest_help": help, "reviews_reported": reported, "today": q.today, "from": q.from, "at": stamp(q.now)}, nil
}

// signupStages counts a phone once at its most advanced active step. The
// smaller T70 steps count with the old stage they belong to. Never counts
// completed owners, reset attempts, or earlier replaced sessions.
func (s *Server) signupStages(ctx context.Context, now time.Time) (map[string]int, error) {
	stages := map[string]int{"code": 0, "hotel": 0, "location": 0, "review": 0}
	rows, err := s.control.db.QueryContext(ctx, `SELECT stage,count(*) FROM (SELECT MAX(CASE step WHEN 'review' THEN 3 WHEN 'location' THEN 2 WHEN 'address' THEN 2 WHEN 'hotel' THEN 1 WHEN 'owner' THEN 1 WHEN 'plan' THEN 1 ELSE 0 END) stage
 FROM signups s WHERE purpose='signup' AND tenant_id IS NULL AND step IN ('code','hotel','owner','plan','location','address','review')
 AND ((verified_at IS NOT NULL AND updated_at>=?) OR (verified_at IS NULL AND code_expires_at>? AND code_hash!='' AND code_tries<5))
 AND NOT EXISTS(SELECT 1 FROM owners o WHERE o.phone=s.phone) GROUP BY phone) GROUP BY stage`, stamp(now.AddDate(0, 0, -30)), stamp(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		stages[[]string{"code", "hotel", "location", "review"}[k]] = n
	}
	return stages, rows.Err()
}

// pageRows answers with one page of a query on the control database, as a list of
// column names and values. order must end with something unique.
func (s *Server) pageRows(ctx context.Context, cols, from, where, order string, v vals, page, size int) (map[string]any, error) {
	var total int
	if err := s.rowOf(ctx, `SELECT count(*) FROM `+from+` WHERE `+where, v).Scan(&total); err != nil {
		return nil, err
	}
	page = min(page, max(1, (total+size-1)/size))
	rows, err := s.rowsOf(ctx, `SELECT `+cols+` FROM `+from+` WHERE `+where+` ORDER BY `+order+` LIMIT @size OFFSET @skip`, v.with("size", size).with("skip", (page-1)*size))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list, err := anyRows(rows)
	return map[string]any{"rows": list, "total": total, "page": page, "size": size}, err
}

func anyRows(rows *sql.Rows) ([]map[string]any, error) {
	names, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for rows.Next() {
		val, to := make([]any, len(names)), make([]any, len(names))
		for i := range val {
			to[i] = &val[i]
		}
		if err := rows.Scan(to...); err != nil {
			return nil, err
		}
		m := map[string]any{}
		for i, n := range names {
			if b, ok := val[i].([]byte); ok {
				val[i] = string(b)
			}
			m[n] = val[i]
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// find adds a search over some columns to a condition.
func find(where, columns string, v vals, text string) (string, vals) {
	for i, w := range strings.Fields(strings.ToLower(clip(text, 100))) {
		if i == 6 {
			break
		}
		k := "w" + strconv.Itoa(i)
		where += ` AND instr(lower(` + columns + `),@` + k + `)>0`
		v = v.with(k, w)
	}
	return where, v
}

// adminPayments lists guests' online payments. The money goes to the hotels'
// own accounts; this is for helping, not bookkeeping.
func (s *Server) adminPayments(w http.ResponseWriter, r *http.Request, a Admin) {
	q := r.URL.Query()
	where, v := `1`, vals{}
	if x := q.Get("status"); x != "" {
		where, v = `p.status=@status`, v.with("status", x)
		switch x {
		case "refund_needed":
			where += ` AND p.refunded_kobo<p.amount_kobo`
		case "problem":
			where = `p.problem!=''`
		}
	}
	where, v = find(where, `t.name||' '||p.reference||' '||p.booking_ref`, v, q.Get("q"))
	page, size := paging(q, 25)
	res, err := s.pageRows(r.Context(), `p.id,p.tenant_id hotel,t.name,p.amount_kobo amount,p.reference,p.booking_ref booking,p.status,p.method,p.problem,p.refunded_kobo refunded,p.updated_at updated`,
		`payments p JOIN tenants t ON t.id=p.tenant_id`, where, `p.problem!='' DESC,p.status='refund_needed' AND p.refunded_kobo<p.amount_kobo DESC,p.updated_at DESC,p.id DESC`, v, page, size)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// What GHMS is owed and paid by hotels, apart from guests' payments.
var ledgerKinds = map[string][3]string{
	"open": {`i.id,i.tenant_id hotel,t.name,i.amount_kobo amount,i.period_start "from",i.period_end "to",i.rooms,i.created_at at,'' note,i.status`, `billing_invoices i JOIN tenants t ON t.id=i.tenant_id`, `i.status='open'`},
	"paid": {`i.id,i.tenant_id hotel,t.name,i.amount_kobo amount,i.period_start "from",i.period_end "to",i.rooms,i.paid_at at,i.paid_by||CASE i.paid_reference WHEN '' THEN '' ELSE ' · '||i.paid_reference END note,i.status`, `billing_invoices i JOIN tenants t ON t.id=i.tenant_id`, `i.status='paid'`},
	"failed": {`b.rowid id,i.tenant_id hotel,t.name,i.amount_kobo amount,i.period_start "from",i.period_end "to",i.rooms,b.updated_at at,b.kind||' · '||b.reference||CASE b.message WHEN '' THEN '' ELSE ' · '||b.message END note,b.status`,
		`billing_attempts b JOIN billing_invoices i ON i.id=b.invoice_id JOIN tenants t ON t.id=i.tenant_id`, `b.status IN ('failed','refund_needed')`},
	"adjusted": {`a.id,a.tenant_id hotel,coalesce(t.name,'') name,0 amount,'' "from",'' "to",0 rooms,a.created_at at,a.admin_email||' · '||a.details note,a.action status`,
		`admin_audit a LEFT JOIN tenants t ON t.id=a.tenant_id`, `a.action IN ('billing_extend','billing_free','billing_free_end','billing_price','billing_paid')`},
}

func (s *Server) ledger(ctx context.Context, q url.Values, page, size int) (map[string]any, error) {
	k, ok := ledgerKinds[q.Get("kind")]
	if !ok {
		return nil, bad("choose open, paid, failed or adjusted")
	}
	where, v := find(k[2], `t.name`, vals{}, q.Get("q"))
	return s.pageRows(ctx, k[0], k[1], where, `at DESC,1 DESC`, v, page, size)
}

func (s *Server) adminLedger(w http.ResponseWriter, r *http.Request, a Admin) {
	ctx, q := r.Context(), r.URL.Query()
	page, size := paging(q, 25)
	res, err := s.ledger(ctx, q, page, size)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if q.Get("months") == "1" { // the last 12 months, by when the hotel paid
		rows, err := s.control.db.QueryContext(ctx, `SELECT substr(datetime(paid_at,'+1 hour'),1,7) month,count(*) bills,sum(amount_kobo) kobo FROM billing_invoices WHERE status='paid' AND paid_by!='free' AND paid_at>=? GROUP BY 1 ORDER BY 1 DESC`, stamp(s.now().AddDate(-1, 0, 0)))
		if err != nil {
			s.writeErr(w, err)
			return
		}
		defer rows.Close()
		if res["months"], err = anyRows(rows); err != nil {
			s.writeErr(w, err)
			return
		}
		var n int
		var kobo int64
		if err := s.control.db.QueryRowContext(ctx, `SELECT count(*),coalesce(sum(amount_kobo),0) FROM billing_invoices WHERE status='open'`).Scan(&n, &kobo); err != nil {
			s.writeErr(w, err)
			return
		}
		res["owed"], res["owed_kobo"] = n, kobo
	}
	writeJSON(w, http.StatusOK, res)
}

// adminExport writes a whole list as a file, reading it 500 rows at a time.
func (s *Server) adminExport(w http.ResponseWriter, r *http.Request, a Admin) {
	ctx, v := r.Context(), r.URL.Query()
	what := strings.TrimSuffix(r.PathValue("what"), ".csv")
	days, _ := strconv.Atoi(v.Get("days"))
	q := s.ask(days)
	area := map[string]string{"hotels": "hotels", "messages": "hotels", "areas": "hotels", "daily": "hotels", "ledger": "money"}[what]
	if area == "" {
		http.NotFound(w, r)
		return
	}
	if !a.may(area) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "your account can't do this"})
		return
	}
	naira := func(k any) string { n, _ := k.(int64); return fmt.Sprintf("%d.%02d", n/100, n%100) }
	var lines [][]string
	add := func(row ...any) {
		line := make([]string, len(row))
		for i, x := range row {
			line[i] = safeCell(fmt.Sprint(x))
		}
		lines = append(lines, line)
	}
	var err error
	switch what {
	case "hotels", "messages":
		if what == "hotels" {
			add("Hotel", "Address on ghms.ng", "State", "City", "Area", "Mode", "Rooms", "Subscription", "Due", "Booking open", "Registered")
		} else {
			add("Hotel", "SMS", "Failed SMS", "Email", "WhatsApp", "Failed attempts", "Last attempt", "From", "To")
		}
		from := hotelFrom + usageFrom
		where, args, e := q.where(v)
		if e != nil {
			s.writeErr(w, e)
			return
		}
		for last := int64(0); ; {
			list, e := s.hotelRows(ctx, q, from+` WHERE `+where+` AND t.id>@after ORDER BY t.id LIMIT 500`, args.with("after", last))
			if err = e; err != nil || len(list) == 0 {
				break
			}
			for _, h := range list {
				if what == "hotels" {
					add(h.Name, h.Slug, h.State, h.City, h.Area, h.Mode, h.Rooms, h.BillingState, h.BillingDue, h.BookingOpen, h.CreatedAt)
				} else {
					add(h.Name, h.SMS, h.SMSFailed, h.Email, h.WA, h.Failed, h.LastSend, q.from, q.today)
				}
			}
			last = list[len(list)-1].ID
		}
	case "areas":
		add("Location", "Hotels", "Booking open", "Rooms", "Bookings this month", "Paying", "In trial", "SMS")
		var list []map[string]any
		list, _, _, _, err = s.areas(ctx, q, v, true)
		for _, x := range list {
			add(x["label"], x["total"], x["open"], x["rooms"], x["bookings"], x["paying"], x["trial"], x["sms"])
		}
	case "daily":
		add("Day", "New hotels", "SMS", "Email", "WhatsApp", "Failures")
		var sum map[string]any
		if sum, err = s.summary(ctx, q); err == nil {
			for _, d := range sum["daily"].([]dailyUsage) {
				add(d.Day, d.Joined, d.SMS, d.Email, d.WA, d.Failed)
			}
		}
	case "ledger":
		add("Hotel", "Amount (naira)", "From", "To", "Rooms", "When", "Status", "Note")
		for page := 1; ; page++ {
			res, e := s.ledger(ctx, v, page, 100)
			if err = e; err != nil || res["page"].(int) < page {
				break
			}
			for _, x := range res["rows"].([]map[string]any) {
				add(x["name"], naira(x["amount"]), x["from"], x["to"], x["rooms"], x["at"], x["status"], x["note"])
			}
			if page*100 >= res["total"].(int) {
				break
			}
		}
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	s.control.RecordAdmin(ctx, a, "export", 0, fmt.Sprintf("%s, %d rows", what, len(lines)-1))
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="ghms-`+what+`-`+q.today+`.csv"`)
	w.Write([]byte("\ufeff"))
	out := csv.NewWriter(w)
	out.WriteAll(lines)
}

// safeCell stops Excel from running a hotel's name as a formula.
func safeCell(s string) string {
	if t := strings.TrimLeft(s, " \t\r\n"); t != "" && strings.ContainsRune("=+-@", rune(t[0])) {
		return "'" + s
	}
	return s
}
