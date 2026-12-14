package e2e

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"hms/internal/cloud"
	"hms/internal/edge"
	"hms/internal/staffapi"
)

// startCloudWith runs a VPS with the given settings on top of the test defaults.
func startCloudWith(t *testing.T, data string, tune func(*cloud.Config)) (*httptest.Server, *cloud.Server) {
	t.Helper()
	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	cfg := cloud.Config{DataDir: data, PublicURL: ts.URL, Secret: strings.Repeat("s", 40),
		Lease: lease, PollWait: pollWait, RPCTimeout: 3 * time.Second, DeliveryEvery: 150 * time.Millisecond}
	if tune != nil {
		tune(&cfg)
	}
	cfg.OTP = fakeCodes(t)
	s, err := cloud.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = s
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	t.Cleanup(func() { cancel(); ts.Close(); s.Close() })
	return ts, s
}

// send makes a request with optional host, token, client address and body.
func send(t *testing.T, method, u, host, token, ip string, body []byte) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(method, u, bytes.NewReader(body))
	if host != "" {
		req.Host = host
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if ip != "" {
		req.Header.Set("X-Forwarded-For", ip)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := noRedirect().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func jsonBody(v any) []byte { b, _ := json.Marshal(v); return b }

func b64Decode(s string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(s) }
func b64Encode(b []byte) string          { return base64.RawURLEncoding.EncodeToString(b) }

func staffLogin(t *testing.T, base, user, password string) *client {
	t.Helper()
	c := &client{t: t, base: base}
	c.token = c.must("POST", "/api/v1/auth/login", map[string]string{"username": user, "password": password})["token"].(string)
	return c
}

// A staff token from one hotel can't read or change anything at another
// hotel, through any route the staff app has.
func TestStaffTokenNeverCrossesHotels(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "alpha", "cloud")
	signup(t, ts.URL, "bravo", "cloud")
	signup(t, ts.URL, "charlie", "edge")
	alpha := staffLogin(t, ts.URL+"/h/alpha/staff", "admin", "owner-password")
	bravo := staffLogin(t, ts.URL+"/h/bravo/staff", "admin", "owner-password")

	rt := bravo.must("POST", "/api/v1/room-types", map[string]any{"name": "Garden Chalet", "rate_kobo": 3100000})
	room := bravo.must("POST", "/api/v1/rooms", map[string]any{"number": "B1", "room_type_id": rt["id"], "active": true})
	today := bravo.must("GET", "/api/v1/me", nil)["today"].(string)
	b := bravo.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": today, "check_out": addDate(t, today, 2),
		"check_in_now": true, "guest": map[string]any{"name": "Yemi Okonkwo", "phone": "08039990000"}})
	ref := b["ref"].(string)
	bravo.must("POST", "/api/v1/bookings/"+ref+"/folio", map[string]any{"kind": "payment", "method": "cash", "amount_kobo": 100000})

	snapshot := func() string {
		var out []string
		for _, p := range []string{"/api/v1/rooms", "/api/v1/room-types", "/api/v1/bookings", "/api/v1/staff", "/api/v1/audit",
			"/api/v1/guests", "/api/v1/bookings/" + ref} {
			_, body := bravo.call("GET", p, nil)
			out = append(out, jsonText(body))
		}
		return strings.Join(out, "\n")
	}
	before := snapshot()

	fill := strings.NewReplacer("{ref}", ref, "{id}", "1", "{number}", "1", "{date}", addDate(t, today, -1),
		"{name}", "rooms", "{action}", "check-in", "{$}", "")
	// The sign-in screen's hotel name and logo (T65) answer anyone, with the
	// name and logo of the hotel whose address it is: both are on its
	// public booking page.
	public := map[string]bool{"GET /": true, "POST /api/v1/auth/login": true, "GET /api/v1/welcome": true, "GET /api/v1/welcome/logo": true}
	checked := 0
	for _, route := range staffapi.Routes() {
		if public[route] {
			continue
		}
		method, path, _ := strings.Cut(route, " ")
		u := ts.URL + "/h/bravo/staff" + fill.Replace(path)
		res, body := send(t, method, u, "", alpha.token, "", []byte(`{}`))
		if res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s answered hotel alpha's token at hotel bravo: %d %.120s", route, res.StatusCode, body)
		}
		// The same request at alpha's own address must not be refused for
		// the token, or this test would prove nothing.
		if method == "GET" && !strings.Contains(path, "{") {
			if res, _ := send(t, method, ts.URL+"/h/alpha/staff"+path, "", alpha.token, "", nil); res.StatusCode == http.StatusUnauthorized {
				t.Errorf("%s refused alpha's own token", route)
			}
		}
		checked++
	}
	if checked < 80 {
		t.Fatalf("only %d routes were checked; the route list looks wrong", checked)
	}
	if after := snapshot(); after != before {
		t.Fatalf("hotel bravo changed:\nbefore %s\nafter  %s", before, after)
	}

	// Other kinds of token, a forged one, and an edge hotel's address.
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "bravo@example.com", "password": "owner-password"})["token"].(string)
	payload, sig, _ := strings.Cut(alpha.token, ".")
	raw, _ := b64Decode(payload)
	forged := b64Encode(bytes.Replace(raw, []byte(`"t":`), []byte(`"t":9`), 1)) + "." + sig
	for name, token := range map[string]string{"bravo's owner token": owner.token, "a forged token": forged} {
		if res, _ := send(t, "GET", ts.URL+"/h/bravo/staff/api/v1/bookings", "", token, "", nil); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s read bravo's bookings: %d", name, res.StatusCode)
		}
	}
	if res, body := send(t, "GET", ts.URL+"/h/charlie/staff/api/v1/me", "", alpha.token, "", nil); res.StatusCode == http.StatusOK {
		t.Fatalf("an edge hotel's staff API answered on the VPS: %s", body)
	}
	t.Logf("%d staff routes checked", checked)
}

