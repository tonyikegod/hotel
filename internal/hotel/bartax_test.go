package hotel

import (
	"context"
	"testing"
	"time"
)

// Bar and restaurant prices that already include VAT: VAT isn't added again
// on bar items charged to a room, the tax report shows the VAT inside bar
// sales, profit leaves it out, and turning the setting on or off never
// changes a stay that already started (docs/decisions.md, decision 5).
func TestTaxIncludedInBarPrices(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101", "102")
	rooms, _ := h.ListRooms(ctx)
	desk := Actor{Name: "Desk"}

	if _, err := h.SaveTax(ctx, Tax{Name: "Levy", RateBP: 500, AppliesTo: "rooms", InBarPrices: true, Active: true}); CodeOf(err) != "invalid" {
		t.Fatalf("room-only tax inside bar prices: %v", err)
	}
	vat, err := h.SaveTax(ctx, Tax{Name: "VAT", RateBP: 750, AppliesTo: "all", InBarPrices: true, Active: true})
	if err != nil {
		t.Fatal(err)
	}

	bar, _ := h.SaveOutlet(ctx, Outlet{Name: "Bar", Active: true})
	wine, _ := h.SaveMenuItem(ctx, MenuItem{OutletID: bar.ID, Name: "Wine", PriceKobo: 10_750_00, Active: true})
	sell := func(qty int, room string) {
		t.Helper()
		o, _ := h.OpenOrder(ctx, bar.ID, "Table", desk)
		if _, err := h.AddToOrder(ctx, o.Ref, wine.ID, qty, "", desk); err != nil {
			t.Fatal(err)
		}
		if room != "" {
			_, err = h.ChargeOrderToRoom(ctx, o.Ref, room, desk)
		} else {
			_, err = h.PayOrder(ctx, o.Ref, "cash", desk)
		}
		if err != nil {
			t.Fatal(err)
		}
	}

	// Ada stays two nights (₦50,000), has laundry (₦2,000) and wine on her bill.
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-14", Guest: guest, CheckInNow: true})
	if err != nil {
		t.Fatal(err)
	}
	h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "charge", Description: "Laundry", AmountKobo: 2_000_00}, desk)
	sell(1, b.Ref) // ₦10,750 to the room
	sell(2, "")    // ₦21,500 paid at the bar

	f, _ := h.Folio(ctx, b.Ref)
	if len(f.Taxes) != 1 || f.Taxes[0].BaseKobo != 52_000_00 || f.Taxes[0].AmountKobo != 3_900_00 || !f.Taxes[0].BarIncluded {
		t.Fatalf("VAT on the bill should leave out the wine: %+v", f.Taxes)
	}

	day := func(from, to string) TaxReport {
		t.Helper()
		r, err := h.Taxes(ctx, from, to)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	// VAT inside ₦32,250 of wine at 7.5%: 32,250 × 750 / 10,750 = ₦2,250.
	r := day("2026-12-12", "2026-12-13")
	if len(r.Bar) != 1 || r.Bar[0].SalesKobo != 32_250_00 || r.Bar[0].AmountKobo != 2_250_00 || r.BarTaxKobo != 2_250_00 {
		t.Fatalf("bar VAT: %+v", r.Bar)
	}
	p, err := h.Profit(ctx, "2026-12-12", "2026-12-13")
	if err != nil {
		t.Fatal(err)
	}
	if p.Revenue.BarRestaurantKobo != 32_250_00 || p.Revenue.BarTaxKobo != 2_250_00 ||
		p.Revenue.TotalKobo != p.Revenue.RoomsKobo+32_250_00+2_000_00-2_250_00 {
		t.Fatalf("profit should leave out the VAT inside bar prices: %+v", p.Revenue)
	}

	// Later that day the hotel stops including VAT in bar prices. Ada has
	// already arrived under the old way, so the change starts tomorrow.
	c.advance(8 * time.Hour)
	vat.InBarPrices = false
	v2, err := h.SaveTax(ctx, vat)
	if err != nil {
		t.Fatal(err)
	}
	if v2.ID == vat.ID || v2.EffectiveFrom != "2026-12-13" {
		t.Fatalf("changing a tax in use should start a new version tomorrow: %+v", v2)
	}
	taxes, _ := h.ListTaxes(ctx)
	if len(taxes) != 2 || taxes[0].EffectiveTo != "2026-12-13" || !taxes[0].InBarPrices || taxes[1].InBarPrices {
		t.Fatalf("versions: %+v", taxes)
	}
	if _, err := h.SaveTax(ctx, taxes[0]); CodeOf(err) != "invalid" {
		t.Fatalf("editing the replaced version: %v", err)
	}
	if f, _ := h.Folio(ctx, b.Ref); f.Taxes[0].BaseKobo != 52_000_00 {
		t.Fatalf("Ada's bill changed the same day: %+v", f.Taxes)
	}

	// Next day: more wine on Ada's bill still has VAT inside, as her stay
	// began under the old version.
	c.advance(16 * time.Hour)
	sell(1, b.Ref)
	if f, _ := h.Folio(ctx, b.Ref); f.Taxes[0].BaseKobo != 52_000_00 {
		t.Fatalf("Ada's bill changed: %+v", f.Taxes)
	}
	// A guest arriving today pays VAT on top of bar prices, and a sale at
	// the bar itself has no VAT inside: neither is in the bar section.
	g, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[1].ID, CheckIn: "2026-12-13", CheckOut: "2026-12-14",
		Guest: Guest{Name: "Bola Ade", Phone: "+2348000000001"}, CheckInNow: true})
	if err != nil {
		t.Fatal(err)
	}
	sell(1, g.Ref)
	sell(1, "")
	if f, _ := h.Folio(ctx, g.Ref); f.Taxes[0].BaseKobo != 35_750_00 || f.Taxes[0].BarIncluded {
		t.Fatalf("new guest's VAT should include the wine: %+v", f.Taxes)
	}
	r = day("2026-12-13", "2026-12-14")
	if len(r.Bar) != 1 || r.Bar[0].SalesKobo != 10_750_00 || r.BarTaxKobo != 750_00 {
		t.Fatalf("only Ada's wine has VAT inside today: %+v", r.Bar)
	}

	// Several taxes inside the same prices share them out:
	// ₦11,250 with VAT 7.5% and a 5% levy → ₦750 VAT and ₦500 levy.
	vat2 := v2
	vat2.InBarPrices = true
	if v3, err := h.SaveTax(ctx, vat2); err != nil || v3.EffectiveFrom != "2026-12-14" {
		t.Fatalf("ticking it again (Bola has the current version): %+v %v", v3, err)
	}
	if _, err := h.SaveTax(ctx, Tax{Name: "Levy", RateBP: 500, AppliesTo: "all", InBarPrices: true, Active: true, EffectiveFrom: "2026-12-14"}); err != nil {
		t.Fatal(err)
	}
	c.advance(24 * time.Hour)
	beer, _ := h.SaveMenuItem(ctx, MenuItem{OutletID: bar.ID, Name: "Beer", PriceKobo: 11_250_00, Active: true})
	o, _ := h.OpenOrder(ctx, bar.ID, "Table", desk)
	h.AddToOrder(ctx, o.Ref, beer.ID, 1, "", desk)
	h.PayOrder(ctx, o.Ref, "cash", desk)
	r = day("2026-12-14", "2026-12-15")
	if len(r.Bar) != 2 || r.Bar[0].AmountKobo != 750_00 || r.Bar[1].AmountKobo != 500_00 || r.BarTaxKobo != 1_250_00 {
		t.Fatalf("shared bar taxes: %+v", r.Bar)
	}
}

