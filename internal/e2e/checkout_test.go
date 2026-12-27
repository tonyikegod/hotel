package e2e

import (
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"hms/internal/cloud"
)

func checkoutFixture(t *testing.T) (*fakePaystack, *client, *client, string, url.Values) {
	t.Helper()
	fake := newFakePaystack(t)
	ts, _ := startCloudWith(t, t.TempDir(), func(c *cloud.Config) {
		c.Paystack = &cloud.Paystack{Secret: "sk_test_platform", BaseURL: fake.srv.URL}
	})
	owner, staff, rt := cloudHotel(t, ts, "checkinn")
	owner.must("POST", "/owner/api/settings", map[string]any{"pay_online": true, "paystack_subaccount": "ACCT_checkinn"})
	in, out := stayIn(8)
	return fake, owner, staff, ts.URL + "/h/checkinn", url.Values{
		"request_id": {"checkout-once"}, "room_type_id": {fmt.Sprint(rt["id"])}, "check_in": {in}, "check_out": {out},
		"name": {"Example Guest"}, "phone": {"08030000000"}, "email": {"guest@example.com"}, "pay": {"online"}}
}

func postCheckout(t *testing.T, public string, form url.Values, want int) string {
	t.Helper()
	r, err := noRedirect().PostForm(public+"/book", form)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	body, err := io.ReadAll(r.Body)
	if err != nil || r.StatusCode != want {
		t.Fatalf("checkout %v: got HTTP %d, want %d (%v)", form["pay"], r.StatusCode, want, err)
	}
	if want == 303 {
		return r.Header.Get("Location")
	}
	return string(body)
}

func TestCheckoutPreservesChoice(t *testing.T) {
	_, owner, _, public, f := checkoutFixture(t)
	if !strings.Contains(getPage(t, public+"/"), "Pay now") {
		t.Fatal("missing online option")
	}
	owner.must("POST", "/owner/api/settings", map[string]any{"pay_online": false})
	page := postCheckout(t, public, f, 409)
	if !strings.Contains(page, "Online payment is no longer available") || strings.Contains(page, "Booking confirmed") || !strings.Contains(page, "Example Guest") {
		t.Fatal("stale checkout needs a clear error and preserved guest details")
	}
	f.Set("pay", "other")
	postCheckout(t, public, f, 400)
	f["pay"] = []string{"hotel", "online"}
	postCheckout(t, public, f, 400)
	if len(ownerPayments(t, owner)) != 0 {
		t.Fatal("unexpected payment")
	}
	f.Set("request_id", "fresh-choice")
	f.Set("pay", "hotel")
	if !strings.Contains(postCheckout(t, public, f, 200), "Booking confirmed") {
		t.Fatal("only room was reserved by a rejected attempt")
	}
}

func TestCheckoutReplaysAndSettlement(t *testing.T) {
	fake, owner, staff, public, f := checkoutFixture(t)
	location := postCheckout(t, public, f, 303)
	ref := strings.TrimPrefix(location, fake.srv.URL+"/checkout/")
	if ref == location {
		t.Fatal("no checkout")
	}
	postCheckout(t, public, f, 409)
	if len(ownerPayments(t, owner)) != 1 {
		t.Fatal("repeat started a second payment")
	}
	back := public + "/pay/return?reference=" + url.QueryEscape(ref)
	for _, tc := range []struct {
		status, currency string
		amount           int64
	}{
		{"failed", "NGN", 9000000}, {"success", "USD", 9000000}, {"success", "NGN", 9000001}, {"success", "NGN", 8999999},
	} {
		fake.mu.Lock()
		tx := fake.txns[ref]
		tx.Status, tx.Amount, tx.Currency = tc.status, tc.amount, tc.currency
		fake.mu.Unlock()
		sendWebhook(t, owner.base, fake, ref)
		page := getPage(t, back)
		if strings.Contains(page, "Booking confirmed") || strings.Contains(page, "no money was taken") || paymentStatus(t, owner, ref) != "pending" {
			t.Fatalf("unsafe settlement %+v", tc)
		}
	}
	fake.mu.Lock()
	fake.txns[ref].Amount = 9000000
	fake.mu.Unlock()
	sendWebhook(t, owner.base, fake, ref)
	sendWebhook(t, owner.base, fake, ref)
	eventually(t, "one confirmed booking", func() bool { return paymentStatus(t, owner, ref) == "confirmed" })
	if !strings.Contains(getPage(t, back), "Booking confirmed") {
		t.Fatal("missing confirmation")
	}
	folio := staff.must("GET", "/api/v1/bookings/"+ownerPayments(t, owner)[0]["booking_ref"].(string), nil)
	if folio["payments_kobo"] != float64(9000000) || folio["balance_kobo"] != float64(0) {
		t.Fatalf("wrong payment after replay: %v", folio)
	}
	postCheckout(t, public, f, 409)
}

func TestPartyAndQuoteAtCheckout(t *testing.T) {
	_, _, staff, public, f := checkoutFixture(t)
	f.Set("pay", "hotel")
	f.Set("adults", "2")
	f.Set("children", "1")
	page := getPage(t, public+"/?adults=2&children=1")
	if strings.Contains(page, "Book this room") || !strings.Contains(page, "Too small for 3 guests") {
		t.Fatal("room over capacity should not offer checkout")
	}
	postCheckout(t, public, f, 400)
	f.Set("adults", "1")
	f.Set("quoted_kobo", "8999999")
	if !strings.Contains(postCheckout(t, public, f, 409), "price has changed") {
		t.Fatal("stale quote must require review")
	}
	f.Set("quoted_kobo", "9000000")
	page = postCheckout(t, public, f, 200)
	ref := regexp.MustCompile(`class="ref">([^<]+)<`).FindStringSubmatch(page)
	if len(ref) != 2 {
		t.Fatal("booking not confirmed")
	}
	reg := staff.must("GET", "/api/v1/bookings/"+ref[1]+"/registration", nil)
	if reg["adults"] != float64(1) || reg["children"] != float64(1) {
		t.Fatalf("missing party: %v", reg)
	}
	f.Set("children", "0")
	postCheckout(t, public, f, 409)
}
