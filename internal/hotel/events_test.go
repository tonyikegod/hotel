package hotel

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCheckInRecordsOneEvent(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101", "102")
	rooms, _ := h.ListRooms(ctx)
	var hooks atomic.Int32
	h.OnEvent = func() { hooks.Add(1) }
	guest := Guest{Name: "Ada Obi", Phone: "+2348000000000"}

	// A booking made at the desk records a desk_booking event, not a check-in.
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-14", Guest: guest})
	if err != nil {
		t.Fatal(err)
	}
	if ev, _ := h.EventsAfter(ctx, 0, 10); len(ev) != 1 || ev[0].Kind != EventDeskBooking || hooks.Load() != 1 {
		t.Fatalf("events before check-in: %v (hooks %d)", ev, hooks.Load())
	}
	first, _ := h.EventsAfter(ctx, 0, 10)
	start := first[0].ID
	if _, err := h.CheckIn(ctx, b.Ref); err != nil {
		t.Fatal(err)
	}
	// A check-in that fails (already checked in) records nothing.
	if _, err := h.CheckIn(ctx, b.Ref); err == nil {
		t.Fatal("second check-in accepted")
	}
	// A walk-in is checked in at once and records its own event.
	w, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[1].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-13",
		Guest: Guest{Name: "Bayo Ade", Phone: "+2348000000001"}, CheckInNow: true})
	if err != nil {
		t.Fatal(err)
	}
	ev, err := h.EventsAfter(ctx, start, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(ev) != 2 || hooks.Load() != 3 {
		t.Fatalf("events %v, hooks %d", ev, hooks.Load())
	}
	if ev[0].Kind != EventCheckIn || ev[0].Subject != b.Ref || !strings.Contains(ev[0].Details, "Room 101: Ada Obi, until 2026-12-14") ||
		ev[0].CreatedAt != "2026-12-12T10:00:00Z" {
		t.Fatalf("event: %+v", ev[0])
	}
	if ev[1].Subject != w.Ref || !strings.Contains(ev[1].Details, "Room 102: Bayo Ade") {
		t.Fatalf("walk-in event: %+v", ev[1])
	}
	// Events are in the change log (rule 4), so they reach the VPS.
	changes, _ := h.ChangesAfter(ctx, 0, 1000)
	n := 0
	for _, ch := range changes {
		if ch.Entity == "events" {
			n++
		}
	}
	if n != 3 {
		t.Fatalf("%d events in the change log, want 3", n)
	}
	if more, _ := h.EventsAfter(ctx, ev[1].ID, 10); len(more) != 0 {
		t.Fatal("EventsAfter returned old events")
	}
	if err := h.RecordEvent(ctx, "test", "x", strings.Repeat("d", 2000)); err != nil {
		t.Fatal(err)
	}
	if last, _ := h.EventsAfter(ctx, ev[1].ID, 10); len(last) != 1 || len(last[0].Details) != 1000 {
		t.Fatal("long details not trimmed")
	}
}
