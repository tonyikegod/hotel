package hotel

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestChangeStay(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)} // Sat 12 Dec, 10:00 in Lagos
	h := newTestHotel(t, c)
	seed(t, h, "101", "102", "103") // Standard, ₦25,000 a night
	deluxe, _ := h.SaveRoomType(ctx, RoomType{Name: "Deluxe", RateKobo: 40_000_00})
	h.SaveRoom(ctx, Room{Number: "201", RoomTypeID: deluxe.ID, Active: true})
	rooms := map[string]int64{}
	list, _ := h.ListRooms(ctx)
	for _, r := range list {
		rooms[r.Number] = r.ID
	}
	var mu sync.Mutex
	var events []string
	h.OnRoomEvent = func(id int64, ev string) {
		mu.Lock()
		defer mu.Unlock()
		for n, rid := range rooms {
			if rid == id {
				events = append(events, n+" "+ev)
			}
		}
	}
	by := Actor{ID: 1, Name: "Amaka"}
	total := func(ref string) int64 { b, _ := h.GetBooking(ctx, ref); return b.TotalKobo }

	// A booking at a special desk rate of ₦20,000: 2 nights = ₦40,000.
	a, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms["101"], CheckIn: "2026-12-14", CheckOut: "2026-12-16", Guest: guest, RateKobo: 20_000_00})

	// Preview first: nothing is saved.
	pv, err := h.ChangeStay(ctx, a.Ref, StayChangeRequest{CheckOut: "2026-12-18", By: by}, true)
	if err != nil || pv.NewTotalKobo != 90_000_00 || pv.OldTotalKobo != 40_000_00 {
		t.Fatalf("preview: %v %+v", err, pv)
	}
	if b, _ := h.GetBooking(ctx, a.Ref); b.CheckOut != "2026-12-16" || b.TotalKobo != 40_000_00 {
		t.Fatalf("preview changed the booking: %+v", b)
	}
	// Extend, keeping prices: the 2 nights stay at ₦20,000, the 2 added nights
	// come from the price list (₦25,000).
	ch, err := h.ChangeStay(ctx, a.Ref, StayChangeRequest{CheckOut: "2026-12-18", Reason: "staying longer", By: by}, false)
	if err != nil || ch.NewTotalKobo != 90_000_00 || total(a.Ref) != 90_000_00 {
		t.Fatalf("extend: %v %+v", err, ch)
	}
	// Shorten by one night: it comes off at the average (₦90,000 / 4).
	if ch, err = h.ChangeStay(ctx, a.Ref, StayChangeRequest{CheckOut: "2026-12-17", By: by}, false); err != nil || ch.NewTotalKobo != 67_500_00 {
		t.Fatalf("shorten: %v %+v", err, ch)
	}
	// Arrive a day earlier (not yet arrived): one more night from the list.
	if ch, err = h.ChangeStay(ctx, a.Ref, StayChangeRequest{CheckIn: "2026-12-13", By: by}, false); err != nil || ch.NewTotalKobo != 92_500_00 {
		t.Fatalf("earlier arrival: %v %+v", err, ch)
	}
	if _, err := h.ChangeStay(ctx, a.Ref, StayChangeRequest{CheckIn: "2026-12-11", By: by}, false); CodeOf(err) != "invalid" {
		t.Fatalf("arrival in the past accepted: %v", err)
	}

	// Rule 3: a room that is taken cannot be moved into or extended over.
	other, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms["102"], CheckIn: "2026-12-16", CheckOut: "2026-12-18", Guest: guest})
	if _, err := h.ChangeStay(ctx, a.Ref, StayChangeRequest{RoomID: rooms["102"], By: by}, false); CodeOf(err) != "conflict" {
		t.Fatalf("moved into a booked room: %v", err)
	}
	if _, err := h.ChangeStay(ctx, other.Ref, StayChangeRequest{CheckIn: "2026-12-15", RoomID: rooms["101"], By: by}, false); CodeOf(err) != "conflict" {
		t.Fatalf("moved over another stay: %v", err)
	}
	if total(other.Ref) != 50_000_00 {
		t.Fatalf("a refused change altered the booking: %d", total(other.Ref))
	}
	// Special rate for every night, and the full price list.
	if ch, _ = h.ChangeStay(ctx, a.Ref, StayChangeRequest{Pricing: "rate", RateKobo: 18_000_00, By: by}, false); ch.NewTotalKobo != 72_000_00 {
		t.Fatalf("rate: %+v", ch)
	}
	if _, err := h.ChangeStay(ctx, a.Ref, StayChangeRequest{Pricing: "rate", By: by}, false); CodeOf(err) != "invalid" {
		t.Fatalf("rate without amount: %v", err)
	}
	if _, err := h.ChangeStay(ctx, a.Ref, StayChangeRequest{By: by}, false); CodeOf(err) != "invalid" {
		t.Fatalf("nothing to change accepted: %v", err)
	}

	// In-house guest, arrived on the 10th, moves to a Deluxe room today.
	// Another guest had that room until today: past nights don't count.
	g, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms["103"], CheckIn: "2026-12-10", CheckOut: "2026-12-14", Guest: guest, CheckInNow: true})
	prev, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms["201"], CheckIn: "2026-12-10", CheckOut: "2026-12-12", Guest: guest, CheckInNow: true})
	h.CheckOut(ctx, prev.Ref, true)
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	events = nil
	mu.Unlock()
	if _, err := h.ChangeStay(ctx, g.Ref, StayChangeRequest{CheckIn: "2026-12-11", By: by}, false); CodeOf(err) != "invalid" {
		t.Fatalf("in-house arrival date changed: %v", err)
	}
	if _, err := h.ChangeStay(ctx, g.Ref, StayChangeRequest{CheckOut: "2026-12-11", By: by}, false); CodeOf(err) != "invalid" {
		t.Fatalf("departure in the past accepted: %v", err)
	}
	if _, err := h.SetHousekeeping(ctx, rooms["201"], "clean", ""); err != nil { // cleaned since the last guest (T102)
		t.Fatal(err)
	}
	ch, err = h.ChangeStay(ctx, g.Ref, StayChangeRequest{RoomID: rooms["201"], Reason: "air conditioning broken", By: by}, false)
	if err != nil || ch.NewTotalKobo != 100_000_00 || ch.OldRoom != "103" || ch.NewRoom != "201" {
		t.Fatalf("room move keeping the price: %v %+v", err, ch)
	}
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	got := strings.Join(events, ", ")
	mu.Unlock()
	if got != "103 check_out, 201 check_in" && got != "201 check_in, 103 check_out" {
		t.Fatalf("power events: %q", got)
	}
	r103, _ := h.ListRooms(ctx)
	for _, r := range r103 {
		if r.Number == "103" && r.HKStatus != "dirty" {
			t.Fatalf("room left behind should need cleaning: %+v", r)
		}
	}
	// Upgrade priced from the list: 4 nights of Deluxe.
	if ch, _ = h.ChangeStay(ctx, g.Ref, StayChangeRequest{Pricing: "list", By: by}, false); ch.NewTotalKobo != 160_000_00 {
		t.Fatalf("upgrade at list price: %+v", ch)
	}

	// Finished or cancelled stays can't change.
	h.Cancel(ctx, other.Ref, "no longer coming")
	if _, err := h.ChangeStay(ctx, other.Ref, StayChangeRequest{CheckOut: "2026-12-19", By: by}, false); CodeOf(err) != "bad_state" {
		t.Fatalf("cancelled booking changed: %v", err)
	}

	// The bill shows the room charge as it is now, and every change.
	f, _ := h.Folio(ctx, a.Ref)
	if f.RoomKobo != 72_000_00 || len(f.Changes) != 4 || f.Changes[0].Reason != "staying longer" ||
		f.Changes[0].OldCheckOut != "2026-12-16" || f.Changes[0].StaffName != "Amaka" {
		t.Fatalf("bill: room %d changes %+v", f.RoomKobo, f.Changes)
	}
	if s := f.Changes[0].Summary(); !strings.Contains(s, "2026-12-14→2026-12-16 now 2026-12-14→2026-12-18") || !strings.Contains(s, "₦40,000 → ₦90,000") {
		t.Fatalf("summary: %s", s)
	}
	// Occupancy and revenue follow the stay as it is now.
	rep, _ := h.Report(ctx, "2026-12-13", "2026-12-17")
	if rep.RevenueKobo < 72_000_00 {
		t.Fatalf("report revenue %d does not include the changed stay", rep.RevenueKobo)
	}

	// The VPS copy has the history too.
	dst := newTestHotel(t, c)
	changes, _ := h.ChangesAfter(ctx, 0, 10000)
	if _, err := dst.ApplyChanges(ctx, changes); err != nil {
		t.Fatal(err)
	}
	if rf, _ := dst.Folio(ctx, a.Ref); len(rf.Changes) != 4 || rf.Changes[3].NewTotalKobo != 72_000_00 {
		t.Fatalf("replica history: %+v", rf.Changes)
	}
}

