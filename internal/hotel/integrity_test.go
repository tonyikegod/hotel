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

// Two programs with the same hotel file open (T159): the in-memory lock of
// one says nothing to the other, so only the database can keep them honest.

func twoPrograms(t *testing.T, rooms ...string) (a, b *Hotel, c *clock, rt RoomType) {
	t.Helper()
	c = &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	a = newTestHotel(t, c)
	rt = seed(t, a, rooms...)
	var path string
	if err := a.db.QueryRow(`SELECT file FROM pragma_database_list WHERE name='main'`).Scan(&path); err != nil {
		t.Fatal(err)
	}
	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	b.Now = c.now
	return a, b, c, rt
}

// soldTwice counts nights sold twice, straight from the records.
func soldTwice(t *testing.T, h *Hotel) (n int) {
	t.Helper()
	if err := h.db.QueryRow(`SELECT count(*) FROM bookings x JOIN bookings y ON x.room_id=y.room_id AND x.id<y.id
		AND x.check_in<y.check_out AND y.check_in<x.check_out
		WHERE x.status IN ('hold','confirmed','checked_in') AND y.status IN ('hold','confirmed','checked_in')`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func together(n int, f func(i int) error) []error {
	errs, start := make([]error, n), make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() { defer wg.Done(); <-start; errs[i] = f(i) }()
	}
	close(start)
	wg.Wait()
	return errs
}

func TestLastRoomAcrossTwoPrograms(t *testing.T) {
	ctx := context.Background()
	a, b, _, rt := twoPrograms(t, "101", "102")
	rooms, _ := a.ListRooms(ctx)
	won := 0
	for i, err := range together(40, func(i int) error {
		h := []*Hotel{a, b}[i%2]
		if i%4 < 2 { // the desk takes a room by number, guests take any of the type
			_, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[i%2].ID, CheckIn: "2026-12-20", CheckOut: "2026-12-23", Guest: guest})
			return err
		}
		_, err := h.Hold(ctx, HoldRequest{RequestID: fmt.Sprint("r", i), RoomTypeID: rt.ID, CheckIn: "2026-12-21", CheckOut: "2026-12-22", Guest: guest}, 15*time.Minute)
		return err
	}) {
		switch {
		case err == nil:
			won++
		case !errors.Is(err, ErrSoldOut) && !strings.Contains(err.Error(), "already booked"):
			t.Fatalf("%d: %v", i, err)
		}
	}
	if n := soldTwice(t, a); won != 2 || n != 0 {
		t.Fatalf("%d bookings for 2 rooms, %d overlap", won, n)
	}
	// The night a guest leaves is free for the next one.
	if _, err := b.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-23", CheckOut: "2026-12-24", Guest: guest}); err != nil {
		t.Fatal("next guest on the day of leaving:", err)
	}
}

// Moving a guest into a room while others book it, and two moves at once.
func TestRoomMoveRaces(t *testing.T) {
	ctx := context.Background()
	a, b, _, _ := twoPrograms(t, "101", "102", "103")
	rooms, _ := a.ListRooms(ctx)
	var refs []string
	for i := range 2 {
		bk, err := a.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[i].ID, CheckIn: "2026-12-20", CheckOut: "2026-12-24", Guest: guest})
		if err != nil {
			t.Fatal(err)
		}
		refs = append(refs, bk.Ref)
	}
	won := 0
	for i, err := range together(12, func(i int) error {
		h := []*Hotel{a, b}[i%2]
		if i < 6 {
			_, err := h.ChangeStay(ctx, refs[i%2], StayChangeRequest{RoomID: rooms[2].ID, By: Actor{ID: 1, Name: "Desk"}}, false)
			return err
		}
		_, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[2].ID, CheckIn: "2026-12-22", CheckOut: "2026-12-25", Guest: guest})
		return err
	}) {
		if err == nil {
			won++
		} else if c := CodeOf(err); c != "sold_out" && c != "invalid" && c != "conflict" && c != "bad_state" {
			t.Fatalf("%d: %q %v", i, c, err)
		}
	}
	var in int
	a.db.QueryRow(`SELECT count(*) FROM bookings WHERE room_id=? AND status='confirmed'`, rooms[2].ID).Scan(&in)
	if n := soldTwice(t, a); n != 0 || in != 1 || won != 1 {
		t.Fatalf("%d overlap, %d in the room, %d succeeded", n, in, won)
	}
}

