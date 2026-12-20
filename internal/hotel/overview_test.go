package hotel

import (
	"context"
	"testing"
	"time"
)

// T96: the owner's overview, every figure checked to the kobo against what
// was recorded. Revenue and money received are separate; profit is only
// estimated when expenses were recorded.
func TestOwnerOverviewFigures(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 11, 5, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101", "102")
	chika := staffWith(t, h, "chika", "frontdesk")
	by := Actor{ID: chika.ID, Name: "chika"}
	pay := func(ref string, kobo int64) {
		t.Helper()
		if _, err := h.AddFolioLine(ctx, ref, FolioLine{Kind: "payment", Method: "cash", AmountKobo: kobo}, by); err != nil {
			t.Fatal(err)
		}
	}

	// November: Ada, two nights, paid in full, no expenses recorded.
	ada := walkIn(t, h, "101", "Ada", "2026-11-07", 0)
	pay(ada.Ref, 50_000_00)
	c.advance(2 * 24 * time.Hour)
	if _, err := h.CheckOut(ctx, ada.Ref, false); err != nil {
		t.Fatal(err)
	}

	// December 3: Bola, two nights; chika's shift takes ₦30,000 and counts
	// ₦1,000 short. Fuel ₦12,000. A repair costing ₦8,000.
	c.t = time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	sh, err := h.OpenShift(ctx, 5_000_00, by)
	if err != nil {
		t.Fatal(err)
	}
	bola := walkIn(t, h, "102", "Bola", "2026-12-05", 0)
	pay(bola.Ref, 30_000_00)
	if _, err := h.CloseShift(ctx, sh.ID, ShiftClose{CountedCashKobo: 34_000_00, Note: "short"}, by); err != nil {
		t.Fatal(err)
	}
	if _, err := h.AddExpense(ctx, Expense{Date: "2026-12-03", Category: "Fuel", Description: "Diesel", AmountKobo: 12_000_00, Method: "cash"}, by); err != nil {
		t.Fatal(err)
	}
	f, err := h.ReportFault(ctx, FaultReport{Area: "Kitchen", Title: "Cooker knob", Priority: "normal"}, by)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.FinishFault(ctx, f.ID, "replaced", 8_000_00, by, true); err != nil {
		t.Fatal(err)
	}
	c.t = time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	if _, err := h.CheckOut(ctx, bola.Ref, true); err != nil { // leaves owing ₦20,000
		t.Fatal(err)
	}

	// December 10: Chidi in room 101 (cleaned since Ada left), nothing paid yet.
	c.t = time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	rooms, err := h.ListRooms(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rooms {
		if r.Number == "101" {
			if _, err := h.SetHousekeeping(ctx, r.ID, "clean", ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	walkIn(t, h, "101", "Chidi", "2026-12-12", 0)

	o, err := h.Overview(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	p, b := o.Period, o.Before
	check := func(name string, got, want int64) {
		t.Helper()
		if got != want {
			t.Errorf("%s: %d, want %d", name, got, want)
		}
	}
	check("days", int64(o.Days), 10)
	check("nights sold (Bola 2, Chidi 1)", int64(p.SoldNights), 3)
	check("room revenue", p.RoomsKobo, 75_000_00)
	check("earned", p.EarnedKobo, 75_000_00)
	check("received", p.ReceivedKobo, 30_000_00)
	check("expenses", p.ExpensesKobo, 12_000_00)
	if p.ProfitKobo == nil {
		t.Fatal("profit missing although an expense was recorded")
	}
	check("profit estimate", *p.ProfitKobo, 63_000_00)
	check("ADR", p.ADRKobo, 25_000_00)

	check("November earned", b.EarnedKobo, 50_000_00)
	check("November received", b.ReceivedKobo, 50_000_00)
	if b.ProfitKobo != nil {
		t.Errorf("November has no expenses, so no profit estimate; got %d", *b.ProfitKobo)
	}
	check("today earned", o.TodayFigures.EarnedKobo, 25_000_00)
	check("today received", o.TodayFigures.ReceivedKobo, 0)

	check("in-house owing", o.Owing.Kobo, 50_000_00)
	check("left owing", o.LeftOwingKobo, 20_000_00)
	check("left owing guests", int64(o.LeftOwing), 1)
	check("short shifts", int64(o.ShortShifts), 1)
	check("short", o.ShortKobo, 1_000_00)
	check("repairs", o.RepairsKobo, 8_000_00)
	check("cash received by method", o.Methods["cash"], 30_000_00)
	if len(o.Staff) != 1 || o.Staff[0].Name != "chika" || o.Staff[0].Kobo != 30_000_00 || o.Staff[0].Payments != 1 {
		t.Errorf("staff: %+v", o.Staff)
	}
	var typeNights, typeKobo int64
	for _, r := range o.RoomTypes {
		typeNights += int64(r.SoldNights)
		typeKobo += r.EarnedKobo
	}
	check("room types add up: nights", typeNights, int64(p.SoldNights))
	check("room types add up: money", typeKobo, p.RoomsKobo)
	if len(o.Missing) == 0 {
		t.Error("the overview must say what profit leaves out")
	}

	// A month that hasn't started, and a bad month.
	if _, err := h.Overview(ctx, "2027-02"); CodeOf(err) != "invalid" {
		t.Errorf("future month: %v", err)
	}
	if _, err := h.Overview(ctx, "December"); CodeOf(err) != "invalid" {
		t.Errorf("bad month: %v", err)
	}
	// November as a whole month, compared with all of October.
	nov, err := h.Overview(ctx, "2026-11")
	if err != nil || nov.Days != 30 || nov.Period.EarnedKobo != 50_000_00 || nov.Before.From != "2026-10-01" || nov.Before.To != "2026-10-31" {
		t.Errorf("November: %+v %v", nov.Period, err)
	}
}