func TestLateCheckoutAndOverstay(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)} // 10:00 in Lagos
	h := newTestHotel(t, c)
	seed(t, h, "101", "102", "103")
	list, _ := h.ListRooms(ctx)
	by := Actor{Name: "Amaka"}
	due, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: list[0].ID, CheckIn: "2026-12-10", CheckOut: "2026-12-12", Guest: guest, CheckInNow: true})
	late, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: list[1].ID, CheckIn: "2026-12-09", CheckOut: "2026-12-11", Guest: guest, CheckInNow: true})
	future, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: list[2].ID, CheckIn: "2026-12-20", CheckOut: "2026-12-21", Guest: guest})

	// No fee set yet.
	if _, err := h.LateCheckout(ctx, due.Ref, by); CodeOf(err) != "invalid" {
		t.Fatalf("late check-out without a fee: %v", err)
	}
	for _, bad := range []CheckoutRules{{CheckoutTime: "noon"}, {CheckoutTime: "12:00", LateFeeKobo: 1, LateFeePct: 10},
		{CheckoutTime: "12:00", LateFeePct: 150}} {
		if _, err := h.SetCheckoutRules(ctx, bad); CodeOf(err) != "invalid" {
			t.Fatalf("bad rules accepted: %+v", bad)
		}
	}
	if _, err := h.SetCheckoutRules(ctx, CheckoutRules{CheckoutTime: "12:00", LateFeePct: 50}); err != nil {
		t.Fatal(err)
	}
	// Half of one night (₦25,000) = ₦12,500, once only.
	f, err := h.LateCheckout(ctx, due.Ref, by)
	if err != nil || f.ChargesKobo != 12_500_00 || f.Lines[0].Description != "Late check-out (50% of a night)" {
		t.Fatalf("late check-out: %v %+v", err, f)
	}
	if _, err := h.LateCheckout(ctx, due.Ref, by); CodeOf(err) != "conflict" {
		t.Fatalf("late fee twice: %v", err)
	}
	if _, err := h.LateCheckout(ctx, future.Ref, by); CodeOf(err) != "bad_state" {
		t.Fatalf("late fee for a guest not in: %v", err)
	}
	h.SetCheckoutRules(ctx, CheckoutRules{CheckoutTime: "11:00", LateFeeKobo: 5_000_00})
	if f, _ = h.LateCheckout(ctx, late.Ref, by); f.ChargesKobo != 5_000_00 {
		t.Fatalf("fixed fee: %+v", f)
	}

	// At 10:00 only the guest due yesterday is overstaying; after 11:00
	// the one due today is too.
	h.SetCheckoutRules(ctx, CheckoutRules{CheckoutTime: "11:00"})
	today, _ := h.TodayView(ctx)
	if strings.Join(today.Overstays, ",") != late.Ref || today.CheckoutTime != "11:00" {
		t.Fatalf("overstays at 10:00: %v", today.Overstays)
	}
	c.advance(90 * time.Minute) // 11:30
	today, _ = h.TodayView(ctx)
	if len(today.Overstays) != 2 {
		t.Fatalf("overstays at 11:30: %v", today.Overstays)
	}
	// Charging the nights stayed: extend to today, then the overstay is
	// only about the check-out time.
	if _, err := h.ChangeStay(ctx, late.Ref, StayChangeRequest{CheckOut: "2026-12-12", Reason: "overstayed", By: by}, false); err != nil {
		t.Fatal(err)
	}
	if b, _ := h.GetBooking(ctx, late.Ref); b.TotalKobo != 75_000_00 {
		t.Fatalf("overstay night charged: %+v", b)
	}
}

