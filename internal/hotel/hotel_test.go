package hotel

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"hms/internal/auth"
)

func init() { auth.Iterations = 1000 }

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }
func newTestHotel(t *testing.T, c *clock) *Hotel {
	t.Helper()
	h, err := Open(filepath.Join(t.TempDir(), "hotel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	h.Now = c.now
	return h
}

// seed creates a "Standard" type at ₦25,000 with the given room numbers.
func seed(t *testing.T, h *Hotel, rooms ...string) RoomType {
	t.Helper()
	ctx := context.Background()
	rt, err := h.SaveRoomType(ctx, RoomType{Name: "Standard", RateKobo: 25_000_00, SellOnline: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range rooms {
		if _, err := h.SaveRoom(ctx, Room{Number: n, RoomTypeID: rt.ID, Active: true}); err != nil {
			t.Fatal(err)
		}
	}
	return rt
}

var guest = Guest{Name: "Ada Obi", Phone: "+2348000000000"}

func TestHoldConfirmAndSoldOut(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	rt := seed(t, h, "101")

	req := HoldRequest{RequestID: "r1", RoomTypeID: rt.ID, CheckIn: "2026-12-20", CheckOut: "2026-12-23", Guest: guest}
	b, err := h.Hold(ctx, req, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if b.Status != "hold" || b.TotalKobo != 3*25_000_00 || b.RoomNumber != "101" {
		t.Fatalf("unexpected hold: %+v", b)
	}

	// Same request again (e.g. a retry after a dropped connection): same booking.
	again, err := h.Hold(ctx, req, 15*time.Minute)
	if err != nil || again.Ref != b.Ref {
		t.Fatalf("hold is not idempotent: %v %+v", err, again)
	}

	// Only room is held, so a second guest is told it is sold out.
	req2 := req
	req2.RequestID = "r2"
	if _, err := h.Hold(ctx, req2, 15*time.Minute); !errors.Is(err, ErrSoldOut) {
		t.Fatalf("want sold out, got %v", err)
	}

	got, err := h.Confirm(ctx, b.Ref, "pay_at_hotel", 0)
	if err != nil || got.Status != "confirmed" {
		t.Fatalf("confirm: %v %+v", err, got)
	}
	if _, err := h.Confirm(ctx, b.Ref, "pay_at_hotel", 0); err != nil {
		t.Fatalf("second confirm should be harmless: %v", err)
	}

	// A stay that starts on our check-out day does not clash.
	req3 := req
	req3.RequestID, req3.CheckIn, req3.CheckOut = "r3", "2026-12-23", "2026-12-24"
	if _, err := h.Hold(ctx, req3, 15*time.Minute); err != nil {
		t.Fatalf("back-to-back stay should be allowed: %v", err)
	}
}

func TestHoldExpiryAndLatePayment(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	rt := seed(t, h, "101")

	held, err := h.Hold(ctx, HoldRequest{RequestID: "a", RoomTypeID: rt.ID, CheckIn: "2026-12-20", CheckOut: "2026-12-21", Guest: guest}, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	c.advance(16 * time.Minute)
	if n, err := h.ExpireHolds(ctx); err != nil || n != 1 {
		t.Fatalf("expire: n=%d err=%v", n, err)
	}

	// Payment arrives late but the room is still free: keep the booking.
	b, err := h.Confirm(ctx, held.Ref, "PSK-1", 2500000)
	if err != nil || b.Status != "confirmed" {
		t.Fatalf("late confirm with free room: %v %+v", err, b)
	}

	// Second guest: hold expires, a desk booking takes the room, then payment arrives.
	if _, err := h.Cancel(ctx, b.Ref, ""); err != nil {
		t.Fatal(err)
	}
	held2, err := h.Hold(ctx, HoldRequest{RequestID: "b", RoomTypeID: rt.ID, CheckIn: "2026-12-20", CheckOut: "2026-12-21", Guest: guest}, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	c.advance(16 * time.Minute)
	if _, err := h.ExpireHolds(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: held2.RoomID, CheckIn: "2026-12-20", CheckOut: "2026-12-21", Guest: guest}); err != nil {
		t.Fatal(err)
	}
	lost, err := h.Confirm(ctx, held2.Ref, "PSK-2", 2500000)
	if !errors.Is(err, ErrHoldLost) || lost.CancelReason != "paid_after_expiry" || lost.PaymentRef != "PSK-2" {
		t.Fatalf("want hold lost marked for refund, got %v %+v", err, lost)
	}
}

func TestDeskConflictAndLifecycle(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101")
	rooms, _ := h.ListRooms(ctx)

	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-14", Guest: guest, CheckInNow: true})
	if err != nil || b.Status != "checked_in" {
		t.Fatalf("walk-in: %v %+v", err, b)
	}
	if _, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-13", CheckOut: "2026-12-15", Guest: guest}); !errors.Is(err, ErrConflict) {
		t.Fatalf("want conflict, got %v", err)
	}
	if _, err := h.Cancel(ctx, b.Ref, ""); !errors.Is(err, ErrBadState) {
		t.Fatalf("checked-in booking should not cancel: %v", err)
	}
	if _, err := h.CheckOut(ctx, b.Ref, false); hotelCode(err) != "balance_due" {
		t.Fatalf("unpaid check-out should be refused: %v", err)
	}
	if b, err = h.CheckOut(ctx, b.Ref, true); err != nil || b.Status != "checked_out" {
		t.Fatalf("check-out: %v %+v", err, b)
	}
}

func TestReport(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101", "102")
	rooms, _ := h.ListRooms(ctx)

	// 3 nights at ₦25,000 in room 101, 1 night at ₦30,000 in 102.
	h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-01", CheckOut: "2026-12-04", Guest: guest})
	h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[1].ID, CheckIn: "2026-12-02", CheckOut: "2026-12-03", Guest: guest, RateKobo: 30_000_00})

	s, err := h.Report(ctx, "2026-12-01", "2026-12-05")
	if err != nil {
		t.Fatal(err)
	}
	if s.Rooms != 2 || s.AvailableRoomNights != 8 || s.SoldRoomNights != 4 {
		t.Fatalf("nights: %+v", s)
	}
	if s.RevenueKobo != 105_000_00 || s.OccupancyPct != 50 || s.ADRKobo != 26_250_00 {
		t.Fatalf("money: revenue=%d occ=%v adr=%d", s.RevenueKobo, s.OccupancyPct, s.ADRKobo)
	}
	if s.Daily[1].Sold != 2 || s.Daily[1].OccupancyPct != 100 {
		t.Fatalf("day 2: %+v", s.Daily[1])
	}
}

func TestReplicaMatchesSource(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	src := newTestHotel(t, c)
	dst := newTestHotel(t, c)
	rt := seed(t, src, "101", "102")
	b, _ := src.Hold(ctx, HoldRequest{RequestID: "x", RoomTypeID: rt.ID, CheckIn: "2026-12-20", CheckOut: "2026-12-22", Guest: guest}, time.Hour)
	src.Confirm(ctx, b.Ref, "pay_at_hotel", 0)

	changes, err := src.ChangesAfter(ctx, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	last, err := dst.ApplyChanges(ctx, changes)
	if err != nil {
		t.Fatal(err)
	}
	// Applying the same batch again must change nothing.
	if again, err := dst.ApplyChanges(ctx, changes); err != nil || again != last {
		t.Fatalf("replay: %v %d %d", err, again, last)
	}
	got, err := dst.GetBooking(ctx, b.Ref)
	if err != nil || got.Status != "confirmed" || got.Guest.Name != guest.Name || got.TotalKobo != b.TotalKobo {
		t.Fatalf("replica booking: %v %+v", err, got)
	}
	av, _ := dst.Availability(ctx, "2026-12-20", "2026-12-21", true)
	if len(av) != 1 || av[0].Free != 1 {
		t.Fatalf("replica availability: %+v", av)
	}
}

func TestStaffLogin(t *testing.T) {
	ctx := context.Background()
	h := newTestHotel(t, &clock{time.Now()})
	if _, err := h.CreateStaff(ctx, "Admin", "correct horse", "admin"); err != nil {
		t.Fatal(err)
	}
	if st, err := h.CheckStaff(ctx, "admin", "correct horse"); err != nil || st.Role != "admin" {
		t.Fatalf("login: %v %+v", err, st)
	}
	if _, err := h.CheckStaff(ctx, "admin", "wrong password"); err == nil {
		t.Fatal("wrong password accepted")
	}
}

// 50 guests try to grab 3 rooms at the same moment: exactly 3 must win.
func TestConcurrentHoldsNeverOverbook(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	rt := seed(t, h, "101", "102", "103")

	results := make(chan error, 50)
	for i := range 50 {
		go func() {
			_, err := h.Hold(ctx, HoldRequest{RequestID: fmt.Sprint("req-", i), RoomTypeID: rt.ID,
				CheckIn: "2026-12-24", CheckOut: "2026-12-26", Guest: guest}, 15*time.Minute)
			results <- err
		}()
	}
	won, soldOut := 0, 0
	for range 50 {
		switch err := <-results; {
		case err == nil:
			won++
		case errors.Is(err, ErrSoldOut):
			soldOut++
		default:
			t.Fatal(err)
		}
	}
	if won != 3 || soldOut != 47 {
		t.Fatalf("won=%d soldOut=%d", won, soldOut)
	}
}

func TestFolioCheckoutAndHousekeeping(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101")
	rooms, _ := h.ListRooms(ctx)
	desk := Actor{ID: 1, Name: "Amaka"}

	// Walk-in, 2 nights at ₦25,000, ₦20,000 deposit in cash.
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-14",
		Guest: guest, CheckInNow: true, DepositKobo: 20_000_00, DepositMethod: "cash", By: desk})
	if err != nil {
		t.Fatal(err)
	}
	f, err := h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "charge", Description: "Laundry", AmountKobo: 5_000_00}, desk)
	if err != nil {
		t.Fatal(err)
	}
	if f.BalanceKobo != 35_000_00 || len(f.Lines) != 2 || f.Lines[0].StaffName != "Amaka" {
		t.Fatalf("folio: %+v", f)
	}
	board, _ := h.RoomBoard(ctx)
	if board[0].State != "occupied" || board[0].Current.Ref != b.Ref {
		t.Fatalf("board: %+v", board[0])
	}

	// Cannot check out while money is owed.
	if _, err := h.CheckOut(ctx, b.Ref, false); hotelCode(err) != "balance_due" {
		t.Fatalf("want balance_due, got %v", err)
	}
	f, _ = h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "payment", Method: "pos", AmountKobo: 40_000_00}, desk)
	if f.BalanceKobo != -5_000_00 {
		t.Fatalf("overpaid balance: %d", f.BalanceKobo)
	}
	// Void the wrong POS payment, post the right one.
	f, err = h.VoidFolioLine(ctx, b.Ref, f.Lines[2].ID, "wrong amount", desk)
	if err != nil || f.BalanceKobo != 35_000_00 {
		t.Fatalf("void: %v %d", err, f.BalanceKobo)
	}
	h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "payment", Method: "transfer", AmountKobo: 35_000_00, Reference: "TRF-1"}, desk)
	// The same transfer reference again is ignored.
	f, _ = h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "payment", Method: "transfer", AmountKobo: 35_000_00, Reference: "TRF-1"}, desk)
	if f.BalanceKobo != 0 {
		t.Fatalf("settled balance: %d", f.BalanceKobo)
	}
	if _, err := h.CheckOut(ctx, b.Ref, false); err != nil {
		t.Fatal(err)
	}
	rooms, _ = h.ListRooms(ctx)
	if rooms[0].HKStatus != "dirty" {
		t.Fatalf("room should be dirty after check-out: %s", rooms[0].HKStatus)
	}

	// Out-of-order rooms are not sold.
	if n, err := h.SetHousekeeping(ctx, rooms[0].ID, "out_of_order", "AC broken"); err != nil || n != "101" {
		t.Fatal(n, err)
	}
	av, _ := h.Availability(ctx, "2026-12-20", "2026-12-21", true)
	if av[0].Free != 0 {
		t.Fatalf("out-of-order room offered: %+v", av)
	}

	today, err := h.TodayView(ctx)
	if err != nil || today.PaymentsTodayKobo != 55_000_00 || today.OutOfOrder != 1 {
		t.Fatalf("today: %v %+v", err, today)
	}
	rep, _ := h.Report(ctx, "2026-12-12", "2026-12-14")
	if rep.Payments["cash"] != 20_000_00 || rep.Payments["transfer"] != 35_000_00 || rep.Payments["pos"] != 0 {
		t.Fatalf("payments by method: %+v", rep.Payments)
	}
}

