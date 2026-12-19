package cloud

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Registered hotels in the admin console (T88). Every list is asked of the
// database a page at a time, and the numbers on the overview are counted with
// the very same conditions (hotelFilters), so a number and the list it opens
// always agree.

// adminHotel is one row of the hotel list.
type adminHotel struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	Slug            string `json:"slug"`
	City            string `json:"city"`
	Phone           string `json:"phone"`
	Mode            string `json:"mode"`
	OwnerEmail      string `json:"owner_email"`
	HotelURL        string `json:"hotel_url"`
	Online          bool   `json:"online"`
	LastSeen        string `json:"last_seen,omitempty"`
	OfflineLong     bool   `json:"offline_long"` // hotel PC silent for 24 hours or more, or never connected
	Rooms           int    `json:"rooms"`
	BookingsMonth   int    `json:"bookings_month"`
	Photos          int    `json:"photos"`      // booking-page photos (T26)
	PhotoBytes      int64  `json:"photo_bytes"` // disk they use on the VPS
	StatsError      string `json:"stats_error,omitempty"`
	Paystack        string `json:"paystack"` // ready, no_subaccount, off
	BookingOpen     bool   `json:"booking_open"`
	ClosedReason    string `json:"closed_reason,omitempty"`
	Suspended       bool   `json:"suspended"`
	SuspendedReason string `json:"suspended_reason,omitempty"`
	SuspendedAt     string `json:"suspended_at,omitempty"`
	BillingState    string `json:"billing_state"` // free, trial, active, past_due, suspended (T04, T70)
	BillingDue      string `json:"billing_due,omitempty"`
	CreatedAt       string `json:"created_at"`

	State, Area, Address, Reason                                     string
	Pin, Listed, Verified, PhoneVerified, Notify, WhatsApp, Featured bool
	Lat, Lng                                                         int64
	SMS, SMSFailed, Email, WA, Failed, Tasks                         int
	LastSend                                                         string
}

// The tables behind every hotel list. Named values (@…) come from ask.
const hotelFrom = ` FROM tenants t
 LEFT JOIN listings l ON l.tenant_id=t.id
 LEFT JOIN hotel_figures f ON f.tenant_id=t.id
 LEFT JOIN subscriptions s ON s.tenant_id=t.id
 LEFT JOIN owners o ON o.id=(SELECT min(id) FROM owners WHERE tenant_id=t.id)`

// What was sent in the period, for filters and orders that need it.
const usageFrom = ` LEFT JOIN (SELECT tenant_id,
 sum(CASE channel WHEN 'sms' THEN accepted ELSE 0 END) sms, sum(CASE channel WHEN 'sms' THEN failed ELSE 0 END) sms_failed,
 sum(CASE channel WHEN 'email' THEN accepted ELSE 0 END) email, sum(CASE channel WHEN 'whatsapp' THEN accepted ELSE 0 END) wa,
 sum(failed) failed, max(last_at) last_at FROM message_usage WHERE day BETWEEN @from AND @today GROUP BY tenant_id) u ON u.tenant_id=t.id`

const (
	isOnline = `(t.mode='cloud' OR t.id IN (SELECT value FROM json_each(@online)))`
	isOpen   = `(t.suspended=0 AND t.billing_state!='suspended' AND t.ownership_hold='' AND t.booking_enabled=1 AND ` + isOnline + `)`
	isListed = `(coalesce(l.ready,0)=1 AND l.hidden_reason='' AND t.suspended=0 AND t.billing_state!='suspended')`
	isSilent = `(NOT ` + isOnline + ` AND t.last_seen_at<@dayago AND t.id NOT IN (SELECT value FROM json_each(@recent)))`
	bookings = `(CASE WHEN f.month=@month THEN f.bookings ELSE 0 END)`
)

