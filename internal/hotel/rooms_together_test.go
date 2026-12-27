package hotel

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

var ctx = context.Background()

// roomsHotel has two doubles (₦45,000, for 2) and one suite (₦75,000, for 4), and a 7.5% tax.
func roomsHotel(t *testing.T) (*Hotel, *clock, RoomType, RoomType) {
	t.Helper()
	c := &clock{t: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	kind := func(name string, sleeps int, kobo int64, rooms ...string) RoomType {
		rt, err := h.SaveRoomType(ctx, RoomType{Name: name, Capacity: sleeps, RateKobo: kobo, SellOnline: true})
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range rooms {
			if _, err := h.SaveRoom(ctx, Room{Number: n, RoomTypeID: rt.ID, Active: true, HKStatus: "clean"}); err != nil {
				t.Fatal(err)
			}
		}
		return rt
	}
	double, suite := kind("Double", 2, 4_500_000, "101", "102"), kind("Suite", 4, 7_500_000, "201")
	if _, err := h.SaveTax(ctx, Tax{Name: "VAT", RateBP: 750, AppliesTo: "rooms", Active: true, EffectiveFrom: "2026-01-01"}); err != nil {
		t.Fatal(err)
	}
	return h, c, double, suite
}

func wantRooms(id string, kobo int64, rooms ...RoomWanted) HoldRoomsRequest {
	return HoldRoomsRequest{RequestID: id, CheckIn: "2026-12-10", CheckOut: "2026-12-12", QuotedKobo: &kobo, Rooms: rooms,
		Guest: Guest{Name: "Ada Obi", Phone: "08030000000", Email: "ada@example.com"}}
}

const ttl15 = 15 * time.Minute

func count(t *testing.T, h *Hotel, sql string, args ...any) (n int) {
	t.Helper()
	if err := h.db.QueryRow(sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRoomsTogetherAllOrNone(t *testing.T) {
	h, _, double, suite := roomsHotel(t)
	d, s := RoomWanted{RoomTypeID: double.ID, Adults: 2, Children: 0}, RoomWanted{RoomTypeID: suite.ID, Adults: 2, Children: 2}
	// Two nights: 2 doubles and a suite, each taxed on its own bill.
	const total = 2*(9_000_000+675_000) + 15_000_000 + 1_125_000
	none := func(why string) {
		t.Helper()
		if n := count(t, h, `SELECT (SELECT COUNT(*) FROM bookings) + (SELECT COUNT(*) FROM booking_groups) + (SELECT COUNT(*) FROM guests)`); n != 0 {
			t.Fatalf("%s left %d rows behind", why, n)
		}
	}
	for _, bad := range []struct {
		why, code string
		req       HoldRoomsRequest
	}{
		{"a third double", "sold_out", wantRooms("x", total, d, s, d, d)},
		{"an old price", "conflict", wantRooms("x", total-1, d, s, d)},
		{"too many in one room", "invalid", wantRooms("x", total, d, s, RoomWanted{RoomTypeID: double.ID, Adults: 2, Children: 1})},
		{"an unknown room", "invalid", wantRooms("x", total, d, RoomWanted{RoomTypeID: 999, Adults: 1})},
		{"no adult in a room", "invalid", wantRooms("x", total, d, RoomWanted{RoomTypeID: suite.ID, Adults: 0, Children: 2})},
		{"one room", "invalid", wantRooms("x", total, d)},
		{"six rooms", "invalid", wantRooms("x", total, d, d, d, d, d, d)},
	} {
		if _, err := h.HoldRooms(ctx, bad.req, ttl15); CodeOf(err) != bad.code {
			t.Errorf("%s: %v, want %s", bad.why, err, bad.code)
		}
		none(bad.why)
	}

	b, err := h.HoldRooms(ctx, wantRooms("one", total, d, s, d), ttl15)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(b.Ref, "GR-") || b.Status != "hold" || len(b.Rooms) != 3 || b.GrandTotalKobo != total || b.TaxKobo != 2*675_000+1_125_000 || b.RoomType != "2 x Double, 1 x Suite" || b.HoldExpiresAt == "" {
		t.Fatalf("held %+v", b)
	}
	if g, _ := h.ListGroups(ctx, false); len(g) != 0 {
		t.Error("rooms nobody has booked yet should not be listed as a group")
	}
	// Sent again: the same rooms. The same number for other rooms: refused.
	if again, err := h.HoldRooms(ctx, wantRooms("one", total, d, s, d), ttl15); err != nil || again.Ref != b.Ref {
		t.Fatalf("again: %s %v", again.Ref, err)
	}
	if _, err := h.HoldRooms(ctx, wantRooms("one", total, d, d, s), ttl15); CodeOf(err) != "conflict" {
		t.Errorf("a used request number: %v", err)
	}
	if n := count(t, h, `SELECT COUNT(*) FROM bookings`); n != 3 {
		t.Fatalf("%d bookings", n)
	}
	// Paid, and told twice: one payment, spread so that every bill is settled.
	for range 2 {
		if b, err = h.Confirm(ctx, b.Ref, "HMS-1-abc", total); err != nil || b.Status != "confirmed" {
			t.Fatal(b.Status, err)
		}
	}
	f, err := h.StayFolio(ctx, b.Ref)
	if err != nil || f.PaymentsKobo != total || f.BalanceKobo != 0 || len(f.Lines) != 1 || f.Lines[0].AmountKobo != total {
		t.Fatalf("bill %+v %v", f, err)
	}
	for _, r := range b.Rooms {
		if one, _ := h.Folio(ctx, r.Ref); one.BalanceKobo != 0 {
			t.Errorf("room %s: %d left", r.RoomNumber, one.BalanceKobo)
		}
		if h.StayRef(ctx, r.Ref) != b.Ref {
			t.Error("a room doesn't lead to its booking")
		}
	}
	if q, err := h.StayCancelQuote(ctx, b.Ref); err != nil || q.PaidKobo != total || q.RefundKobo+q.KeptKobo != total {
		t.Errorf("cancel quote %+v %v", q, err)
	}
	if g, _ := h.ListGroups(ctx, true); len(g) != 1 || g[0].Rooms != 3 {
		t.Errorf("the front desk should see one group: %+v", g)
	}
	if found, _ := h.SearchBookings(ctx, b.Ref); len(found) != 3 {
		t.Errorf("the group's code finds %d rooms", len(found))
	}
	if n := count(t, h, `SELECT COUNT(*) FROM notifications`); n != 1 {
		t.Errorf("%d notices for one booking", n)
	}
}

func TestRoomsTogetherPaidLate(t *testing.T) {
	h, c, double, suite := roomsHotel(t)
	d, s := RoomWanted{RoomTypeID: double.ID, Adults: 1, Children: 0}, RoomWanted{RoomTypeID: suite.ID, Adults: 1, Children: 0}
	const total = 9_675_000 + 16_125_000
	hold := func(id string) Booking {
		t.Helper()
		b, err := h.HoldRooms(ctx, wantRooms(id, total, d, s), ttl15)
		if err != nil {
			t.Fatal(err)
		}
		c.advance(16 * time.Minute)
		if n, err := h.ExpireHolds(ctx); err != nil || n != 2 {
			t.Fatal("expired", n, err)
		}
		return b
	}
	// The rooms are still free, though not the same double: all are kept.
	b := hold("late")
	if _, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: b.Rooms[0].RoomID, CheckIn: "2026-12-10", CheckOut: "2026-12-11", Guest: Guest{Name: "X", Phone: "1"}}); err != nil {
		t.Fatal(err)
	}
	kept, err := h.Confirm(ctx, b.Ref, "PAY-1", total)
	if err != nil || kept.Status != "confirmed" || len(kept.Rooms) != 2 {
		t.Fatalf("late: %+v %v", kept, err)
	}
	for _, r := range kept.Rooms {
		if _, err := h.Cancel(ctx, r.Ref, "test"); err != nil {
			t.Fatal(err)
		}
	}
	// The only suite is gone: no room is kept, and all the money is owed back.
	b = hold("lost")
	if _, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: b.Rooms[1].RoomID, CheckIn: "2026-12-10", CheckOut: "2026-12-11", Guest: Guest{Name: "Y", Phone: "2"}}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		lost, err := h.Confirm(ctx, b.Ref, "PAY-2", total)
		if !errors.Is(err, ErrHoldLost) || lost.Status != "cancelled" || lost.CancelReason != "paid_after_expiry" {
			t.Fatalf("lost: %s %s %v", lost.Status, lost.CancelReason, err)
		}
	}
	f, err := h.StayFolio(ctx, b.Ref)
	if err != nil || f.PaymentsKobo != total || f.BalanceKobo != -total {
		t.Fatalf("owed back %d of %d, %v", -f.BalanceKobo, total, err)
	}
	if n := count(t, h, `SELECT COUNT(*) FROM bookings b JOIN booking_groups g ON g.id=b.group_id WHERE g.ref=? AND b.status='confirmed'`, b.Ref); n != 0 {
		t.Fatalf("%d rooms of a lost booking were kept", n)
	}
	// The VPS copy tells the same story, including the undone attempt.
	copied := newTestHotel(t, c)
	changes, err := h.ChangesAfter(ctx, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := copied.ApplyChanges(ctx, changes); err != nil {
		t.Fatal(err)
	}
	if g, err := copied.StayFolio(ctx, b.Ref); err != nil || g.Booking.Status != "cancelled" || g.BalanceKobo != -total {
		t.Fatalf("the copy: %s %d %v", g.Booking.Status, g.BalanceKobo, err)
	}
	// Given up before paying: every room is free at once.
	b, err = h.HoldRooms(ctx, HoldRoomsRequest{RequestID: "gone", CheckIn: "2026-12-20", CheckOut: "2026-12-22", QuotedKobo: ptr(int64(total)), Rooms: []RoomWanted{d, s},
		Guest: Guest{Name: "Ada", Phone: "1"}}, ttl15)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := h.Release(ctx, b.Ref); err != nil || r.Status != "cancelled" {
		t.Fatal(r.Status, err)
	}
	if _, err := h.Confirm(ctx, b.Ref, "pay_at_hotel", 0); !errors.Is(err, ErrNotHeld) {
		t.Errorf("a released booking: %v", err)
	}
	a, _ := h.Availability(ctx, "2026-12-20", "2026-12-22", true)
	if a[0].Free+a[1].Free != 3 {
		t.Error("released rooms are still taken")
	}
}

