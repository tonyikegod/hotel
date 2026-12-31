package cloud

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"hms/internal/auth"
	"hms/internal/guide"
	"hms/internal/hotel"
)

// The admin console (T88).

// consoleServer has 60 registered hotels in every sort of state.
func consoleServer(t *testing.T) (*Server, string) {
	t.Helper()
	s, _ := guideServer(t)
	ctx := context.Background()
	for i := 1; i <= 60; i++ {
		mode := "cloud"
		if i%3 == 0 {
			mode = "edge"
		}
		tn, err := s.control.CreateTenant(ctx, SignupInput{Name: fmt.Sprintf("Console Hotel %02d", (i*7)%60), Slug: fmt.Sprintf("console-%d", i), Phone: "+2348011111111", City: []string{"Ikeja", "ikeja", "Kano"}[i%3], Email: fmt.Sprintf("o%d@example.com", i), Password: "owner-password", Mode: mode})
		if err != nil {
			t.Fatal(err)
		}
		do := func(q string, a ...any) {
			if _, err := s.control.db.Exec(q, a...); err != nil {
				t.Fatal(q, err)
			}
		}
		do(`UPDATE tenants SET state=?,suspended=?,billing_state=?,ownership_hold=?,notify_guests=?,whatsapp=? WHERE id=?`, []string{"Lagos", "Kano", ""}[i%3], i%10 == 0, []string{"trial", "active", "past_due", "free", "suspended"}[i%5], map[bool]string{true: "check"}[i%17 == 0], i%4 != 0, i%6 == 0, tn.ID)
		if i%2 == 0 {
			do(`UPDATE tenants SET lat_e6=6500000,lng_e6=3300000,address='1 Test Road' WHERE id=?`, tn.ID)
		}
		do(`INSERT INTO message_usage(day,tenant_id,channel,purpose,accepted,failed,last_at) VALUES(?,?,'sms','guest_confirm',?,?,?)`, lagosDate(s.now()), tn.ID, i%4, i%9, stamp(s.now()))
		if i%8 == 0 {
			do(`INSERT INTO support_tasks(tenant_id,subject,priority,due,author,created_at) VALUES(?,'Call them','normal','2026-01-01','a',?)`, tn.ID, stamp(s.now()))
		}
	}
	return s, admin(t, s, "boss@x.example", "super")
}

// A number on the overview and the list it opens must always agree.
func TestConsoleNumbersMatchTheirLists(t *testing.T) {
	s, boss := consoleServer(t)
	_, sum := call(s, boss, "GET", "/summary?days=30&fresh=1", nil)
	counts := sum["counts"].(map[string]any)
	for f := range hotelFilters {
		_, list := call(s, boss, "GET", "/hotels?size=1&filter="+f, nil)
		if list["total"] != counts[f] {
			t.Errorf("%s: %v on the overview, %v in the list", f, counts[f], list["total"])
		}
	}
	for f, q := range map[string]string{ // the same, asked another way
		"all": `1`, "paid": `billing_state='active'`, "trial": `billing_state='trial'`, "suspended": `suspended=1`, "pin": `lat_e6 IS NULL`, "held": `ownership_hold!=''`,
		"open": `mode='cloud' AND suspended=0 AND billing_state!='suspended' AND ownership_hold='' AND booking_enabled=1`, "sent": `id IN (SELECT tenant_id FROM message_usage WHERE channel='sms' AND accepted>0)`,
	} {
		var n float64
		if err := s.control.db.QueryRow(`SELECT count(*) FROM tenants WHERE ` + q).Scan(&n); err != nil || counts[f] != n {
			t.Errorf("%s: %v on the overview, %v in the database %v", f, counts[f], n, err)
		}
	}
	if code, _ := call(s, boss, "GET", "/hotels?filter=x'--", nil); code != 400 {
		t.Error("an unknown list must be refused")
	}
	// The directory's numbers and lists.
	_, o := call(s, boss, "GET", "/guide/overview", nil)
	for q, k := range map[string]string{"": "imported", "published": "published", "draft": "drafts", "no_address": "no_address", "doubles": "in_doubt", "addressed": "with_address", "phoned": "verified_contacts", "pinned": "verified_pins", "pictured": "licensed_photos", "claimed": "approved_claims"} {
		if _, l := call(s, boss, "GET", "/guide/hotels?page=1&queue="+q, nil); l["total"] != o[k] {
			t.Errorf("directory %q: %v in the list, %v on the overview", q, l["total"], o[k])
		}
	}
	if o["imported"] == counts["all"] || o["registered"] != counts["all"] {
		t.Error("imported records and registered hotels are different things")
	}
}