// A tax that hasn't started yet is simply edited; one already in use gets a
// new version, so earlier stays keep the rate they were charged.
func TestChangingTaxRateKeepsEarlierStays(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101")
	rooms, _ := h.ListRooms(ctx)
	vat, _ := h.SaveTax(ctx, Tax{Name: "VAT", RateBP: 750, AppliesTo: "rooms", Active: true})
	b, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-13", Guest: guest})

	c.advance(24 * time.Hour)
	vat.RateBP = 1000
	vat.EffectiveFrom = "2027-01-01"
	v2, err := h.SaveTax(ctx, vat)
	if err != nil || v2.ID == vat.ID || v2.EffectiveFrom != "2027-01-01" {
		t.Fatalf("new rate: %+v %v", v2, err)
	}
	if f, _ := h.Folio(ctx, b.Ref); f.TaxKobo != 1_875_00 {
		t.Fatalf("earlier stay re-taxed: %d", f.TaxKobo)
	}
	if q, _ := h.QuoteStay(ctx, rooms[0].RoomTypeID, "2026-12-20", "2026-12-21"); q.TaxKobo != 1_875_00 {
		t.Fatalf("before the new rate starts: %+v", q.Taxes)
	}
	if q, _ := h.QuoteStay(ctx, rooms[0].RoomTypeID, "2027-01-02", "2027-01-03"); q.TaxKobo != 2_500_00 {
		t.Fatalf("after the new rate starts: %+v", q.Taxes)
	}
	// The new version hasn't started, so correcting it again edits it in place.
	v2.RateBP = 1050
	v3, err := h.SaveTax(ctx, v2)
	if err != nil || v3.ID != v2.ID {
		t.Fatalf("editing a version that hasn't started: %+v %v", v3, err)
	}
	if taxes, _ := h.ListTaxes(ctx); len(taxes) != 2 {
		t.Fatalf("versions: %+v", taxes)
	}
	// A tax added this morning with a typo, before any guest arrived under
	// it, is corrected in place and applies from today.
	levy, _ := h.SaveTax(ctx, Tax{Name: "Levy", RateBP: 5000, AppliesTo: "rooms", Active: true})
	levy.RateBP = 500
	if fixed, err := h.SaveTax(ctx, levy); err != nil || fixed.ID != levy.ID || fixed.EffectiveFrom != "2026-12-13" {
		t.Fatalf("typo fix: %+v %v", fixed, err)
	}
	// Once a guest has arrived under it, a change waits until tomorrow.
	h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-13", CheckOut: "2026-12-14", Guest: guest, CheckInNow: true})
	levy.RateBP = 600
	if v, err := h.SaveTax(ctx, levy); err != nil || v.ID == levy.ID || v.EffectiveFrom != "2026-12-14" {
		t.Fatalf("change after an arrival: %+v %v", v, err)
	}
}