// hotelFilters are the lists the console offers.
var hotelFilters = map[string]string{
	"all":       `1`,
	"open":      isOpen,
	"paused":    `NOT ` + isOpen,
	"offline":   isSilent,
	"suspended": `t.suspended=1`,
	"edge":      `t.mode='edge'`,
	"cloud":     `t.mode='cloud'`,
	"paid":      `t.billing_state='active'`,
	"trial":     `t.billing_state='trial'`,
	"ending":    `(t.billing_state='trial' AND s.due_date<=@soon)`,
	"free":      `t.billing_state='free'`,
	"unpaid":    `t.billing_state IN ('past_due','suspended')`,
	"pin":       `(t.lat_e6 IS NULL OR t.lng_e6 IS NULL)`,
	"pinned":    `(t.lat_e6 IS NOT NULL AND t.lng_e6 IS NOT NULL)`,
	"addressed": `(t.address!='' AND t.state!='')`,
	"missing":   `NOT ` + isListed,
	"listed":    isListed,
	"photos":    `NOT EXISTS(SELECT 1 FROM photos WHERE tenant_id=t.id)`,
	"pictured":  `EXISTS(SELECT 1 FROM photos WHERE tenant_id=t.id)`,
	"rooms":     `(coalesce(f.rooms,0)=0 AND coalesce(f.err,'')='')`,
	"ready":     `(t.pay_online=1 AND t.paystack_subaccount!='')`,
	"verified":  `coalesce(l.verified,0)=1`,
	"featured":  `EXISTS(SELECT 1 FROM featured WHERE tenant_id=t.id AND status='active' AND starts_at<=@now AND ends_at>@now)`,
	"owner":     `EXISTS(SELECT 1 FROM owners WHERE tenant_id=t.id AND phone_verified_at IS NOT NULL)`,
	"wa":        `t.whatsapp=1`,
	"sent":      `coalesce(u.sms,0)>0`,
	"smsFailed": `coalesce(u.sms_failed,0)>0`,
	"failed":    `coalesce(u.failed,0)>0`,
	"recent":    `t.created_at>=@since`,
	"notify":    `t.notify_guests=0`,
	"tasks":     `EXISTS(SELECT 1 FROM support_tasks WHERE tenant_id=t.id AND closed_at IS NULL)`,
	"held":      `t.ownership_hold!=''`,
	"active":    `(t.suspended=0 AND ` + bookings + `>0)`,
	"unread":    `coalesce(f.err,'')!=''`,
	"quiet":     `(t.suspended=0 AND t.created_at<@monthago AND ` + bookings + `=0)`,
}

// hotelOrders always end with the id, so a hotel is never on two pages.
var hotelOrders = map[string]string{
	"joined": `t.id DESC`, "name": `t.name COLLATE NOCASE, t.id`, "rooms": `coalesce(f.rooms,0) DESC, t.id DESC`,
	"bookings_month": bookings + ` DESC, t.id DESC`, "due": `coalesce(s.due_date,'9999'), t.id`,
	"SMS": `coalesce(u.sms,0) DESC, t.id DESC`, "Email": `coalesce(u.email,0) DESC, t.id DESC`, "Failed": `coalesce(u.failed,0) DESC, t.id DESC`,
}

// hotelAsk is one look at the registered hotels: a moment and a period.
type hotelAsk struct {
	now         time.Time
	from, today string
	since       time.Time // when the period began
	online      map[int64]bool
	last        map[int64]time.Time
	vals        vals
}

// vals are named values for a query. named puts them in: every @name becomes a
// bound value (never text in the SQL), in the order the query uses them.
type vals map[string]any

var atName = regexp.MustCompile(`@[a-z0-9]+`)

func (v vals) with(k string, x any) vals {
	out := make(vals, len(v)+1)
	for a, b := range v {
		out[a] = b
	}
	out[k] = x
	return out
}

func (v vals) named(query string) (string, []any) {
	var args []any
	return atName.ReplaceAllStringFunc(query, func(n string) string {
		x, ok := v[n[1:]]
		if !ok {
			panic("no value for " + n + " in a query")
		}
		args = append(args, x)
		return "?"
	}), args
}

