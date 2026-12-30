package financeops

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"hms/internal/hotel"
)

func TestPurchaseAgainstHotel(t *testing.T) {
	ctx := context.Background()
	h, err := hotel.Open(filepath.Join(t.TempDir(), "hotel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Now = func() time.Time { return time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC) }
	chart, err := h.ChangeLedgerAccount(ctx, hotel.AccountChange{Name: "Reviewed inventory", Code: "1876543", Type: hotel.AccAsset})
	if err != nil {
		t.Fatal(err)
	}
	var key string
	for _, a := range chart {
		if a.Name == "Reviewed inventory" {
			key = a.Key
		}
	}
	s := Scope{"hotel1", "supplier1", "order", "line", "rice", "bag"}
	p := PurchaseReview{
		Order:      Order{s, "buyer", "checker", 12, 1000000},
		Deliveries: []Delivery{{s, "grn", day, 10, 2}},
		Invoice:    Bill{s, "invoice", "R-1", "grn", day, "2027-01-01", 10, 1000000, 10000000},
		Department: "kitchen",
		DebitKey:   key,
	}
	for i := 0; i < 2; i++ {
		j, err := PreviewPurchase(ctx, h, "hotel1", p)
		if err != nil || j.ID != 0 || j.TotalKobo != 10000000 || len(j.Lines) != 2 {
			t.Fatal(j, err)
		}
		if j.Lines[0].Key != key || j.Lines[0].Kobo != 10000000 || j.Lines[1].Key != "std:suppliers" || j.Lines[1].Kobo != -10000000 {
			t.Fatal(j.Lines)
		}
	}
	if _, err := PreviewPurchase(ctx, h, "hotel2", p); err == nil {
		t.Fatal("wrong property")
	}
	for _, change := range []func(*PurchaseReview){
		func(v *PurchaseReview) { v.Prior = []Bill{v.Invoice} },
		func(v *PurchaseReview) { v.DebitKey = "guests" },
		func(v *PurchaseReview) { v.DebitKey = "transfer" },
		func(v *PurchaseReview) { v.Invoice.Units++ },
		func(v *PurchaseReview) { v.Department = "invalid reference" },
	} {
		v := p
		change(&v)
		if _, err := PreviewPurchase(ctx, h, "hotel1", v); err == nil {
			t.Fatal("invalid preview accepted")
		}
	}
	books, err := h.Books(ctx, day, "2027-01-01")
	if err != nil || books.Entries != 0 || books.DebitKobo != 0 || books.CreditKobo != 0 {
		t.Fatal("preview changed the books", books, err)
	}
}
