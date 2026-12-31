package hotel

import (
	"context"
	"testing"
	"time"
)

func TestSearchBookingsTreatsWildcardsLiterally(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	rt := seed(t, h, "101")
	b, err := h.Hold(ctx, HoldRequest{RequestID: "staff-search", RoomTypeID: rt.ID, CheckIn: "2026-12-20", CheckOut: "2026-12-21", Guest: guest}, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"%%", "__", "%_", "A%", "A_", "!!", "  %  "} {
		got, err := h.SearchBookings(ctx, q)
		if err != nil || len(got) != 0 {
			t.Fatalf("search %q matched unrelated bookings: %+v, %v", q, got, err)
		}
	}
	for _, q := range []string{"Ada", "800000", b.Ref} {
		got, err := h.SearchBookings(ctx, q)
		if err != nil || len(got) != 1 || got[0].Ref != b.Ref {
			t.Fatalf("ordinary search %q: %+v, %v", q, got, err)
		}
	}
}
