package e2e

import (
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
)

// The Cashier role offered in Setup (T87) is an ordinary hotel-made role. It
// must be able to do the cashier's whole job and nothing else, and no one may
// read another hotel's bills.
func TestCashierAndHousekeeperAccess(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "cashone", "cloud")
	signup(t, ts.URL, "cashtwo", "cloud")
	base := ts.URL + "/h/cashone/staff"
	admin := staffLogin(t, base, "admin", "owner-password")
	today := admin.must("GET", "/api/v1/me", nil)["today"].(string)
	rt := admin.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000, "capacity": 2})
	room := admin.must("POST", "/api/v1/rooms", map[string]any{"number": "101", "room_type_id": rt["id"], "active": true})
	ref := admin.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": today, "check_out": addDate(t, today, 2),
		"check_in_now": true, "guest": map[string]any{"name": "Kemi Ade", "phone": "08031112222"}})["ref"].(string)

	// The permissions exactly as the New role form fills them in.
	js, err := os.ReadFile("../staffapi/web/roles.js")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`const cashier = \[([^\]]+)\]`).FindSubmatch(js)
	if m == nil {
		t.Fatal("no Cashier preset in roles.js")
	}
	perms := strings.Split(strings.ReplaceAll(strings.ReplaceAll(string(m[1]), "'", ""), " ", ""), ",")
	role := admin.must("POST", "/api/v1/roles", map[string]any{"name": "Cashier", "base": "frontdesk", "perms": perms})
	person := func(user string, role any) *client {
		admin.must("POST", "/api/v1/staff", map[string]any{"username": user, "password": "first-" + user, "role": role})
		c := staffLogin(t, base, user, "first-"+user)
		c.must("POST", "/api/v1/auth/password", map[string]string{"current": "first-" + user, "new": user + "-secret-1"})
		return staffLogin(t, base, user, user+"-secret-1")
	}
	chika, bisi := person("chika", role["code"]), person("bisi", "housekeeping")

	// The job: open a shift, find the bill, take money once, print, close.
	chika.must("POST", "/api/v1/shifts", map[string]any{"float_kobo": 1000000})
	bills := chika.must("GET", "/api/v1/bills?q=kemi&owing=1", nil)
	if b := bills["bills"].([]any); len(b) != 1 || b[0].(map[string]any)["balance_kobo"] != 5000000.0 || bills["owing_kobo"] != 5000000.0 {
		t.Fatalf("bills: %v", bills)
	}
	pay := map[string]any{"kind": "payment", "method": "cash", "amount_kobo": 5000000, "request_id": "tap-1"}
	if f := chika.must("POST", "/api/v1/bookings/"+ref+"/folio", pay); f["repeated"] != nil || f["balance_kobo"] != 0.0 {
		t.Fatalf("payment: %v", f)
	}
	if f := chika.must("POST", "/api/v1/bookings/"+ref+"/folio", pay); f["repeated"] != true || f["payments_kobo"] != 5000000.0 {
		t.Fatalf("the same tap again: %v", f)
	}
	pays := chika.must("GET", "/api/v1/bill-payments", nil)
	if pays["total"] != 1.0 || pays["receipt"] == nil || pays["payments"].([]any)[0].(map[string]any)["staff_name"] == "" {
		t.Fatalf("payments: %v", pays)
	}
	if n := strings.Count(jsonText(admin.mustList(t, "GET", "/api/v1/audit", nil)), "folio.payment"); n > 1 {
		t.Errorf("the activity log shows the payment %d times", n)
	}
	if s := chika.must("GET", "/api/v1/shifts/current", nil)["shift"].(map[string]any); s["expected_cash_kobo"] != 6000000.0 {
		t.Errorf("drawer: %v", s["expected_cash_kobo"])
	}

	// Not the job: each must be refused by the server, whatever the screen shows.
	deny := func(c *client, who, method, path string, body any) {
		t.Helper()
		if status, out := c.call(method, path, body); status != http.StatusForbidden {
			t.Errorf("%s: %s %s gave %d %v", who, method, path, status, out)
		}
	}
	line := func(kind string) map[string]any {
		return map[string]any{"kind": kind, "method": "cash", "amount_kobo": 100, "description": "x"}
	}
	for _, d := range [][2]string{{"POST", "/api/v1/bookings"}, {"POST", "/api/v1/bookings/" + ref + "/check-out"}, {"POST", "/api/v1/room-types"},
		{"GET", "/api/v1/guests"}, {"GET", "/api/v1/reports/payments"}, {"POST", "/api/v1/staff"}, {"POST", "/api/v1/roles"}, {"GET", "/api/v1/audit"},
		{"GET", "/api/v1/hk/staff"}, {"POST", "/api/v1/settings/approvals"}, {"POST", "/api/v1/expenses"}} {
		deny(chika, "cashier", d[0], d[1], map[string]any{})
	}
	deny(chika, "cashier discount", "POST", "/api/v1/bookings/"+ref+"/folio", line("discount"))
	deny(chika, "cashier refund", "POST", "/api/v1/bookings/"+ref+"/folio", line("refund"))
	for _, p := range []string{"/api/v1/bills", "/api/v1/bill-payments", "/api/v1/bookings/" + ref, "/api/v1/bookings/search?q=kemi", "/api/v1/today", "/api/v1/shifts/current"} {
		deny(bisi, "housekeeper", "GET", p, nil)
	}
	// The housekeeper sees rooms, not who sleeps in them.
	if board := jsonText(bisi.mustList(t, "GET", "/api/v1/board", nil)); strings.Contains(board, "Kemi") || strings.Contains(board, ref) || !strings.Contains(board, `"occupied"`) {
		t.Errorf("the housekeeper's board: %s", board)
	}
	if board := jsonText(admin.mustList(t, "GET", "/api/v1/board", nil)); !strings.Contains(board, "Kemi Ade") {
		t.Errorf("the desk's board lost the guest: %s", board)
	}

	// Another hotel: the token is no good there, and nothing is listed.
	other := &client{t: t, base: ts.URL + "/h/cashtwo/staff", token: chika.token}
	if status, _ := other.call("GET", "/api/v1/bills", nil); status != http.StatusUnauthorized && status != http.StatusForbidden {
		t.Errorf("another hotel's bills with this hotel's sign-in: %d", status)
	}
	two := staffLogin(t, ts.URL+"/h/cashtwo/staff", "admin", "owner-password")
	if l := two.must("GET", "/api/v1/bills", nil); l["total"] != 0.0 {
		t.Errorf("hotel two sees %v", l)
	}
	if status, _ := (&client{t: t, base: base}).call("GET", "/api/v1/bills", nil); status != http.StatusUnauthorized {
		t.Errorf("bills without signing in: %d", status)
	}
}