func TestConsolePagesShowEachHotelOnce(t *testing.T) {
	s, boss := consoleServer(t)
	for sort := range hotelOrders {
		seen := map[float64]bool{}
		for page := 1; page <= 4; page++ {
			_, r := call(s, boss, "GET", fmt.Sprintf("/hotels?size=17&page=%d&sort=%s", page, sort), nil)
			for _, x := range r["hotels"].([]any) {
				id := x.(map[string]any)["id"].(float64)
				if seen[id] {
					t.Fatalf("%s: hotel %v is on two pages", sort, id)
				}
				seen[id] = true
			}
		}
		if len(seen) != 60 {
			t.Errorf("%s: %d of 60 hotels reached", sort, len(seen))
		}
	}
	if _, r := call(s, boss, "GET", "/hotels?size=100000", nil); r["size"].(float64) > 100 {
		t.Error("a page must be bounded")
	}
	if _, r := call(s, boss, "GET", "/hotels?page=999&size=25", nil); r["page"] != 3.0 || len(r["hotels"].([]any)) != 10 {
		t.Error("a page past the end is the last page", r["page"])
	}
	if _, r := call(s, boss, "GET", "/hotels?q="+url.QueryEscape("IKEJA console 07"), nil); r["total"] != 1.0 && r["total"] != 0.0 {
		t.Error("every word must match", r["total"])
	}
	for _, l := range []string{"tasks", "tasks_closed", "enquiries", "enquiries_done", "reviews", "audit", "feature"} {
		if code, r := call(s, boss, "GET", "/list/"+l+"?q=x&page=2", nil); code != 200 || r["rows"] == nil {
			t.Error(l, code, r)
		}
	}
	for _, l := range []string{"reports", "answered", "doubles", "history", "imports", "claims?is=pending", "invites", "problems?is=1"} {
		if code, r := call(s, boss, "GET", "/guide/list/"+l, nil); code != 200 || r["rows"] == nil || r["total"] == nil {
			t.Error(l, code, r)
		}
	}
}

