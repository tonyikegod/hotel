package e2e

import (
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"context"
	"hms/internal/cloud"
)

type moneyCloud struct {
	*testing.T
	fake         *fakePaystack
	clock        *testClock
	owner, staff *client
	boss         *client
	base, public string
	form         url.Values
}

func newMoneyCloud(t *testing.T) *moneyCloud {
	t.Helper()
	m := &moneyCloud{T: t, fake: newFakePaystack(t), clock: &testClock{t: time.Now()}}
	dir := t.TempDir()
	if _, _, err := cloud.CreateAdminAccount(context.Background(), dir, adminEmail, adminPassword); err != nil {
		t.Fatal(err)
	}
	ts, _ := startCloudWith(t, dir, func(c *cloud.Config) {
		c.Paystack = &cloud.Paystack{Secret: "sk_test_platform", BaseURL: m.fake.srv.URL}
		c.Now = m.clock.now
	})
	var rt map[string]any
	m.owner, m.staff, rt = cloudHotel(t, ts, "checkinn")
	m.owner.must("POST", "/owner/api/settings", map[string]any{"pay_online": true, "paystack_subaccount": "ACCT_checkinn"})
	m.boss = adminLogin(t, ts.URL)
	in, out := stayIn(8)
	m.base, m.public = ts.URL, ts.URL+"/h/checkinn"
	m.form = url.Values{"request_id": {"r1"}, "room_type_id": {fmt.Sprint(rt["id"])}, "check_in": {in}, "check_out": {out},
		"name": {"Example Guest"}, "phone": {"08030000000"}, "email": {"guest@example.com"}, "pay": {"online"}}
	return m
}

func (m *moneyCloud) checkout(request string) string {
	m.Helper()
	m.form.Set("request_id", request)
	return strings.TrimPrefix(postCheckout(m.T, m.public, m.form, 303), m.fake.srv.URL+"/checkout/")
}

func (m *moneyCloud) set(ref string, do func(*fakeTxn)) {
	m.fake.mu.Lock()
	do(m.fake.txns[ref])
	m.fake.mu.Unlock()
}

func (m *moneyCloud) row(ref string) map[string]any {
	for _, p := range ownerPayments(m.T, m.owner) {
		if p["reference"] == ref {
			return p
		}
	}
	return map[string]any{}
}

