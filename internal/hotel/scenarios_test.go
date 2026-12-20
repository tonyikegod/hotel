package hotel

// Booking scenarios the owner asked about (T64): a guest who wants to stay
// on in a room someone else has paid for, moving dates, overstays, early
// arrivals and departures, cancellations and no-shows. Each one runs the
// real hotel code and says, in its name, what must happen.

import (
	"context"
	"testing"
	"time"
)

type scene struct {
	t     *testing.T
	ctx   context.Context
	c     *clock
	h     *Hotel
	rt    RoomType
	rooms map[string]int64
	by    Actor
}

// Sat 12 Dec 2026, 10:00 in Lagos. Rooms 101 and 102, ₦25,000 a night.
func newScene(t *testing.T, numbers ...string) *scene {
	t.Helper()
	if len(numbers) == 0 {
		numbers = []string{"101", "102"}
	}
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	s := &scene{t: t, ctx: context.Background(), c: c, h: h, rt: seed(t, h, numbers...), rooms: map[string]int64{}, by: Actor{ID: 1, Name: "Amaka"}}
	list, _ := h.ListRooms(s.ctx)
	for _, r := range list {
		s.rooms[r.Number] = r.ID
	}
	return s
}

func (s *scene) book(room, in, out string, paidKobo int64) Booking {
	s.t.Helper()
	b, err := s.h.CreateDeskBooking(s.ctx, DeskBooking{RoomID: s.rooms[room], CheckIn: in, CheckOut: out, Guest: guest,
		DepositKobo: paidKobo, DepositMethod: map[bool]string{true: "cash", false: ""}[paidKobo > 0], By: s.by})
	if err != nil {
		s.t.Fatalf("book %s %s→%s: %v", room, in, out, err)
	}
	return b
}

func (s *scene) balance(ref string) int64 {
	s.t.Helper()
	f, err := s.h.Folio(s.ctx, ref)
	if err != nil {
		s.t.Fatal(err)
	}
	return f.BalanceKobo
}

func (s *scene) freeOnline(in, out string) int {
	s.t.Helper()
	av, err := s.h.Availability(s.ctx, in, out, true)
	if err != nil {
		s.t.Fatal(err)
	}
	n := 0
	for _, a := range av {
		n += a.Free
	}
	return n
}

// 1. A guest in 101 wants two more nights, but 101 is booked and paid for
// from Monday by someone else: staying on in 101 is refused, and 102 is
// offered for those nights.
func TestScenarioStayOnInARoomPaidAheadIsRefused(t *testing.T) {
	s := newScene(t)
	a := s.book("101", "2026-12-12", "2026-12-14", 50_000_00)
	s.h.CheckIn(s.ctx, a.Ref)
	s.book("101", "2026-12-14", "2026-12-16", 50_000_00) // paid ahead by another guest
	_, err := s.h.ChangeStay(s.ctx, a.Ref, StayChangeRequest{CheckOut: "2026-12-16", By: s.by}, false)
	if CodeOf(err) != "conflict" {
		t.Fatalf("stayed on in a room paid for by someone else: %v", err)
	}
	free, _ := s.h.FreeRoomsExcept(s.ctx, "2026-12-14", "2026-12-16", a.Ref)
	if len(free) != 1 || free[0].Number != "102" {
		t.Fatalf("rooms offered instead: %+v", free)
	}
	// Moving the guest to 102 and extending in one step works.
	if _, err := s.h.ChangeStay(s.ctx, a.Ref, StayChangeRequest{CheckOut: "2026-12-16", RoomID: s.rooms["102"], By: s.by}, false); err != nil {
		t.Fatalf("move to 102 and stay on: %v", err)
	}
}