func (s *Server) rowsOf(ctx context.Context, query string, v vals) (*sql.Rows, error) {
	q, args := v.named(query)
	return s.control.db.QueryContext(ctx, q, args...)
}

func (s *Server) rowOf(ctx context.Context, query string, v vals) *sql.Row {
	q, args := v.named(query)
	return s.control.db.QueryRowContext(ctx, q, args...)
}

func (s *Server) ask(days int) hotelAsk {
	if days != 7 && days != 90 {
		days = 30
	}
	now := s.now()
	today := lagosDate(now)
	midnight, _ := time.ParseInLocation("2006-01-02", today, lagos())
	q := hotelAsk{now: now, today: today, since: midnight.AddDate(0, 0, 1-days), online: map[int64]bool{}}
	q.from = lagosDate(q.since)
	on, last := s.hub.Seen()
	q.last = last
	for _, id := range on {
		q.online[id] = true
	}
	recent := []int64{}
	for id, at := range last {
		if now.Sub(at) < 24*time.Hour {
			recent = append(recent, id)
		}
	}
	list := func(ids []int64) string { b, _ := json.Marshal(ids); return string(b) }
	month, _, _ := lagosMonth(now)
	q.vals = vals{"online": list(on), "recent": list(recent), "dayago": stamp(now.Add(-24 * time.Hour)), "monthago": stamp(now.AddDate(0, 0, -30)), "now": stamp(now),
		"month": month, "soon": addDays(today, 30), "from": q.from, "today": today, "since": stamp(q.since)}
	return q
}

func needsUsage(sql string) bool { return strings.Contains(sql, "u.") }

// where turns the console's choices into SQL.
func (q hotelAsk) where(v url.Values) (string, vals, error) {
	filter := v.Get("filter")
	if filter == "" {
		filter = "all"
	}
	c, ok := hotelFilters[filter]
	if !ok {
		return "", nil, bad("unknown list")
	}
	args := q.vals
	if x := v.Get("state"); x != "" {
		c += ` AND t.state=@state`
		args = args.with("state", noPlace(x))
	}
	if x := v.Get("city"); x != "" {
		c += ` AND t.city=@city COLLATE NOCASE`
		args = args.with("city", noPlace(x))
	}
	for i, w := range strings.Fields(strings.ToLower(clip(v.Get("q"), 100))) {
		if i == 6 {
			break
		}
		n := "w" + strconv.Itoa(i)
		c += ` AND instr(lower(t.name||' '||t.slug||' '||t.phone||' '||t.city||' '||t.state||' '||t.area||' '||t.address||' '||coalesce(o.email,'')),@` + n + `)>0`
		args = args.with(n, w)
	}
	return c, args, nil
}

const notSaid = "Unspecified"

func noPlace(s string) string {
	if s == notSaid {
		return ""
	}
	return s
}

// paging reads page and size, with a size the server can afford.
func paging(v url.Values, size int) (int, int) {
	page, _ := strconv.Atoi(v.Get("page"))
	if n, _ := strconv.Atoi(v.Get("size")); n > 0 {
		size = min(n, 100)
	}
	return max(1, page), size
}

func (s *Server) listHotels(ctx context.Context, v url.Values) (map[string]any, error) {
	days, _ := strconv.Atoi(v.Get("days"))
	q := s.ask(days)
	where, args, err := q.where(v)
	if err != nil {
		return nil, err
	}
	order, ok := hotelOrders[v.Get("sort")]
	if !ok {
		order = hotelOrders["name"]
	}
	from := hotelFrom
	if needsUsage(where + order) {
		from += usageFrom
	}
	page, size := paging(v, 25)
	var total int
	if err := s.rowOf(ctx, `SELECT count(*)`+from+` WHERE `+where, args).Scan(&total); err != nil {
		return nil, err
	}
	pages := max(1, (total+size-1)/size)
	page = min(page, pages)
	list, err := s.hotelRows(ctx, q, from+` WHERE `+where+` ORDER BY `+order+` LIMIT @size OFFSET @skip`, args.with("size", size).with("skip", (page-1)*size))
	if err != nil {
		return nil, err
	}
	return map[string]any{"hotels": list, "total": total, "page": page, "pages": pages, "size": size}, nil
}

