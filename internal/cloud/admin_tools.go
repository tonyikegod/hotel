package cloud

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"hms/internal/guide"
)

// Tools for running the platform (T90): one search over everything, notes,
// saved lists, notices for owners, expected income, setup progress, who did
// what, the month's figures, and what we hold. And the routes of the
// directory's tools and the hotel checker.

func (s *Server) toolRoutes(m *http.ServeMux) {
	on := func(area, route string, h func(*http.Request, Admin) (any, error)) {
		m.HandleFunc(route, s.adminMay(area, s.answer(h)))
	}
	sure := func(route string, h func(*http.Request, Admin) (any, error)) {
		m.HandleFunc(route, s.adminAuth(s.sure(s.answer(h))))
	}
	id := func(r *http.Request) int64 { n, _ := strconv.ParseInt(r.PathValue("id"), 10, 64); return n }
	body := func(r *http.Request) (map[string]any, error) {
		in := map[string]any{}
		return in, readJSON(nil, r, &in, 64<<10)
	}
	whole := func(n any, err error) (any, error) { return n, err }

	// ---- the directory ----
	on("guide", "GET /admin/api/guide/quality", func(r *http.Request, a Admin) (any, error) { return whole(s.guide.Quality(r.Context())) })
	on("guide", "GET /admin/api/guide/same-phone", func(r *http.Request, a Admin) (any, error) {
		page, size := paging(r.URL.Query(), 20)
		return whole(s.guide.SamePhone(r.Context(), page, size))
	})
	on("guide", "GET /admin/api/guide/town-names", func(r *http.Request, a Admin) (any, error) {
		return whole(s.guide.TownNames(r.Context(), r.URL.Query().Get("state")))
	})
	on("guide", "POST /admin/api/guide/town-names", func(r *http.Request, a Admin) (any, error) {
		in, err := body(r)
		if err != nil {
			return nil, err
		}
		n, err := s.guide.RenameTown(r.Context(), a.Email, str(in, "state"), str(in, "from"), str(in, "to"))
		return map[string]int64{"changed": n}, err
	})
	on("guide", "POST /admin/api/guide/fix", func(r *http.Request, a Admin) (any, error) {
		in, err := body(r)
		if err != nil {
			return nil, err
		}
		ids := idList(in)
		if in["all"] == true {
			if ids, err = s.guide.IDs(r.Context(), workOf(in)); err != nil {
				return nil, err
			}
		}
		n, err := s.guide.FixMany(r.Context(), a.Email, ids, str(in, "what"), str(in, "value"))
		return map[string]int64{"changed": n}, err
	})
	m.HandleFunc("GET /admin/api/guide/records.csv", s.reviewerAuth(s.recordsFile))
	on("guide", "GET /admin/api/guide/hotels/{id}/near", func(r *http.Request, a Admin) (any, error) { return whole(s.guide.NearPins(r.Context(), id(r))) })

	// ---- the hotel checker ----
	on("guide", "GET /admin/api/guide/checks", func(r *http.Request, a Admin) (any, error) {
		v := r.URL.Query()
		page, size := paging(v, 10)
		hotel, _ := strconv.ParseInt(v.Get("hotel"), 10, 64)
		return whole(s.guide.Checks(r.Context(), v.Get("is"), v.Get("state"), clip(v.Get("q"), 100), hotel, page, size))
	})
	on("guide", "GET /admin/api/guide/check-counts", func(r *http.Request, a Admin) (any, error) {
		c, err := s.guide.CheckCounts(r.Context(), s.lagosMidnight())
		if err != nil {
			return nil, err
		}
		set, err := s.checkSettings(r.Context())
		c["settings"] = set
		return c, err
	})
	on("guide", "POST /admin/api/guide/checks", func(r *http.Request, a Admin) (any, error) {
		in, err := body(r)
		if err != nil {
			return nil, err
		}
		ids := idList(in)
		if n := int(whole0(in["next"])); n > 0 {
			if ids, err = s.guide.Unchecked(r.Context(), workOf(in), n); err != nil {
				return nil, err
			}
			if len(ids) == 0 {
				return nil, bad("every hotel in this list has been checked")
			}
		}
		set, err := s.checkSettings(r.Context())
		if err != nil {
			return nil, err
		}
		if !set.HasKey {
			return nil, bad("the hotel checker has no key yet. A super administrator puts it in under Hotel checker, Settings")
		}
		n, err := s.guide.AskCheck(r.Context(), a.Email, ids)
		s.wakeChecks()
		return map[string]int64{"queued": n}, err
	})
	on("guide", "POST /admin/api/guide/checks/{id}/seen", func(r *http.Request, a Admin) (any, error) {
		return map[string]bool{"ok": true}, s.guide.SeenCheck(r.Context(), a.Email, id(r))
	})
	on("guide", "POST /admin/api/guide/checks/drop", func(r *http.Request, a Admin) (any, error) {
		n, err := s.guide.DropChecks(r.Context(), a.Email)
		return map[string]int64{"dropped": n}, err
	})
	on("guide", "GET /admin/api/guide/positions", func(r *http.Request, a Admin) (any, error) { return whole(s.guide.Positions(r.Context())) })
	on("guide", "GET /admin/api/guide/positions/ready", func(r *http.Request, a Admin) (any, error) {
		page, size := paging(r.URL.Query(), 20)
		return whole(s.guide.PinsReady(r.Context(), r.URL.Query().Get("state"), page, size))
	})
	on("guide", "POST /admin/api/guide/positions/approve", func(r *http.Request, a Admin) (any, error) {
		in, err := body(r)
		if err != nil {
			return nil, err
		}
		pins, err := pinChoices(in)
		if err != nil {
			return nil, err
		}
		n, err := s.guide.ApprovePins(r.Context(), a.Email, pins)
		return map[string]int{"approved": n}, err
	})
	on("guide", "POST /admin/api/guide/pins-from-map", func(r *http.Request, a Admin) (any, error) {
		n, err := s.guide.PinsFromMap(r.Context(), a.Email)
		return map[string]int{"proposed": n}, err
	})
	sure("POST /admin/api/check-settings", func(r *http.Request, a Admin) (any, error) {
		in, err := body(r)
		if err != nil {
			return nil, err
		}
		if err := s.setChecks(r.Context(), a, str(in, "key"), in["running"] == true, int(whole0(in["daily"]))); err != nil {
			return nil, err
		}
		s.wakeChecks()
		return whole(s.checkSettings(r.Context()))
	})

	// ---- everything ----
	on("", "GET /admin/api/search", func(r *http.Request, a Admin) (any, error) {
		return whole(s.searchAll(r.Context(), a, r.URL.Query().Get("q")))
	})
	on("", "GET /admin/api/notes", s.notes)
	on("", "POST /admin/api/notes", s.writeNote)
	on("", "POST /admin/api/notes/{id}/remove", func(r *http.Request, a Admin) (any, error) {
		var kind string
		if err := s.control.db.QueryRowContext(r.Context(), `SELECT kind FROM admin_notes WHERE id=? AND removed_at=''`, id(r)).Scan(&kind); err != nil || !a.may(noteArea[kind]) {
			return nil, bad("this note is gone already")
		}
		_, err := s.control.db.ExecContext(r.Context(), `UPDATE admin_notes SET removed_by=?,removed_at=? WHERE id=?`, a.Email, stamp(s.now()), id(r))
		return map[string]bool{"ok": true}, err
	})
	on("", "GET /admin/api/views", func(r *http.Request, a Admin) (any, error) {
		return whole(s.list(r.Context(), `SELECT id,name,route FROM saved_views WHERE admin_id=? ORDER BY name COLLATE NOCASE`, a.ID))
	})
	on("", "POST /admin/api/views", func(r *http.Request, a Admin) (any, error) {
		in, err := body(r)
		if err != nil {
			return nil, err
		}
		name, route := strings.TrimSpace(clip(str(in, "name"), 60)), str(in, "route")
		if name == "" || !viewRoute.MatchString(route) {
			return nil, bad("give the list a name")
		}
		var n int
		if err := s.control.db.QueryRowContext(r.Context(), `SELECT count(*) FROM saved_views WHERE admin_id=?`, a.ID).Scan(&n); err != nil || n >= 30 {
			return nil, errors.Join(err, bad("you have 30 saved lists. Remove one first"))
		}
		_, err = s.control.db.ExecContext(r.Context(), `INSERT INTO saved_views(admin_id,name,route,created_at) VALUES(?,?,?,?) ON CONFLICT(admin_id,name) DO UPDATE SET route=excluded.route`, a.ID, name, route, stamp(s.now()))
		return map[string]bool{"ok": true}, err
	})
	on("", "POST /admin/api/views/{id}/remove", func(r *http.Request, a Admin) (any, error) {
		_, err := s.control.db.ExecContext(r.Context(), `DELETE FROM saved_views WHERE id=? AND admin_id=?`, id(r), a.ID)
		return map[string]bool{"ok": true}, err
	})
	on("hotels", "GET /admin/api/notices", func(r *http.Request, a Admin) (any, error) {
		page, size := paging(r.URL.Query(), 20)
		return whole(s.pageRows(r.Context(), `id,title,body,audience,from_day,to_day,created_by,created_at,ended_by,ended_at,CASE WHEN ended_at!='' OR to_day<@today THEN 'over' WHEN from_day>@today THEN 'later' ELSE 'now' END state`, `platform_notices`, `1`, `id DESC`, vals{"today": lagosDate(s.now())}, page, size))
	})
	sure("POST /admin/api/notices", s.writeNotice)
	on("all", "POST /admin/api/notices/{id}/end", func(r *http.Request, a Admin) (any, error) {
		res, err := s.control.db.ExecContext(r.Context(), `UPDATE platform_notices SET ended_by=?,ended_at=? WHERE id=? AND ended_at=''`, a.Email, stamp(s.now()), id(r))
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return nil, bad("this notice has ended already")
			}
			err = s.control.RecordAdmin(r.Context(), a, "notice_ended", 0, r.PathValue("id"))
		}
		return map[string]bool{"ok": true}, err
	})
	on("money", "GET /admin/api/income", func(r *http.Request, a Admin) (any, error) { return whole(s.incomeAhead(r.Context(), r.URL.Query())) })
	on("hotels", "GET /admin/api/setup", func(r *http.Request, a Admin) (any, error) { return whole(s.setupProgress(r.Context(), r.URL.Query())) })
	on("all", "GET /admin/api/team", func(r *http.Request, a Admin) (any, error) {
		days, _ := strconv.Atoi(r.URL.Query().Get("days"))
		return whole(s.teamWork(r.Context(), days))
	})
	on("all", "GET /admin/api/month", func(r *http.Request, a Admin) (any, error) {
		return whole(s.monthFigures(r.Context(), r.URL.Query().Get("month")))
	})
	on("all", "GET /admin/api/held", func(r *http.Request, a Admin) (any, error) { return whole(s.whatWeHold(r.Context())) })
}