// A hotel's public pages never show another hotel's rooms, prices, guests or
// payments, by path or by subdomain.
func TestPublicPagesShowOnlyTheirHotel(t *testing.T) {
	fake := newFakePaystack(t)
	ts, _ := startCloudWith(t, t.TempDir(), func(c *cloud.Config) {
		c.BaseDomain = "hms.test"
		c.PublicURL = "https://hms.test"
		c.Paystack = &cloud.Paystack{Secret: "sk_test_platform", BaseURL: fake.srv.URL}
	})
	for _, slug := range []string{"alpha", "bravo"} {
		signup(t, ts.URL, slug, "cloud")
	}
	setup := func(slug, roomType string, rate int) (*client, map[string]any) {
		owner := &client{t: t, base: ts.URL}
		owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": slug + "@example.com", "password": "owner-password"})["token"].(string)
		owner.must("POST", "/owner/api/settings", map[string]any{"pay_online": true, "paystack_subaccount": "ACCT_" + slug})
		staff := staffLogin(t, ts.URL+"/h/"+slug+"/staff", "admin", "owner-password")
		rt := staff.must("POST", "/api/v1/room-types", map[string]any{"name": roomType, "rate_kobo": rate, "sell_online": true})
		staff.must("POST", "/api/v1/rooms", map[string]any{"number": "101", "room_type_id": rt["id"], "active": true})
		return staff, rt
	}
	alpha, _ := setup("alpha", "Ocean Suite", 5000000)
	_, brt := setup("bravo", "Garden Chalet", 3100000)
	today := alpha.must("GET", "/api/v1/me", nil)["today"].(string)
	in, out := addDate(t, today, 3), addDate(t, today, 4)

	// A guest of bravo starts paying online.
	form := url.Values{"request_id": {"bravo-guest"}, "room_type_id": {fmt.Sprint(brt["id"])}, "check_in": {in}, "check_out": {out},
		"name": {"Yemi Okonkwo"}, "phone": {"+2348039990000"}, "email": {"yemi@example.com"}, "pay": {"online"}}
	res, err := noRedirect().PostForm(ts.URL+"/h/bravo/book", form)
	if err != nil || res.StatusCode != http.StatusSeeOther {
		t.Fatalf("bravo pay now: %v %v", err, res)
	}
	res.Body.Close()
	bravoRef := strings.TrimPrefix(res.Header.Get("Location"), fake.srv.URL+"/checkout/")

	dates := "?check_in=" + in + "&check_out=" + out
	foreign := regexp.MustCompile(`(?i)bravo|Garden Chalet|31,000|31000|Yemi|Okonkwo|` + regexp.QuoteMeta(bravoRef))
	inlineScript := regexp.MustCompile(`<script(\s[^>]*)?>`)
	pages := []struct{ host, path string }{
		{"", "/h/alpha/"}, {"", "/h/alpha/" + dates}, {"", "/h/alpha/api/availability" + dates},
		{"", "/h/alpha/pay/return?reference=" + url.QueryEscape(bravoRef)}, {"", "/h/alpha/staff/"},
		{"alpha.hms.test", "/"}, {"alpha.hms.test", "/" + dates}, {"alpha.hms.test", "/api/availability" + dates},
		{"alpha.hms.test", "/pay/return?reference=" + url.QueryEscape(bravoRef)},
		{"alpha.hms.test", "/h/bravo/"}, {"alpha.hms.test", "/h/bravo/api/availability" + dates},
	}
	for _, p := range pages {
		res, body := send(t, "GET", ts.URL+p.path, p.host, "", "", nil)
		if m := foreign.FindString(body); m != "" {
			t.Errorf("%s%s shows hotel bravo's %q:\n%.300s", p.host, p.path, m, body)
		}
		if strings.Contains(p.path, "reference=") && res.StatusCode != http.StatusNotFound {
			t.Errorf("bravo's payment opened on alpha's page: %d", res.StatusCode)
		}
		if strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") {
			for _, tag := range inlineScript.FindAllString(body, -1) {
				if !strings.Contains(tag, "src=") && !strings.Contains(tag, `type="application/ld+json"`) { // search-engine data is never run
					t.Errorf("%s%s has an inline script", p.host, p.path)
				}
			}
		}
	}
	// Bravo's own page does show its room and its guest's payment.
	if _, body := send(t, "GET", ts.URL+"/", "bravo.hms.test", "", "", nil); !strings.Contains(body, "Garden Chalet") {
		t.Fatal("bravo's page doesn't show its own room type; the test proves nothing")
	}
	if res, _ := send(t, "GET", ts.URL+"/pay/return?reference="+url.QueryEscape(bravoRef), "bravo.hms.test", "", "", nil); res.StatusCode != http.StatusOK {
		t.Fatalf("bravo's own payment page: %d", res.StatusCode)
	}
}

