package e2e

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"hms/internal/cloud"
)

const adminEmail, adminPassword = "ops@platform.example", "admin-password-123"

func startCloudAt(t *testing.T, data string, paystackURL string) (*httptest.Server, *cloud.Server, context.CancelFunc) {
	t.Helper()
	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	cfg := cloud.Config{DataDir: data, PublicURL: ts.URL, Secret: strings.Repeat("s", 40),
		Lease: lease, PollWait: pollWait, RPCTimeout: 3 * time.Second, DeliveryEvery: 150 * time.Millisecond}
	if paystackURL != "" {
		cfg.Paystack = &cloud.Paystack{Secret: "sk_test_platform", BaseURL: paystackURL}
	}
	cfg.OTP = fakeCodes(t)
	s, err := cloud.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = s
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	stop := func() { cancel(); ts.Close(); s.Close() }
	t.Cleanup(stop)
	return ts, s, stop
}

func adminLogin(t *testing.T, base string) *client {
	t.Helper()
	c := &client{t: t, base: base}
	c.token = c.must("POST", "/admin/api/login", map[string]string{"email": adminEmail, "password": adminPassword})["token"].(string)
	return c
}

func getPage(t *testing.T, u string) string {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

// hotelsBy lists hotels from the admin API, keyed by slug.
func hotelsBy(t *testing.T, admin *client, query string) (map[string]map[string]any, map[string]any) {
	t.Helper()
	res := admin.must("GET", "/admin/api/hotels"+query, nil)
	out := map[string]map[string]any{}
	for _, h := range res["hotels"].([]any) {
		m := h.(map[string]any)
		out[m["slug"].(string)] = m
	}
	return out, res
}

func TestAdminLoginAndAccess(t *testing.T) {
	data := t.TempDir()
	ts, _, _ := startCloudAt(t, data, "")
	signup(t, ts.URL, "citylodge", "cloud")

	// No admin yet: nobody gets in.
	anon := &client{t: t, base: ts.URL}
	if status, _ := anon.call("POST", "/admin/api/login", map[string]string{"email": adminEmail, "password": adminPassword}); status != http.StatusUnauthorized {
		t.Fatalf("login before any admin exists: %d", status)
	}
	if _, created, err := cloud.CreateAdminAccount(context.Background(), data, adminEmail, "short"); err == nil || created {
		t.Fatal("a short admin password was accepted")
	}
	if _, created, err := cloud.CreateAdminAccount(context.Background(), data, adminEmail, adminPassword); err != nil || !created {
		t.Fatalf("create admin: %v %v", created, err)
	}
	if status, _ := anon.call("POST", "/admin/api/login", map[string]string{"email": adminEmail, "password": "wrong-password"}); status != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d", status)
	}
	admin := adminLogin(t, ts.URL)
	if me := admin.must("GET", "/admin/api/me", nil); me["email"] != adminEmail {
		t.Fatalf("me: %v", me)
	}

	// Tokens of one kind never open another's doors.
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "citylodge@example.com", "password": "owner-password"})["token"].(string)
	staff := login(t, ts.URL+"/h/citylodge/staff", "admin", "owner-password")
	for name, c := range map[string]*client{"no token": anon, "owner": owner, "staff": {t: t, base: ts.URL, token: staff.token}} {
		if status, _ := c.call("GET", "/admin/api/hotels", nil); status != http.StatusUnauthorized {
			t.Fatalf("%s token on admin API: %d", name, status)
		}
	}
	if status, _ := (&client{t: t, base: ts.URL, token: admin.token}).call("GET", "/owner/api/status", nil); status != http.StatusUnauthorized {
		t.Fatalf("admin token on owner API: %d", status)
	}
	if status, _ := (&client{t: t, base: ts.URL + "/h/citylodge/staff", token: admin.token}).call("GET", "/api/v1/rooms", nil); status != http.StatusUnauthorized {
		t.Fatalf("admin token on staff API: %d", status)
	}

	// Running -create-admin again resets the password.
	if _, created, err := cloud.CreateAdminAccount(context.Background(), data, adminEmail, "a-new-admin-password"); err != nil || created {
		t.Fatalf("reset admin password: %v %v", created, err)
	}
	if status, _ := anon.call("POST", "/admin/api/login", map[string]string{"email": adminEmail, "password": adminPassword}); status != http.StatusUnauthorized {
		t.Fatal("old admin password still works")
	}
	if page := getPage(t, ts.URL+"/admin/"); !strings.Contains(page, "Platform admin") {
		t.Fatal("admin page not served")
	}
}