func ptr[T any](v T) *T { return &v }

// Many guests after the same rooms at once: never more rooms than there are,
// and never part of a booking.
func TestRoomsTogetherRace(t *testing.T) {
	h, _, double, suite := roomsHotel(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	won := 0
	for i := range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := wantRooms(fmt.Sprint("race", i), 9_675_000+16_125_000, RoomWanted{RoomTypeID: double.ID, Adults: 1, Children: 0}, RoomWanted{RoomTypeID: suite.ID, Adults: 1, Children: 0})
			if i%2 == 1 { // others want both doubles
				req = wantRooms(fmt.Sprint("race", i), 2*9_675_000, RoomWanted{RoomTypeID: double.ID, Adults: 1, Children: 0}, RoomWanted{RoomTypeID: double.ID, Adults: 1, Children: 0})
			}
			b, err := h.HoldRooms(ctx, req, ttl15)
			if err == nil {
				b, err = h.Confirm(ctx, b.Ref, "pay_at_hotel", 0)
			}
			if err != nil && CodeOf(err) != "sold_out" {
				t.Error(err)
			}
			if err == nil {
				mu.Lock()
				won++
				mu.Unlock()
				if len(b.Rooms) != 2 {
					t.Errorf("%d rooms", len(b.Rooms))
				}
			}
		}()
	}
	wg.Wait()
	if won != 1 { // either choice takes a double the other needs
		t.Errorf("%d bookings won", won)
	}
	if n := count(t, h, `SELECT COUNT(*) FROM bookings a JOIN bookings b ON a.room_id=b.room_id AND a.id<b.id AND a.check_in<b.check_out AND b.check_in<a.check_out
		WHERE a.status='confirmed' AND b.status='confirmed'`); n != 0 {
		t.Errorf("%d rooms sold twice", n)
	}
	if n := count(t, h, `SELECT COUNT(*) FROM bookings`); n != 2 {
		t.Errorf("%d bookings were written, want 2", n)
	}
}