// The same tap sent many times from two programs is one payment, and closing
// the shift at the same moment counts each naira once.
func TestCashierRaces(t *testing.T) {
	ctx := context.Background()
	a, b, c, _ := twoPrograms(t, "101")
	id, _ := a.CreateStaffNamed(ctx, "funmi", "Funmi", "pass-funmi-123", "frontdesk")
	by := Actor{ID: id, Name: "Funmi"}
	bk := walkIn(t, a, "101", "Ada", "2026-12-14", 0)
	s, err := a.OpenShift(ctx, 0, by)
	if err != nil {
		t.Fatal(err)
	}
	c.advance(time.Minute)
	for i, err := range together(24, func(i int) error {
		_, err := []*Hotel{a, b}[i%2].AddFolioLine(ctx, bk.Ref, FolioLine{Kind: "payment", Method: "cash", AmountKobo: 1000_00, RequestID: fmt.Sprint("tap", i%6)}, by)
		return err
	}) {
		if err != nil {
			t.Fatal(i, err)
		}
	}
	var paid int64
	a.db.QueryRow(`SELECT sum(amount_kobo) FROM folio_lines WHERE kind='payment' AND voided=0`).Scan(&paid)
	if paid != 6000_00 {
		t.Fatalf("6 taps came to %s", nairaText(paid))
	}
	closed := 0
	for _, err := range together(6, func(i int) error {
		_, err := []*Hotel{a, b}[i%2].CloseShift(ctx, s.ID, ShiftClose{CountedCashKobo: 6000_00}, by)
		return err
	}) {
		if err == nil {
			closed++
		} else if CodeOf(err) != "bad_state" {
			t.Fatal(err)
		}
	}
	var in int64
	a.db.QueryRow(`SELECT cash_in_kobo FROM shifts WHERE id=?`, s.ID).Scan(&in)
	if closed != 1 || in != 6000_00 {
		t.Fatalf("closed %d times with %s", closed, nairaText(in))
	}
}

// A guest pays just as the hold runs out and somebody else takes the room.
func TestHoldEndsWhileConfirming(t *testing.T) {
	ctx := context.Background()
	a, b, c, rt := twoPrograms(t, "101")
	for round := range 8 {
		in := time.Date(2027, 1, 1+round*2, 0, 0, 0, 0, time.UTC).Format(dateLayout)
		out := time.Date(2027, 1, 2+round*2, 0, 0, 0, 0, time.UTC).Format(dateLayout)
		hold, err := a.Hold(ctx, HoldRequest{RequestID: fmt.Sprint("h", round), RoomTypeID: rt.ID, CheckIn: in, CheckOut: out, Guest: guest}, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		c.advance(2 * time.Minute)
		together(2, func(i int) error {
			if i == 0 {
				_, err := a.Confirm(ctx, hold.Ref, "pay", hold.TotalKobo)
				return err
			}
			_, err := b.Hold(ctx, HoldRequest{RequestID: fmt.Sprint("n", round), RoomTypeID: rt.ID, CheckIn: in, CheckOut: out, Guest: guest}, time.Hour)
			return err
		})
		if n := soldTwice(t, a); n != 0 {
			t.Fatalf("round %d: the night was sold twice", round)
		}
	}
}

// A guest is cancelled at one desk while being checked in at another: one of
// the two happens, never both, and the room is never left half taken.
func TestCancelAgainstCheckIn(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 14, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101")
	rooms, _ := h.ListRooms(ctx)
	for i := range 40 {
		b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-13", Guest: guest})
		if err != nil {
			t.Fatal(i, err)
		}
		var in, out error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); _, in = h.CheckIn(ctx, b.Ref) }()
		go func() { defer wg.Done(); _, out = h.Cancel(ctx, b.Ref, "changed plans") }()
		wg.Wait()
		now, err := h.Stay(ctx, b.Ref)
		if err != nil || (in == nil) == (out == nil) || in == nil && now.Status != "checked_in" || out == nil && now.Status != "cancelled" {
			t.Fatalf("round %d: check-in %v, cancel %v, booking %s %v", i, in, out, now.Status, err)
		}
		if in == nil {
			if _, err := h.CheckOut(ctx, b.Ref, true); err != nil {
				t.Fatal(err)
			}
			if _, err := h.db.Exec(`UPDATE rooms SET hk_status='clean'`); err != nil {
				t.Log(err)
			}
		}
	}
}