func TestAdminConsoleManagesHotels(t *testing.T) {
	fake := newFakePaystack(t)
	data := t.TempDir()
	ts, _, stopCloud := startCloudAt(t, data, fake.srv.URL)
	if _, _, err := cloud.CreateAdminAccount(context.Background(), data, adminEmail, adminPassword); err != nil {
		t.Fatal(err)
	}

	// Lagoon View: hotel PC online, rooms, Paystack ready.
	code := signup(t, ts.URL, "lagoonview", "edge")
	pc := startEdge(t, t.TempDir(), ts.URL, code)
	desk := login(t, pc.http.URL, "admin", "admin-password")
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Deluxe", "rate_kobo": 3000000, "sell_online": true})
	desk.must("POST", "/api/v1/rooms", map[string]any{"number": "7", "room_type_id": rt["id"], "active": true})
	desk.must("POST", "/api/v1/rooms", map[string]any{"number": "8", "room_type_id": rt["id"], "active": true})
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "lagoonview@example.com", "password": "owner-password"})["token"].(string)
	owner.must("POST", "/owner/api/settings", map[string]any{"pay_online": true, "paystack_subaccount": "ACCT_lagoon"})
	day := func(n int) string { return time.Now().AddDate(0, 0, n).Format("2006-01-02") }
	desk.must("POST", "/api/v1/bookings", map[string]any{"room_id": 1, "check_in": day(10), "check_out": day(11),
		"guest": map[string]any{"name": "Desk Guest", "phone": "+2348000000001"}})
	// City Lodge: cloud-only. Quiet Inn: has a hotel PC that never connected.
	signup(t, ts.URL, "citylodge", "cloud")
	signup(t, ts.URL, "quietinn", "edge")

	admin := adminLogin(t, ts.URL)
	eventually(t, "Lagoon View synced", func() bool {
		hs, _ := hotelsBy(t, admin, "?fresh=1")
		h := hs["lagoonview"]
		return h != nil && h["online"] == true && h["rooms"] == float64(2) && h["bookings_month"] == float64(1)
	})

	// The list.
	hs, res := hotelsBy(t, admin, "")
	if res["total"] != float64(3) || len(hs) != 3 {
		t.Fatalf("hotel list: %v", res)
	}
	if h := hs["lagoonview"]; h["paystack"] != "ready" || h["mode"] != "edge" || h["owner_email"] != "lagoonview@example.com" ||
		h["booking_open"] != true || h["last_seen"] == nil || h["offline_long"] != false {
		t.Fatalf("lagoonview row: %v", h)
	}
	if h := hs["quietinn"]; h["online"] != false || h["offline_long"] != true || h["last_seen"] != nil || h["paystack"] != "off" {
		t.Fatalf("quietinn row: %v", h)
	}
	if h := hs["citylodge"]; h["online"] != true || h["mode"] != "cloud" || h["offline_long"] != false {
		t.Fatalf("citylodge row: %v", h)
	}
	if only, _ := hotelsBy(t, admin, "?filter=offline"); len(only) != 1 || only["quietinn"] == nil {
		t.Fatalf("offline filter: %v", only)
	}
	if only, _ := hotelsBy(t, admin, "?q=LAGOON"); len(only) != 1 || only["lagoonview"] == nil {
		t.Fatalf("search: %v", only)
	}
	tot := admin.must("GET", "/admin/api/totals", nil)
	if tot["hotels"] != float64(3) || tot["edge"] != float64(2) || tot["cloud"] != float64(1) ||
		tot["offline_24h"] != float64(1) || tot["bookings_month"] != float64(1) || tot["suspended"] != float64(0) {
		t.Fatalf("totals: %v", tot)
	}

	// A guest starts paying, then the hotel is suspended.
	public := ts.URL + "/h/lagoonview"
	payNow := func(request string) (int, string) {
		form := url.Values{"request_id": {request}, "room_type_id": {fmt.Sprint(rt["id"])}, "check_in": {day(5)}, "check_out": {day(6)},
			"name": {"Ngozi Eze"}, "phone": {"+2348055555555"}, "email": {"ngozi@example.com"}, "pay": {"online"}}
		resp, err := noRedirect().PostForm(public+"/book", form)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Location") + string(b)
	}
	status, loc := payNow("before-suspend")
	if status != http.StatusSeeOther {
		t.Fatalf("pay now before suspending: %d %s", status, loc)
	}
	ref := strings.TrimPrefix(loc, fake.srv.URL+"/checkout/")

	id := fmt.Sprint(hs["lagoonview"]["id"])
	if status, _ := admin.call("POST", "/admin/api/hotels/"+id+"/suspend", map[string]any{"suspended": true}); status != http.StatusBadRequest {
		t.Fatalf("suspend without a reason: %d", status)
	}
	admin.must("POST", "/admin/api/hotels/"+id+"/suspend", map[string]any{"suspended": true, "reason": "subscription unpaid"})

	if page := getPage(t, public+"/"); !strings.Contains(page, "not available for this hotel") || strings.Contains(page, "Pay now") {
		t.Fatal("suspended hotel's page still offers booking")
	}
	if status, body := payNow("after-suspend"); status == http.StatusSeeOther || !strings.Contains(body, "not available") {
		t.Fatalf("new booking on a suspended hotel: %d %.200s", status, body)
	}
	// The guest who was already paying is still confirmed (owner's decision).
	fake.pay(ref)
	if page := getPage(t, public+"/pay/return?reference="+url.QueryEscape(ref)); !strings.Contains(page, "Booking confirmed") {
		t.Fatalf("in-flight payment after suspend:\n%.500s", page)
	}
	// The owner is told why, and cannot switch it back on themselves.
	owner.must("POST", "/owner/api/settings", map[string]any{"booking_enabled": true})
	st := owner.must("GET", "/owner/api/status", nil)
	if st["booking_open"] != false || !strings.Contains(st["closed_reason"].(string), "suspended by the platform") {
		t.Fatalf("owner status while suspended: %v", st)
	}
	// The hotel PC keeps working and syncing.
	desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Suite", "rate_kobo": 5000000})
	eventually(t, "hotel PC still syncs", func() bool {
		s := desk.must("GET", "/api/v1/status", nil)
		return s["online"] == true && s["changes_waiting_upload"] == float64(0)
	})
	if hs, _ := hotelsBy(t, admin, "?filter=suspended"); hs["lagoonview"]["suspended_reason"] != "subscription unpaid" {
		t.Fatalf("suspended filter: %v", hs)
	}

	admin.must("POST", "/admin/api/hotels/"+id+"/suspend", map[string]any{"suspended": false})
	if page := getPage(t, public+"/"); !strings.Contains(page, "Pay now") {
		t.Fatal("unsuspended hotel does not take bookings again")
	}

	// A new owner password: the admin gets a link at most, never a password,
	// and the old password works until the owner uses the link.
	ownerIn := func(pw string) int {
		status, _ := (&client{t: t, base: ts.URL}).call("POST", "/owner/api/login", map[string]string{"email": "lagoonview@example.com", "password": pw})
		return status
	}
	first := admin.must("POST", "/admin/api/hotels/"+id+"/reset-owner", nil)["link"].(string)
	reset := admin.must("POST", "/admin/api/hotels/"+id+"/reset-owner", nil)
	link := reset["link"].(string)
	if reset["password"] != nil || !strings.Contains(link, "/reset/") || ownerIn("owner-password") != http.StatusOK {
		t.Fatalf("reset: %v", reset)
	}
	choose := func(link, pw, again string) int {
		resp, err := noRedirect().PostForm(ts.URL+link[strings.Index(link, "/reset/"):], url.Values{"password": {pw}, "again": {again}})
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if got := choose(first, "a-brand-new-one", "a-brand-new-one"); got != http.StatusNotFound {
		t.Fatalf("an older link still works: %d", got)
	}
	for _, x := range [][2]string{{"short", "short"}, {"a-brand-new-one", "a-different-one"}} {
		if got := choose(link, x[0], x[1]); got != http.StatusBadRequest {
			t.Fatalf("password %q accepted: %d", x, got)
		}
	}
	if got := choose(link, "a-brand-new-one", "a-brand-new-one"); got != http.StatusSeeOther {
		t.Fatalf("choosing a password: %d", got)
	}
	if got := choose(link, "another-new-one", "another-new-one"); got != http.StatusNotFound {
		t.Fatalf("the link worked twice: %d", got)
	}
	if ownerIn("owner-password") != http.StatusUnauthorized || ownerIn("a-brand-new-one") != http.StatusOK {
		t.Fatal("the owner's new password did not take over")
	}
	if status, _ := owner.call("GET", "/owner/api/status", nil); status != http.StatusUnauthorized {
		t.Fatalf("a device signed in with the old password is still in: %d", status)
	}
	owner.token = (&client{t: t, base: ts.URL}).must("POST", "/owner/api/login", map[string]string{"email": "lagoonview@example.com", "password": "a-brand-new-one"})["token"].(string)

	// New pairing code: refused for cloud-only, works for a replacement PC.
	if status, _ := admin.call("POST", "/admin/api/hotels/"+fmt.Sprint(hs["citylodge"]["id"])+"/pairing-code", nil); status != http.StatusBadRequest {
		t.Fatalf("pairing code for a cloud-only hotel: %d", status)
	}
	pair := admin.must("POST", "/admin/api/hotels/"+fmt.Sprint(hs["quietinn"]["id"])+"/pairing-code", nil)
	quiet := startEdge(t, t.TempDir(), ts.URL, pair["code"].(string))
	eventually(t, "Quiet Inn connected with the admin's code", func() bool {
		return login(t, quiet.http.URL, "admin", "admin-password").must("GET", "/api/v1/status", nil)["online"] == true
	})

	// Audit: the hotel's own log, and every admin action, with no secrets.
	audit := admin.must("GET", "/admin/api/hotels/"+id+"/audit", nil)
	if len(audit["hotel"].([]any)) == 0 {
		t.Fatal("hotel activity log is empty")
	}
	var actions []string
	for _, e := range audit["admin"].([]any) {
		actions = append(actions, e.(map[string]any)["action"].(string))
	}
	if want := "reset_owner_link unsuspend suspend"; !strings.Contains(strings.Join(actions, " "), want) {
		t.Fatalf("admin actions on the hotel: %v", actions)
	}
	// The client returns a JSON list as {"raw": "<the JSON text>"}.
	raw := admin.must("GET", "/admin/api/audit", nil)["raw"].(string)
	for _, want := range []string{`"login"`, `"pairing_code"`, `"view_audit"`, "subscription unpaid"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("admin audit is missing %s: %s", want, raw)
		}
	}
	if strings.Contains(raw, "a-brand-new-one") || strings.Contains(raw, link[strings.Index(link, "/reset/")+7:]) || strings.Contains(raw, pair["code"].(string)) {
		t.Fatal("a password or pairing code was written to the admin audit log")
	}

	// "Last seen" survives a VPS restart.
	pc.stop()
	quiet.stop()
	stopCloud()
	ts2, _, _ := startCloudAt(t, data, "")
	admin2 := adminLogin(t, ts2.URL)
	hs2, _ := hotelsBy(t, admin2, "")
	if h := hs2["lagoonview"]; h["online"] != false || h["last_seen"] == nil || h["offline_long"] != false {
		t.Fatalf("after a VPS restart, lagoonview row: %v", h)
	}
}
