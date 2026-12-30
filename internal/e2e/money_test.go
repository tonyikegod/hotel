package e2e

import (
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// T98: two cashiers take money at the same time on a bad network. Every tap
// is sent three times at once (a frozen screen tapped again), and some
// answers are lost and the tap sent again. Afterwards every figure must
// match what was meant, to the kobo: each bill, each cash shift, the
// day's payments report, the front desk's Today, and the activity log.
func TestTwoCashiersReconcileToTheKobo(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "money", "cloud")
	base := ts.URL + "/h/money/staff"
	admin := staffLogin(t, base, "admin", "owner-password")
	today := admin.must("GET", "/api/v1/me", nil)["today"].(string)
	rt := admin.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000, "capacity": 2})
	var refs []string
	for i := range 6 {
		room := admin.must("POST", "/api/v1/rooms", map[string]any{"number": fmt.Sprint(201 + i), "room_type_id": rt["id"], "active": true})
		b := admin.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": today, "check_out": addDate(t, today, 2),
			"check_in_now": true, "guest": map[string]any{"name": fmt.Sprintf("Guest %d", i), "phone": fmt.Sprintf("0803111000%d", i)}})
		refs = append(refs, b["ref"].(string)) // each owes ₦50,000
	}

	js, err := os.ReadFile("../staffapi/web/roles.js")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`const cashier = \[([^\]]+)\]`).FindSubmatch(js)
	perms := strings.Split(strings.ReplaceAll(strings.ReplaceAll(string(m[1]), "'", ""), " ", ""), ",")
	role := admin.must("POST", "/api/v1/roles", map[string]any{"name": "Cashier", "base": "frontdesk", "perms": perms})
	cashier := func(user string) *client {
		admin.must("POST", "/api/v1/staff", map[string]any{"username": user, "password": "first-" + user, "role": role["code"]})
		c := staffLogin(t, base, user, "first-"+user)
		c.must("POST", "/api/v1/auth/password", map[string]string{"current": "first-" + user, "new": user + "-secret-1"})
		return staffLogin(t, base, user, user+"-secret-1")
	}
	chika, bisi := cashier("chika"), cashier("bisi")
	chika.must("POST", "/api/v1/shifts", map[string]any{"float_kobo": 1000000})
	bisi.must("POST", "/api/v1/shifts", map[string]any{"float_kobo": 500000})

	type tap struct {
		who    *client
		ref    string
		method string
		kobo   int64
		id     string
	}
	var taps []tap
	for i, ref := range refs {
		who := chika
		if i >= 3 {
			who = bisi
		}
		// A part payment and the rest, by different methods.
		part := int64(1000000 + 337*int64(i)) // odd kobo amounts on purpose
		taps = append(taps,
			tap{who, ref, []string{"cash", "pos", "transfer"}[i%3], part, fmt.Sprintf("t%d-a", i)},
			tap{who, ref, []string{"cash", "transfer", "pos"}[i%3], 5000000 - part, fmt.Sprintf("t%d-b", i)})
	}
	var wg sync.WaitGroup
	errs := make(chan string, 100)
	for _, tp := range taps {
		for range 3 { // the same tap three times at once
			wg.Add(1)
			go func(tp tap) {
				defer wg.Done()
				st, out := tp.who.call("POST", "/api/v1/bookings/"+tp.ref+"/folio",
					map[string]any{"kind": "payment", "method": tp.method, "amount_kobo": tp.kobo, "request_id": tp.id})
				if st != http.StatusOK {
					errs <- fmt.Sprintf("%s %s: %d %v", tp.ref, tp.id, st, out)
				}
			}(tp)
		}
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
	// An answer lost: the same tap sent again later, after everything else.
	for _, tp := range taps[:4] {
		if f := tp.who.must("POST", "/api/v1/bookings/"+tp.ref+"/folio",
			map[string]any{"kind": "payment", "method": tp.method, "amount_kobo": tp.kobo, "request_id": tp.id}); f["repeated"] != true {
			t.Errorf("%s sent again was not recognised as the same tap: %v", tp.id, f["repeated"])
		}
	}

	// What was meant, worked out here.
	want := map[string]map[string]int64{"chika": {}, "bisi": {}}
	var total int64
	for _, tp := range taps {
		name := "chika"
		if tp.who == bisi {
			name = "bisi"
		}
		want[name][tp.method] += tp.kobo
		total += tp.kobo
	}
	for _, ref := range refs {
		f := admin.must("GET", "/api/v1/bookings/"+ref, nil)
		if f["payments_kobo"] != 5000000.0 || f["balance_kobo"] != 0.0 {
			t.Errorf("%s: paid %v, balance %v", ref, f["payments_kobo"], f["balance_kobo"])
		}
	}
	for name, c := range map[string]*client{"chika": chika, "bisi": bisi} {
		s := c.must("GET", "/api/v1/shifts/current", nil)["shift"].(map[string]any)
		float := map[string]int64{"chika": 1000000, "bisi": 500000}[name]
		if int64(s["cash_in_kobo"].(float64)) != want[name]["cash"] || int64(s["pos_kobo"].(float64)) != want[name]["pos"] ||
			int64(s["transfer_kobo"].(float64)) != want[name]["transfer"] || int64(s["expected_cash_kobo"].(float64)) != float+want[name]["cash"] {
			t.Errorf("%s's shift: cash %v pos %v transfer %v expected %v, want %v (float %d)", name, s["cash_in_kobo"], s["pos_kobo"],
				s["transfer_kobo"], s["expected_cash_kobo"], want[name], float)
		}
		// Close: Chika's drawer is right; Bisi's is ₦1,000.50 short.
		count := float + want[name]["cash"]
		if name == "bisi" {
			count -= 100050
		}
		pos, tr := want[name]["pos"], want[name]["transfer"]
		closed := c.must("POST", fmt.Sprintf("/api/v1/shifts/%v/close", s["id"]), map[string]any{"counted_cash_kobo": count,
			"counted_pos_kobo": pos, "counted_transfer_kobo": tr, "note": "end of shift"})
		wantDiff := map[string]float64{"chika": 0, "bisi": -100050}[name]
		if closed["cash_difference_kobo"] != wantDiff || closed["pos_difference_kobo"] != 0.0 || closed["transfer_difference_kobo"] != 0.0 {
			t.Errorf("%s closed: cash %v pos %v transfer %v", name, closed["cash_difference_kobo"], closed["pos_difference_kobo"], closed["transfer_difference_kobo"])
		}
	}
	rep := admin.must("GET", "/api/v1/reports/payments?from="+today+"&to="+addDate(t, today, 1), nil)
	if int64(rep["total_kobo"].(float64)) != total {
		t.Errorf("payments report %v, taps %d", rep["total_kobo"], total)
	}
	if d := admin.must("GET", "/api/v1/today", nil); int64(d["payments_today_kobo"].(float64)) != total {
		t.Errorf("Today says %v received, taps %d", d["payments_today_kobo"], total)
	}
	if n := strings.Count(jsonText(admin.mustList(t, "GET", "/api/v1/audit", nil)), "folio_payment"); n != len(taps) {
		t.Errorf("activity log: %d payments, %d taps", n, len(taps))
	}
}

