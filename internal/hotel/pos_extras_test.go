package hotel

import (
	"context"
	"io/fs"
	"path/filepath"
	"reflect"
	"testing"
	"testing/fstest"
	"time"

	"hms/internal/store"
)

func posSetup(t *testing.T) (*Hotel, *clock, Outlet, Actor) {
	t.Helper()
	c := &clock{t: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)} // 10:00 in Lagos
	h := newTestHotel(t, c)
	out, err := h.SaveOutlet(context.Background(), Outlet{Name: "Restaurant", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	return h, c, out, Actor{ID: 1, Name: "Tunde"}
}

func item(t *testing.T, h *Hotel, outletID int64, name string, kobo int64) MenuItem {
	t.Helper()
	m, err := h.SaveMenuItem(context.Background(), MenuItem{OutletID: outletID, Name: name, PriceKobo: kobo, Active: true})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func add(t *testing.T, h *Hotel, ref string, m MenuItem, qty int) Order {
	t.Helper()
	o, err := h.AddToOrder(context.Background(), ref, m.ID, qty, "", Actor{ID: 1, Name: "Tunde"})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// T22: one open bill per table, the table map, moving a bill, holding and
// resuming.
func TestPosTablesAndHeldOrders(t *testing.T) {
	ctx := context.Background()
	h, c, out, tunde := posSetup(t)
	t1, err := h.SaveTable(ctx, Table{OutletID: out.ID, Name: "T1", Seats: 4, Active: true})
	if err != nil {
		t.Fatal(err)
	}
	t2, _ := h.SaveTable(ctx, Table{OutletID: out.ID, Name: "T2", Seats: 2, Active: true})
	if _, err := h.SaveTable(ctx, Table{OutletID: out.ID, Name: "t1", Active: true}); err == nil {
		t.Fatal("two tables called T1")
	}
	rice := item(t, h, out.ID, "Jollof rice", 3_500_00)

	o, err := h.OpenTableOrder(ctx, out.ID, t1.ID, "", tunde)
	if err != nil || o.TableName != "T1" || o.Label != "T1" {
		t.Fatalf("open on T1: %v %+v", err, o)
	}
	if _, err := h.OpenTableOrder(ctx, out.ID, t1.ID, "", tunde); CodeOf(err) != "table_busy" {
		t.Fatalf("second bill on T1: %v", err)
	}
	add(t, h, o.Ref, rice, 2)
	c.advance(20 * time.Minute)
	tables, _ := h.ListTables(ctx, out.ID)
	if tables[0].OrderRef != o.Ref || tables[0].TotalKobo != 7_000_00 || tables[0].OpenedAt != "2026-12-12T09:00:00Z" || tables[1].OrderRef != "" {
		t.Fatalf("table map: %+v", tables)
	}
	// Moved to T2; T1 is free again, and T2 can't take a second bill.
	if o, err = h.MoveOrderToTable(ctx, o.Ref, t2.ID); err != nil || o.TableName != "T2" {
		t.Fatalf("move: %v", err)
	}
	if _, err := h.OpenTableOrder(ctx, out.ID, t2.ID, "", tunde); CodeOf(err) != "table_busy" {
		t.Fatalf("T2 busy: %v", err)
	}
	if _, err := h.OpenTableOrder(ctx, out.ID, t1.ID, "", tunde); err != nil {
		t.Fatalf("T1 should be free: %v", err)
	}

	// Held, then resumed from another till (another person).
	if _, err := h.HoldOrder(ctx, o.Ref, " "); err == nil {
		t.Fatal("held without a label")
	}
	if o, err = h.HoldOrder(ctx, o.Ref, "Mr Okafor's tab"); err != nil || !o.Held || o.HeldLabel != "Mr Okafor's tab" {
		t.Fatalf("hold: %v %+v", err, o)
	}
	if list, _ := h.OpenOrders(ctx, out.ID); len(list) != 2 || !list[0].Held {
		t.Fatalf("open orders: %+v", list)
	}
	if o, err = h.ResumeOrder(ctx, o.Ref); err != nil || o.Held || o.HeldLabel != "" {
		t.Fatalf("resume: %v %+v", err, o)
	}
	if _, err := h.ResumeOrder(ctx, o.Ref); err == nil {
		t.Fatal("resumed an order that wasn't held")
	}
	o = add(t, h, o.Ref, rice, 1)
	if o, err = h.PayOrder(ctx, o.Ref, "cash", Actor{ID: 2, Name: "Amaka"}); err != nil || o.TotalKobo != 10_500_00 {
		t.Fatalf("pay: %v %+v", err, o)
	}
	if tables, _ = h.ListTables(ctx, out.ID); tables[1].OrderRef != "" {
		t.Fatal("T2 still busy after paying")
	}
	if len(o.Payments) != 1 || o.Payments[0] != (OrderPayment{ID: o.Payments[0].ID, Method: "cash", AmountKobo: 10_500_00,
		StaffName: "Amaka", CreatedAt: "2026-12-12T09:20:00Z"}) {
		t.Fatalf("payment row: %+v", o.Payments)
	}
}

// T22: a discount by rate rounds half up, a fixed one can't exceed the bill,
// the total never goes below ₦0, and it is audited and reported.
func TestPosDiscount(t *testing.T) {
	ctx := context.Background()
	h, _, out, tunde := posSetup(t)
	fish := item(t, h, out.ID, "Grilled fish", 12_345_00)
	o, _ := h.OpenOrder(ctx, out.ID, "T3", tunde)
	add(t, h, o.Ref, fish, 1)

	for _, bad := range []struct {
		amount int64
		bp     int
		reason string
	}{{-1, 0, "x"}, {100, 500, "x"}, {0, 10001, "x"}, {0, 500, " "}} {
		if _, err := h.DiscountOrder(ctx, o.Ref, bad.amount, bad.bp, bad.reason, tunde); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	if _, err := h.DiscountOrder(ctx, o.Ref, 20_000_00, 0, "Regular", tunde); CodeOf(err) != "too_much" {
		t.Fatalf("discount above the bill: %v", err)
	}
	// 12.5% of ₦12,345.00 is ₦1,543.125: half a kobo rounds up to ₦1,543.13.
	o, err := h.DiscountOrder(ctx, o.Ref, 0, 1250, "Birthday", tunde)
	if err != nil {
		t.Fatal(err)
	}
	if o.SubtotalKobo != 1_234_500 || o.DiscountKobo != 154_313 || o.TotalKobo != 1_080_187 || o.DiscountReason != "Birthday" || o.DiscountBy != "Tunde" {
		t.Fatalf("12.5%%: %+v", o)
	}
	// A fixed ₦10,000, then the fish is voided: the total stops at ₦0.
	if o, err = h.DiscountOrder(ctx, o.Ref, 10_000_00, 0, "Complaint", tunde); err != nil || o.TotalKobo != 2_345_00 {
		t.Fatalf("fixed: %v %+v", err, o)
	}
	if a, _ := h.ListAudit(ctx, 3); a[0].Action != "pos_discount" || a[0].Details != "₦10,000: Complaint" || a[1].Details != "12.5% (₦1,543.13): Birthday" {
		t.Fatalf("audit: %+v", a[:2])
	}
	if o, err = h.VoidOrderLine(ctx, o.Ref, o.Lines[0].ID, tunde); err != nil || o.TotalKobo != 0 || o.DiscountKobo != 0 {
		t.Fatalf("after voiding: %v %+v", err, o)
	}
	add(t, h, o.Ref, fish, 1)
	if o, err = h.DiscountOrder(ctx, o.Ref, 0, 0, "", tunde); err != nil || o.TotalKobo != 12_345_00 || o.DiscountReason != "" {
		t.Fatalf("removed: %v %+v", err, o)
	}
	o, _ = h.DiscountOrder(ctx, o.Ref, 345_00, 0, "Round down", tunde)
	if o, err = h.PayOrder(ctx, o.Ref, "pos", tunde); err != nil || o.TotalKobo != 12_000_00 || o.Payments[0].AmountKobo != 12_000_00 {
		t.Fatalf("paid: %v %+v", err, o)
	}
	r, _ := h.Sales(ctx, "2026-12-12", "2026-12-13")
	if r.TotalKobo != 12_000_00 || r.DiscountKobo != 345_00 {
		t.Fatalf("sales report: %+v", r)
	}
}

// T22: split by amount (equal parts, kobo left over on the last; two
// methods; one part to a room) and by items, with order_payments rows.
func TestPosSplitBills(t *testing.T) {
	ctx := context.Background()
	h, c, out, tunde := posSetup(t)
	seed(t, h, "101")
	rooms, _ := h.ListRooms(ctx)
	beer := item(t, h, out.ID, "Star", 1_000_00)
	suya := item(t, h, out.ID, "Suya", 2_500_00)

	// ₦10,000 in three equal parts: ₦3,333.33, ₦3,333.33 and ₦3,333.34.
	o, _ := h.OpenOrder(ctx, out.ID, "T1", tunde)
	add(t, h, o.Ref, beer, 10)
	if _, err := h.PaySplit(ctx, o.Ref, []SplitPart{{Method: "cash"}}, tunde); err == nil {
		t.Fatal("a split into one part")
	}
	o, err := h.PaySplit(ctx, o.Ref, []SplitPart{{Method: "cash"}, {Method: "pos"}, {Method: "cash"}}, tunde)
	if err != nil {
		t.Fatal(err)
	}
	var got []int64
	for _, p := range o.Payments {
		got = append(got, p.AmountKobo)
	}
	if o.Status != "paid" || o.Method != "split" || !reflect.DeepEqual(got, []int64{333_333, 333_333, 333_334}) {
		t.Fatalf("equal parts: %+v", o)
	}
	if _, err := h.PaySplit(ctx, o.Ref, []SplitPart{{Method: "cash"}, {Method: "pos"}}, tunde); CodeOf(err) != "bad_state" {
		t.Fatalf("paid twice: %v", err)
	}

	// ₦8,500 paid ₦5,000 cash and ₦3,500 by card; wrong totals refused.
	o2, _ := h.OpenOrder(ctx, out.ID, "T2", tunde)
	add(t, h, o2.Ref, beer, 6)
	add(t, h, o2.Ref, suya, 1)
	if _, err := h.PaySplit(ctx, o2.Ref, []SplitPart{{AmountKobo: 5_000_00, Method: "cash"}, {AmountKobo: 3_000_00, Method: "pos"}}, tunde); CodeOf(err) != "wrong_total" {
		t.Fatalf("parts short of the bill: %v", err)
	}
	if _, err := h.PaySplit(ctx, o2.Ref, []SplitPart{{AmountKobo: 5_000_00, Method: "cash"}, {AmountKobo: 3_500_00, Method: "paystack"}}, tunde); err == nil {
		t.Fatal("paystack accepted at the till")
	}
	c.advance(time.Hour)
	o2, err = h.PaySplit(ctx, o2.Ref, []SplitPart{{AmountKobo: 5_000_00, Method: "cash"}, {AmountKobo: 3_500_00, Method: "pos"}}, Actor{ID: 2, Name: "Amaka"})
	if err != nil {
		t.Fatal(err)
	}
	want := []OrderPayment{
		{ID: o2.Payments[0].ID, Method: "cash", AmountKobo: 5_000_00, StaffName: "Amaka", CreatedAt: "2026-12-12T10:00:00Z"},
		{ID: o2.Payments[1].ID, Method: "pos", AmountKobo: 3_500_00, StaffName: "Amaka", CreatedAt: "2026-12-12T10:00:00Z"},
	}
	if !reflect.DeepEqual(o2.Payments, want) || o2.ChargedKobo != 0 {
		t.Fatalf("two methods: %+v", o2.Payments)
	}

	// Part to a room: the bill line keeps the order's ORD- reference.
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-13", Guest: guest, CheckInNow: true})
	if err != nil {
		t.Fatal(err)
	}
	o3, _ := h.OpenOrder(ctx, out.ID, "T3", tunde)
	add(t, h, o3.Ref, suya, 2)
	if _, err := h.PaySplit(ctx, o3.Ref, []SplitPart{{AmountKobo: 1_000_00, BookingRef: b.Ref}, {AmountKobo: 4_000_00, BookingRef: b.Ref}}, tunde); err == nil {
		t.Fatal("two room parts")
	}
	o3, err = h.PaySplit(ctx, o3.Ref, []SplitPart{{AmountKobo: 2_000_00, Method: "transfer"}, {AmountKobo: 3_000_00, BookingRef: b.Ref}}, tunde)
	if err != nil || o3.ChargedKobo != 3_000_00 || o3.BookingRef != b.Ref || len(o3.Payments) != 1 || o3.Payments[0].AmountKobo != 2_000_00 {
		t.Fatalf("part to a room: %v %+v", err, o3)
	}
	f, _ := h.Folio(ctx, b.Ref)
	last := f.Lines[len(f.Lines)-1]
	if last.Reference != o3.Ref || last.AmountKobo != 3_000_00 || last.Description != "Restaurant: 2× Suya (part of a bill of ₦5,000)" {
		t.Fatalf("bill line: %+v", last)
	}

	// By items: one of two beers and nothing else moves to a new bill.
	o4, _ := h.OpenOrder(ctx, out.ID, "T4", tunde)
	add(t, h, o4.Ref, beer, 2)
	o4 = add(t, h, o4.Ref, suya, 1)
	if _, err := h.SplitOrderItems(ctx, o4.Ref, []LineMove{{LineID: o4.Lines[0].ID}, {LineID: o4.Lines[1].ID}}, tunde); err == nil {
		t.Fatal("moved everything")
	}
	if _, err := h.SplitOrderItems(ctx, o4.Ref, []LineMove{{LineID: o4.Lines[0].ID, Qty: 3}}, tunde); err == nil {
		t.Fatal("moved more than was there")
	}
	part, err := h.SplitOrderItems(ctx, o4.Ref, []LineMove{{LineID: o4.Lines[0].ID, Qty: 1}}, tunde)
	if err != nil || part.Label != "T4 (split)" || part.TotalKobo != 1_000_00 || len(part.Lines) != 1 || part.Lines[0].Qty != 1 {
		t.Fatalf("new bill: %v %+v", err, part)
	}
	if o4, _ = h.GetOrder(ctx, o4.Ref); o4.TotalKobo != 3_500_00 || o4.Lines[0].Qty != 1 {
		t.Fatalf("what's left: %+v", o4)
	}
	h.PayOrder(ctx, part.Ref, "cash", tunde)
	h.PayOrder(ctx, o4.Ref, "transfer", tunde)
	o5, _ := h.OpenOrder(ctx, out.ID, "T5", tunde)
	o5 = add(t, h, o5.Ref, beer, 2)
	h.DiscountOrder(ctx, o5.Ref, 100_00, 0, "x", tunde)
	if _, err := h.SplitOrderItems(ctx, o5.Ref, []LineMove{{LineID: o5.Lines[0].ID, Qty: 1}}, tunde); err == nil {
		t.Fatal("split a discounted bill by items")
	}

	// Reports count each method once per payment.
	rep, _ := h.Report(ctx, "2026-12-12", "2026-12-13")
	if rep.Payments["cash"] != 666_667+5_000_00+1_000_00 || rep.Payments["pos"] != 333_333+3_500_00 || rep.Payments["transfer"] != 2_000_00+3_500_00 {
		t.Fatalf("payments by method: %v", rep.Payments)
	}
	sales, _ := h.Sales(ctx, "2026-12-12", "2026-12-13")
	if sales.TotalKobo != 10_000_00+8_500_00+5_000_00+4_500_00 || sales.ChargedKobo != 3_000_00 || sales.PaidKobo != sales.TotalKobo-3_000_00 {
		t.Fatalf("sales: %+v", sales)
	}
	room := false
	for _, m := range sales.ByMethod {
		if m.Name == "room" && m.Kobo == 3_000_00 && m.Orders == 1 {
			room = true
		}
	}
	if !room {
		t.Fatalf("by method: %+v", sales.ByMethod)
	}
}

// T22: shop and minibar items take stock off in the same write, are refused
// at zero unless the hotel allows it, and count as bar and restaurant sales
// for a tax included in bar prices.
func TestPosShopSales(t *testing.T) {
	ctx := context.Background()
	h, _, _, tunde := posSetup(t)
	if _, err := h.SaveTax(ctx, Tax{Name: "VAT", RateBP: 750, AppliesTo: "all", InBarPrices: true, Active: true}); err != nil {
		t.Fatal(err)
	}
	shop, _ := h.SaveOutlet(ctx, Outlet{Name: "Shop", Active: true})
	water, _ := h.SaveStockItem(ctx, StockItem{Name: "Water 75cl", Unit: "bottle", Active: true})
	h.MoveStock(ctx, water.ID, "receive", 2, "", tunde)
	if _, err := h.SaveMenuItem(ctx, MenuItem{OutletID: shop.ID, Name: "Toothbrush", PriceKobo: 500_00, Shop: true, Active: true}); err == nil {
		t.Fatal("a shop item without stock")
	}
	sw, err := h.SaveMenuItem(ctx, MenuItem{OutletID: shop.ID, Name: "Water", PriceKobo: 5_375_00, StockItemID: &water.ID, Shop: true, Active: true})
	if err != nil {
		t.Fatal(err)
	}
	o, _ := h.OpenOrder(ctx, shop.ID, "", tunde)
	add(t, h, o.Ref, sw, 2)
	if onHand(t, h, water.ID) != 0 {
		t.Fatalf("stock after selling 2: %v", onHand(t, h, water.ID))
	}
	if _, err := h.AddToOrder(ctx, o.Ref, sw.ID, 1, "", tunde); CodeOf(err) != "out_of_stock" || err.Error() != "Water is out of stock" {
		t.Fatalf("selling past zero: %v", err)
	}
	if onHand(t, h, water.ID) != 0 {
		t.Fatal("a refused sale moved stock")
	}
	if _, err := h.PayOrder(ctx, o.Ref, "cash", tunde); err != nil {
		t.Fatal(err)
	}
	// ₦10,750 of shop sales has ₦750 of VAT inside.
	r, _ := h.Taxes(ctx, "2026-12-12", "2026-12-13")
	if r.BarTaxKobo != 750_00 || len(r.Bar) != 1 || r.Bar[0].SalesKobo != 10_750_00 {
		t.Fatalf("tax report: %+v", r.Bar)
	}
	// The hotel allows selling into negative stock.
	if err := h.SetPosSettings(ctx, PosSettings{AllowNegativeStock: true}); err != nil {
		t.Fatal(err)
	}
	o2, _ := h.OpenOrder(ctx, shop.ID, "", tunde)
	add(t, h, o2.Ref, sw, 1)
	if onHand(t, h, water.ID) != -1 {
		t.Fatalf("stock: %v", onHand(t, h, water.ID))
	}
	// Bar drinks linked to stock (not shop items) still sell as before.
	h.SetPosSettings(ctx, PosSettings{})
	bar, _ := h.SaveOutlet(ctx, Outlet{Name: "Bar", Active: true})
	beerStock, _ := h.SaveStockItem(ctx, StockItem{Name: "Star", Unit: "bottle", Active: true})
	beer, _ := h.SaveMenuItem(ctx, MenuItem{OutletID: bar.ID, Name: "Star", PriceKobo: 1_000_00, StockItemID: &beerStock.ID, Active: true})
	o3, _ := h.OpenOrder(ctx, bar.ID, "", tunde)
	if _, err := h.AddToOrder(ctx, o3.Ref, beer.ID, 1, "", tunde); err != nil {
		t.Fatalf("bar drink with no stock counted: %v", err)
	}
}

// T22: menu categories, renaming them on their items, and the old text
// category still working.
func TestMenuCategories(t *testing.T) {
	ctx := context.Background()
	h, _, out, _ := posSetup(t)
	bar, _ := h.SaveOutlet(ctx, Outlet{Name: "Bar", Active: true})
	drinks, err := h.SaveMenuCategory(ctx, MenuCategory{OutletID: out.ID, Name: "Drinks", Sort: 2, Active: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.SaveMenuCategory(ctx, MenuCategory{OutletID: out.ID, Name: "drinks", Active: true}); err == nil {
		t.Fatal("two categories called Drinks")
	}
	coke, err := h.SaveMenuItem(ctx, MenuItem{OutletID: out.ID, Name: "Coke", PriceKobo: 500_00, CategoryID: &drinks.ID, Active: true})
	if err != nil || coke.Category != "Drinks" {
		t.Fatalf("by id: %v %+v", err, coke)
	}
	if _, err := h.SaveMenuItem(ctx, MenuItem{OutletID: bar.ID, Name: "Fanta", CategoryID: &drinks.ID, Active: true}); err == nil {
		t.Fatal("a category of another outlet")
	}
	// The old way, by name: the category is created once.
	rice, _ := h.SaveMenuItem(ctx, MenuItem{OutletID: out.ID, Name: "Rice", Category: "Mains", PriceKobo: 3_000_00, Active: true})
	beans, _ := h.SaveMenuItem(ctx, MenuItem{OutletID: out.ID, Name: "Beans", Category: "mains", PriceKobo: 2_000_00, Active: true})
	if rice.CategoryID == nil || beans.CategoryID == nil || *rice.CategoryID != *beans.CategoryID {
		t.Fatalf("by name: %+v %+v", rice, beans)
	}
	cats, _ := h.ListMenuCategories(ctx, out.ID)
	if len(cats) != 2 || cats[0].Name != "Mains" || cats[1].Name != "Drinks" {
		t.Fatalf("categories in order: %+v", cats)
	}
	drinks.Name = "Soft drinks"
	if _, err := h.SaveMenuCategory(ctx, drinks); err != nil {
		t.Fatal(err)
	}
	menu, _ := h.ListMenu(ctx, out.ID, true)
	if menu[len(menu)-1].Name != "Coke" || menu[len(menu)-1].Category != "Soft drinks" {
		t.Fatalf("renamed on the item, Mains first: %+v", menu)
	}
}

// Decision 4: a bill closed on a day that has been closed can't be voided,
// split or paid again (day_closed); a new day can't take payments dated in
// a closed one either.
func TestPosClosedDay(t *testing.T) {
	ctx := context.Background()
	h, c, out, tunde := posSetup(t)
	beer := item(t, h, out.ID, "Star", 1_000_00)
	o, _ := h.OpenOrder(ctx, out.ID, "", tunde)
	add(t, h, o.Ref, beer, 2)
	h.PayOrder(ctx, o.Ref, "cash", tunde)
	open, _ := h.OpenOrder(ctx, out.ID, "", tunde)
	add(t, h, open.Ref, beer, 1)
	c.advance(15 * time.Hour) // 01:00 on the 13th
	if _, err := h.CloseDay(ctx, CloseDayRequest{Date: "2026-12-12", By: tunde}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.VoidOrder(ctx, o.Ref, tunde); CodeOf(err) != "day_closed" {
		t.Fatalf("void: %v", err)
	}
	if _, err := h.PaySplit(ctx, o.Ref, []SplitPart{{Method: "cash"}, {Method: "pos"}}, tunde); CodeOf(err) != "day_closed" {
		t.Fatalf("split again: %v", err)
	}
	if _, err := h.PayOrder(ctx, o.Ref, "pos", tunde); CodeOf(err) != "day_closed" {
		t.Fatalf("pay again: %v", err)
	}
	// A bill left open over the close is paid today, as normal.
	if p, err := h.PayOrder(ctx, open.Ref, "cash", tunde); err != nil || p.Payments[0].CreatedAt != "2026-12-13T00:00:00Z" {
		t.Fatalf("open bill paid the next day: %v", err)
	}
	// With the clock wrong (back on the closed day), nothing is paid.
	c.advance(-2 * time.Hour)
	late, _ := h.OpenOrder(ctx, out.ID, "", tunde)
	add(t, h, late.Ref, beer, 1)
	if _, err := h.PaySplit(ctx, late.Ref, []SplitPart{{Method: "cash"}, {Method: "pos"}}, tunde); CodeOf(err) != "day_closed" {
		t.Fatalf("split on a closed day: %v", err)
	}
}

// Rule 4: tables, categories, discounts, held orders and payments reach the
// VPS copy and come back in a restore.
func TestPosExtrasReplicate(t *testing.T) {
	ctx := context.Background()
	h, c, out, tunde := posSetup(t)
	seed(t, h, "101")
	cat, _ := h.SaveMenuCategory(ctx, MenuCategory{OutletID: out.ID, Name: "Food", Active: true})
	fish, _ := h.SaveMenuItem(ctx, MenuItem{OutletID: out.ID, Name: "Fish", PriceKobo: 6_000_00, CategoryID: &cat.ID, Active: true})
	tbl, _ := h.SaveTable(ctx, Table{OutletID: out.ID, Name: "T1", Active: true})
	o, _ := h.OpenTableOrder(ctx, out.ID, tbl.ID, "", tunde)
	add(t, h, o.Ref, fish, 2)
	h.DiscountOrder(ctx, o.Ref, 0, 1000, "Regular", tunde)
	h.PaySplit(ctx, o.Ref, []SplitPart{{Method: "cash"}, {Method: "pos"}}, tunde)
	held, _ := h.OpenOrder(ctx, out.ID, "", tunde)
	add(t, h, held.Ref, fish, 1)
	h.HoldOrder(ctx, held.Ref, "Tab")

	vps := newTestHotel(t, c)
	changes, _ := h.ChangesAfter(ctx, 0, 100000)
	if _, err := vps.ApplyChanges(ctx, changes); err != nil {
		t.Fatal(err)
	}
	rows, seq, err := vps.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pc := newTestHotel(t, c)
	if err := pc.Restore(ctx, rows, seq); err != nil {
		t.Fatal(err)
	}
	for name, other := range map[string]*Hotel{"VPS copy": vps, "restored PC": pc} {
		for _, ref := range []string{o.Ref, held.Ref} {
			a, _ := h.GetOrder(ctx, ref)
			b, err := other.GetOrder(ctx, ref)
			if err != nil || !reflect.DeepEqual(a, b) {
				t.Fatalf("%s: order %s differs:\n%+v\n%+v", name, ref, a, b)
			}
		}
		t1, _ := h.ListTables(ctx, 0)
		t2, _ := other.ListTables(ctx, 0)
		c1, _ := h.ListMenuCategories(ctx, 0)
		c2, _ := other.ListMenuCategories(ctx, 0)
		m1, _ := h.ListMenu(ctx, 0, false)
		m2, _ := other.ListMenu(ctx, 0, false)
		if !reflect.DeepEqual(t1, t2) || !reflect.DeepEqual(c1, c2) || !reflect.DeepEqual(m1, m2) {
			t.Fatalf("%s differs", name)
		}
	}
}

// Migration 0025 (POS extras) on a hotel with sales already: a payment row for every
// paid order (by its method, total, person and time), charged orders marked
// as on a room bill, text categories turned into categories, and all of it
// written to the change log once so the VPS copy gets the same rows.
func TestPosExtrasMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hotel.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	before := fstest.MapFS{}
	all, _ := fs.Sub(migrationsFS, "migrations")
	names, _ := fs.Glob(all, "*.sql")
	for _, n := range names {
		if n < "0025" {
			b, _ := fs.ReadFile(all, n)
			before[n] = &fstest.MapFile{Data: b}
		}
	}
	if err := store.Migrate(db, before); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO outlets (id, name, active, updated_at) VALUES (1, 'Bar', 1, '2026-12-01T00:00:00Z')`,
		`INSERT INTO menu_items (id, outlet_id, name, category, price_kobo, active, updated_at) VALUES
			(1, 1, 'Star', 'Beer', 100000, 1, 'x'), (2, 1, 'Gulder', 'Beer', 100000, 1, 'x'), (3, 1, 'Coke', 'Soft', 50000, 1, 'x'),
			(4, 1, 'Nuts', '', 30000, 1, 'x')`,
		`INSERT INTO orders (id, ref, outlet_id, status, total_kobo, method, staff_id, staff_name, created_at, closed_at, updated_at) VALUES
			(1, 'ORD-A', 1, 'paid', 250000, 'cash', 3, 'Tunde', 'x', '2026-12-01T20:00:00Z', 'x'),
			(2, 'ORD-B', 1, 'paid', 100000, 'pos', 4, 'Amaka', 'x', '2026-12-01T21:00:00Z', 'x'),
			(3, 'ORD-C', 1, 'charged', 50000, '', 3, 'Tunde', 'x', '2026-12-01T22:00:00Z', 'x'),
			(4, 'ORD-D', 1, 'open', 30000, '', 3, 'Tunde', 'x', '', 'x'),
			(5, 'ORD-E', 1, 'void', 0, '', 3, 'Tunde', 'x', '2026-12-01T23:00:00Z', 'x')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	ctx := context.Background()
	h, err := Open(path) // runs 0025 and logs what it filled in
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	a, _ := h.GetOrder(ctx, "ORD-A")
	b, _ := h.GetOrder(ctx, "ORD-B")
	c, _ := h.GetOrder(ctx, "ORD-C")
	d, _ := h.GetOrder(ctx, "ORD-D")
	if len(a.Payments) != 1 || a.Payments[0] != (OrderPayment{ID: a.Payments[0].ID, Method: "cash", AmountKobo: 250000, StaffName: "Tunde",
		CreatedAt: "2026-12-01T20:00:00Z"}) || len(b.Payments) != 1 || b.Payments[0].Method != "pos" {
		t.Fatalf("payments: %+v %+v", a.Payments, b.Payments)
	}
	if len(c.Payments) != 0 || c.ChargedKobo != 50000 || c.SubtotalKobo != 50000 || len(d.Payments) != 0 || d.SubtotalKobo != 30000 {
		t.Fatalf("charged and open: %+v %+v", c, d)
	}
	cats, _ := h.ListMenuCategories(ctx, 1)
	menu, _ := h.ListMenu(ctx, 1, false)
	if len(cats) != 2 || cats[0].Name != "Beer" || cats[1].Name != "Soft" {
		t.Fatalf("categories: %+v", cats)
	}
	for _, m := range menu {
		if (m.CategoryID == nil) != (m.Name == "Nuts") {
			t.Fatalf("category link: %+v", m)
		}
	}
	// The same day's money as before the upgrade.
	r, _ := h.Report(ctx, "2026-12-01", "2026-12-02")
	if r.Payments["cash"] != 250000 || r.Payments["pos"] != 100000 || r.PosSalesKobo != 400000 {
		t.Fatalf("report: %v %d", r.Payments, r.PosSalesKobo)
	}
	// Logged once: a VPS copy built from the change log has the same rows,
	// and opening again logs nothing more.
	changes, _ := h.ChangesAfter(ctx, 0, 1000)
	vps := newTestHotel(t, &clock{t: time.Now()})
	vps.db.Exec(`INSERT INTO outlets (id, name, active, updated_at) VALUES (1, 'Bar', 1, 'x')`)
	for _, q := range []string{`INSERT INTO menu_items (id, outlet_id, name, category, price_kobo, active, updated_at) VALUES
		(1, 1, 'Star', 'Beer', 100000, 1, 'x'), (2, 1, 'Gulder', 'Beer', 100000, 1, 'x'), (3, 1, 'Coke', 'Soft', 50000, 1, 'x'),
		(4, 1, 'Nuts', '', 30000, 1, 'x')`} {
		vps.db.Exec(q)
	}
	for _, ref := range []string{"ORD-A", "ORD-B", "ORD-C", "ORD-D", "ORD-E"} {
		vps.db.Exec(`INSERT INTO orders (id, ref, outlet_id, status, created_at, updated_at) SELECT ?, ?, 1, 'open', 'x', 'x'`,
			map[string]int{"ORD-A": 1, "ORD-B": 2, "ORD-C": 3, "ORD-D": 4, "ORD-E": 5}[ref], ref)
	}
	if _, err := vps.ApplyChanges(ctx, changes); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"ORD-A", "ORD-C"} {
		x, _ := h.GetOrder(ctx, ref)
		y, _ := vps.GetOrder(ctx, ref)
		if !reflect.DeepEqual(x.Payments, y.Payments) || x.ChargedKobo != y.ChargedKobo {
			t.Fatalf("VPS copy of %s: %+v / %+v", ref, x, y)
		}
	}
	h.Close()
	h2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()
	again, _ := h2.ChangesAfter(ctx, 0, 1000)
	if len(again) != len(changes) {
		t.Fatalf("logged again: %d then %d", len(changes), len(again))
	}
}
