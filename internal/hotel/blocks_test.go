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
	if _, err := h.SyncBlocks(ctx, f); err != nil {
		t.Fatal(err)
	}
	seq, _ := h.LastChangeSeq(ctx)
	if _, err := h.SyncBlocks(ctx, f); err != nil {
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
	if _, err := h.SyncBlocks(ctx, f); err != nil {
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
	if _, e = h.SyncBlocks(ctx, FeedBlocks{FeedID: 3, RoomID: b.RoomID, Channel: "Expedia", Events: []Block{{"uid", b.CheckIn, b.CheckOut}}}); e != nil {
		t.Fatal(e)
	}
	if _, e = h.Confirm(ctx, b.Ref, "payment", b.TotalKobo); e != ErrHoldLost {
		t.Fatalf("confirmed overlapping block: %v", e)
	}
}

// A travel site that sells dates our guest already has must be reported at
// once to the desk (and to the VPS for the owner), and only once.
func TestDoubleSaleWarning(t *testing.T) {
	h, _, rooms, _, _, amaka, _, _ := hkSetup(t)
	ctx := context.Background()
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, Guest: Guest{Name: "Tola Bello", Phone: "08031234567"}, CheckIn: "2026-12-14", CheckOut: "2026-12-16"})
	if err != nil {
		t.Fatal(err)
	}
	desk, err := h.GetStaff(ctx, amaka.ID)
	if err != nil {
		t.Fatal(err)
	}
	warnings := func() int {
		t.Helper()
		list, err := h.StaffNotifications(ctx, desk, 100)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, item := range list.Items {
			if item.Kind == NoteDoubleSale {
				n++
			}
		}
		return n
	}
	f := FeedBlocks{FeedID: 7, RoomID: rooms[0].ID, Channel: "Airbnb", Events: []Block{{"far", "2026-12-20", "2026-12-21"}}}
	if clashes, err := h.SyncBlocks(ctx, f); err != nil || len(clashes) != 0 || warnings() != 0 {
		t.Fatal("no clash expected", clashes, err)
	}
	f.Events = append(f.Events, Block{"sold", "2026-12-15", "2026-12-17"})
	clashes, err := h.SyncBlocks(ctx, f)
	if err != nil || len(clashes) != 1 {
		t.Fatal(clashes, err)
	}
	c := clashes[0]
	if c.Booking != b.Ref || c.Room != "101" || c.Guest != "Tola Bello" || c.Channel != "Airbnb" || c.Start != "2026-12-15" {
		t.Fatal(c)
	}
	if warnings() != 1 {
		t.Fatal("desk not told")
	}
	if again, err := h.SyncBlocks(ctx, f); err != nil || len(again) != 0 || warnings() != 1 {
		t.Fatal("repeated warning", again, err)
	}
	f.Events[1].End = "2026-12-18" // the site changed the dates: still a clash, tell again
	if again, err := h.SyncBlocks(ctx, f); err != nil || len(again) != 1 || warnings() != 2 {
		t.Fatal("changed dates not reported", again, err)
	}
}