// Each role against each kind of route: the server decides, not the menu.
func TestConsoleRoles(t *testing.T) {
	s, boss := consoleServer(t)
	tok := map[string]string{"super": boss}
	for r := range adminRoles {
		if r != "super" {
			tok[r] = admin(t, s, r+"@x.example", r)
		}
	}
	routes := []struct{ method, path, who string }{ // who may, apart from super
		{"GET", "/me", "reviewer support finance marketing"}, {"GET", "/sessions", "reviewer support finance marketing"},
		{"GET", "/summary", "support finance marketing"}, {"GET", "/hotels", "support finance marketing"}, {"GET", "/hotels/1", "support finance marketing"}, {"GET", "/areas", "support finance marketing"}, {"GET", "/export/hotels.csv", "support finance marketing"},
		{"GET", "/hotels/1/audit", "support"}, {"GET", "/list/tasks", "support"}, {"GET", "/list/enquiries", "support"}, {"GET", "/list/reviews", "support"}, {"GET", "/drafts", "support"}, {"POST", "/tasks", "support"}, {"POST", "/enquiries/1", "support"}, {"GET", "/health", "support"}, {"POST", "/hotels/1/reset-owner", "support"}, {"POST", "/hotels/1/pairing-code", "support"},
		{"GET", "/payments", "finance"}, {"GET", "/ledger?kind=open", "finance"}, {"GET", "/export/ledger.csv?kind=open", "finance"}, {"GET", "/billing/settings", "finance"}, {"GET", "/hotels/1/billing", "finance"}, {"POST", "/hotels/1/billing/extend", "finance"},
		{"GET", "/featured", "marketing"}, {"GET", "/site", "marketing"}, {"GET", "/list/feature", "marketing"},
		{"GET", "/guide/overview", "reviewer marketing"}, {"GET", "/guide/hotels", "reviewer marketing"}, {"GET", "/guide/photos", "reviewer marketing"}, {"GET", "/guide/leads", "reviewer marketing"}, {"GET", "/guide/places", "reviewer marketing"}, {"GET", "/guide/visits", "reviewer marketing"}, {"POST", "/guide/lifecycle", "reviewer marketing"}, {"GET", "/guide/list/reports", "reviewer marketing"},
		{"GET", "/guide/permissions", "reviewer marketing"}, {"POST", "/guide/photo-check", "reviewer marketing"}, {"GET", "/guide/photo-jobs", "reviewer marketing"}, {"POST", "/guide/photo-jobs", "reviewer marketing"}, {"POST", "/guide/photo-jobs/1/stop", "reviewer marketing"}, {"POST", "/guide/permissions", "reviewer marketing"}, {"POST", "/guide/permissions/1/end", "reviewer marketing"}, {"GET", "/guide/permissions/1/file", "reviewer marketing"}, {"POST", "/guide/permissions/import", ""}, {"POST", "/guide/photo-jobs/1/undo", "reviewer marketing"}, {"POST", "/guide/photo-move", "reviewer marketing"}, {"POST", "/guide/images/1/keep", "reviewer marketing"}, {"GET", "/guide/photo-places?state=Lagos", "reviewer marketing"}, {"GET", "/guide/photo-space", "reviewer marketing"}, {"GET", "/guide/photo-jobs/1/record.csv", "reviewer marketing"},
		{"GET", "/guide/quality", "reviewer marketing"}, {"GET", "/guide/same-phone", "reviewer marketing"}, {"GET", "/guide/town-names?state=Lagos", "reviewer marketing"}, {"POST", "/guide/town-names", "reviewer marketing"}, {"POST", "/guide/fix", "reviewer marketing"}, {"GET", "/guide/records.csv", "reviewer marketing"}, {"GET", "/guide/hotels/1/near", "reviewer marketing"},
		{"GET", "/guide/checks", "reviewer marketing"}, {"GET", "/guide/check-counts", "reviewer marketing"}, {"POST", "/guide/checks", "reviewer marketing"}, {"POST", "/guide/checks/1/seen", "reviewer marketing"}, {"POST", "/guide/checks/drop", "reviewer marketing"}, {"POST", "/guide/pins-from-map", "reviewer marketing"}, {"GET", "/guide/positions", "reviewer marketing"}, {"GET", "/guide/positions/ready", "reviewer marketing"}, {"POST", "/guide/positions/approve", "reviewer marketing"}, {"POST", "/check-settings", ""},
		{"GET", "/guide/locate", "reviewer marketing"}, {"GET", "/guide/coverage", "reviewer marketing"}, {"GET", "/guide/coverage/hotels", "reviewer marketing"}, {"GET", "/guide/locate/candidates", "reviewer marketing"}, {"POST", "/guide/locate/decide", "reviewer marketing"}, {"POST", "/guide/locate/start", ""}, {"POST", "/guide/locate/pause", ""}, {"POST", "/guide/locate/stop", ""}, {"POST", "/guide/locate/1/trial", ""}, {"POST", "/guide/locate/1/apply", ""}, {"POST", "/guide/locate/1/undo", ""},
		{"GET", "/search?q=hotel", "reviewer support finance marketing"}, {"GET", "/notes", "reviewer support finance marketing"}, {"GET", "/views", "reviewer support finance marketing"}, {"GET", "/notices", "support finance marketing"}, {"POST", "/notices", ""}, {"POST", "/notices/1/end", ""}, {"GET", "/income", "finance"}, {"GET", "/setup", "support finance marketing"}, {"GET", "/team", ""}, {"GET", "/month", ""}, {"GET", "/held", ""},
		{"GET", "/guide/list/claims", ""}, {"GET", "/guide/list/invites", ""}, {"GET", "/guide/claims", ""}, {"GET", "/guide/held", ""}, {"GET", "/guide/evidence/1", ""}, {"POST", "/guide/claims/1", ""}, {"POST", "/guide/imports", ""}, {"POST", "/guide/imports/1/stop", ""}, {"POST", "/guide/imports/1/resume", ""}, {"POST", "/guide/publish-next", ""}, {"POST", "/guide/invites/1/send", ""},
		{"GET", "/admins", ""}, {"POST", "/admins", ""}, {"POST", "/admins/1", ""}, {"GET", "/delivery", ""}, {"POST", "/delivery", ""}, {"POST", "/delivery/test", ""}, {"GET", "/delivery/dns", ""}, {"GET", "/signup-checks", ""}, {"POST", "/signup-checks", ""}, {"GET", "/list/audit", ""}, {"GET", "/audit", ""}, {"POST", "/billing/settings", ""}, {"POST", "/hotels/1/suspend", ""}, {"POST", "/directory", ""}, {"GET", "/totals", ""}, {"GET", "/operations", ""},
	}
	owner := "Bearer " + s.signer.Sign(auth.Claims{Kind: "owner", UserID: 1, TenantID: 1}, time.Hour)
	for _, x := range routes {
		for role, token := range tok {
			code, _ := call(s, token, x.method, x.path, map[string]any{})
			if may := role == "super" || strings.Contains(" "+x.who+" ", " "+role+" "); may && (code == 401 || code == 403) || !may && code != 403 {
				t.Errorf("%s %s as %s: %d", x.method, x.path, role, code)
			}
		}
		for name, token := range map[string]string{"nobody": "", "a hotel owner": owner, "a made-up token": "Bearer x.y.z"} {
			if code, _ := call(s, token, x.method, x.path, map[string]any{}); code != 401 {
				t.Errorf("%s %s as %s: %d", x.method, x.path, name, code)
			}
		}
	}
	// Money stays out of the numbers of those who may not see it.
	if _, r := call(s, tok["support"], "GET", "/summary", nil); r["money"] != nil || r["counts"] == nil {
		t.Error("support must not see money")
	}
	w := send(s, "GET", "/admin/api/summary", nil, "Authorization", boss)
	if w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Header().Get("X-Robots-Tag"), "noindex") {
		t.Error("answers of the console must not be kept or indexed", w.Header())
	}
}