// T57: the front desk sees what guests in the hotel owe on /today, and the
// owner on the owner dashboard. Someone who can't take payments gets no
// money figures at all (not a zero).
func TestTodayShowsWhatGuestsOwe(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "owing", "cloud")
	base := ts.URL + "/h/owing/staff"
	admin := staffLogin(t, base, "admin", "owner-password")
	today := admin.must("GET", "/api/v1/me", nil)["today"].(string)
	rt := admin.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000, "capacity": 2})
	for i, name := range []string{"Kemi Ade", "Tolu Bello"} {
		room := admin.must("POST", "/api/v1/rooms", map[string]any{"number": []string{"101", "102"}[i], "room_type_id": rt["id"], "active": true})
		admin.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": today, "check_out": addDate(t, today, 1+i),
			"check_in_now": true, "guest": map[string]any{"name": name, "phone": "0803111222" + []string{"1", "2"}[i]}})
	}
	o := admin.must("GET", "/api/v1/today", nil)["owing"].(map[string]any)
	if o["count"] != 2.0 || o["kobo"] != 7500000.0 || o["guests"].([]any)[0].(map[string]any)["guest"] != "Tolu Bello" {
		t.Fatalf("owing: %v", o)
	}

	// Front desk without "take payments": no owing at all.
	defaults := admin.must("GET", "/api/v1/permissions", nil)["defaults"].(map[string]any)["frontdesk"].([]any)
	var noMoney []any
	for _, p := range defaults {
		if p != "folio.post" {
			noMoney = append(noMoney, p)
		}
	}
	role := admin.must("POST", "/api/v1/roles", map[string]any{"name": "Porter desk", "base": "frontdesk", "perms": noMoney})
	admin.must("POST", "/api/v1/staff", map[string]any{"username": "porter", "password": "first-porter", "role": role["code"]})
	p := staffLogin(t, base, "porter", "first-porter")
	p.must("POST", "/api/v1/auth/password", map[string]string{"current": "first-porter", "new": "porter-secret-1"})
	p = staffLogin(t, base, "porter", "porter-secret-1")
	if day := p.must("GET", "/api/v1/today", nil); day["owing"] != nil || day["in_house"] != 2.0 {
		t.Fatalf("without folio.post: %v", day["owing"])
	}

	// The owner sees the same figure.
	owner := ownerLogin(t, ts.URL, "owing")
	if o := owner.must("GET", "/owner/api/today", nil)["owing"].(map[string]any); o["count"] != 2.0 || o["kobo"] != 7500000.0 {
		t.Fatalf("owner owing: %v", o)
	}
}