// T98: a discount, a voided charge, a refund and a reprinted receipt. The
// bill, the payments report and the shift must all agree to the kobo, and a
// reprint must not record anything.
func TestRefundDiscountVoidReconcile(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "money2", "cloud")
	base := ts.URL + "/h/money2/staff"
	admin := staffLogin(t, base, "admin", "owner-password")
	today := admin.must("GET", "/api/v1/me", nil)["today"].(string)
	rt := admin.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000, "capacity": 2})
	room := admin.must("POST", "/api/v1/rooms", map[string]any{"number": "301", "room_type_id": rt["id"], "active": true})
	ref := admin.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": today, "check_out": addDate(t, today, 2),
		"check_in_now": true, "guest": map[string]any{"name": "Efe Okon", "phone": "08031112299"}})["ref"].(string)
	admin.must("POST", "/api/v1/shifts", map[string]any{"float_kobo": 0})
	post := func(body map[string]any) map[string]any {
		return admin.must("POST", "/api/v1/bookings/"+ref+"/folio", body)
	}
	post(map[string]any{"kind": "charge", "description": "Laundry", "amount_kobo": 350050})
	f := post(map[string]any{"kind": "charge", "description": "Minibar (wrong room)", "amount_kobo": 200000})
	lines := f["lines"].([]any)
	wrong := lines[len(lines)-1].(map[string]any)["id"]
	admin.must("POST", fmt.Sprintf("/api/v1/bookings/%s/folio/%v/void", ref, wrong), map[string]any{"reason": "charged to the wrong room"})
	post(map[string]any{"kind": "discount", "description": "Regular guest", "amount_kobo": 500000})
	// Bill: ₦50,000 room + ₦3,500.50 laundry − ₦5,000 discount = ₦48,500.50.
	post(map[string]any{"kind": "payment", "method": "cash", "amount_kobo": 6000000, "request_id": "pay-1"})
	f = post(map[string]any{"kind": "refund", "method": "cash", "amount_kobo": 1149950, "description": "Change given back", "request_id": "ref-1"})
	if f["balance_kobo"] != 0.0 || f["payments_kobo"] != 6000000.0 || f["refunds_kobo"] != 1149950.0 {
		t.Fatalf("bill: balance %v payments %v refunds %v", f["balance_kobo"], f["payments_kobo"], f["refunds_kobo"])
	}
	// The refund sent twice is recorded once.
	if f2 := post(map[string]any{"kind": "refund", "method": "cash", "amount_kobo": 1149950, "description": "Change given back", "request_id": "ref-1"}); f2["refunds_kobo"] != 1149950.0 {
		t.Fatalf("refund twice: %v", f2["refunds_kobo"])
	}
	// More than was paid can't be given back, and the desk is told why.
	if code, m := admin.call("POST", "/api/v1/bookings/"+ref+"/folio", map[string]any{"kind": "refund", "method": "cash", "amount_kobo": 4850051}); code != 400 || m["code"] != "too_much" {
		t.Fatalf("a refund over what was paid: %d %v", code, m)
	}
	net := int64(6000000 - 1149950)
	if rep := admin.must("GET", "/api/v1/reports/payments?from="+today+"&to="+addDate(t, today, 1), nil); int64(rep["total_kobo"].(float64)) != net {
		t.Errorf("payments report %v, want %d", rep["total_kobo"], net)
	}
	s := admin.must("GET", "/api/v1/shifts/current", nil)["shift"].(map[string]any)
	if int64(s["expected_cash_kobo"].(float64)) != net || int64(s["cash_out_kobo"].(float64)) != 1149950 {
		t.Errorf("shift: expected %v cash out %v", s["expected_cash_kobo"], s["cash_out_kobo"])
	}
	// Reprinting a receipt reads the payment; it adds nothing.
	before := admin.must("GET", "/api/v1/bill-payments?q="+ref, nil)["total"]
	admin.must("GET", "/api/v1/bookings/"+ref, nil)
	if after := admin.must("GET", "/api/v1/bill-payments?q="+ref, nil)["total"]; after != before || before != 2.0 {
		t.Errorf("payments listed before %v after %v (want 2: the payment and the refund)", before, after)
	}
}