// hotelRows reads full rows; messages are added for just these hotels.
func (s *Server) hotelRows(ctx context.Context, q hotelAsk, rest string, args vals) ([]adminHotel, error) {
	rows, err := s.rowsOf(ctx, `SELECT t.id,t.name,t.slug,t.city,t.phone,t.mode,coalesce(o.email,''),t.last_seen_at,coalesce(f.rooms,0),`+bookings+`,coalesce(f.err,''),
 (SELECT count(*) FROM photos WHERE tenant_id=t.id),(SELECT coalesce(sum(bytes),0) FROM photos WHERE tenant_id=t.id),
 t.pay_online,t.paystack_subaccount!='',t.booking_enabled,t.ownership_hold,t.suspended,t.suspended_reason,t.suspended_at,t.billing_state,coalesce(s.due_date,''),t.created_at,
 t.state,t.area,t.address,coalesce(nullif(l.hidden_reason,''),l.why_not,''),t.lat_e6 IS NOT NULL AND t.lng_e6 IS NOT NULL,coalesce(t.lat_e6,0),coalesce(t.lng_e6,0),
 `+isListed+`,coalesce(l.verified,0),`+hotelFilters["owner"]+`,t.notify_guests,t.whatsapp,`+hotelFilters["featured"]+`,
 (SELECT count(*) FROM support_tasks WHERE tenant_id=t.id AND closed_at IS NULL)`+rest, args)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []adminHotel{}
	at := map[int64]int{}
	ids := []int64{}
	for rows.Next() {
		var h adminHotel
		var pay, sub, taking bool
		var hold string
		var listed sql.NullBool
		if err := rows.Scan(&h.ID, &h.Name, &h.Slug, &h.City, &h.Phone, &h.Mode, &h.OwnerEmail, &h.LastSeen, &h.Rooms, &h.BookingsMonth, &h.StatsError,
			&h.Photos, &h.PhotoBytes, &pay, &sub, &taking, &hold, &h.Suspended, &h.SuspendedReason, &h.SuspendedAt, &h.BillingState, &h.BillingDue, &h.CreatedAt,
			&h.State, &h.Area, &h.Address, &h.Reason, &h.Pin, &h.Lat, &h.Lng, &listed, &h.Verified, &h.PhoneVerified, &h.Notify, &h.WhatsApp, &h.Featured, &h.Tasks); err != nil {
			return nil, err
		}
		h.Listed = listed.Bool
		h.HotelURL = s.HotelURL(h.Slug)
		switch {
		case !pay:
			h.Paystack = "off"
		case !sub:
			h.Paystack = "no_subaccount"
		default:
			h.Paystack = "ready"
		}
		if h.Mode == "cloud" {
			h.Online, h.LastSeen = true, ""
		} else {
			h.Online = q.online[h.ID]
			if t := q.last[h.ID]; !t.IsZero() {
				h.LastSeen = stamp(t)
			}
			h.OfflineLong = !h.Online && h.LastSeen < stamp(q.now.Add(-24*time.Hour))
		}
		h.BookingOpen, h.ClosedReason = s.bookingOpen(Tenant{ID: h.ID, Mode: h.Mode, Suspended: h.Suspended, BillingState: h.BillingState, OwnershipHold: hold, BookingEnabled: taking})
		at[h.ID] = len(list)
		ids = append(ids, h.ID)
		list = append(list, h)
	}
	if err := rows.Err(); err != nil || len(list) == 0 {
		return list, err
	}
	b, _ := json.Marshal(ids)
	use, err := s.control.db.QueryContext(ctx, `SELECT tenant_id,channel,sum(accepted),sum(failed),max(last_at) FROM message_usage WHERE tenant_id IN (SELECT value FROM json_each(?)) AND day BETWEEN ? AND ? GROUP BY 1,2`, string(b), q.from, q.today)
	if err != nil {
		return nil, err
	}
	defer use.Close()
	for use.Next() {
		var id int64
		var ch, last string
		var ok, fail int
		if err := use.Scan(&id, &ch, &ok, &fail, &last); err != nil {
			return nil, err
		}
		list[at[id]].add(ch, ok, fail, last)
	}
	return list, use.Err()
}

