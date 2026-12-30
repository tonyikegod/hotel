package hotel

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// Keep the clock fixed. A later write can have the exact close timestamp.
func TestShiftDetailAfterClose(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 13, 7, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101")
	rooms, _ := h.ListRooms(ctx)
	id, err := h.CreateStaffNamed(ctx, "cashier", "Cashier", "pass-cashier-123", "frontdesk")
	if err != nil {
		t.Fatal(err)
	}
	by := Actor{ID: id, Name: "Cashier"}
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-13", CheckOut: "2026-12-15", Guest: guest, CheckInNow: true})
	if err != nil {
		t.Fatal(err)
	}
	s, err := h.OpenShift(ctx, 0, by)
	if err != nil {
		t.Fatal(err)
	}
	c.advance(time.Minute)
	pay := func(amount int64) {
		t.Helper()
		if _, err := h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "payment", Method: "cash", AmountKobo: amount}, by); err != nil {
			t.Fatal(err)
		}
	}
	pay(50000)
	if _, err = h.CloseShift(ctx, s.ID, ShiftClose{CountedCashKobo: 50000}, by); err != nil {
		t.Fatal(err)
	}
	detail := func(warn bool) {
		t.Helper()
		got, err := h.GetShift(ctx, s.ID, true)
		if err != nil {
			t.Fatal(err)
		}
		var response struct {
			Review bool `json:"review_payments"`
		}
		data, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(data, &response); err != nil {
			t.Fatal(err)
		}
		if got.ExpectedCashKobo != 50000 || got.CountedCashKobo != 50000 || got.CashDiffKobo != 0 || response.Review != warn {
			t.Fatalf("stored cash=%d, detail rows=%d, review=%v, want review=%v", got.ExpectedCashKobo, len(got.Payments), response.Review, warn)
		}
	}
	detail(false)
	pay(10000)
	detail(true)
}