func TestConsoleSessionsAndConfirming(t *testing.T) {
	s, boss := consoleServer(t)
	clock := time.Now()
	s.cfg.Now = func() time.Time { return clock }
	stop := func(tok string) (int, map[string]any) {
		return call(s, tok, "POST", "/hotels/1/suspend", map[string]any{"suspended": true, "reason": "a test"})
	}
	if code, _ := stop(boss); code != 200 {
		t.Fatal("just signed in, so it is still them:", code)
	}
	clock = clock.Add(11 * time.Minute)
	if code, r := stop(boss); code != 403 || r["confirm"] != true {
		t.Fatal("after ten minutes the person must prove it is them", code, r)
	}
	if code, _ := call(s, boss, "POST", "/confirm", map[string]any{"password": "wrong"}); code != 400 {
		t.Error("a wrong password proves nothing")
	}
	if code, _ := stop(boss); code != 403 {
		t.Error("still not proved")
	}
	if code, _ := call(s, boss, "POST", "/confirm", map[string]any{"password": "a-long-password"}); code != 200 {
		t.Fatal("the right password")
	}
	if code, _ := stop(boss); code != 200 {
		t.Error("proved, so it goes on")
	}
	// A second sign-in, ended from the first.
	_, r := call(s, "", "POST", "/login", map[string]any{"email": "boss@x.example", "password": "a-long-password"})
	phone := "Bearer " + r["token"].(string)
	if code, _ := call(s, phone, "GET", "/me", nil); code != 200 {
		t.Fatal(code)
	}
	call(s, boss, "POST", "/sessions/end", map[string]any{"others": true})
	if code, _ := call(s, phone, "GET", "/me", nil); code != 401 {
		t.Error("an ended sign-in must stop at once", code)
	}
	if code, _ := call(s, boss, "GET", "/me", nil); code != 200 {
		t.Error("the one asking stays signed in")
	}
	// An account that is switched off.
	rev := admin(t, s, "rev@x.example", "reviewer")
	if code, _ := call(s, boss, "POST", "/admins/2", map[string]any{"action": "off"}); code != 200 {
		t.Fatal(code)
	}
	if code, _ := call(s, rev, "GET", "/me", nil); code != 401 {
		t.Error("switched off, so out at once", code)
	}
	if code, _ := call(s, "", "POST", "/login", map[string]any{"email": "rev@x.example", "password": "a-long-password"}); code != 401 {
		t.Error("switched off, so no sign-in", code)
	}
	if code, _ := call(s, boss, "POST", "/admins/1", map[string]any{"action": "off"}); code != 400 {
		t.Error("nobody may switch themselves off")
	}
	call(s, boss, "POST", "/logout", map[string]any{})
	if code, _ := call(s, boss, "GET", "/me", nil); code != 401 {
		t.Error("signed out, so the token is worth nothing", code)
	}
}