func TestPaidAfterCancelShowsRefund(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	rt := seed(t, h, "101")
	held, _ := h.Hold(ctx, HoldRequest{RequestID: "p", RoomTypeID: rt.ID, CheckIn: "2026-12-20", CheckOut: "2026-12-21", Guest: guest}, time.Hour)
	h.Cancel(ctx, held.Ref, "guest changed mind")
	_, err := h.Confirm(ctx, held.Ref, "PSK-9", 25_000_00)
	if hotelCode(err) != "hold_lost" {
		t.Fatalf("want hold_lost, got %v", err)
	}
	f, _ := h.Folio(ctx, held.Ref)
	if f.BalanceKobo != -25_000_00 {
		t.Fatalf("refund should show as negative balance: %d", f.BalanceKobo)
	}
}

func hotelCode(err error) string {
	if err == nil {
		return ""
	}
	return CodeOf(err)
}

func TestBarKitchenAndStock(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 18, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101")
	rooms, _ := h.ListRooms(ctx)
	barman := Actor{ID: 2, Name: "Emeka"}

	beer, _ := h.SaveStockItem(ctx, StockItem{Name: "Star lager", Unit: "bottle", ReorderLevel: 12, Active: true})
	h.MoveStock(ctx, beer.ID, "receive", 24, "Delivery from distributor", barman)
	bar, _ := h.SaveOutlet(ctx, Outlet{Name: "Bar", Active: true})
	star, _ := h.SaveMenuItem(ctx, MenuItem{OutletID: bar.ID, Name: "Star", Category: "Beer", PriceKobo: 1_000_00, StockItemID: &beer.ID, Active: true})
	soup, _ := h.SaveMenuItem(ctx, MenuItem{OutletID: bar.ID, Name: "Pepper soup", Category: "Food", PriceKobo: 3_500_00, Kitchen: true, Active: true})

	// Table order, paid in cash.
	o, err := h.OpenOrder(ctx, bar.ID, "Table 4", barman)
	if err != nil {
		t.Fatal(err)
	}
	h.AddToOrder(ctx, o.Ref, star.ID, 3, "", barman)
	o, _ = h.AddToOrder(ctx, o.Ref, soup.ID, 1, "extra hot", barman)
	if o.TotalKobo != 6_500_00 || len(o.Lines) != 2 {
		t.Fatalf("order: %+v", o)
	}
	tickets, _ := h.KitchenTickets(ctx)
	if len(tickets) != 1 || len(tickets[0].Lines) != 1 || tickets[0].Lines[0].Note != "extra hot" {
		t.Fatalf("kitchen: %+v", tickets)
	}
	soupLine := tickets[0].Lines[0].ID
	if err := h.SetKitchenStatus(ctx, soupLine, "preparing"); err != nil {
		t.Fatal(err)
	}
	if err := h.SetKitchenStatus(ctx, soupLine, "new"); err == nil {
		t.Fatal("kitchen status went backwards")
	}
	h.SetKitchenStatus(ctx, soupLine, "ready")
	h.SetKitchenStatus(ctx, soupLine, "served")
	if tickets, _ := h.KitchenTickets(ctx); len(tickets) != 0 {
		t.Fatalf("served dish still on kitchen screen: %+v", tickets)
	}
	if _, err := h.PayOrder(ctx, o.Ref, "cash", barman); err != nil {
		t.Fatal(err)
	}
	if _, err := h.AddToOrder(ctx, o.Ref, star.ID, 1, "", barman); hotelCode(err) != "bad_state" {
		t.Fatalf("paid order accepted more items: %v", err)
	}

	// Room guest: two beers, one voided by mistake, rest charged to the room.
	b, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-13", Guest: guest, CheckInNow: true})
	o2, _ := h.OpenOrder(ctx, bar.ID, "Pool", barman)
	o2, _ = h.AddToOrder(ctx, o2.Ref, star.ID, 1, "", barman)
	o2, _ = h.AddToOrder(ctx, o2.Ref, star.ID, 1, "", barman)
	if len(o2.Lines) != 1 || o2.Lines[0].Qty != 2 {
		t.Fatalf("second tap should add to the same line: %+v", o2.Lines)
	}
	o2, _ = h.AddToOrder(ctx, o2.Ref, star.ID, 1, "warm", barman)
	o2, _ = h.VoidOrderLine(ctx, o2.Ref, o2.Lines[1].ID, barman)
	if o2.TotalKobo != 2_000_00 {
		t.Fatalf("after void: %d", o2.TotalKobo)
	}
	if _, err := h.ChargeOrderToRoom(ctx, o2.Ref, b.Ref, barman); err != nil {
		t.Fatal(err)
	}
	f, _ := h.Folio(ctx, b.Ref)
	if f.ChargesKobo != 2_000_00 || f.Lines[0].Description != "Bar: 2× Star" || f.Lines[0].Reference != o2.Ref {
		t.Fatalf("room bill: %+v", f.Lines)
	}

	// Stock: 24 in, 3 + 2 sold (1 voided back) = 19 left.
	list, _ := h.ListStock(ctx)
	if list[0].OnHand != 19 || list[0].Low {
		t.Fatalf("stock: %+v", list[0])
	}
	moves, _ := h.StockMoves(ctx, beer.ID)
	if len(moves) != 6 {
		t.Fatalf("moves: %+v", moves)
	}
	// Count finds 17 bottles: 2 missing are recorded as a count difference.
	it, _ := h.MoveStock(ctx, beer.ID, "issue", 6, "Pool bar", barman)
	it, _ = h.MoveStock(ctx, beer.ID, "count", 11, "Night count", barman)
	if it.OnHand != 11 || !it.Low {
		t.Fatalf("after count: %+v", it)
	}
	moves, _ = h.StockMoves(ctx, beer.ID)
	if moves[0].Kind != "count" || moves[0].Qty != -2 {
		t.Fatalf("count move: %+v", moves[0])
	}

	today, _ := h.TodayView(ctx)
	if today.PaymentsTodayKobo != 6_500_00 || today.PosSalesTodayKobo != 8_500_00 || today.LowStock != 1 {
		t.Fatalf("today: paid %d pos %d low %d", today.PaymentsTodayKobo, today.PosSalesTodayKobo, today.LowStock)
	}
	rep, _ := h.Report(ctx, "2026-12-01", "2027-01-01")
	if rep.PosByOutlet["Bar"] != 8_500_00 || rep.Payments["cash"] != 6_500_00 {
		t.Fatalf("report pos: %+v %+v", rep.PosByOutlet, rep.Payments)
	}

	// A voided whole order returns all its stock.
	o3, _ := h.OpenOrder(ctx, bar.ID, "Table 9", barman)
	h.AddToOrder(ctx, o3.Ref, star.ID, 4, "", barman)
	if o3, err = h.VoidOrder(ctx, o3.Ref, barman); err != nil || o3.Status != "void" {
		t.Fatal(err)
	}
	list, _ = h.ListStock(ctx)
	if list[0].OnHand != 11 {
		t.Fatalf("void order did not return stock: %v", list[0].OnHand)
	}
}