// 2. A guest whose booking starts tomorrow can't be checked in today: that
// would put them in a room for a night nobody booked, which can still be
// sold to someone else. The arrival date must be moved to today first,
// which checks the room is free tonight and prices the extra night.
func TestScenarioCheckInBeforeTheArrivalDateIsRefused(t *testing.T) {
	s := newScene(t, "101")
	b := s.book("101", "2026-12-13", "2026-12-15", 0)
	if _, err := s.h.CheckIn(s.ctx, b.Ref); err == nil {
		t.Fatal("checked in a day before the booking starts")
	}
	if n := s.freeOnline("2026-12-12", "2026-12-13"); n != 1 {
		t.Fatalf("tonight should still be free to sell: %d free", n)
	}
	// Arrive today instead: the extra night is checked and charged, then check-in works.
	if _, err := s.h.ChangeStay(s.ctx, b.Ref, StayChangeRequest{CheckIn: "2026-12-12", By: s.by}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.h.CheckIn(s.ctx, b.Ref); err != nil {
		t.Fatalf("check in after moving the arrival to today: %v", err)
	}
	if b, _ = s.h.GetBooking(s.ctx, b.Ref); b.TotalKobo != 75_000_00 {
		t.Fatalf("3 nights should be ₦75,000: %d", b.TotalKobo)
	}
}

// 3. A guest who hasn't left by check-out time is still in the room:
// tonight isn't sold online until they check out. The front desk can see
// the room, may still book tonight for someone expected later, and can't
// check that person in until the room is empty (TestOccupiedRoomBlocksCheckIn).
func TestScenarioOverstayingGuestBlocksTheRoom(t *testing.T) {
	s := newScene(t, "101")
	a := s.book("101", "2026-12-12", "2026-12-13", 25_000_00)
	s.h.CheckIn(s.ctx, a.Ref)
	if n := s.freeOnline("2026-12-13", "2026-12-14"); n != 1 {
		t.Fatalf("on Saturday, Sunday night is for sale: %d free", n)
	}
	s.c.advance(26 * time.Hour) // Sun 13 Dec, 12:00: check-out time, not late yet
	if n := s.freeOnline("2026-12-13", "2026-12-14"); n != 1 {
		t.Fatalf("on the departure day, before check-out time, tonight is for sale: %d free", n)
	}
	s.c.advance(time.Hour) // 13:00: past check-out, still in the room
	if n := s.freeOnline("2026-12-13", "2026-12-14"); n != 0 {
		t.Fatalf("room sold online while the guest is still in it: %d free", n)
	}
	if _, err := s.h.Hold(s.ctx, HoldRequest{RequestID: "r1", RoomTypeID: s.rt.ID, CheckIn: "2026-12-13", CheckOut: "2026-12-14", Guest: guest}, 15*time.Minute); err != ErrSoldOut {
		t.Fatalf("online hold on an occupied room: %v", err)
	}
	if _, err := s.h.CreateDeskBooking(s.ctx, DeskBooking{RoomID: s.rooms["101"], CheckIn: "2026-12-13", CheckOut: "2026-12-14", Guest: guest, CheckInNow: true}); CodeOf(err) != "room_occupied" {
		t.Fatalf("walk-in put into an occupied room: %v", err)
	}
	s.c.advance(24 * time.Hour) // Mon 14 Dec, 13:00: a day after the departure date, still in
	if n := s.freeOnline("2026-12-14", "2026-12-15"); n != 0 {
		t.Fatalf("a day later, the room is still sold online under the guest: %d free", n)
	}
	// Once they leave, tonight is free again.
	s.h.CheckOut(s.ctx, a.Ref, true)
	if n := s.freeOnline("2026-12-14", "2026-12-15"); n != 1 {
		t.Fatalf("room not free after the guest left: %d", n)
	}
	// A booking already made for tonight (before the overstay) still stands;
	// the front desk sees it can't check in (roomStillOccupied).
}

// 4. Same-day turnover: one guest leaves 101 on Monday, the next arrives in
// 101 on Monday.
func TestScenarioSameDayTurnover(t *testing.T) {
	s := newScene(t, "101")
	a := s.book("101", "2026-12-12", "2026-12-14", 0)
	b := s.book("101", "2026-12-14", "2026-12-16", 0)
	s.h.CheckIn(s.ctx, a.Ref)
	s.c.advance(48 * time.Hour)
	if _, err := s.h.CheckIn(s.ctx, b.Ref); CodeOf(err) != "room_occupied" {
		t.Fatalf("next guest checked in while the first is still in: %v", err)
	}
	s.h.CheckOut(s.ctx, a.Ref, true)
	// T98: the room is dirty until housekeeping cleans it. The desk is told,
	// and can still put a guest who will wait into it.
	if _, err := s.h.CheckIn(s.ctx, b.Ref); CodeOf(err) != "room_not_ready" {
		t.Fatalf("next guest into the room before it was cleaned: %v", err)
	}
	if _, err := s.h.SetHousekeeping(s.ctx, a.RoomID, "clean", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.h.CheckIn(s.ctx, b.Ref); err != nil {
		t.Fatalf("next guest after the first left and the room was cleaned: %v", err)
	}
}

// 5. A paid future booking moves to other dates ("jumping dates"): the
// payment stays on the bill, the new nights are priced, and nights someone
// else holds are refused.
func TestScenarioMoveAPaidBookingToOtherDates(t *testing.T) {
	s := newScene(t, "101")
	b := s.book("101", "2026-12-14", "2026-12-16", 50_000_00)
	s.book("101", "2026-12-20", "2026-12-22", 0)
	if _, err := s.h.ChangeStay(s.ctx, b.Ref, StayChangeRequest{CheckIn: "2026-12-19", CheckOut: "2026-12-21", By: s.by}, false); CodeOf(err) != "conflict" {
		t.Fatalf("moved onto nights someone else booked: %v", err)
	}
	if _, err := s.h.ChangeStay(s.ctx, b.Ref, StayChangeRequest{CheckIn: "2026-12-17", CheckOut: "2026-12-19", By: s.by}, false); err != nil {
		t.Fatal(err)
	}
	if bal := s.balance(b.Ref); bal != 0 {
		t.Fatalf("paid ₦50,000 for 2 nights at ₦25,000, after moving: balance %d", bal)
	}
	// The old nights are free again.
	if n := s.freeOnline("2026-12-14", "2026-12-16"); n != 1 {
		t.Fatalf("old nights not released: %d free", n)
	}
}

// 6. A guest leaves after 1 of 3 paid nights: the bill still shows 3
// nights (nothing is refunded by itself), and the room can be sold again
// for the nights left.
func TestScenarioEarlyDepartureFreesTheRoom(t *testing.T) {
	s := newScene(t, "101")
	b := s.book("101", "2026-12-12", "2026-12-15", 75_000_00)
	s.h.CheckIn(s.ctx, b.Ref)
	s.c.advance(24 * time.Hour)
	if _, err := s.h.CheckOut(s.ctx, b.Ref, false); err != nil {
		t.Fatal(err)
	}
	if bal := s.balance(b.Ref); bal != 0 {
		t.Fatalf("balance after leaving early: %d", bal)
	}
	if n := s.freeOnline("2026-12-13", "2026-12-15"); n != 1 {
		t.Fatalf("room not free for the nights left: %d", n)
	}
}

// 7. An online payment that arrives after the hold ran out, when the room
// has been sold at the desk meanwhile, is kept on the bill and flagged for
// refund: the room is never sold twice.
func TestScenarioLatePaymentForASoldRoomIsFlagged(t *testing.T) {
	s := newScene(t, "101")
	hold, err := s.h.Hold(s.ctx, HoldRequest{RequestID: "r1", RoomTypeID: s.rt.ID, CheckIn: "2026-12-14", CheckOut: "2026-12-15", Guest: guest}, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	s.c.advance(20 * time.Minute)
	s.h.ExpireHolds(s.ctx)
	s.book("101", "2026-12-14", "2026-12-15", 0)
	if _, err := s.h.Confirm(s.ctx, hold.Ref, "PSK-1", 25_000_00); err != ErrHoldLost {
		t.Fatalf("late payment: %v", err)
	}
	if bal := s.balance(hold.Ref); bal != -25_000_00 {
		t.Fatalf("refund due should show as -₦25,000: %d", bal)
	}
}

// 8. An online hold blocks the room while the guest pays: the desk can't
// extend another guest over it.
func TestScenarioHoldBlocksAnExtension(t *testing.T) {
	s := newScene(t, "101")
	a := s.book("101", "2026-12-12", "2026-12-13", 0)
	s.h.CheckIn(s.ctx, a.Ref)
	if _, err := s.h.Hold(s.ctx, HoldRequest{RequestID: "r1", RoomTypeID: s.rt.ID, CheckIn: "2026-12-13", CheckOut: "2026-12-14", Guest: guest}, 15*time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := s.h.ChangeStay(s.ctx, a.Ref, StayChangeRequest{CheckOut: "2026-12-14", By: s.by}, false); CodeOf(err) != "conflict" {
		t.Fatalf("extended over a guest paying online: %v", err)
	}
}