func TestNewAdminChoosesTheirOwnPassword(t *testing.T) {
	s, _ := guideServer(t)
	clock := time.Now()
	s.cfg.Now = func() time.Time { return clock }
	boss := admin(t, s, "boss@x.example", "super")
	_, r := call(s, boss, "POST", "/admins", map[string]any{"email": "Ada@X.example", "role": "support"})
	link, _ := r["link"].(string)
	if !strings.HasPrefix(link, "https://ghms.ng/reset/") || r["password"] != nil {
		t.Fatal(r)
	}
	path := strings.TrimPrefix(link, "https://ghms.ng")
	set := func(path, pw, again string) int {
		return send(s, "POST", path, []byte(url.Values{"password": {pw}, "again": {again}}.Encode()), "Content-Type", "application/x-www-form-urlencoded", "Origin", "https://ghms.ng").Code
	}
	if set(path, "short", "short") != 400 || set(path, "a-good-password", "another-password") != 400 {
		t.Error("a short password, or two different ones")
	}
	if w := send(s, "GET", path, nil); w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Error("the page", w.Code, w.Header())
	}
	if c := set(path, "a-good-password", "a-good-password"); c != 303 {
		t.Fatal(c)
	}
	if c := set(path, "thief-password", "thief-password"); c != 404 {
		t.Error("the link works once", c)
	}
	if code, _ := call(s, "", "POST", "/login", map[string]any{"email": "ada@x.example", "password": "a-good-password"}); code != 200 {
		t.Error("Ada signs in with her own password", code)
	}
	_, r = call(s, boss, "POST", "/admins/2", map[string]any{"action": "reset"})
	old := strings.TrimPrefix(r["link"].(string), "https://ghms.ng")
	_, r = call(s, boss, "POST", "/admins/2", map[string]any{"action": "reset"})
	next := strings.TrimPrefix(r["link"].(string), "https://ghms.ng")
	if send(s, "GET", old, nil).Code != 404 {
		t.Error("a newer link ends the older one")
	}
	clock = clock.Add(61 * time.Minute)
	if send(s, "GET", next, nil).Code != 404 {
		t.Error("a link ends after an hour")
	}
	var n int
	s.control.db.QueryRow(`SELECT count(*) FROM admin_audit WHERE details LIKE '%/reset/%' OR details LIKE '%a-good-password%'`).Scan(&n)
	if n != 0 {
		t.Error("a link or password is in the log")
	}
}

