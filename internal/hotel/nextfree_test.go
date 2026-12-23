package hotel

import (
	"context"
	"testing"
	"time"
)

// T126: when a room type is sold out, the first day it is free again.
func TestNextFree(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	rt := seed(t, h, "101")
	guest := Guest{Name: "Ada", Phone: "08030000001"}
	if _, err := h.Hold(ctx, HoldRequest{RequestID: "a", RoomTypeID: rt.ID, CheckIn: "2026-12-20", CheckOut: "2026-12-23", Guest: guest}, time.Hour); err != nil {
		t.Fatal(err)
	}
	if n, _ := h.FreeOfType(ctx, rt.ID, "2026-12-21", "2026-12-22"); n != 0 {
		t.Fatalf("%d free while held", n)
	}
	// One night from the 20th: free again on the 23rd, the hold's check-out.
	if d, err := h.NextFree(ctx, rt.ID, "2026-12-20", 1, 30); err != nil || d != "2026-12-23" {
		t.Fatalf("next free: %q %v", d, err)
	}
	// Two nights from the 19th: the 19th itself would run into the hold.
	if d, _ := h.NextFree(ctx, rt.ID, "2026-12-18", 2, 30); d != "2026-12-23" {
		t.Fatalf("two nights: %q", d)
	}
	if d, _ := h.NextFree(ctx, rt.ID, "2026-12-20", 1, 2); d != "" {
		t.Fatalf("within 2 days: %q", d)
	}
}
