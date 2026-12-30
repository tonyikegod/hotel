package cloud

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"hms/internal/auth"
)

func init() { auth.Iterations = 1000 }

// A pairing code works once, and not after it expires (T08).
func TestPairingCodesExpireAndWorkOnce(t *testing.T) {
	ctx := context.Background()
	c, err := openControl(filepath.Join(t.TempDir(), "control.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	now := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	tn, err := c.CreateTenant(ctx, SignupInput{Name: "Harbour View", Slug: "harbourview", Phone: "+2348011111111",
		City: "Lagos", Email: "owner@example.com", Password: "owner-password", Mode: "edge"})
	if err != nil {
		t.Fatal(err)
	}

	code, _ := c.NewPairingCode(ctx, tn.ID, 24*time.Hour)
	if _, token, err := c.Pair(ctx, code, "front office PC"); err != nil || token == "" {
		t.Fatalf("first use: %v", err)
	}
	if _, _, err := c.Pair(ctx, code, "someone else"); err == nil {
		t.Fatal("a pairing code worked twice")
	}

	late, _ := c.NewPairingCode(ctx, tn.ID, 24*time.Hour)
	now = now.Add(24*time.Hour + time.Second)
	if _, _, err := c.Pair(ctx, late, "late PC"); err == nil {
		t.Fatal("an expired pairing code worked")
	}
	// The code is checked in any case and spacing.
	fresh, _ := c.NewPairingCode(ctx, tn.ID, time.Hour)
	if _, _, err := c.Pair(ctx, "  "+lower(fresh)+" ", "new PC"); err != nil {
		t.Fatalf("code typed in lower case: %v", err)
	}
	// A made-up hotel PC token is refused.
	if _, err := c.TenantForToken(ctx, "not-a-token"); err == nil {
		t.Fatal("a made-up token was accepted")
	}
}

func lower(s string) string {
	b := []byte(s)
	for i, ch := range b {
		if ch >= 'A' && ch <= 'Z' {
			b[i] = ch + 32
		}
	}
	return string(b)
}

func TestOnlyOneCheckoutAndFinalOutcome(t *testing.T) {
	ctx := context.Background()
	c, err := openControl(filepath.Join(t.TempDir(), "control.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	tn, err := c.CreateTenant(ctx, SignupInput{Name: "Garden", Slug: "garden", Email: "test@example.com", Password: "test-password", Mode: "cloud"})
	if err != nil {
		t.Fatal(err)
	}
	a := Payment{TenantID: tn.ID, BookingRef: "BK-1", Reference: "HMS-one", AmountKobo: 100}
	b := a
	b.Reference = "HMS-two"
	results := make(chan error, 2)
	for _, p := range []Payment{a, b} {
		go func() { results <- c.CreatePayment(ctx, p) }()
	}
	first, second := <-results, <-results
	if (first == nil) == (second == nil) {
		t.Fatalf("want one winner: %v, %v", first, second)
	}
	rows, err := c.ListPayments(ctx, tn.ID)
	if err != nil || len(rows) != 1 {
		t.Fatalf("payments: %v %v", rows, err)
	}
	ref := rows[0].Reference
	if ok, err := c.MarkPaid(ctx, ref, ""); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, err := c.SetPaymentStatus(ctx, ref, "confirmed", ""); !ok || err != nil {
		t.Fatal(ok, err)
	}
	for _, status := range []string{"paid", "refund_needed"} {
		if ok, err := c.SetPaymentStatus(ctx, ref, status, "late attempt"); ok || err != nil {
			t.Fatal(ok, err)
		}
	}
	got, err := c.PaymentByReference(ctx, ref)
	if err != nil || got.Status != "confirmed" || got.Attempts != 1 {
		t.Fatalf("final state: %+v %v", got, err)
	}
	if (bookingCharge{Reference: "different", Amount: got.AmountKobo, Currency: "NGN", Status: "success"}).matches(got) {
		t.Fatal("accepted a different reference")
	}
}