// Rooms and bookings come from each hotel's own file, kept, and read again
// only when that file changed.
func TestHotelFiguresAreKeptAndFresh(t *testing.T) {
	s, tok := consoleServer(t)
	ctx := context.Background()
	rooms := func(id int) (n int, why string) {
		_, h := call(s, tok, "GET", fmt.Sprintf("/hotels/%d", id), nil)
		why, _ = h["stats_error"].(string)
		return int(h["rooms"].(float64)), why
	}
	tn, _ := s.control.TenantByID(ctx, 1)
	h, err := s.hotelDB(tn)
	if err != nil {
		t.Fatal(err)
	}
	s.lookAtFigures(ctx, true)
	if n, _ := rooms(1); n != 0 {
		t.Fatal(n)
	}
	mark := func() (m string) {
		s.control.db.QueryRow(`SELECT mark FROM hotel_figures WHERE tenant_id=1`).Scan(&m)
		return
	}
	first := mark()
	s.lookAtFigures(ctx, true)
	if mark() != first || first == "" {
		t.Error("a file that didn't change must not be read again")
	}
	rt, err := h.SaveRoomType(ctx, hotel.RoomType{Name: "A", RateKobo: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"1", "2"} {
		if _, err := h.SaveRoom(ctx, hotel.Room{Number: n, RoomTypeID: rt.ID, Active: true}); err != nil {
			t.Fatal(err)
		}
	}
	s.lookAtFigures(ctx, true)
	if n, _ := rooms(1); n != 2 {
		t.Error("two new rooms must show, got", n)
	}
	// A damaged file is said so, and doesn't spoil the rest.
	os.WriteFile(s.hotelFile(2), []byte(strings.Repeat("not a database ", 100)), 0o600)
	st := s.lookAtFigures(ctx, true)
	if _, why := rooms(2); why == "" || st.Broken != 1 {
		t.Error("a file that can't be read must be said so", why, st)
	}
	// A count that is cut off leaves what was there.
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	s.control.db.Exec(`UPDATE hotel_figures SET mark='old'`)
	if _, err := s.countFigures(stopped); err == nil {
		t.Error("a cut-off count must say so")
	}
	if n, _ := rooms(1); n != 2 {
		t.Error("a cut-off count must not overwrite", n)
	}
}

func TestConsoleFilesForExcel(t *testing.T) {
	s, boss := consoleServer(t)
	s.control.db.Exec(`UPDATE tenants SET name='=HYPERLINK("http://x")' WHERE id=1`)
	w := send(s, "GET", "/admin/api/export/hotels.csv", nil, "Authorization", boss)
	b := w.Body.String()
	if w.Code != 200 || strings.Count(b, "\n") != 61 || !strings.Contains(b, `"'=HYPERLINK(`) || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("%d, %d lines\n%.300s", w.Code, strings.Count(b, "\n"), b)
	}
	if send(s, "GET", "/admin/api/export/secrets.csv", nil, "Authorization", boss).Code != 404 {
		t.Error("only the known files")
	}
	var n int
	if s.control.db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='export'`).Scan(&n); n != 1 {
		t.Error("a download is written down")
	}
}

// The page: compressed, versioned, small, and only screens that exist.
func TestConsolePage(t *testing.T) {
	s, _ := guideServer(t)
	w := send(s, "GET", "/admin/", nil, "Accept-Encoding", "gzip")
	if w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "script-src 'self'") || w.Header().Get("X-Robots-Tag") == "" {
		t.Fatal(w.Code, w.Header())
	}
	size := w.Body.Len()
	page := send(s, "GET", "/admin/", nil).Body.String()
	for _, m := range regexp.MustCompile(`(?:src|href)="([^":]+\?v=[0-9a-f]+)"`).FindAllStringSubmatch(page, -1) {
		w := send(s, "GET", "/admin/"+m[1], nil, "Accept-Encoding", "gzip")
		if w.Code != 200 || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
			t.Error(m[1], w.Code, w.Header())
		}
		size += w.Body.Len()
	}
	if size > 150<<10 || size < 20<<10 {
		t.Errorf("the console is %d KB compressed, want at most 150", size>>10)
	}
	if strings.Contains(page, "<!-- waiting") || strings.Contains(page, "<!-- guide") || regexp.MustCompile(`<script(?: defer)?>|\son[a-z]+="`).MatchString(page) {
		t.Error("a part is missing, or there is an inline script")
	}
	script := string(must(adminWeb.ReadFile("admin_web/admin.js")))
	for _, m := range regexp.MustCompile(`(?m)^    \['([a-z]+)', '`).FindAllStringSubmatch(script, -1) {
		if !strings.Contains(page, `tab==='`+m[1]+`'`) {
			t.Errorf("the menu has %q, but there is no such screen", m[1])
		}
	}
	// A list inside a screen must not call the screen's own "got" or "start":
	// it once emptied the form of an open record (T230).
	if !strings.Contains(script, "got: null, start: null,") {
		t.Error("a list without its own got and start would use the ones of the screen around it")
	}
	// Every list the console can ask for exists on the server.
	for _, name := range []string{"admin.js", "guide.js"} {
		b := string(must(adminWeb.ReadFile("admin_web/" + name)))
		if name == "admin.js" {
			block := b[strings.Index(b, "const FILTERS = {"):]
			for _, m := range regexp.MustCompile(`[{ ]([a-zA-Z]+): '`).FindAllStringSubmatch(block[:strings.Index(block, "};")], -1) {
				if hotelFilters[m[1]] == "" {
					t.Errorf("no list of hotels called %q", m[1])
				}
			}
		}
	}
	for _, m := range regexp.MustCompile(`queue:'([a-z_]+)'`).FindAllStringSubmatch(page, -1) {
		if _, err := s.guide.Hotels(context.Background(), guideWork(m[1])); err != nil {
			t.Errorf("no directory list called %q", m[1])
		}
	}
}

func guideWork(queue string) guide.Work { return guide.Work{Queue: queue, Page: 1} }
