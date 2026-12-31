package e2e

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestConflictingRefundCannotFinishOriginal(t *testing.T) {
	m := newMoneyCloud(t)
	ref, _ := m.lateMoney()
	m.refund("pending", ref, "RF-42", 9000000)
	m.refund("processed", ref, "RF-42", 1)
	if m.row(ref)["refunded_kobo"] != float64(0) || m.open() != 1 {
		t.Fatal("a different amount cleared the original obligation")
	}
	m.refund("processed", ref, "RF-42", 9000000)
	m.refund("processed", ref, "RF-42", 9000000)
	if m.row(ref)["refunded_kobo"] != float64(9000000) || m.open() != 0 {
		t.Fatal("matching evidence must settle once")
	}
}

func TestUnresolvedGuestPayment(t *testing.T) {
	m := newMoneyCloud(t)
	ref := m.checkout("unresolved")
	m.set(ref, func(x *fakeTxn) { x.Status = "awaiting_review" })
	for range 6 {
		m.clock.move(5 * time.Hour)
		page := getPage(t, m.public+"/pay/return?reference="+ref)
		if !strings.Contains(page, "do not pay again") {
			t.Fatal("missing recovery instructions")
		}
	}
	if m.row(ref)["status"] != "pending" {
		t.Fatal("unknown response abandoned the payment")
	}
	m.clock.move(48 * time.Hour)
	getPage(t, m.public+"/pay/return?reference="+ref)
	if m.row(ref)["problem"] != "no_answer" {
		t.Fatal("unresolved payment needs a human")
	}
	if m.notice(strings.Repeat("x", 1<<20+1), true) != http.StatusRequestEntityTooLarge {
		t.Fatal("oversized webhook accepted")
	}
}

func TestGuestReturnPrivacyAndWrongCurrency(t *testing.T) {
	m := newMoneyCloud(t)
	ref := m.checkout("different-currency")
	m.set(ref, func(x *fakeTxn) { x.Status, x.Currency = "success", "USD" })
	res, body := send(t, "GET", m.public+"/pay/return?reference="+ref, "", "", "", nil)
	if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Cache-Control"), "no-store") || res.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("payment return must stay private")
	}
	if m.row(ref)["problem"] != "amount" || !strings.Contains(body, "do not pay again") || strings.Contains(body, "guest@example.com") {
		t.Fatal("wrong currency should leave a private review notice")
	}
}