// Who stays in each room, when they come and what they ask for reach the front
// desk, and a repeat of the same form is still the same booking.
func TestRoomsTogetherNamesAndRequests(t *testing.T) {
	h, _, double, suite := roomsHotel(t)
	req := wantRooms("names", 25_800_000, RoomWanted{RoomTypeID: double.ID, Adults: 1}, RoomWanted{RoomTypeID: suite.ID, Adults: 2, Guest: "  Second   Guest "})
	req.Arrival, req.Request = "18:00", "Rooms close to each other,\nplease"
	b, err := h.HoldRooms(ctx, req, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := h.HoldRooms(ctx, req, time.Minute); err != nil || again.Ref != b.Ref {
		t.Fatal("a repeat", again.Ref, err)
	}
	if b.Rooms[0].Guest.Name != req.Guest.Name || b.Rooms[1].Guest.Name != "Second Guest" || b.Rooms[1].Guest.Phone != req.Guest.Phone || b.Guest.Name != req.Guest.Name {
		t.Fatalf("guests: %+v", b)
	}
	if b, err = h.Confirm(ctx, b.Ref, "pay_at_hotel", 0); err != nil {
		t.Fatal(err)
	}
	g, err := h.GroupBill(ctx, b.GroupID)
	if err != nil || g.Group.Notes != "Booked online. Arriving about 18:00. Guest asks: Rooms close to each other, please" {
		t.Fatal(g.Group.Notes, err)
	}
	req.RequestID, req.Arrival = "bad", "soon"
	if _, err := h.HoldRooms(ctx, req, time.Minute); CodeOf(err) != "invalid" {
		t.Fatal("arrival", err)
	}
	if until, still, err := h.FreeCancelUntil(ctx, "2026-12-10"); err != nil || !still || until.UTC().Format(time.RFC3339) != "2026-12-09T13:00:00Z" {
		t.Fatal(until, still, err)
	}
}

// BenchmarkHoldRooms books three rooms at once in a hotel of 60 rooms, on
// disk with full sync, and lets them go again.
func BenchmarkHoldRooms(b *testing.B) {
	c := &clock{t: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	h, err := Open(b.TempDir() + "/hotel.db")
	if err != nil {
		b.Fatal(err)
	}
	defer h.Close()
	h.Now = c.now
	rt, err := h.SaveRoomType(ctx, RoomType{Name: "Double", Capacity: 2, RateKobo: 4_500_000, SellOnline: true})
	if err != nil {
		b.Fatal(err)
	}
	for i := range 60 {
		if _, err := h.SaveRoom(ctx, Room{Number: fmt.Sprint(100 + i), RoomTypeID: rt.ID, Active: true, HKStatus: "clean"}); err != nil {
			b.Fatal(err)
		}
	}
	one := RoomWanted{RoomTypeID: rt.ID, Adults: 2}
	n := 0
	for b.Loop() {
		n++
		s, err := h.HoldRooms(ctx, wantRooms(fmt.Sprint("bench-", n), 27_000_000, one, one, one), time.Minute)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := h.Release(ctx, s.Ref); err != nil {
			b.Fatal(err)
		}
	}
}
