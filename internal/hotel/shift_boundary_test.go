package hotel

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"
)

// Keep the clock fixed. A later write can have the exact close timestamp.
// A shift from before T193 goes by time: all we can do is warn.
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
	if _, err := h.db.Exec(`UPDATE shifts SET exact = 0`); err != nil {
		t.Fatal(err)
	}
	detail(false)
	pay(10000)
	detail(true)
}

// Payments keep the shift they were taken in, whatever the clock says: two in
// one second on either side of a close, a clock put back, a void afterwards,
// and money taken with no shift open (T193).
func TestPaymentsStayInTheirShift(t *testing.T) {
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
	line := func(kind string, amount int64) int64 {
		t.Helper()
		f, err := h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: kind, Method: "cash", AmountKobo: amount}, by)
		if err != nil {
			t.Fatal(err)
		}
		return f.Lines[len(f.Lines)-1].ID
	}
	open := func() int64 {
		t.Helper()
		s, err := h.OpenShift(ctx, 1000, by)
		if err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	closeAt := func(shift, cash int64) {
		t.Helper()
		if _, err := h.CloseShift(ctx, shift, ShiftClose{CountedCashKobo: cash}, by); err != nil {
			t.Fatal(err)
		}
	}
	check := func(shift, cash int64, rows, late int) {
		t.Helper()
		s, err := h.GetShift(ctx, shift, true)
		if err != nil || s.ExpectedCashKobo != cash || len(s.Payments) != rows || s.LateVoids != late || s.ReviewPayments {
			t.Fatalf("shift %d: cash %d of %d, %d of %d payments, %d late voids, review %v, %v", shift, s.ExpectedCashKobo, cash, len(s.Payments), rows, s.LateVoids, s.ReviewPayments, err)
		}
	}
	line("payment", 700) // before any shift: said nowhere to be missing
	one := open()
	first := line("payment", 5000)
	line("refund", 500)
	closeAt(one, 1000+5000-500)
	line("payment", 300) // the same second, no shift open
	two := open()
	c.advance(-time.Hour) // the computer's clock is put right
	line("payment", 2000)
	c.advance(time.Hour)
	closeAt(two, 3000)
	check(one, 5500, 2, 0)
	check(two, 3000, 1, 0)

	// Voided after it was counted: the handover keeps it, marked, and its
	// totals don't move.
	if _, err := h.VoidFolioLine(ctx, b.Ref, first, "wrong guest", by); err != nil {
		t.Fatal(err)
	}
	check(one, 5500, 2, 1)
	if s, _ := h.GetShift(ctx, one, true); s.LateVoidsKobo != 5000 {
		t.Fatal(s.LateVoidsKobo)
	}
	// Voided while the shift is open: it just isn't there.
	three := open()
	gone := line("payment", 900)
	if _, err := h.VoidFolioLine(ctx, b.Ref, gone, "typed twice", by); err != nil {
		t.Fatal(err)
	}
	closeAt(three, 1000)
	check(three, 1000, 0, 0)

	out, err := h.OutsideShifts(ctx, 1, 20)
	if err != nil || out.Total != 2 {
		t.Fatalf("money outside a shift: %+v %v", out, err)
	}
	for _, q := range []string{`UPDATE folio_lines SET shift_id = 99 WHERE shift_id != 0`, `UPDATE folio_lines SET shift_id = 0 WHERE shift_id != 0`} {
		if _, err := h.db.Exec(q); err == nil {
			t.Error("a payment was moved to another shift:", q)
		}
	}
}

// Payments and closes at the same moment: every payment is in exactly one
// shift or in none, and each close adds up to what it holds.
func TestPaymentsRaceTheClose(t *testing.T) {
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
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 25 {
				if _, err := h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "payment", Method: "cash", AmountKobo: 100}, by); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	for range 15 {
		s, err := h.OpenShift(ctx, 0, by)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.CloseShift(ctx, s.ID, ShiftClose{Note: "race"}, by); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	var inShifts, outside, wrong int64
	h.db.QueryRow(`SELECT coalesce(sum(cash_in_kobo), 0) FROM shifts`).Scan(&inShifts)
	h.db.QueryRow(`SELECT coalesce(sum(amount_kobo), 0) FROM folio_lines WHERE kind = 'payment' AND shift_id = 0`).Scan(&outside)
	h.db.QueryRow(`SELECT count(*) FROM shifts s WHERE cash_in_kobo != (SELECT coalesce(sum(amount_kobo), 0) FROM folio_lines WHERE shift_id = s.id)`).Scan(&wrong)
	if inShifts+outside != 100*100 || wrong != 0 {
		t.Fatalf("%d in shifts and %d outside, want 10000 in all; %d shifts don't add up", inShifts, outside, wrong)
	}
}
