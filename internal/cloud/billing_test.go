package cloud

import (
	"strings"
	"testing"
)

func TestAddMonthKeepsTheBillingDay(t *testing.T) {
	// A hotel billed on the 31st: short months clamp, then it comes back.
	d, anchor := "2026-01-31", 31
	var got []string
	for range 4 {
		d = addMonth(d, anchor)
		got = append(got, d)
	}
	if want := "2026-02-28 2026-03-31 2026-04-30 2026-05-31"; strings.Join(got, " ") != want {
		t.Fatalf("got %v, want %s", got, want)
	}
	if got := addMonth("2026-12-15", 15); got != "2027-01-15" {
		t.Fatalf("year end: %s", got)
	}
	if got := addMonth("2028-01-30", 30); got != "2028-02-29" {
		t.Fatalf("leap year: %s", got)
	}
}

func TestBillingState(t *testing.T) {
	sub := Subscription{DueDate: "2026-12-10", Trial: true}
	cases := map[string]string{
		"2026-12-09": "trial",
		"2026-12-10": "past_due", // the due day itself: unpaid
		"2026-12-12": "past_due", // 3 days of grace: 10th, 11th, 12th
		"2026-12-13": "suspended",
	}
	for day, want := range cases {
		if got := billingState(sub, day, 3); got != want {
			t.Errorf("%s: %s, want %s", day, got, want)
		}
	}
	sub.Trial = false
	if got := billingState(sub, "2026-12-01", 3); got != "active" {
		t.Errorf("paid: %s", got)
	}
	if got := billingState(sub, "2026-12-10", 0); got != "suspended" {
		t.Errorf("no grace: %s", got)
	}
}

func TestNextDueAfterPayment(t *testing.T) {
	inv := Invoice{PeriodStart: "2026-12-10", PeriodEnd: "2027-01-10"}
	sub := Subscription{AnchorDay: 10}
	// Paid early or within grace: the next month follows on.
	for _, today := range []string{"2026-12-05", "2026-12-12"} {
		if due, anchor := nextDue(inv, sub, today, 3); due != "2027-01-10" || anchor != 10 {
			t.Fatalf("paid %s: due %s anchor %d", today, due, anchor)
		}
	}
	// Paid after suspension: a fresh month from the day of payment.
	if due, anchor := nextDue(inv, sub, "2026-12-20", 3); due != "2027-01-20" || anchor != 20 {
		t.Fatalf("paid after suspension: due %s anchor %d", due, anchor)
	}
}

func TestBillAmount(t *testing.T) {
	set := BillingSettings{PricePerRoomKobo: 500_00, MinimumKobo: 5_000_00}
	if got := billAmount(20, set); got != 10_000_00 {
		t.Fatalf("20 rooms: %d", got)
	}
	if got := billAmount(4, set); got != 5_000_00 {
		t.Fatalf("minimum: %d", got)
	}
	if got := billAmount(0, BillingSettings{}); got != 0 {
		t.Fatalf("no price: %d", got)
	}
}

func TestFitSMSStaysOnePart(t *testing.T) {
	long := strings.Repeat("Grand Lagoon Ãpartments & Suites ", 6)
	msg := fitSMS("HMS: {hotel} subscription N12,000 due 10 Dec. Pay at hms.example.com/owner", long)
	if len(msg) > 160 || !strings.HasSuffix(msg, "hms.example.com/owner") || strings.ContainsRune(msg, 'Ã') {
		t.Fatalf("%d chars: %q", len(msg), msg)
	}
}