func (h *adminHotel) add(channel string, ok, fail int, last string) {
	switch channel {
	case "sms":
		h.SMS += ok
		h.SMSFailed += fail
	case "email":
		h.Email += ok
	case "whatsapp":
		h.WA += ok
	}
	h.Failed += fail
	h.LastSend = max(h.LastSend, last)
}

// hotelCounts counts every list at once, in one pass over the hotels.
func (s *Server) hotelCounts(ctx context.Context, q hotelAsk) (map[string]int, error) {
	keys := make([]string, 0, len(hotelFilters))
	for k := range hotelFilters {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	cols := make([]string, len(keys))
	n := make([]sql.NullInt64, len(keys)+2)
	to := make([]any, len(n))
	for i := range n {
		to[i] = &n[i]
	}
	for i, k := range keys {
		cols[i] = `sum(CASE WHEN ` + hotelFilters[k] + ` THEN 1 ELSE 0 END)`
	}
	if err := s.rowOf(ctx, `SELECT `+strings.Join(cols, ",")+`,sum(f.rooms),sum(`+bookings+`)`+hotelFrom+usageFrom, q.vals).Scan(to...); err != nil {
		return nil, err
	}
	out := map[string]int{"room_count": int(n[len(keys)].Int64), "booking_count": int(n[len(keys)+1].Int64)}
	for i, k := range keys {
		out[k] = int(n[i].Int64)
	}
	return out, nil
}

// adminHotels is a page of registered hotels. fresh=1 waits for new figures.
func (s *Server) adminHotels(w http.ResponseWriter, r *http.Request, a Admin) {
	at := s.lookAtFigures(r.Context(), r.URL.Query().Get("fresh") == "1")
	res, err := s.listHotels(r.Context(), r.URL.Query())
	if err != nil {
		s.writeErr(w, err)
		return
	}
	res["stats_at"], res["figures"] = at.At, at
	writeJSON(w, http.StatusOK, res)
}

// adminHotel is one hotel, for opening it from anywhere.
func (s *Server) adminHotel(w http.ResponseWriter, r *http.Request, a Admin) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	q := s.ask(days)
	list, err := s.hotelRows(r.Context(), q, hotelFrom+` WHERE t.id=@id`, q.vals.with("id", t.ID))
	if err != nil || len(list) == 0 {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list[0])
}

// adminTotals is kept for anything that still asks for it.
func (s *Server) adminTotals(w http.ResponseWriter, r *http.Request, a Admin) {
	at := s.lookAtFigures(r.Context(), r.URL.Query().Get("fresh") == "1")
	n, err := s.hotelCounts(r.Context(), s.ask(30))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	tot, err := s.moneyTotals(r.Context())
	if err != nil {
		s.writeErr(w, err)
		return
	}
	tot["stats_at"] = at.At
	tot["hotels"], tot["edge"], tot["cloud"], tot["rooms"] = n["all"], n["edge"], n["cloud"], n["room_count"]
	tot["offline_24h"], tot["suspended"], tot["bookings_month"] = n["offline"], n["suspended"], n["booking_count"]
	tot["unpaid"], tot["trial"] = n["unpaid"], n["trial"]
	writeJSON(w, http.StatusOK, tot)
}

