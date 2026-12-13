package hotel

import (
	"context"
	"testing"
	"time"
)

// The daily email's "money still owed" (T30): guests in the house who owe,
// and guests who left owing in the last 30 days, largest first.
func TestMoneyOwed(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101", "102", "103")
	rooms, _ := h.ListRooms(ctx)
	desk := Actor{ID: 1, Name: "Amaka"}

	// Ada: 2 nights at ₦25,000 with ₦20,000 paid, so she owes ₦30,000.
	ada, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-14",
		Guest: Guest{Name: "Ada Obi", Phone: "+2348000000001"}, CheckInNow: true, DepositKobo: 20_000_00, DepositMethod: "cash", By: desk})
	if err != nil {
		t.Fatal(err)
	}
	// Bola paid in full: not listed.
	if _, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[1].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-13",
		Guest: Guest{Name: "Bola Ade", Phone: "+2348000000002"}, CheckInNow: true, DepositKobo: 25_000_00, DepositMethod: "pos", By: desk}); err != nil {
		t.Fatal(err)
	}
	// Chidi left owing ₦25,000; a manager forced the check-out.
	chidi, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[2].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-13",
		Guest: Guest{Name: "Chidi Eze", Phone: "+2348000000003"}, CheckInNow: true, By: desk})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.CheckOut(ctx, chidi.Ref, true); err != nil {
		t.Fatal(err)
	}

	owed, total, err := h.MoneyOwed(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(owed) != 2 || total != 55_000_00 {
		t.Fatalf("owed %d, total %d: %+v", len(owed), total, owed)
	}
	if owed[0].Booking.Ref != ada.Ref || owed[0].BalanceKobo != 30_000_00 || owed[0].Booking.Status != "checked_in" {
		t.Fatalf("first: %+v", owed[0])
	}
	if owed[1].Booking.Ref != chidi.Ref || owed[1].BalanceKobo != 25_000_00 || owed[1].Booking.Status != "checked_out" {
		t.Fatalf("second: %+v", owed[1])
	}

	// Once Ada pays she drops off; a month later so does Chidi's old debt.
	if _, err := h.AddFolioLine(ctx, ada.Ref, FolioLine{Kind: "payment", Method: "cash", AmountKobo: 30_000_00}, desk); err != nil {
		t.Fatal(err)
	}
	if owed, total, _ = h.MoneyOwed(ctx); len(owed) != 1 || total != 25_000_00 {
		t.Fatalf("after Ada paid: %d %d", len(owed), total)
	}
	c.advance(32 * 24 * time.Hour)
	if owed, _, _ = h.MoneyOwed(ctx); len(owed) != 0 {
		t.Fatalf("a debt from over 30 days ago is still listed: %+v", owed)
	}
}
