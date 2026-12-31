package financeops

import (
	"hms/internal/hotel"
	"path/filepath"
	"testing"
	"time"
)

func TestStatementControls(t *testing.T) {
	w, _ := procurementFixture()
	path := filepath.Join(t.TempDir(), "review.db")
	ctx := t.Context()
	h, err := hotel.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	h.Now = func() time.Time { return time.Date(2026, 12, 31, 11, 0, 0, 0, time.UTC) }
	// Disposable fixture only. The actual reader never creates an entry.
	j, err := h.SaveJournal(ctx, hotel.Journal{Kind: "general", Date: "2026-12-02", Memo: "Fixture only", Lines: []hotel.JournalLine{{Key: "std:food", Kobo: 400}, {Key: "std:generator", Kobo: 270}, {Key: "std:suppliers", Kobo: -670}}}, true, hotel.Actor{ID: 21, Name: "Maker"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.PostJournal(ctx, j.ID, hotel.Actor{ID: 22, Name: "Checker"}); err != nil {
		t.Fatal(err)
	}
	h.Close()
	h, err = hotel.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Now = func() time.Time { return time.Date(2026, 12, 31, 11, 0, 0, 0, time.UTC) }
	c, err := ReadControls(ctx, h, w.Property, w, "std:food", "std:generator")
	if err != nil || c.Suppliers == nil || *c.Suppliers != 670 || c.Stock == nil || *c.Stock != 400 || c.Assets == nil || *c.Assets != 270 || c.Deposits != nil {
		t.Fatal(c, err)
	}
	_, e := procurementFixture()
	r, err := ReviewPurchases(ctx, w, e, c.Suppliers)
	if err != nil || r.Difference == nil || *r.Difference != 0 {
		t.Fatal(r, err)
	}
	if _, err = ReadControls(ctx, h, "other", w, "", ""); err == nil {
		t.Fatal("scope")
	}
	if _, err = ReadControls(ctx, h, w.Property, w, "std:generator", ""); err == nil {
		t.Fatal("wrong type")
	}
}
func TestAssetTimeline(t *testing.T) {
	w, _ := procurementFixture()
	a := Asset{"hotel", "G", "power", "west", "2026-12-15", "PO", "2027-01-01", "m", "c", 1100, 100, 3}
	d, err := ReviewAsset(w, a, nil, nil)
	if err != nil || d.Closing != 1100 || d.Depreciation != 0 {
		t.Fatal(d, err)
	}
	w.AsOf = "2027-04-30"
	d, err = ReviewAsset(w, a, nil, nil)
	if err != nil || d.Closing != 100 || len(d.Charges) != 3 || d.Depreciation != 1000 {
		t.Fatal(d, err)
	}
	e := []AssetChange{{"hotel", "G", "t", "2027-01-10", "transfer", "north", "m", "c", "move", 0}, {"hotel", "G", "i", "2027-01-31", "impair", "", "m", "c", "damage", 67}, {"hotel", "G", "s", "2027-02-28", "dispose", "", "m", "c", "retire", 0}}
	d, err = ReviewAsset(w, a, e, nil)
	if err != nil || d.Depreciation != 633 || d.Closing != 0 || d.Disposed != 400 || d.Location != "north" {
		t.Fatal(d, err)
	}
	e[2].Date = "2027-02-25"
	if _, err = ReviewAsset(w, a, e, nil); err == nil {
		t.Fatal("partial month")
	}
	w.ClosedThrough = "2027-01-31"
	if _, err = ReviewAsset(w, a, e, nil); err == nil {
		t.Fatal("backdate")
	}
}
func TestManagementControls(t *testing.T) {
	w, _ := procurementFixture()
	d := PayrollControl{100, 70, 20, 10, 5, 25}
	p := PayrollBatch{"hotel", "monthly", w.AsOf, "maker", "checker", PayrollControl{200, 140, 40, 20, 10, 50}, map[string]PayrollControl{"bar": d, "rooms": d}}
	lines, err := DraftPayroll(w, p, false)
	if err != nil {
		t.Fatal(err)
	}
	undo, err := DraftPayroll(w, p, true)
	if err != nil || len(undo) != 12 {
		t.Fatal(undo, err)
	}
	var sum int64
	for i, l := range lines {
		sum += l.Kobo
		if l.Kobo != -undo[i].Kobo || l.Dimension != undo[i].Dimension {
			t.Fatal("reversal")
		}
	}
	if sum != 0 {
		t.Fatal(sum)
	}
	p.Control = d
	if _, err = DraftPayroll(w, p, false); err == nil {
		t.Fatal("totals")
	}
	a := BudgetVersion{"hotel", "rooms", "linen", "2026-12", "m", "c", "original", 1, 500, true}
	b := a
	b.Version = 2
	b.Kobo = 300
	b.Checker = ""
	v, err := ReviewBudget(w, []BudgetVersion{a, b}, 400)
	if err != nil || !v.Pending || !v.Favourable || v.Delta != -100 || v.Fraction.String() != "-1/5" {
		t.Fatal(v, err)
	}
	b.Checker = "c"
	b.Kobo = 0
	v, err = ReviewBudget(w, []BudgetVersion{a, b}, 400)
	if err != nil || v.Fraction != nil || v.Delta != 400 || v.Pending {
		t.Fatal(v, err)
	}
	f, turn := CostRatios(&a.Kobo, nil, &a.Kobo, &b.Kobo)
	if f != nil || turn != nil {
		t.Fatal(f, turn)
	}
}
