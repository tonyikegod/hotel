package hotel

import (
	"context"
	"testing"
	"time"
)

func TestCalendarBlocks(t *testing.T) {
	h, _, rooms, _, _, _, _, _ := hkSetup(t)
	ctx := context.Background()
	f := FeedBlocks{FeedID: 1, RoomID: rooms[0].ID, Channel: "Booking.com", Events: []Block{{"uid", h.Today(), "2026-12-14"}}}
	if err := h.SyncBlocks(ctx, f); err != nil {
		t.Fatal(err)
	}
	seq, _ := h.LastChangeSeq(ctx)
	if err := h.SyncBlocks(ctx, f); err != nil {
		t.Fatal(err)
	}
	if next, _ := h.LastChangeSeq(ctx); next != seq {
		t.Fatal("duplicate changes")
	}
	board, err := h.RoomBoard(ctx)
	if err != nil || board[0].Block != "Booked on Booking.com" {
		t.Fatal(board, err)
	}
	cal, err := h.Calendar(ctx, h.Today(), 1)
	if err != nil || len(cal.Stays) != 1 || cal.Stays[0].Status != "blocked" {
		t.Fatal(cal, err)
	}
	a, err := h.Availability(ctx, h.Today(), "2026-12-13", true)
	if err != nil || len(a) != 1 || a[0].Free != 2 {
		t.Fatal(a, err)
	}
	d := DeskBooking{RoomID: f.RoomID, Guest: Guest{Name: "Tola", Phone: "08031234567"}, CheckIn: h.Today(), CheckOut: "2026-12-13"}
	if _, err = h.CreateDeskBooking(ctx, d); err == nil {
		t.Fatal("booked a block")
	}
	f.Events = nil
	if err := h.SyncBlocks(ctx, f); err != nil {
		t.Fatal(err)
	}
	if _, err = h.CreateDeskBooking(ctx, d); err != nil {
		t.Fatal(err)
	}
}

func TestBlockArrivingDuringHold(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	rt := seed(t, h, "101")
	b, e := h.Hold(ctx, HoldRequest{RoomTypeID: rt.ID, RequestID: "pending", CheckIn: "2026-12-14", CheckOut: "2026-12-15", Guest: guest}, time.Hour)
	if e != nil {
		t.Fatal(e)
	}
	if e = h.SyncBlocks(ctx, FeedBlocks{FeedID: 3, RoomID: b.RoomID, Channel: "Expedia", Events: []Block{{"uid", b.CheckIn, b.CheckOut}}}); e != nil {
		t.Fatal(e)
	}
	if _, e = h.Confirm(ctx, b.Ref, "payment", b.TotalKobo); e != ErrHoldLost {
		t.Fatalf("confirmed overlapping block: %v", e)
	}
}