// A guest who has not left by check-out time keeps the room: nobody else is
// checked in there, and nobody is moved in, until they are checked out.
func TestOccupiedRoomBlocksCheckIn(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 15, 0, 0, 0, time.UTC)} // 16:00 in Lagos
	h := newTestHotel(t, c)
	seed(t, h, "101", "102")
	list, _ := h.ListRooms(ctx)
	r101, r102 := list[0].ID, list[1].ID
	stay, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: r101, CheckIn: "2026-12-11", CheckOut: "2026-12-12", Guest: Guest{Name: "Kunle", Phone: "1"}, CheckInNow: true})

	// The room is free for tonight on paper, but Kunle is still in it.
	if _, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: r101, CheckIn: "2026-12-12", CheckOut: "2026-12-13", Guest: guest, CheckInNow: true}); CodeOf(err) != "room_occupied" ||
		!strings.Contains(err.Error(), "Kunle") {
		t.Fatalf("walk-in into an occupied room: %v", err)
	}
	next, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: r101, CheckIn: "2026-12-12", CheckOut: "2026-12-13", Guest: guest})
	if err != nil {
		t.Fatalf("a booking for tonight is fine: %v", err)
	}
	if _, err := h.CheckIn(ctx, next.Ref); CodeOf(err) != "room_occupied" {
		t.Fatalf("check-in into an occupied room: %v", err)
	}
	other, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: r102, CheckIn: "2026-12-12", CheckOut: "2026-12-13", Guest: guest, CheckInNow: true})
	if _, err := h.ChangeStay(ctx, other.Ref, StayChangeRequest{RoomID: r101}, false); CodeOf(err) != "room_occupied" {
		t.Fatalf("moved into an occupied room: %v", err)
	}
	// Once Kunle is checked out, the room can be used.
	h.CheckOut(ctx, stay.Ref, true)
	if _, err := h.SetHousekeeping(ctx, next.RoomID, "clean", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := h.CheckIn(ctx, next.Ref); err != nil {
		t.Fatalf("check-in after the room was freed: %v", err)
	}
}