// Adding, stopping or restarting a tax never reaches a guest who has
// already arrived, even on the same day (rule 8).
func TestTaxChangesNeverReachArrivedGuests(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	rt := seed(t, h, "101", "102", "103")
	rooms, _ := h.ListRooms(ctx)
	arrive := func(room int, in, out, phone string) Booking {
		t.Helper()
		b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[room].ID, CheckIn: in, CheckOut: out,
			Guest: Guest{Name: "Guest " + phone, Phone: "+23480000000" + phone}, CheckInNow: true})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	taxOn := func(ref string) int64 {
		t.Helper()
		f, err := h.Folio(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		return f.TaxKobo
	}
	quoteTax := func(in, out string) int64 {
		t.Helper()
		q, _ := h.QuoteStay(ctx, rt.ID, in, out)
		return q.TaxKobo
	}

	// A walks in this morning; VAT is set up after, so it starts tomorrow.
	a := arrive(0, "2026-12-12", "2026-12-14", "01")
	vat, err := h.SaveTax(ctx, Tax{Name: "VAT", RateBP: 750, AppliesTo: "rooms", Active: true})
	if err != nil || vat.EffectiveFrom != "2026-12-13" {
		t.Fatalf("new tax after an arrival: %+v %v", vat, err)
	}
	if taxOn(a.Ref) != 0 || quoteTax("2026-12-13", "2026-12-14") != 1_875_00 {
		t.Fatal("A's bill changed, or tomorrow's guests don't get VAT")
	}

	// B arrives with VAT; VAT is stopped the same day: B keeps it.
	c.advance(24 * time.Hour)
	b := arrive(1, "2026-12-13", "2026-12-15", "02")
	vat.Active = false
	if vat, err = h.SaveTax(ctx, vat); err != nil || vat.EffectiveTo != "2026-12-14" {
		t.Fatalf("stop after an arrival: %+v %v", vat, err)
	}
	if taxOn(b.Ref) != 3_750_00 || quoteTax("2026-12-14", "2026-12-15") != 0 {
		t.Fatal("B lost VAT, or it is still charged after the stop")
	}

	// C arrives while VAT is off; turning it back on starts a new version
	// tomorrow, so C doesn't get it and B keeps theirs.
	c.advance(3 * 24 * time.Hour)
	cc := arrive(2, "2026-12-16", "2026-12-18", "03")
	vat.Active = true
	again, err := h.SaveTax(ctx, vat)
	if err != nil || again.ID == vat.ID || again.EffectiveFrom != "2026-12-17" {
		t.Fatalf("restart after arrivals: %+v %v", again, err)
	}
	if taxOn(cc.Ref) != 0 || taxOn(b.Ref) != 3_750_00 || taxOn(a.Ref) != 0 || quoteTax("2026-12-17", "2026-12-18") != 1_875_00 {
		t.Fatal("restarting VAT changed a bill")
	}
}
