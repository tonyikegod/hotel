package hotel

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestCalendar(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	std := seed(t, h, "10", "9", "101")
	deluxe, _ := h.SaveRoomType(ctx, RoomType{Name: "Deluxe", RateKobo: 40_000_00, SellOnline: true})
	d1, _ := h.SaveRoom(ctx, Room{Number: "201", RoomTypeID: deluxe.ID, Active: true})
	h.SaveRoom(ctx, Room{Number: "999", RoomTypeID: deluxe.ID, Active: false})
	rooms := map[string]int64{}
	list, _ := h.ListRooms(ctx)
	for _, r := range list {
		rooms[r.Number] = r.ID
	}
	book := func(room, in, out string) Booking {
		b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[room], CheckIn: in, CheckOut: out, Guest: guest})
		if err != nil {
			t.Fatalf("book %s %s-%s: %v", room, in, out, err)
		}
		return b
	}
	before := book("9", "2026-12-08", "2026-12-12")  // leaves on the first day shown: not drawn
	across := book("10", "2026-12-10", "2026-12-14") // started before the view
	inside := book("101", "2026-12-15", "2026-12-17")
	edge := book("201", "2026-12-25", "2026-12-27") // starts on the first day after the view
	cancelled := book("9", "2026-12-20", "2026-12-21")
	h.Cancel(ctx, cancelled.Ref, "changed plans")
	gone := book("9", "2026-12-12", "2026-12-13")
	h.CheckIn(ctx, gone.Ref)
	h.CheckOut(ctx, gone.Ref, true)
	live, err := h.Hold(ctx, HoldRequest{RequestID: "live", RoomTypeID: deluxe.ID, CheckIn: "2026-12-20", CheckOut: "2026-12-22", Guest: guest}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Hold(ctx, HoldRequest{RequestID: "old", RoomTypeID: std.ID, CheckIn: "2026-12-18", CheckOut: "2026-12-19", Guest: guest}, time.Minute); err != nil {
		t.Fatal(err)
	}
	c.advance(2 * time.Minute) // the second hold has run out

	cal, err := h.Calendar(ctx, "2026-12-12", 13) // 12th to 24th
	if err != nil {
		t.Fatal(err)
	}
	if cal.To != "2026-12-25" || cal.Today != "2026-12-12" {
		t.Fatalf("range: %+v", cal)
	}
	// Active rooms only, numbers in natural order.
	var order []string
	for _, r := range cal.Rooms {
		order = append(order, r.Number)
	}
	if fmt.Sprint(order) != "[9 10 101 201]" {
		t.Fatalf("room order: %v", order)
	}
	got := map[string]string{}
	for _, s := range cal.Stays {
		got[s.Ref] = s.Status
	}
	want := map[string]string{across.Ref: "confirmed", inside.Ref: "confirmed", gone.Ref: "checked_out", live.Ref: "hold"}
	if len(got) != len(want) {
		t.Fatalf("stays: got %v want %v", got, want)
	}
	for ref, st := range want {
		if got[ref] != st {
			t.Fatalf("stay %s: got %q want %q (all: %v)", ref, got[ref], st, got)
		}
	}
	_ = before
	_ = edge
	_ = d1

	for _, bad := range []struct {
		from string
		days int
	}{{"12-12-2026", 14}, {"2026-12-12", 0}, {"2026-12-12", MaxCalendarDays + 1}} {
		if _, err := h.Calendar(ctx, bad.from, bad.days); CodeOf(err) != "invalid" {
			t.Fatalf("Calendar(%q, %d): %v", bad.from, bad.days, err)
		}
	}
}

// A 100-room hotel with a busy month still loads in one quick call.
func TestCalendarBigHotel(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	rt := seed(t, h)
	var ids []int64
	for i := 1; i <= 100; i++ {
		r, err := h.SaveRoom(ctx, Room{Number: fmt.Sprint(100 + i), RoomTypeID: rt.ID, Active: true})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	n := 0
	for i, id := range ids {
		for day := 1 + i%3; day < 30; day += 3 { // 2-night stays back to back
			in := fmt.Sprintf("2026-12-%02d", day)
			out := fmt.Sprintf("2026-12-%02d", day+2)
			if day+2 > 31 {
				break
			}
			if _, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: id, CheckIn: in, CheckOut: out, Guest: guest, RateKobo: 1}); err != nil {
				continue // overlaps are expected; the room is simply taken
			}
			n++
		}
	}
	// The fastest of five: CI runs this under the race detector on shared
	// machines (about 100 times slower than a hotel PC), where one pause
	// made a 3 ms screen read as 311 ms against the limit (T103).
	var cal Calendar
	took := time.Hour
	for range 5 {
		start := time.Now()
		var err error
		if cal, err = h.Calendar(ctx, "2026-12-01", 30); err != nil {
			t.Fatal(err)
		}
		took = min(took, time.Since(start))
	}
	if len(cal.Rooms) != 100 || len(cal.Stays) != n || n < 800 {
		t.Fatalf("rooms %d stays %d (booked %d)", len(cal.Rooms), len(cal.Stays), n)
	}
	if took > 300*time.Millisecond {
		t.Fatalf("calendar for 100 rooms x 30 days took %v", took)
	}
	t.Logf("100 rooms, %d stays, 30 days: %v", n, took)
}