func TestRatesSeasonsAndTaxes(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)} // Saturday
	h := newTestHotel(t, c)
	rt, _ := h.SaveRoomType(ctx, RoomType{Name: "Standard", RateKobo: 25_000_00, WeekendRateKobo: 30_000_00, SellOnline: true})
	h.SaveRoom(ctx, Room{Number: "101", RoomTypeID: rt.ID, Active: true})
	h.SaveRoom(ctx, Room{Number: "102", RoomTypeID: rt.ID, Active: true})

	// Thu, Fri, Sat nights: 25k + 30k + 30k.
	q, err := h.QuoteStay(ctx, rt.ID, "2026-12-17", "2026-12-20")
	if err != nil || q.RoomKobo != 85_000_00 || q.Nights[1].Why != "weekend" {
		t.Fatalf("weekend pricing: %v %+v", err, q)
	}

	// Christmas +20% for everyone, and a fixed ₦50,000 on Christmas night for Standard.
	if _, err := h.SaveSeason(ctx, Season{Name: "Christmas", StartDate: "2026-12-24", EndDate: "2026-12-26", AdjustPct: 20, Active: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SaveSeason(ctx, Season{Name: "Christmas night", StartDate: "2026-12-25", EndDate: "2026-12-25", RoomTypeID: &rt.ID, RateKobo: 50_000_00, Active: true}); err != nil {
		t.Fatal(err)
	}
	// Wed 25k, Thu 25k+20% = 30k, Fri (fixed) 50k, Sat 30k+20% = 36k.
	q, _ = h.QuoteStay(ctx, rt.ID, "2026-12-23", "2026-12-27")
	if q.RoomKobo != 141_000_00 || q.Nights[2].Why != "Christmas night" || q.Nights[3].RateKobo != 36_000_00 {
		t.Fatalf("season pricing: %+v", q.Nights)
	}

	// VAT 7.5% on everything, service charge 10% on rooms.
	h.SaveTax(ctx, Tax{Name: "VAT", RateBP: 750, AppliesTo: "all", Active: true})
	h.SaveTax(ctx, Tax{Name: "Service charge", RateBP: 1000, AppliesTo: "rooms", Active: true})

	av, _ := h.Availability(ctx, "2026-12-17", "2026-12-20", true)
	// 85,000 + VAT 6,375 + service 8,500 = 99,875.
	if av[0].TotalKobo != 85_000_00 || av[0].GrandKobo != 99_875_00 || av[0].AvgNightKobo != 28_333_33 {
		t.Fatalf("availability: %+v", av[0])
	}

	// Online guest pays the grand total; the bill is settled.
	b, err := h.Hold(ctx, HoldRequest{RequestID: "tax-1", RoomTypeID: rt.ID, CheckIn: "2026-12-17", CheckOut: "2026-12-20", Guest: guest}, time.Hour)
	if err != nil || b.TotalKobo != 85_000_00 || b.GrandTotalKobo != 99_875_00 {
		t.Fatalf("hold: %v %+v", err, b)
	}
	if _, err := h.Confirm(ctx, b.Ref, "PSK-T", b.GrandTotalKobo); err != nil {
		t.Fatal(err)
	}
	f, _ := h.Folio(ctx, b.Ref)
	if f.BalanceKobo != 0 || len(f.Taxes) != 2 {
		t.Fatalf("paid bill: balance %d taxes %+v", f.BalanceKobo, f.Taxes)
	}
	// Extras attract VAT but not service charge: +10,000 laundry → +750 VAT.
	h.CheckIn(ctx, b.Ref)
	f, _ = h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "charge", Description: "Laundry", AmountKobo: 10_000_00}, Actor{Name: "desk"})
	if f.BalanceKobo != 10_750_00 || f.TaxKobo != 15_625_00 {
		t.Fatalf("extras tax: balance %d tax %d", f.BalanceKobo, f.TaxKobo)
	}

	// A rate typed at the desk overrides the price list.
	rooms, _ := h.ListRooms(ctx)
	d, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[1].ID, CheckIn: "2026-12-24", CheckOut: "2026-12-26", Guest: guest, RateKobo: 20_000_00})
	if err != nil || d.TotalKobo != 40_000_00 {
		t.Fatalf("desk override: %v %+v", err, d)
	}
	if _, err := h.SaveSeason(ctx, Season{Name: "Bad", StartDate: "2026-12-30", EndDate: "2026-12-01", Active: true}); err == nil {
		t.Fatal("season ending before it starts was accepted")
	}

	// Taxes never change stays that began before them...
	old, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[1].ID, CheckIn: "2026-12-10", CheckOut: "2026-12-11", Guest: guest})
	if f, _ := h.Folio(ctx, old.Ref); f.TaxKobo != 0 {
		t.Fatalf("tax added to an earlier stay: %d", f.TaxKobo)
	}
	// ...and stopping a tax keeps it on bills it already applied to.
	taxes, _ := h.ListTaxes(ctx)
	vat := taxes[0]
	vat.Active = false
	c.advance(10 * 24 * time.Hour) // stopped on 22 Dec
	if _, err := h.SaveTax(ctx, vat); err != nil {
		t.Fatal(err)
	}
	if f, _ := h.Folio(ctx, b.Ref); f.TaxKobo != 15_625_00 {
		t.Fatalf("stopping VAT changed an earlier bill: %d", f.TaxKobo)
	}
	q, _ = h.QuoteStay(ctx, rt.ID, "2026-12-28", "2026-12-29")
	if len(q.Taxes) != 1 || q.Taxes[0].Name != "Service charge" {
		t.Fatalf("after stopping VAT: %+v", q.Taxes)
	}
}

