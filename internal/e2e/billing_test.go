package e2e

import (
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"hms/internal/cloud"
)

// testClock is the billing clock; the test moves it a day at a time.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time       { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *testClock) set(t time.Time)      { c.mu.Lock(); c.t = t; c.mu.Unlock() }
func (c *testClock) move(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

// fakeTermii keeps every SMS sent.
type fakeTermii struct {
	mu   sync.Mutex
	sent []string
	srv  *httptest.Server
}

func newFakeTermii(t *testing.T) *fakeTermii {
	f := &fakeTermii{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]string
		json.NewDecoder(r.Body).Decode(&m)
		if m["api_key"] != "TK" {
			w.WriteHeader(401)
			return
		}
		f.mu.Lock()
		f.sent = append(f.sent, m["to"]+" "+m["sms"])
		f.mu.Unlock()
		w.Write([]byte(`{"message_id":"1","message":"Successfully Sent"}`))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// countIn counts messages that mention the hotel and contain substr.
func countIn(mu *sync.Mutex, list *[]string, hotel, substr string) int {
	mu.Lock()
	defer mu.Unlock()
	n := 0
	for _, m := range *list {
		if strings.Contains(m, hotel) && strings.Contains(m, substr) {
			n++
		}
	}
	return n
}

// sendWebhook delivers a signed charge.success webhook for ref.
func sendWebhook(t *testing.T, base string, fake *fakePaystack, ref string) {
	t.Helper()
	fake.mu.Lock()
	data := fake.chargeData(ref, fake.txns[ref])
	fake.mu.Unlock()
	body, _ := json.Marshal(map[string]any{"event": "charge.success", "data": data})
	mac := hmac.New(sha512.New, []byte("sk_test_platform"))
	mac.Write(body)
	req, _ := http.NewRequest("POST", base+"/paystack/webhook", strings.NewReader(string(body)))
	req.Header.Set("X-Paystack-Signature", hex.EncodeToString(mac.Sum(nil)))
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("webhook: %v %v", err, resp)
	}
	resp.Body.Close()
}

func TestHotelSubscriptions(t *testing.T) {
	fake := newFakePaystack(t)
	tg := newFakeTelegram(t)
	sms := newFakeTermii(t)
	mail := newFakeSMTP(t)
	host, port, _ := net.SplitHostPort(mail.addr)
	lagos, _ := time.LoadLocation("Africa/Lagos")
	n := time.Now().In(lagos)
	start := time.Date(n.Year(), n.Month(), n.Day(), 12, 0, 0, 0, lagos)
	clock := &testClock{t: start}
	at := func(days int) string { return start.AddDate(0, 0, days).Format("2006-01-02") }
	goTo := func(days int) { clock.set(start.AddDate(0, 0, days)) }

	data := t.TempDir()
	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	s, err := cloud.New(cloud.Config{OTP: fakeCodes(t), DataDir: data, PublicURL: ts.URL, Secret: strings.Repeat("s", 40),
		Lease: lease, PollWait: pollWait, RPCTimeout: 3 * time.Second, DeliveryEvery: 150 * time.Millisecond,
		Paystack:     &cloud.Paystack{Secret: "sk_test_platform", BaseURL: fake.srv.URL},
		Telegram:     &cloud.Telegram{Token: "TOKEN", BaseURL: tg.srv.URL},
		SMS:          &cloud.Termii{APIKey: "TK", Sender: "HMS", Channel: "dnd", BaseURL: sms.srv.URL},
		Mail:         &cloud.Mailer{Host: host, Port: port, User: "u", Pass: "p", From: "billing@hms.test"},
		BillingEvery: time.Hour, Now: clock.now, AlertEvery: time.Hour, SummaryAt: 23 * time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = s
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	t.Cleanup(func() { cancel(); ts.Close(); s.Close() })
	run := func() {
		t.Helper()
		if err := s.RunBilling(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := cloud.CreateAdminAccount(ctx, data, adminEmail, adminPassword); err != nil {
		t.Fatal(err)
	}
	admin := adminLogin(t, ts.URL)
	if status, _ := admin.call("POST", "/admin/api/billing/settings", map[string]any{"price_per_room_kobo": -1, "trial_days": 30}); status != http.StatusBadRequest {
		t.Fatal("negative price accepted")
	}
	admin.must("POST", "/admin/api/billing/settings", map[string]any{
		"price_per_room_kobo": 500_00, "minimum_kobo": 5_000_00, "trial_days": 30, "grace_days": 3})

	// Palm View has its own hotel PC and 12 rooms. City Lodge is cloud-only
	// with no rooms yet, so it pays the monthly minimum.
	code := signup(t, ts.URL, "palmview", "edge")
	pc := startEdge(t, t.TempDir(), ts.URL, code)
	desk := login(t, pc.http.URL, "admin", "admin-password")
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2000000, "sell_online": true})
	var firstRoom any
	for i := 1; i <= 12; i++ {
		r := desk.must("POST", "/api/v1/rooms", map[string]any{"number": fmt.Sprint(100 + i), "room_type_id": rt["id"], "active": true})
		if i == 1 {
			firstRoom = r["id"]
		}
	}
	signup(t, ts.URL, "citylodge", "cloud")
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "palmview@example.com", "password": "owner-password"})["token"].(string)
	owner.must("POST", "/owner/api/settings", map[string]any{"telegram_chat_id": "5550001"})
	city := &client{t: t, base: ts.URL}
	city.token = city.must("POST", "/owner/api/login", map[string]string{"email": "citylodge@example.com", "password": "owner-password"})["token"].(string)
	eventually(t, "rooms reach the VPS", func() bool {
		hs, _ := hotelsBy(t, admin, "?fresh=1")
		return hs["palmview"]["rooms"] == float64(12)
	})
	ids := map[string]string{}
	hs, _ := hotelsBy(t, admin, "")
	for slug, h := range hs {
		ids[slug] = fmt.Sprint(h["id"])
	}
	public := ts.URL + "/h/palmview/"
	bookingOpen := func() bool {
		return strings.Contains(getPage(t, public), "Book") && !strings.Contains(getPage(t, public), "not available")
	}
	// Reminders to Palm View's owner, by email, SMS and Telegram.
	notices := func(substr string) (int, int, int) {
		h := "Hotel palmview"
		return countIn(&mail.mu, &mail.mail, h, substr), countIn(&sms.mu, &sms.sent, h, substr), countIn(&tg.mu, &tg.msgs, h, substr)
	}
	charges := func() int {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return fake.cards["AUTH_palm"].Charges
	}

	// 1. The trial.
	run()
	b := owner.must("GET", "/owner/api/billing", nil)
	if b["state"] != "trial" || b["due_date"] != at(30) || b["open_invoice"] != nil {
		t.Fatalf("billing during trial: %v", b)
	}
	if p := b["plan"].(map[string]any); p["rooms"] != float64(12) || p["estimate_kobo"] != float64(6_000_00) {
		t.Fatalf("plan: %v", p)
	}
	if status, _ := owner.call("POST", "/owner/api/billing/pay", nil); status != http.StatusBadRequest {
		t.Fatal("pay now offered before any bill")
	}

	// 2. A week before the trial ends, the first bill and one reminder on
	// each channel, however often billing runs.
	goTo(23)
	run()
	run()
	b = owner.must("GET", "/owner/api/billing", nil)
	inv := b["open_invoice"].(map[string]any)
	if inv["amount_kobo"] != float64(6_000_00) || inv["rooms"] != float64(12) || inv["period_start"] != at(30) {
		t.Fatalf("first bill: %v", inv)
	}
	if e, m, g := notices("trial ends"); e != 1 || m != 1 || g != 1 {
		t.Fatalf("trial reminder: email %d, sms %d, telegram %d", e, m, g)
	}
	cb := city.must("GET", "/owner/api/billing", nil)
	if cb["open_invoice"].(map[string]any)["amount_kobo"] != float64(5_000_00) {
		t.Fatalf("minimum not applied: %v", cb["open_invoice"])
	}

	// 3. A price change applies from the next bill, not this one.
	admin.must("POST", "/admin/api/confirm", map[string]string{"password": adminPassword}) // days later: prove it is still them
	admin.must("POST", "/admin/api/billing/settings", map[string]any{
		"price_per_room_kobo": 700_00, "minimum_kobo": 5_000_00, "trial_days": 30, "grace_days": 3})
	run()
	if owner.must("GET", "/owner/api/billing", nil)["open_invoice"].(map[string]any)["amount_kobo"] != float64(6_000_00) {
		t.Fatal("an issued bill changed with the price")
	}

	// 4. The trial runs out: past due, still taking bookings, one overdue reminder.
	goTo(30)
	run()
	run()
	if b := owner.must("GET", "/owner/api/billing", nil); b["state"] != "past_due" {
		t.Fatalf("after the trial: %v", b["state"])
	}
	if e, m, g := notices("overdue"); e != 1 || m != 1 || g != 1 {
		t.Fatalf("overdue reminders: email %d sms %d telegram %d", e, m, g)
	}
	if !bookingOpen() {
		t.Fatal("booking stopped during the grace period")
	}

	// 5. Grace over: suspended. Booking, guest messages and the dashboard stop;
	// the hotel PC and the cloud-only staff app keep working.
	goTo(33)
	run()
	run()
	if e, m, g := notices("booking suspended"); e != 1 || m != 1 || g != 1 {
		t.Fatalf("suspension notices: email %d sms %d telegram %d", e, m, g)
	}
	if bookingOpen() {
		t.Fatal("unpaid hotel still takes online bookings")
	}
	if status, out := owner.call("GET", "/owner/api/today", nil); status != http.StatusPaymentRequired {
		t.Fatalf("dashboard while unpaid: %d %v", status, out)
	}
	if st := owner.must("GET", "/owner/api/status", nil); !strings.Contains(st["closed_reason"].(string), "unpaid") {
		t.Fatalf("owner status: %v", st)
	}
	desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Suite", "rate_kobo": 5000000})
	eventually(t, "the hotel PC still syncs", func() bool {
		st := desk.must("GET", "/api/v1/status", nil)
		return st["online"] == true && st["changes_waiting_upload"] == float64(0)
	})
	// Owner alerts stop too, including those that start at the hotel and go
	// through T29's alertKind.
	unpaidRef := newCheckIn(t, desk, firstRoom, "Unpaid Guest")
	eventually(t, "the check-in reaches the VPS", uploaded(desk))
	time.Sleep(time.Second)
	if n := countIn(&tg.mu, &tg.msgs, "Hotel palmview", unpaidRef); n != 0 {
		t.Fatalf("an unpaid hotel got %d check-in alerts", n)
	}
	cityStaff := login(t, ts.URL+"/h/citylodge/staff", "admin", "owner-password")
	cityStaff.must("POST", "/api/v1/room-types", map[string]any{"name": "Single", "rate_kobo": 1500000})
	if hs, _ := hotelsBy(t, admin, "?filter=unpaid"); len(hs) != 2 || hs["palmview"]["billing_state"] != "suspended" {
		t.Fatalf("admin unpaid filter: %v", hs)
	}

	// 6. The owner pays by link. The webhook arrives twice and the owner comes
	// back through the return page: the bill is settled once.
	pay := owner.must("POST", "/owner/api/billing/pay", nil)["url"].(string)
	ref := strings.TrimPrefix(pay, fake.srv.URL+"/checkout/")
	if tx := fake.txns[ref]; tx.Amount != 6_000_00 || tx.Subaccount != "" || tx.Email != "palmview@example.com" {
		t.Fatalf("checkout: %+v", tx)
	}
	fake.payByCard(ref, "AUTH_palm", "4081")
	sendWebhook(t, ts.URL, fake, ref)
	sendWebhook(t, ts.URL, fake, ref)
	resp, err := noRedirect().Get(ts.URL + "/owner/billing/return?reference=" + url.QueryEscape(ref))
	if err != nil || !strings.Contains(resp.Header.Get("Location"), "billing=paid") {
		t.Fatalf("return page: %v %v", err, resp.Header)
	}
	b = owner.must("GET", "/owner/api/billing", nil)
	// Paid after suspension: a fresh month starts on the day of payment, and
	// that day of the month becomes the billing day.
	anchor := parseDate(at(33)).Day()
	if b["state"] != "active" || b["due_date"] != nextMonth(at(33), anchor) || b["open_invoice"] != nil {
		t.Fatalf("after paying: state %v due %v", b["state"], b["due_date"])
	}
	if c := b["card"].(map[string]any); c["label"] != "Visa ending 4081" || c["auto_charge"] != false {
		t.Fatalf("saved card: %v", c)
	}
	if e, m, g := notices("We received"); e != 1 || m != 0 || g != 1 {
		t.Fatalf("receipts: email %d sms %d telegram %d", e, m, g)
	}
	if !bookingOpen() {
		t.Fatal("booking did not come back after payment")
	}
	owner.must("GET", "/owner/api/today", nil)
	raw, _ := json.Marshal(b)
	if strings.Contains(string(raw), "AUTH_palm") {
		t.Fatal("the card's authorization code reached the owner API")
	}

	// 7. Paying twice for one bill: the second payment is kept for a refund.
	r1 := strings.TrimPrefix(city.must("POST", "/owner/api/billing/pay", nil)["url"].(string), fake.srv.URL+"/checkout/")
	r2 := strings.TrimPrefix(city.must("POST", "/owner/api/billing/pay", nil)["url"].(string), fake.srv.URL+"/checkout/")
	fake.pay(r1)
	fake.pay(r2)
	sendWebhook(t, ts.URL, fake, r1)
	sendWebhook(t, ts.URL, fake, r2)
	cb = city.must("GET", "/owner/api/billing", nil)
	if cb["state"] != "active" || cb["due_date"] != nextMonth(at(33), anchor) {
		t.Fatalf("city lodge after two payments: %v %v", cb["state"], cb["due_date"])
	}
	if tot := admin.must("GET", "/admin/api/totals", nil); tot["subscription_refunds"] != float64(1) ||
		tot["subscriptions_month_kobo"].(float64) < 11_000_00 {
		t.Fatalf("admin totals: %v", tot)
	}

	// 8. Automatic card payment: the next bill uses the new price and the
	// saved card is charged on the due date, once.
	owner.must("POST", "/owner/api/billing/auto", map[string]any{"on": true})
	due := b["due_date"].(string)
	dueDays := int(parseDate(due).Sub(parseDate(at(0))).Hours() / 24)
	goTo(dueDays - 7)
	run()
	inv = owner.must("GET", "/owner/api/billing", nil)["open_invoice"].(map[string]any)
	if inv["amount_kobo"] != float64(8_400_00) || inv["price_per_room_kobo"] != float64(700_00) {
		t.Fatalf("second bill should use the new price: %v", inv)
	}
	goTo(dueDays)
	run()
	run()
	if charges() != 1 {
		t.Fatalf("card charged %d times", charges())
	}
	b = owner.must("GET", "/owner/api/billing", nil)
	if b["state"] != "active" || b["due_date"] != nextMonth(due, anchor) {
		t.Fatalf("after the automatic charge: %v %v", b["state"], b["due_date"])
	}
	if e, _, _ := notices("overdue"); e != 1 {
		t.Fatal("an overdue reminder was sent although the card paid")
	}

	// 9. The card is declined: one try a day, a reminder each time, past due
	// meanwhile; a pay-now link that fails changes nothing; then it works.
	fake.mu.Lock()
	fake.cards["AUTH_palm"].Declined = true
	fake.mu.Unlock()
	due2 := b["due_date"].(string)
	d2 := int(parseDate(due2).Sub(parseDate(at(0))).Hours() / 24)
	goTo(d2)
	run()
	run()
	if charges() != 2 {
		t.Fatalf("declined card charged %d times on one day", charges())
	}
	if e, m, g := notices("could not charge"); e != 1 || g != 1 || m != 0 {
		t.Fatalf("card failed reminders: email %d sms %d telegram %d", e, m, g)
	}
	if _, m, _ := notices("payment of"); m != 1 {
		t.Fatalf("card failed SMS: %d", m)
	}
	if b := owner.must("GET", "/owner/api/billing", nil); b["state"] != "past_due" {
		t.Fatalf("declined card: %v", b["state"])
	}
	failRef := strings.TrimPrefix(owner.must("POST", "/owner/api/billing/pay", nil)["url"].(string), fake.srv.URL+"/checkout/")
	fake.mu.Lock()
	fake.txns[failRef].Status = "failed"
	fake.mu.Unlock()
	if resp, _ := noRedirect().Get(ts.URL + "/owner/billing/return?reference=" + failRef); !strings.Contains(resp.Header.Get("Location"), "billing=failed") {
		t.Fatalf("failed link payment: %v", resp.Header)
	}
	goTo(d2 + 1)
	run()
	if charges() != 3 {
		t.Fatalf("no retry the next day: %d", charges())
	}
	fake.mu.Lock()
	fake.cards["AUTH_palm"].Declined = false
	fake.mu.Unlock()
	goTo(d2 + 2)
	run()
	if b := owner.must("GET", "/owner/api/billing", nil); b["state"] != "active" || b["due_date"] != nextMonth(due2, anchor) {
		t.Fatalf("card works again: %v %v", b["state"], b["due_date"])
	}

	// 10. The admin gives free days, recorded with the reason.
	admin.must("POST", "/admin/api/confirm", map[string]string{"password": adminPassword})
	city2 := admin.must("POST", "/admin/api/hotels/"+ids["citylodge"]+"/billing/extend", map[string]any{"days": 14, "reason": "launch promotion"})
	if city2["due_date"] == nil {
		t.Fatalf("extend: %v", city2)
	}
	if raw := admin.must("GET", "/admin/api/audit", nil)["raw"].(string); !strings.Contains(raw, "launch promotion") || !strings.Contains(raw, "billing_settings") {
		t.Fatalf("admin audit: %s", raw)
	}
	hb := admin.must("GET", "/admin/api/hotels/"+ids["palmview"]+"/billing", nil)
	raw, _ = json.Marshal(hb)
	if strings.Contains(string(raw), "AUTH_palm") || len(hb["invoices"].([]any)) != 3 {
		t.Fatalf("admin hotel billing: %s", raw)
	}
}

func parseDate(d string) time.Time { t, _ := time.Parse("2006-01-02", d); return t }

// nextMonth is the billing day in the month after d (clamped to short months).
func nextMonth(d string, anchor int) string {
	t := parseDate(d)
	first := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 1, 0)
	last := first.AddDate(0, 1, -1).Day()
	return time.Date(first.Year(), first.Month(), min(anchor, last), 0, 0, 0, 0, time.UTC).Format("2006-01-02")
}