// answer turns a function into a handler.
func (s *Server) answer(h func(*http.Request, Admin) (any, error)) func(http.ResponseWriter, *http.Request, Admin) {
	return func(w http.ResponseWriter, r *http.Request, a Admin) {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		v, err := h(r, a)
		if err != nil {
			s.guideErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, v)
	}
}

var viewRoute = regexp.MustCompile(`^#/[a-z]{2,20}(\?[A-Za-z0-9=&%+._~-]{0,400})?$`)

func whole0(v any) int64 { n, _ := v.(float64); return int64(n) }

func workOf(in map[string]any) guide.Work {
	return guide.Work{Queue: str(in, "queue"), State: str(in, "state"), City: str(in, "city"), Claim: str(in, "claim"), Q: clip(str(in, "q"), 100)}
}

func (s *Server) list(ctx context.Context, q string, args ...any) ([]map[string]any, error) {
	rows, err := s.control.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return anyRows(rows)
}

// recordsFile is the list being looked at, for Excel. Only approved phones and
// emails are in it.
func (s *Server) recordsFile(w http.ResponseWriter, r *http.Request, a Admin) {
	v := r.URL.Query()
	work := guide.Work{Queue: v.Get("queue"), State: v.Get("state"), City: v.Get("city"), Q: clip(v.Get("q"), 100)}
	if _, err := s.guide.Hotels(r.Context(), guide.Work{Queue: work.Queue, State: work.State, City: work.City, Q: work.Q, Page: 1, Size: 1}); err != nil {
		s.guideErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="ghms-records-`+lagosDate(s.now())+`.csv"`)
	w.Write([]byte("\ufeff"))
	out := csv.NewWriter(w)
	out.Write([]string{"ID", "Hotel", "State", "Town", "LGA", "Address", "Kind", "Approved phone", "Approved email", "Latitude", "Longitude", "Publication", "Owner", "Rooms reported", "Complete (of 100)", "Source", "Source ID", "Source page", "Changed"})
	_, err := s.guide.EachRecord(r.Context(), a.Email, work, func(x guide.Row) error {
		deg := func(k string) string {
			if n, ok := x[k].(int64); ok {
				return strconv.FormatFloat(float64(n)/1e6, 'f', 6, 64)
			}
			return ""
		}
		line := []string{}
		for _, k := range []string{"id", "name", "state", "city", "lga", "address", "property_type", "phone", "email", "", " ", "lifecycle", "claim_state", "reported_rooms", "quality", "source", "source_id", "source_url", "updated_at"} {
			switch k {
			case "":
				line = append(line, deg("lat_e6"))
			case " ":
				line = append(line, deg("lng_e6"))
			case "phone": // a text that begins with + is a sum to Excel
				line = append(line, strings.TrimPrefix(fmt.Sprint(x[k]), "+"))
			default:
				line = append(line, safeCell(fmt.Sprint(x[k])))
			}
		}
		return out.Write(line)
	})
	out.Flush()
	if err != nil {
		s.log.Error("records file", "err", err)
	}
}

// searchAll looks in everything this account may see, a few of each.
func (s *Server) searchAll(ctx context.Context, a Admin, text string) (any, error) {
	text = strings.TrimSpace(clip(text, 100))
	if len([]rune(text)) < 2 {
		return nil, bad("type at least two letters")
	}
	out := []map[string]any{}
	add := func(name, more string, list []map[string]any, total any) {
		if len(list) > 0 {
			out = append(out, map[string]any{"name": name, "more": more, "rows": list, "total": total})
		}
	}
	row := func(id any, title, small, to string) map[string]any {
		return map[string]any{"id": id, "title": title, "small": small, "to": to}
	}
	words := func(x ...any) string {
		l := []string{}
		for _, v := range x {
			if t := strings.TrimSpace(fmt.Sprint(v)); t != "" && t != "<nil>" {
				l = append(l, t)
			}
		}
		return strings.Join(l, " · ")
	}
	q := url.QueryEscape(text)
	if a.may("hotels") {
		r, err := s.listHotels(ctx, url.Values{"q": {text}, "size": {"6"}})
		if err != nil {
			return nil, err
		}
		l := []map[string]any{}
		for _, h := range r["hotels"].([]adminHotel) {
			l = append(l, row(h.ID, h.Name, words(h.City, h.State, h.Phone, h.OwnerEmail), fmt.Sprintf("#/hotels?id=%d", h.ID)))
		}
		add("Registered hotels", "#/hotels?q="+q, l, r["total"])
	}
	if a.may("guide") {
		r, err := s.guide.Hotels(ctx, guide.Work{Q: text, Page: 1, Size: 6})
		if err != nil {
			return nil, err
		}
		l := []map[string]any{}
		for _, h := range r["hotels"].([]guide.Row) {
			l = append(l, row(h["id"], h["name"].(string), words(h["address"], h["city"], h["state"]), fmt.Sprintf("#/directory?rec=%d", h["id"])))
		}
		add("Directory records", "#/directory?q="+q, l, r["total"])
		found, err := s.guide.ByContact(ctx, text)
		if err != nil {
			return nil, err
		}
		l = nil
		for _, h := range found {
			l = append(l, row(h["id"], h["value"].(string), words(h["name"], h["city"], h["state"], map[string]string{"candidate": "not checked", "approved": "approved", "rejected": "rejected"}[h["status"].(string)]), fmt.Sprintf("#/directory?rec=%d", h["hotel_id"])))
		}
		add("Phones and emails of records", "", l, len(l))
	}
	plain := func(area, name, more, cols, from, where, order, in string, show func(map[string]any) map[string]any) error {
		if !a.may(area) {
			return nil
		}
		c, v := find(where, in, vals{}, text)
		r, err := s.pageRows(ctx, cols, from, c, order, v, 1, 6)
		if err != nil {
			return err
		}
		l := []map[string]any{}
		for _, x := range r["rows"].([]map[string]any) {
			l = append(l, show(x))
		}
		add(name, more, l, r["total"])
		return nil
	}
	hotelAt := func(x map[string]any) string { return fmt.Sprintf("#/hotels?id=%v", x["hotel"]) }
	err := errors.Join(
		plain("money", "Guest payments", "#/payments?q="+q, `p.id,p.reference,p.booking_ref,p.amount_kobo,p.status,t.name,p.tenant_id hotel`, `payments p JOIN tenants t ON t.id=p.tenant_id`, `1`, `p.id DESC`, `p.reference||' '||p.booking_ref||' '||p.email||' '||t.name`, func(x map[string]any) map[string]any {
			n, _ := x["amount_kobo"].(int64)
			return row(x["id"], fmt.Sprint(x["booking_ref"]), words(x["name"], "N"+strconv.FormatInt(n/100, 10), x["status"], x["reference"]), "#/payments?q="+url.QueryEscape(fmt.Sprint(x["reference"])))
		}),
		plain("support", "Follow-ups", "#/tasks?q="+q, `k.id,k.subject,k.due,t.name,k.tenant_id hotel`, `support_tasks k JOIN tenants t ON t.id=k.tenant_id`, `k.closed_at IS NULL`, `k.id DESC`, `k.subject||' '||t.name`, func(x map[string]any) map[string]any {
			return row(x["id"], fmt.Sprint(x["subject"]), words(x["name"], x["due"]), hotelAt(x))
		}),
		plain("support", "Enquiries", "#/enquiries?q="+q, `id,kind,details,created_at`, `enquiries`, `1`, `id DESC`, `kind||' '||slug||' '||details`, func(x map[string]any) map[string]any {
			return row(x["id"], clip(fmt.Sprint(x["details"]), 80), words(x["kind"], clip(fmt.Sprint(x["created_at"]), 10)), "#/enquiries?q="+q)
		}),
		plain("", "Notes", "#/notes?q="+q, `id,kind,ref,name,label,note`, `admin_notes`, `removed_at=''`+s.mayNote(a), `id DESC`, `name||' '||label||' '||note`, func(x map[string]any) map[string]any {
			to := fmt.Sprintf("#/directory?rec=%v", x["ref"])
			if x["kind"] == "hotel" {
				to = fmt.Sprintf("#/hotels?id=%v", x["ref"])
			}
			return row(x["id"], fmt.Sprint(x["name"]), words(x["label"], x["note"]), to)
		}),
		plain("all", "Admin activity", "#/audit?q="+q, `id,admin_email,action,details,created_at`, `admin_audit`, `1`, `id DESC`, `admin_email||' '||replace(action,'_',' ')||' '||details`, func(x map[string]any) map[string]any {
			return row(x["id"], strings.ReplaceAll(fmt.Sprint(x["action"]), "_", " "), words(x["admin_email"], x["details"]), "#/audit?q="+q)
		}),
	)
	return map[string]any{"groups": out}, err
}

// ---- notes ----

var noteArea = map[string]string{"hotel": "hotels", "record": "guide"}

func (s *Server) mayNote(a Admin) string {
	c := ""
	for _, k := range []string{"hotel", "record"} {
		if !a.may(noteArea[k]) {
			c += ` AND kind!='` + k + `'`
		}
	}
	return c
}

func (s *Server) notes(r *http.Request, a Admin) (any, error) {
	q := r.URL.Query()
	where, v := `removed_at=''`+s.mayNote(a), vals{}
	if k := q.Get("kind"); k != "" {
		where, v = where+` AND kind=@kind`, v.with("kind", k)
	}
	if n, _ := strconv.ParseInt(q.Get("ref"), 10, 64); n > 0 {
		where, v = where+` AND ref=@ref`, v.with("ref", n)
	}
	if l := q.Get("label"); l != "" {
		where, v = where+` AND label=@label`, v.with("label", l)
	}
	where, v = find(where, `name||' '||label||' '||note||' '||who`, v, q.Get("q"))
	page, size := paging(q, 20)
	res, err := s.pageRows(r.Context(), `id,kind,ref,name,label,note,who,created_at`, `admin_notes`, where, `id DESC`, v, page, size)
	if err != nil {
		return nil, err
	}
	res["labels"], err = s.list(r.Context(), `SELECT label,count(*) n FROM admin_notes WHERE removed_at='' AND label!=''`+s.mayNote(a)+` GROUP BY label ORDER BY n DESC,label LIMIT 40`)
	return res, err
}

func (s *Server) writeNote(r *http.Request, a Admin) (any, error) {
	in := map[string]any{}
	if err := readJSON(nil, r, &in, 8<<10); err != nil {
		return nil, err
	}
	kind, ref := str(in, "kind"), whole0(in["ref"])
	label, note := strings.TrimSpace(clip(str(in, "label"), 40)), strings.TrimSpace(clip(str(in, "note"), 1000))
	if noteArea[kind] == "" || !a.may(noteArea[kind]) {
		return nil, bad("your account can't write here")
	}
	if label == "" && note == "" {
		return nil, bad("write a note or choose a label")
	}
	var name string
	if kind == "hotel" {
		t, err := s.control.TenantByID(r.Context(), ref)
		if err != nil {
			return nil, err
		}
		name = t.Name
	} else {
		h, err := s.guide.Record(r.Context(), ref)
		if err != nil {
			return nil, err
		}
		name, _ = h["name"].(string)
	}
	_, err := s.control.db.ExecContext(r.Context(), `INSERT INTO admin_notes(kind,ref,name,label,note,who,created_at) VALUES(?,?,?,?,?,?,?)`, kind, ref, name, label, note, a.Email, stamp(s.now()))
	return map[string]bool{"ok": true}, err
}

// ---- notices for owners ----

func (s *Server) writeNotice(r *http.Request, a Admin) (any, error) {
	in := map[string]any{}
	if err := readJSON(nil, r, &in, 8<<10); err != nil {
		return nil, err
	}
	title, text, who := strings.TrimSpace(str(in, "title")), strings.TrimSpace(str(in, "body")), str(in, "audience")
	from, to := str(in, "from"), str(in, "to")
	if len([]rune(title)) < 3 || len([]rune(title)) > 80 || len([]rune(text)) < 5 || len([]rune(text)) > 600 {
		return nil, bad("write a title of up to 80 letters and a text of up to 600")
	}
	if _, ok := noticeFor[who]; !ok {
		return nil, bad("choose who sees it")
	}
	a1, e1 := time.Parse("2006-01-02", from)
	b1, e2 := time.Parse("2006-01-02", to)
	if e1 != nil || e2 != nil || b1.Before(a1) || to < lagosDate(s.now()) || b1.Sub(a1) > 90*24*time.Hour {
		return nil, bad("choose a first and a last day, at most 90 days apart")
	}
	if _, err := s.control.db.ExecContext(r.Context(), `INSERT INTO platform_notices(title,body,audience,from_day,to_day,created_by,created_at) VALUES(?,?,?,?,?,?,?)`, title, text, who, from, to, a.Email, stamp(s.now())); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, s.control.RecordAdmin(r.Context(), a, "notice_written", 0, title+" ("+who+", "+from+" to "+to+")")
}

var noticeFor = map[string]string{"all": `1`, "trial": `t.billing_state='trial'`, "unpaid": `t.billing_state IN ('past_due','suspended')`, "edge": `t.mode='edge'`, "cloud": `t.mode='cloud'`}

func (s *Server) ownerNotices(w http.ResponseWriter, r *http.Request, t Tenant) {
	who := ``
	for k, c := range noticeFor {
		who += ` OR n.audience='` + k + `' AND ` + c
	}
	today := lagosDate(s.now())
	list, err := s.list(r.Context(), `SELECT n.id,n.title,n.body,n.from_day FROM platform_notices n JOIN tenants t ON t.id=? WHERE n.ended_at='' AND n.from_day<=? AND n.to_day>=? AND (0`+who+`) ORDER BY n.id DESC LIMIT 3`, t.ID, today, today)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, list)
}

// ---- money ahead ----

// incomeAhead is what subscriptions should bring in the coming months if
// nothing changes: each hotel pays monthly from its next due date. It is an
// estimate, and says so on the screen.
func (s *Server) incomeAhead(ctx context.Context, v url.Values) (map[string]any, error) {
	set, err := s.control.BillingSettings(ctx)
	if err != nil {
		return nil, err
	}
	q := s.ask(30)
	today := parseDay(q.today)
	months := []map[string]any{}
	at := map[string]int{}
	for i := 0; i < 6; i++ {
		k := time.Date(today.Year(), today.Month()+time.Month(i), 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
		at[k] = i
		months = append(months, map[string]any{"month": k, "paying": int64(0), "trial": int64(0), "hotels": 0})
	}
	subs, err := s.control.Subscriptions(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.control.db.QueryContext(ctx, `SELECT t.id,t.billing_state,s.due_date,coalesce(f.rooms,0) FROM tenants t JOIN subscriptions s ON s.tenant_id=t.id LEFT JOIN hotel_figures f ON f.tenant_id=t.id WHERE t.billing_state IN ('trial','active')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	empty := 0
	for rows.Next() {
		var state, due string
		var id int64
		var rooms int
		if err := rows.Scan(&id, &state, &due, &rooms); err != nil {
			return nil, err
		}
		if rooms == 0 {
			empty++ // no rooms yet: it would pay the least there is, but may never open
			continue
		}
		d, err := time.Parse("2006-01-02", due)
		if err != nil {
			continue
		}
		for i := 0; i < 24; i++ {
			k := time.Date(d.Year(), d.Month()+time.Month(i), 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
			if n, ok := at[k]; ok {
				plan := planFor(set, subs[id], d.AddDate(0, i, 0).Format("2006-01-02"))
				kobo := plan.month(rooms)
				if subs[id].Yearly && plan.YearMonths > 0 { // pays once a year
					if i%12 != 0 {
						continue
					}
					kobo = plan.year(rooms)
				}
				key := map[string]string{"trial": "trial", "active": "paying"}[state]
				months[n][key] = months[n][key].(int64) + kobo
				months[n]["hotels"] = months[n]["hotels"].(int) + 1
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	page, size := paging(v, 25)
	ending, err := s.pageRows(ctx, `t.id,t.name,t.city,t.state,coalesce(f.rooms,0) rooms,`+bookings+` bookings,s.due_date due`, strings.TrimPrefix(hotelFrom, " FROM "), hotelFilters["ending"], `s.due_date,t.id`, q.vals, page, size)
	if err != nil {
		return nil, err
	}
	for _, r := range ending["rows"].([]map[string]any) {
		id, _ := r["id"].(int64)
		rooms, _ := r["rooms"].(int64)
		due, _ := r["due"].(string)
		r["amount"] = planFor(set, subs[id], due).month(int(rooms))
	}
	return map[string]any{"months": months, "price": set.PricePerRoomKobo, "minimum": set.MinimumKobo, "no_rooms": empty, "ending": ending}, nil
}

// ---- setting up ----

// setupSteps are what a hotel needs before guests can book and pay.
var setupSteps = [][2]string{{"Address", "addressed"}, {"Map pin", "pinned"}, {"Rooms", "roomed"}, {"Photos", "pictured"}, {"Booking on", "open"}, {"Online payment", "ready"}, {"First booking", "active"}}

func stepRule(k string) string {
	if k == "roomed" {
		return `coalesce(f.rooms,0)>0`
	}
	return hotelFilters[k]
}

func (s *Server) setupProgress(ctx context.Context, v url.Values) (map[string]any, error) {
	q := s.ask(30)
	done, cols, sums := []string{}, ``, ``
	for i, x := range setupSteps {
		c := `(` + stepRule(x[1]) + `)`
		done = append(done, c)
		cols += fmt.Sprintf(`,%s s%d`, c, i)
		sums += fmt.Sprintf(`,coalesce(sum(%s),0)`, c)
	}
	total := `(` + strings.Join(done, "+") + `)`
	where, args := `1`, q.vals
	if n, err := strconv.Atoi(v.Get("step")); err == nil && n >= 0 && n < len(setupSteps) { // those that lack this one
		where += ` AND NOT ` + done[n]
	}
	if v.Get("all") == "" {
		where += ` AND ` + total + `<` + strconv.Itoa(len(setupSteps))
	}
	where, args = find(where, `t.name||' '||t.city||' '||t.state`, args, v.Get("q"))
	page, size := paging(v, 25)
	res, err := s.pageRows(ctx, `t.id,t.name,t.city,t.state,t.phone,t.created_at,`+total+` done`+cols, strings.TrimPrefix(hotelFrom, " FROM "), where, total+` DESC,t.id DESC`, args, page, size)
	if err != nil {
		return nil, err
	}
	counts := make([]int, len(setupSteps)+1)
	into := make([]any, len(counts))
	for i := range counts {
		into[i] = &counts[i]
	}
	if err := s.rowOf(ctx, `SELECT count(*)`+sums+hotelFrom, q.vals).Scan(into...); err != nil {
		return nil, err
	}
	steps := []map[string]any{}
	for i, x := range setupSteps {
		steps = append(steps, map[string]any{"name": x[0], "done": counts[i+1]})
	}
	res["steps"], res["hotels"] = steps, counts[0]
	return res, nil
}

// ---- who did what, and the month ----

func (s *Server) teamWork(ctx context.Context, days int) (any, error) {
	if days != 7 && days != 90 {
		days = 30
	}
	now := s.now()
	from, to := stamp(now.AddDate(0, 0, -days)), stamp(now.Add(time.Minute))
	list, err := s.guide.Done(ctx, from, to)
	if err != nil {
		return nil, err
	}
	mine, err := s.list(ctx, `SELECT admin_email who,action,count(*) n,max(created_at) last FROM admin_audit WHERE created_at>=? AND created_at<? AND action NOT IN ('view_audit') GROUP BY 1,2`, from, to)
	if err != nil {
		return nil, err
	}
	for _, x := range mine {
		list = append(list, guide.Row(x))
	}
	type person struct {
		Who  string      `json:"who"`
		N    int64       `json:"n"`
		Last string      `json:"last"`
		Did  []guide.Row `json:"did"`
	}
	at, out := map[string]*person{}, []*person{}
	for _, x := range list {
		who := x["who"].(string)
		p := at[who]
		if p == nil {
			p = &person{Who: who}
			at[who], out = p, append(out, p)
		}
		p.N += x["n"].(int64)
		p.Last = max(p.Last, x["last"].(string))
		p.Did = append(p.Did, guide.Row{"action": x["action"], "n": x["n"]})
	}
	for _, p := range out {
		sort.Slice(p.Did, func(i, j int) bool { return p.Did[i]["n"].(int64) > p.Did[j]["n"].(int64) })
	}
	sort.Slice(out, func(i, j int) bool { return out[i].N > out[j].N || out[i].N == out[j].N && out[i].Who < out[j].Who })
	return map[string]any{"days": days, "people": out}, nil
}

// monthFigures puts one month beside the one before it.
func (s *Server) monthFigures(ctx context.Context, month string) (any, error) {
	today := lagosDate(s.now())
	if month == "" {
		month = today[:7]
	}
	first, err := time.ParseInLocation("2006-01", month, lagos())
	if err != nil || first.Year() < 2024 || month > today[:7] {
		return nil, bad("choose a month")
	}
	one := func(from time.Time) (map[string]any, error) {
		a, b := stamp(from), stamp(from.AddDate(0, 1, 0))
		d1, d2 := from.Format("2006-01-02"), from.AddDate(0, 1, 0).Format("2006-01-02")
		l, err := s.list(ctx, `SELECT (SELECT count(*) FROM tenants WHERE created_at>=?1 AND created_at<?2) hotels_joined,(SELECT count(*) FROM tenants WHERE created_at<?2) hotels_in_all,
		 (SELECT coalesce(sum(amount_kobo),0) FROM billing_invoices WHERE status='paid' AND paid_at>=?1 AND paid_at<?2) subscriptions_kobo,(SELECT count(*) FROM billing_invoices WHERE status='paid' AND paid_at>=?1 AND paid_at<?2) bills_paid,
		 (SELECT coalesce(sum(amount_kobo),0) FROM payments WHERE status IN ('paid','confirmed') AND created_at>=?1 AND created_at<?2) guest_payments_kobo,(SELECT count(*) FROM payments WHERE status IN ('paid','confirmed') AND created_at>=?1 AND created_at<?2) guest_payments,
		 (SELECT coalesce(sum(accepted),0) FROM message_usage WHERE channel='sms' AND day>=?3 AND day<?4) sms_sent,(SELECT coalesce(sum(accepted),0) FROM message_usage WHERE channel='email' AND day>=?3 AND day<?4) emails_sent,(SELECT coalesce(sum(failed),0) FROM message_usage WHERE day>=?3 AND day<?4) messages_failed,
		 (SELECT count(*) FROM enquiries WHERE created_at>=?1 AND created_at<?2) enquiries,(SELECT count(*) FROM support_tasks WHERE closed_at>=?1 AND closed_at<?2) follow_ups_closed`, a, b, d1, d2)
		if err != nil {
			return nil, err
		}
		g, err := s.guide.Month(ctx, a, b)
		if err != nil {
			return nil, err
		}
		for k, v := range g {
			l[0][k] = v
		}
		return l[0], nil
	}
	now, err := one(first)
	if err != nil {
		return nil, err
	}
	before, err := one(first.AddDate(0, -1, 0))
	if err != nil {
		return nil, err
	}
	return map[string]any{"month": month, "part": month == today[:7], "now": now, "before": before, "before_month": first.AddDate(0, -1, 0).Format("2006-01")}, nil
}

// ---- what we hold ----

type heldData struct {
	mu   sync.Mutex
	at   time.Time
	kept map[string]any
}

// whatWeHold counts every table and the space each part uses. It is kept for
// ten minutes: the counting reads a lot.
func (s *Server) whatWeHold(ctx context.Context) (any, error) {
	s.held.mu.Lock()
	defer s.held.mu.Unlock()
	if s.held.kept != nil && time.Since(s.held.at) < 10*time.Minute {
		return s.held.kept, nil
	}
	platform, err := guide.CountTables(ctx, s.control.db)
	if err != nil {
		return nil, err
	}
	directory, err := s.guide.Tables(ctx)
	if err != nil {
		return nil, err
	}
	space := []map[string]any{}
	for _, x := range [][2]string{{"Platform database", "control.db"}, {"Directory database", "guide/guide.db"}, {"Directory photos", "guide/photos"}, {"Private documents", "guide/evidence"}, {"Hotels’ own data", "tenants"}, {"Booking page photos", "media"}, {"Map of Nigeria", "map"}, {"Import files", "guide/inbox"}} {
		n, files, err := weigh(ctx, filepath.Join(s.cfg.DataDir, x[1]))
		if err != nil {
			return nil, err
		}
		space = append(space, map[string]any{"name": x[0], "bytes": n, "files": files})
	}
	if s.cfg.BackupDir != "" {
		n, files, err := weigh(ctx, s.cfg.BackupDir)
		if err != nil {
			return nil, err
		}
		space = append(space, map[string]any{"name": "Backups", "bytes": n, "files": files})
	}
	s.held.at = time.Now()
	s.held.kept = map[string]any{"platform": platform, "directory": directory, "space": space, "at": stamp(s.now())}
	return s.held.kept, nil
}

// weigh adds up the files under a path; a database counts with its -wal file.
func weigh(ctx context.Context, path string) (n int64, files int, err error) {
	if st, e := os.Stat(path); e == nil && !st.IsDir() {
		for _, end := range []string{"", "-wal"} {
			if st, e := os.Stat(path + end); e == nil {
				n += st.Size()
				files++
			}
		}
		return n, files, nil
	}
	err = filepath.WalkDir(path, func(_ string, d fs.DirEntry, e error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if e != nil {
			return nil // not there, or gone meanwhile
		}
		if i, e := d.Info(); e == nil && !d.IsDir() {
			n += i.Size()
			files++
		}
		return nil
	})
	return n, files, err
}