// Every page carries the security headers; no page runs inline script; and
// oversized requests are refused.
func TestSecurityHeadersAndBodyLimits(t *testing.T) {
	ts, _ := startCloudWith(t, t.TempDir(), func(c *cloud.Config) { c.PublicURL = "https://hms.test" })
	signup(t, ts.URL, "alpha", "cloud")
	inlineScript := regexp.MustCompile(`<script(\s[^>]*)?>`)
	check := func(base, path, wantCSP string, hsts bool) {
		t.Helper()
		res, body := send(t, "GET", base+path, "", "", "", nil)
		h := res.Header
		if res.StatusCode != http.StatusOK || !strings.Contains(h.Get("Content-Security-Policy"), wantCSP) ||
			h.Get("X-Frame-Options") != "DENY" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") == "" {
			t.Errorf("%s: %d headers %v", path, res.StatusCode, h)
		}
		if strings.Contains(h.Get("Content-Security-Policy"), "script-src 'self' 'unsafe-inline'") {
			t.Errorf("%s allows inline script", path)
		}
		if (h.Get("Strict-Transport-Security") != "") != hsts {
			t.Errorf("%s: HSTS %q, want it %v", path, h.Get("Strict-Transport-Security"), hsts)
		}
		for _, tag := range inlineScript.FindAllString(body, -1) {
			if !strings.Contains(tag, "src=") && !strings.Contains(tag, `type="application/ld+json"`) { // search-engine data is never run
				t.Errorf("%s has an inline script", path)
			}
		}
	}
	app, page := "script-src 'self' 'unsafe-eval'", "script-src 'none'"
	check(ts.URL, "/", "worker-src 'self'", true)
	check(ts.URL, "/h/alpha/", page, true)
	check(ts.URL, "/owner/", app, true)
	check(ts.URL, "/admin/", app, true)
	check(ts.URL, "/h/alpha/staff/", app, true)
	check(ts.URL, "/owner/owner.js", app[:0], true)
	check(ts.URL, "/admin/admin.js", app[:0], true)

	// The hotel PC: same staff app policy, no HSTS (it is plain HTTP on the
	// hotel network).
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pc, err := edge.New(ctx, edge.Config{DataDir: t.TempDir(), AdminPassword: "admin-password"})
	if err != nil {
		t.Fatal(err)
	}
	pc.Start(ctx)
	web := httptest.NewServer(pc)
	defer web.Close()
	defer pc.Close()
	check(web.URL, "/", app, false)

	big := func(n int) []byte { return []byte(`{"email":"` + strings.Repeat("a", n) + `"}`) }
	for _, c := range []struct {
		url  string
		size int
		want int
	}{
		{ts.URL + "/owner/api/login", 2 << 20, http.StatusRequestEntityTooLarge},
		{ts.URL + "/admin/api/login", 2 << 20, http.StatusRequestEntityTooLarge},
		{ts.URL + "/h/alpha/staff/api/v1/auth/login", 5 << 20, http.StatusRequestEntityTooLarge},
		{web.URL + "/api/v1/auth/login", 5 << 20, http.StatusRequestEntityTooLarge},
		{web.URL + "/api/v1/auth/login", 100 << 10, http.StatusBadRequest}, // over the 64 KB JSON limit
		{ts.URL + "/owner/api/login", 8 << 10, http.StatusBadRequest},      // over the 4 KB login limit
	} {
		if res, body := send(t, "POST", c.url, "", "", "", big(c.size)); res.StatusCode != c.want {
			t.Errorf("%d bytes to %s: %d %.100s, want %d", c.size, c.url, res.StatusCode, body, c.want)
		}
	}
}