func TestPowerDevicesReplicateWithoutKeys(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	src, dst := newTestHotel(t, c), newTestHotel(t, c)
	seed(t, src, "101")
	rooms, _ := src.ListRooms(ctx)
	if _, err := src.SavePowerDevice(ctx, PowerDevice{Name: "Room 101 AC", RoomID: &rooms[0].ID, DeviceID: "abc",
		LocalKey: "0123456789abcdef", IP: "192.168.1.20", Version: "3.5", Auto: true}); err != nil {
		t.Fatal(err)
	}
	changes, _ := src.ChangesAfter(ctx, 0, 1000)
	if _, err := dst.ApplyChanges(ctx, changes); err != nil {
		t.Fatal(err)
	}
	list, _ := dst.ListPowerDevices(ctx)
	if len(list) != 1 || list[0].HasKey || list[0].RoomNumber != "101" {
		t.Fatalf("replica device: %+v", list)
	}
}

// A busy cashier can have the last connection in the pool. Reading a bill
// must not wait for another connection while still holding the line cursor.
func TestFolioWithOneConnection(t *testing.T) {
	h := newTestHotel(t, &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)})
	seed(t, h, "101")
	rooms, err := h.ListRooms(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := h.CreateDeskBooking(t.Context(), DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-14",
		Guest: guest, CheckInNow: true, DepositKobo: 2000000, DepositMethod: "cash", By: Actor{ID: 1, Name: "Amaka"}})
	if err != nil {
		t.Fatal(err)
	}
	h.db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	f, err := h.Folio(ctx, b.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Lines) != 1 || f.Lines[0].Locked || f.BalanceKobo != 3000000 {
		t.Fatalf("unexpected bill: %+v", f)
	}
}
