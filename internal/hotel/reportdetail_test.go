package hotel

import (
	"context"
	"reflect"
	"testing"
	"time"
)

// One week at a four-room hotel, with every report checked to the kobo.
func TestDetailedReports(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)} // Tue 1 Dec, 10:00 in Lagos
	h := newTestHotel(t, c)
	rt := seed(t, h, "101", "102", "103", "104") // ₦25,000 a night
	rooms, _ := h.ListRooms(ctx)
	desk, emeka, ada := Actor{Name: "Amaka"}, Actor{Name: "Emeka"}, Actor{Name: "Ada"}
	// VAT 7.5% on the whole bill, service charge 10% on the room.
	h.SaveTax(ctx, Tax{Name: "VAT", RateBP: 750, AppliesTo: "all", Active: true})
	h.SaveTax(ctx, Tax{Name: "Service charge", RateBP: 1000, AppliesTo: "rooms", Active: true})
	must := func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	pay := func(ref string, kind, method string, kobo int64) {
		t.Helper()
		must(h.AddFolioLine(ctx, ref, FolioLine{Kind: kind, Method: method, AmountKobo: kobo, Description: kind}, desk))
	}

	// A: walk-in, 2 nights from today.
	a, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-01", CheckOut: "2026-12-03",
		CheckInNow: true, Guest: Guest{Name: "Ada Obi", Phone: "08030000001"}, By: desk})
	must(a, err)
	must(h.AddFolioLine(ctx, a.Ref, FolioLine{Kind: "charge", Description: "Laundry", AmountKobo: 4_000_00}, desk))
	pay(a.Ref, "payment", "cash", 50_000_00)
	// B: reserved at the desk for 2–5 Dec; leaves early on the 4th.
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[1].ID, CheckIn: "2026-12-02", CheckOut: "2026-12-05",
		Guest: Guest{Name: "Bayo Ade", Phone: "08030000002"}, By: desk})
	must(b, err)
	// C: booked online for the 3rd, paid in full now.
	hold, err := h.Hold(ctx, HoldRequest{RequestID: "web-c", RoomTypeID: rt.ID, CheckIn: "2026-12-03", CheckOut: "2026-12-04",
		Guest: Guest{Name: "Chika Eze", Phone: "08030000003", Email: "chika@example.com"}}, time.Hour)
	must(hold, err)
	must(h.Confirm(ctx, hold.Ref, "PSK-C", 29_375_00)) // 25,000 + VAT 1,875 + service 2,500
	// D: reserved for the 2nd, cancelled with a ₦5,000 fee. E: cancelled, nothing owed.
	d, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[2].ID, CheckIn: "2026-12-02", CheckOut: "2026-12-03",
		Guest: Guest{Name: "Dayo King", Phone: "08030000004"}, By: desk})
	e, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[3].ID, CheckIn: "2026-12-02", CheckOut: "2026-12-03",
		Guest: Guest{Name: "Efe Udo", Phone: "08030000005"}, By: desk})
	must(h.Cancel(ctx, d.Ref, "changed plans"))
	must(h.Cancel(ctx, e.Ref, "changed plans"))
	must(h.AddFolioLine(ctx, d.Ref, FolioLine{Kind: "charge", Description: "Cancellation fee", AmountKobo: 5_000_00}, desk))

	// Bar and restaurant, all today.
	bar, _ := h.SaveOutlet(ctx, Outlet{Name: "Bar", Active: true})
	kitchen, _ := h.SaveOutlet(ctx, Outlet{Name: "Restaurant", Active: true})
	beer, _ := h.SaveMenuItem(ctx, MenuItem{OutletID: bar.ID, Name: "Star", Category: "Drinks", PriceKobo: 1_000_00, Active: true})
	rice, _ := h.SaveMenuItem(ctx, MenuItem{OutletID: kitchen.ID, Name: "Jollof rice", Category: "Food", PriceKobo: 3_500_00, Active: true})
	o1, _ := h.OpenOrder(ctx, bar.ID, "Table 1", emeka)
	h.AddToOrder(ctx, o1.Ref, beer.ID, 3, "", emeka)
	must(h.PayOrder(ctx, o1.Ref, "cash", emeka)) // 3,000 cash
	o2, _ := h.OpenOrder(ctx, kitchen.ID, "Room 101", ada)
	h.AddToOrder(ctx, o2.Ref, rice.ID, 2, "", ada)
	must(h.ChargeOrderToRoom(ctx, o2.Ref, a.Ref, ada)) // 7,000 onto A's bill
	malt, _ := h.SaveMenuItem(ctx, MenuItem{OutletID: bar.ID, Name: "Malt", Category: "Drinks", PriceKobo: 800_00, Active: true})
	o3, _ := h.OpenOrder(ctx, bar.ID, "Pool", emeka)
	o3, _ = h.AddToOrder(ctx, o3.Ref, beer.ID, 1, "", emeka)
	o3, _ = h.AddToOrder(ctx, o3.Ref, malt.ID, 1, "", emeka)
	if len(o3.Lines) != 2 || o3.Lines[1].Name != "Malt" {
		t.Fatalf("order lines: %+v", o3.Lines)
	}
	must(h.VoidOrderLine(ctx, o3.Ref, o3.Lines[1].ID, emeka)) // the malt comes off
	must(h.PayOrder(ctx, o3.Ref, "pos", emeka))               // 1,000 by card
	o4, _ := h.OpenOrder(ctx, bar.ID, "Table 2", ada)
	h.AddToOrder(ctx, o4.Ref, beer.ID, 1, "", ada)
	must(h.VoidOrder(ctx, o4.Ref, ada))

	c.advance(24 * time.Hour) // Wed 2nd
	must(h.CheckIn(ctx, b.Ref))
	c.advance(24 * time.Hour)                    // Thu 3rd
	pay(a.Ref, "payment", "transfer", 20_575_00) // A owes 61,000 + VAT 4,575 + service 5,000 - 50,000
	must(h.CheckOut(ctx, a.Ref, false))
	must(h.SetHousekeeping(ctx, a.RoomID, "clean", "")) // T98: cleaned before the next guest
	must(h.CheckIn(ctx, hold.Ref))
	c.advance(24 * time.Hour) // Fri 4th: B leaves a night early, dates unchanged
	pay(b.Ref, "payment", "transfer", 90_000_00)
	pay(b.Ref, "refund", "cash", 1_875_00) // 75,000 + VAT 5,625 + service 7,500 = 88,125
	must(h.CheckOut(ctx, b.Ref, false))
	c.advance(8 * time.Hour) // C is still in at 18:00 on the day they should leave

	// Money received, day by day, and in total the same as the summary.
	p, err := h.PaymentsByDay(ctx, "2026-12-01", "2026-12-08")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]int64{
		"2026-12-01": {"cash": 53_000_00, "paystack": 29_375_00, "pos": 1_000_00},
		"2026-12-03": {"transfer": 20_575_00},
		"2026-12-04": {"transfer": 90_000_00, "cash": -1_875_00},
	}
	for _, day := range p.Days {
		w := want[day.Date]
		if w == nil {
			w = map[string]int64{}
		}
		if !reflect.DeepEqual(day.ByMethod, w) {
			t.Fatalf("payments on %s: %v, want %v", day.Date, day.ByMethod, w)
		}
	}
	sum, _ := h.Report(ctx, "2026-12-01", "2026-12-08")
	if len(p.Days) != 7 || p.TotalKobo != 192_075_00 || !reflect.DeepEqual(p.ByMethod, sum.Payments) ||
		!reflect.DeepEqual(p.Methods, []string{"cash", "paystack", "pos", "transfer"}) {
		t.Fatalf("payments: %d days, total %d, %v vs summary %v", len(p.Days), p.TotalKobo, p.ByMethod, sum.Payments)
	}

	// Bar and restaurant sales.
	s, err := h.Sales(ctx, "2026-12-01", "2026-12-08")
	if err != nil {
		t.Fatal(err)
	}
	if s.Orders != 3 || s.TotalKobo != 11_000_00 || s.PaidKobo != 4_000_00 || s.ChargedKobo != 7_000_00 || s.VoidOrders != 1 ||
		s.TotalKobo != sum.PosSalesKobo {
		t.Fatalf("sales: %+v", s)
	}
	check := func(what string, got []SalesLine, want ...SalesLine) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s:\n got %+v\nwant %+v", what, got, want)
		}
	}
	check("by outlet", s.ByOutlet, SalesLine{Name: "Restaurant", Orders: 1, Kobo: 7_000_00}, SalesLine{Name: "Bar", Orders: 2, Kobo: 4_000_00})
	check("by item", s.ByItem,
		SalesLine{Name: "Jollof rice", Outlet: "Restaurant", Category: "Food", Orders: 1, Qty: 2, Kobo: 7_000_00},
		SalesLine{Name: "Star", Outlet: "Bar", Category: "Drinks", Orders: 2, Qty: 4, Kobo: 4_000_00})
	check("by staff", s.ByStaff, SalesLine{Name: "Ada", Orders: 1, Kobo: 7_000_00}, SalesLine{Name: "Emeka", Orders: 2, Kobo: 4_000_00})
	check("by method", s.ByMethod, SalesLine{Name: "room", Orders: 1, Kobo: 7_000_00},
		SalesLine{Name: "cash", Orders: 1, Kobo: 3_000_00}, SalesLine{Name: "pos", Orders: 1, Kobo: 1_000_00})

	// Taxes on the bills closed in the week: A, B (on the 4th, the day it
	// really closed) and D's fee. C is still in, so not yet.
	tx, err := h.Taxes(ctx, "2026-12-01", "2026-12-08")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tx.Taxes, []TaxTotal{
		{Name: "VAT", RateBP: 750, BaseKobo: 141_000_00, AmountKobo: 10_575_00, Bills: 3},
		{Name: "Service charge", RateBP: 1000, BaseKobo: 125_000_00, AmountKobo: 12_500_00, Bills: 2},
	}) {
		t.Fatalf("tax totals: %+v", tx.Taxes)
	}
	if tx.RoomKobo != 125_000_00 || tx.ChargesKobo != 16_000_00 || tx.TaxKobo != 23_075_00 || tx.TotalKobo != 164_075_00 || tx.StillIn != 1 || tx.TaxedBills != 3 {
		t.Fatalf("tax report totals: %+v", tx)
	}
	var closed []string
	for _, bill := range tx.Bills {
		closed = append(closed, bill.Ref+"@"+bill.Closed)
	}
	if !reflect.DeepEqual(closed, []string{d.Ref + "@2026-12-02", a.Ref + "@2026-12-03", b.Ref + "@2026-12-04"}) {
		t.Fatalf("bills: %v", closed)
	}
	// Each bill's taxes are the ones on the bill itself.
	for _, bill := range tx.Bills {
		f, _ := h.Folio(ctx, bill.Ref)
		if !reflect.DeepEqual(bill.Taxes, f.Taxes) || bill.TaxKobo != f.TaxKobo {
			t.Fatalf("%s: report %+v, bill %+v", bill.Ref, bill.Taxes, f.Taxes)
		}
	}
	// B closed on the 4th, so it isn't in the period of its planned departure.
	if tx, _ := h.Taxes(ctx, "2026-12-05", "2026-12-06"); len(tx.Bills) != 0 {
		t.Fatalf("early departure counted on its planned date: %+v", tx.Bills)
	}
	if tx, _ := h.Taxes(ctx, "2026-12-01", "2026-12-04"); len(tx.Bills) != 2 || tx.TaxKobo != 9_950_00 {
		t.Fatalf("first three days: %d bills, tax %d", len(tx.Bills), tx.TaxKobo)
	}

	// Where the week's bookings came from.
	src, err := h.Sources(ctx, "2026-12-01", "2026-12-08")
	if err != nil {
		t.Fatal(err)
	}
	if src.Bookings != 3 || !reflect.DeepEqual(src.Lines, []SourceLine{
		{Source: "online", Bookings: 1, Nights: 1, RoomKobo: 25_000_00},
		{Source: "walk_in", Bookings: 1, Nights: 2, RoomKobo: 50_000_00},
		{Source: "reservation", Bookings: 1, Nights: 3, RoomKobo: 75_000_00, Cancelled: 2},
	}) {
		t.Fatalf("sources: %+v", src)
	}

	// Stock valued at cost.
	beerStock, _ := h.SaveStockItem(ctx, StockItem{Name: "Star (bottle)", Unit: "bottle", CostKobo: 600_00, Active: true})
	riceStock, _ := h.SaveStockItem(ctx, StockItem{Name: "Rice", Unit: "kg", ReorderLevel: 5, CostKobo: 1_500_00, Active: true})
	water, _ := h.SaveStockItem(ctx, StockItem{Name: "Water", Unit: "bottle", Active: true})
	h.MoveStock(ctx, beerStock.ID, "receive", 20, "", desk)
	h.MoveStock(ctx, riceStock.ID, "receive", 2.5, "", desk)
	h.MoveStock(ctx, water.ID, "receive", 10, "", desk)
	st, err := h.StockValue(ctx)
	if err != nil || st.TotalKobo != 15_750_00 || st.Low != 1 || st.NoCost != 1 || len(st.Items) != 3 ||
		st.Items[0].Name != "Rice" || st.Items[0].ValueKobo != 3_750_00 || !st.Items[0].Low {
		t.Fatalf("stock: %v %+v", err, st)
	}

	for _, bad := range [][2]string{{"2026-12-08", "2026-12-01"}, {"2026-01-01", "2027-01-03"}, {"1 Dec", "2026-12-08"}} {
		if _, err := h.Sales(ctx, bad[0], bad[1]); CodeOf(err) != "invalid" {
			t.Fatalf("period %v: %v", bad, err)
		}
	}
}