// Wrong passwords are limited per address (shared by every hotel and login
// page) and per owner email.
func TestLoginLimits(t *testing.T) {
	ts, _ := startCloudWith(t, t.TempDir(), func(c *cloud.Config) { c.TrustProxy = true })
	signup(t, ts.URL, "alpha", "cloud")
	signup(t, ts.URL, "bravo", "cloud")
	ownerLogin := func(email, password, ip string) (int, http.Header, string) {
		res, body := send(t, "POST", ts.URL+"/owner/api/login", "", "", ip, jsonBody(map[string]string{"email": email, "password": password}))
		return res.StatusCode, res.Header, body
	}
	staffAt := func(slug, user, password, ip string) int {
		res, _ := send(t, "POST", ts.URL+"/h/"+slug+"/staff/api/v1/auth/login", "", "", ip,
			jsonBody(map[string]string{"username": user, "password": password}))
		return res.StatusCode
	}

	// Five wrong passwords lock that owner's email, from any address.
	for i := 0; i < 5; i++ {
		if st, _, _ := ownerLogin("alpha@example.com", "guess", "10.0.0.1"); st != http.StatusUnauthorized {
			t.Fatalf("wrong owner password %d: %d", i, st)
		}
	}
	if st, h, body := ownerLogin("alpha@example.com", "owner-password", "10.0.0.2"); st != http.StatusTooManyRequests ||
		h.Get("Retry-After") == "" || !strings.Contains(body, "Try again in") {
		t.Fatalf("owner after 5 wrong passwords: %d %v %s", st, h, body)
	}
	if st, _, _ := ownerLogin("bravo@example.com", "owner-password", "10.0.0.1"); st != http.StatusOK {
		t.Fatalf("another owner from the same address: %d", st)
	}

	// Thirty wrong passwords from one address, spread over hotels and
	// usernames, block that address everywhere, and only that address.
	for i := 0; i < 30; i++ {
		slug := []string{"alpha", "bravo"}[i%2]
		if st := staffAt(slug, fmt.Sprintf("nobody%d", i), "guess", "10.0.0.9"); st != http.StatusUnauthorized {
			t.Fatalf("wrong staff login %d: %d", i, st)
		}
	}
	if st := staffAt("bravo", "admin", "owner-password", "10.0.0.9"); st != http.StatusTooManyRequests {
		t.Fatalf("right staff password from a blocked address: %d", st)
	}
	if st, _, _ := ownerLogin("bravo@example.com", "owner-password", "10.0.0.9"); st != http.StatusTooManyRequests {
		t.Fatalf("owner login from a blocked address: %d", st)
	}
	if st := staffAt("bravo", "admin", "owner-password", "10.0.0.10"); st != http.StatusOK {
		t.Fatalf("staff login from another address: %d", st)
	}

	// On a hotel PC the limit is per address too.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pc, err := edge.New(ctx, edge.Config{DataDir: t.TempDir(), AdminPassword: "admin-password"})
	if err != nil {
		t.Fatal(err)
	}
	pc.Start(ctx)
	web := httptest.NewServer(pc)
	defer web.Close()
	defer pc.Close()
	for i := 0; i < 30; i++ {
		res, _ := send(t, "POST", web.URL+"/api/v1/auth/login", "", "", "", jsonBody(map[string]string{"username": fmt.Sprintf("x%d", i), "password": "guess"}))
		if res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("hotel PC wrong login %d: %d", i, res.StatusCode)
		}
	}
	res, _ := send(t, "POST", web.URL+"/api/v1/auth/login", "", "", "", jsonBody(map[string]string{"username": "admin", "password": "admin-password"}))
	if res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("hotel PC after 30 wrong logins: %d", res.StatusCode)
	}
}