func (s *Server) moneyTotals(ctx context.Context) (map[string]any, error) {
	from, to, month := lagosMonth(s.control.now()) // the clock payments are stamped with
	n, kobo, refunds, err := s.control.PaymentTotals(ctx, from, to)
	if err != nil {
		return nil, err
	}
	subKobo, subRefunds, err := s.control.SubscriptionTotals(ctx, from, to)
	return map[string]any{"month": month, "payments_month": n, "payments_month_kobo": kobo, "refunds_needed": refunds,
		"subscriptions_month_kobo": subKobo, "subscription_refunds": subRefunds, "paystack": s.cfg.Paystack.enabled()}, err
}

// adminAreas counts registered hotels by state, or by town.
func (s *Server) adminAreas(w http.ResponseWriter, r *http.Request, a Admin) {
	v := r.URL.Query()
	days, _ := strconv.Atoi(v.Get("days"))
	q := s.ask(days)
	list, total, page, size, err := s.areas(r.Context(), q, v, false)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"areas": list, "total": total, "page": page, "size": size})
}

func (s *Server) areas(ctx context.Context, q hotelAsk, v url.Values, all bool) (list []map[string]any, total, page, size int, err error) {
	state, city := `CASE t.state WHEN '' THEN '`+notSaid+`' ELSE t.state END`, `''`
	if v.Get("towns") == "1" {
		city = `CASE t.city WHEN '' THEN '` + notSaid + `' ELSE t.city END`
	}
	inner := `SELECT ` + state + ` state,` + city + ` city,count(*) total,sum(CASE WHEN ` + isOpen + ` THEN 1 ELSE 0 END) open,sum(coalesce(f.rooms,0)) rooms,sum(coalesce(u.sms,0)) sms,
 sum(` + bookings + `) bookings,sum(t.billing_state='active') paying,sum(t.billing_state='trial') trial` + hotelFrom + usageFrom + ` GROUP BY 1,2 COLLATE NOCASE`
	find := ` WHERE instr(lower(city||', '||state),lower(@find))>0`
	args := q.vals.with("find", clip(strings.TrimSpace(v.Get("q")), 60))
	if err = s.rowOf(ctx, `SELECT count(*) FROM (`+inner+`)`+find, args).Scan(&total); err != nil {
		return
	}
	page, size = paging(v, 25)
	if all {
		page, size = 1, 10000
	}
	page = min(page, max(1, (total+size-1)/size))
	rows, err := s.rowsOf(ctx, `SELECT * FROM (`+inner+`)`+find+` ORDER BY total DESC,state,city LIMIT @size OFFSET @skip`, args.with("size", size).with("skip", (page-1)*size))
	if err != nil {
		return
	}
	defer rows.Close()
	list = []map[string]any{}
	for rows.Next() {
		var state, city string
		var n [7]int
		if err = rows.Scan(&state, &city, &n[0], &n[1], &n[2], &n[3], &n[4], &n[5], &n[6]); err != nil {
			return
		}
		label := state
		if city != "" {
			label = city + ", " + state
		}
		list = append(list, map[string]any{"state": state, "city": city, "label": label, "total": n[0], "open": n[1], "rooms": n[2], "sms": n[3], "bookings": n[4], "paying": n[5], "trial": n[6]})
	}
	err = rows.Err()
	return
}

// adminPlaces fills the state and town choices above a list.
func (s *Server) adminPlaces(w http.ResponseWriter, r *http.Request, a Admin) {
	state := r.URL.Query().Get("state")
	query, args := `SELECT DISTINCT state FROM tenants ORDER BY 1`, []any{}
	if state != "" {
		query, args = `SELECT DISTINCT city FROM tenants WHERE state=? ORDER BY 1 COLLATE NOCASE LIMIT 500`, []any{noPlace(state)}
	}
	rows, err := s.control.db.QueryContext(r.Context(), query, args...)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var x string
		if err := rows.Scan(&x); err != nil {
			s.writeErr(w, err)
			return
		}
		if x == "" {
			x = notSaid
		}
		out = append(out, x)
	}
	writeJSON(w, http.StatusOK, out)
}