// notice sends a signed notice from Paystack, or an unsigned one.
func (m *moneyCloud) notice(body string, signed bool) int {
	m.Helper()
	req, _ := http.NewRequest("POST", m.base+"/paystack/webhook", strings.NewReader(body))
	if signed {
		mac := hmac.New(sha512.New, []byte("sk_test_platform"))
		mac.Write([]byte(body))
		req.Header.Set("X-Paystack-Signature", hex.EncodeToString(mac.Sum(nil)))
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		m.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

func (m *moneyCloud) refund(event, ref, refundRef string, amount any) {
	m.Helper()
	name := "null"
	if refundRef != "" {
		name = `"` + refundRef + `"`
	}
	body := fmt.Sprintf(`{"event":"refund.%s","data":{"status":"%s","transaction_reference":%q,"refund_reference":%s,"amount":%v,"currency":"NGN"}}`, event, event, ref, name, amount)
	if c := m.notice(body, true); c != 200 {
		m.Fatal("refund notice", event, c)
	}
}

// The guest paid, closed the page, and Paystack's notice was lost: we ask
// Paystack ourselves, and the booking is confirmed once (T192). Before, the
// payment was called abandoned after six hours and nobody knew.
func TestPaymentNobodyToldUsAboutIsFound(t *testing.T) {
	m := newMoneyCloud(t)
	ref := m.checkout("r1")
	m.clock.move(4 * time.Minute)
	eventually(t, "a first question", func() bool { m.fake.mu.Lock(); defer m.fake.mu.Unlock(); return m.fake.asked == 1 })
	m.set(ref, func(x *fakeTxn) { x.Status = "success" }) // paid later, by transfer
	m.fake.mu.Lock()
	m.fake.down = true // and Paystack can't be reached for a day
	m.fake.mu.Unlock()
	m.clock.move(24 * time.Hour)
	time.Sleep(500 * time.Millisecond)
	if s := m.row(ref)["status"]; s != "pending" {
		t.Fatal("no answer from Paystack is not a no:", s)
	}
	m.fake.mu.Lock()
	m.fake.down = false
	m.fake.mu.Unlock()
	m.clock.move(11 * time.Minute)
	eventually(t, "found and confirmed", func() bool { return m.row(ref)["status"] == "confirmed" })
	f := m.staff.must("GET", "/api/v1/bookings/"+m.row(ref)["booking_ref"].(string), nil)
	if f["payments_kobo"] != float64(9000000) {
		t.Fatal(f)
	}
}

// A checkout that was never paid is asked about a few times, then left.
func TestUnpaidCheckoutIsLeftAfterAFewQuestions(t *testing.T) {
	m := newMoneyCloud(t)
	m.checkout("r1")
	for range 12 {
		m.clock.move(5 * time.Hour)
		time.Sleep(200 * time.Millisecond)
	}
	m.fake.mu.Lock()
	defer m.fake.mu.Unlock()
	if m.fake.asked != 5 || len(ownerPayments(t, m.owner)) != 0 {
		t.Fatal(m.fake.asked, "questions;", ownerPayments(t, m.owner))
	}
}

// The room is confirmed only when the hotel's own account got exactly what
// was asked for. A change of account afterwards changes nothing.
func TestPaymentToAnotherAccountIsNotConfirmed(t *testing.T) {
	m := newMoneyCloud(t)
	ref := m.checkout("r1")
	m.set(ref, func(x *fakeTxn) { x.Status, x.Subaccount = "success", "ACCT_somebody" })
	sendWebhook(t, m.base, m.fake, ref)
	eventually(t, "put aside", func() bool { return m.row(ref)["problem"] == "account" })
	back := m.public + "/pay/return?reference=" + ref
	if p := getPage(t, back); strings.Contains(p, "Booking confirmed") || !strings.Contains(p, "do not pay again") {
		t.Fatal("the guest should be told it is being checked")
	}
	l := m.boss.must("GET", "/admin/api/payments?status=problem", nil)
	id := jsonText(l["rows"].([]any)[0].(map[string]any)["id"])
	if c, _ := m.boss.call("POST", "/admin/api/payments/"+id, map[string]any{"do": "close"}); c != 400 {
		t.Error("closed without a word", c)
	}
	// Mended at Paystack, and the hotel has moved to a new account meanwhile.
	m.set(ref, func(x *fakeTxn) { x.Subaccount = "ACCT_checkinn" })
	m.owner.must("POST", "/owner/api/settings", map[string]any{"pay_online": true, "paystack_subaccount": "ACCT_new"})
	m.boss.must("POST", "/admin/api/payments/"+id, map[string]any{"do": "ask"})
	eventually(t, "confirmed", func() bool { return m.row(ref)["status"] == "confirmed" && m.row(ref)["problem"] == nil })
	if c, _ := m.boss.call("POST", "/admin/api/payments/"+id, map[string]any{"do": "close", "note": "x"}); c != 404 {
		t.Error("a payment without a problem can't be closed", c)
	}
}

func TestPaystackSilentAboutTheAccount(t *testing.T) {
	m := newMoneyCloud(t)
	ref := m.checkout("r1")
	m.set(ref, func(x *fakeTxn) { x.Status, x.Subaccount = "success", "" })
	getPage(t, m.public+"/pay/return?reference="+ref)
	if r := m.row(ref); r["status"] != "confirmed" || r["problem"] != "account_unknown" {
		t.Fatal("the guest keeps the room and a person looks at the account:", r)
	}
}

// lateMoney is a payment that came when the only room was gone.
func (m *moneyCloud) lateMoney() (ref, booking string) {
	m.Helper()
	ref = m.checkout("r1")
	booking = m.row(ref)["booking_ref"].(string)
	m.staff.must("POST", "/api/v1/bookings/"+booking+"/cancel", map[string]any{})
	m.set(ref, func(x *fakeTxn) { x.Status = "success" })
	getPage(m.T, m.public+"/pay/return?reference="+ref)
	eventually(m.T, "refund needed", func() bool { return m.row(ref)["status"] == "refund_needed" })
	return ref, booking
}

func (m *moneyCloud) open() float64 {
	return m.boss.must("GET", "/admin/api/payments?status=refund_needed", nil)["total"].(float64)
}

// Staff pay the guest back and put it on the bill: the matter closes by
// itself, part by part, and the bill is the only record of the money.
func TestRefundOnTheBillClosesTheMatter(t *testing.T) {
	m := newMoneyCloud(t)
	ref, booking := m.lateMoney()
	if m.open() != 1 {
		t.Fatal("one refund to make")
	}
	m.staff.must("POST", "/api/v1/bookings/"+booking+"/folio", map[string]any{"kind": "refund", "method": "transfer", "amount_kobo": 4000000, "description": "Refund, part"})
	eventually(t, "part", func() bool { return m.row(ref)["refunded_kobo"] == float64(4000000) })
	if m.open() != 1 || !strings.Contains(getPage(t, m.public+"/pay/return?reference="+ref), "₦40,000") {
		t.Fatal("part of it is still owed, and the guest sees how much came")
	}
	m.staff.must("POST", "/api/v1/bookings/"+booking+"/folio", map[string]any{"kind": "refund", "method": "transfer", "amount_kobo": 5000000, "description": "Refund, rest"})
	eventually(t, "all", func() bool { return m.open() == 0 })
	if !strings.Contains(getPage(t, m.public+"/pay/return?reference="+ref), "Your money was given back") {
		t.Fatal("the guest should see it")
	}
}

// Paystack's notices about refunds come late, twice, out of order, without a
// name, and forged.
func TestPaystackRefundNotices(t *testing.T) {
	m := newMoneyCloud(t)
	ref, booking := m.lateMoney()
	back := func() float64 { return m.row(ref)["refunded_kobo"].(float64) }
	forged := fmt.Sprintf(`{"event":"refund.processed","data":{"transaction_reference":%q,"amount":9000000,"currency":"NGN"}}`, ref)
	if c := m.notice(forged, false); c != 401 || back() != 0 {
		t.Fatal("a notice without Paystack's signature was believed", c)
	}
	m.refund("pending", ref, "", `"3000000"`) // the first ones have no name, and the amount in quotes
	m.refund("pending", ref, "", `"3000000"`)
	m.refund("processing", ref, "", 3000000)
	if back() != 0 {
		t.Fatal("on its way is not there yet")
	}
	m.refund("processed", ref, "RF-1", 3000000)
	m.refund("processed", ref, "RF-1", 3000000)
	m.refund("processing", ref, "RF-1", 3000000)
	m.refund("pending", ref, "", 3000000)
	if back() != 3000000 || m.open() != 1 {
		t.Fatal("one refund of ₦30,000, whatever the order:", back())
	}
	m.refund("failed", ref, "RF-2", 6000000)
	if back() != 3000000 {
		t.Fatal("a failed refund counted")
	}
	m.refund("processed", ref, "RF-2", 6000000) // tried again there
	if back() != 9000000 || m.open() != 0 {
		t.Fatal("all of it is back:", back())
	}
	m.refund("processed", "HMS-1-unknown", "RF-9", 100)
	m.refund("processed", ref, "RF-3", -5)
	if back() != 9000000 {
		t.Fatal(back())
	}
	// It is Paystack's word, not an entry: the hotel's bill is untouched.
	if f := m.staff.must("GET", "/api/v1/bookings/"+booking, nil); f["refunds_kobo"] != float64(0) && f["refunds_kobo"] != nil {
		t.Fatal("a notice wrote on the bill", f["refunds_kobo"])
	}
}