// Changing HMS_SECRET with HMS_SECRET_PREVIOUS keeps owners logged in; once
// the old secret is dropped, old sessions end.
func TestRotatingHMSSecret(t *testing.T) {
	data := t.TempDir()
	oldKey, newKey := strings.Repeat("o", 40), strings.Repeat("n", 40)
	start := func(secret string, previous ...string) (*httptest.Server, *cloud.Server) {
		ts := httptest.NewServer(nil)
		s, err := cloud.New(cloud.Config{OTP: fakeCodes(t), DataDir: data, PublicURL: ts.URL, Secret: secret, PreviousSecrets: previous,
			Lease: lease, PollWait: pollWait})
		if err != nil {
			t.Fatal(err)
		}
		ts.Config.Handler = s
		return ts, s
	}
	ts, s := start(oldKey)
	signup(t, ts.URL, "alpha", "cloud")
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "alpha@example.com", "password": "owner-password"})["token"].(string)
	ts.Close()
	s.Close()

	ts, s = start(newKey, oldKey)
	if res, _ := send(t, "GET", ts.URL+"/owner/api/status", "", owner.token, "", nil); res.StatusCode != http.StatusOK {
		t.Fatalf("owner logged out during the rotation: %d", res.StatusCode)
	}
	ts.Close()
	s.Close()

	ts, s = start(newKey)
	defer ts.Close()
	defer s.Close()
	if res, _ := send(t, "GET", ts.URL+"/owner/api/status", "", owner.token, "", nil); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old session after the rotation finished: %d", res.StatusCode)
	}
}
