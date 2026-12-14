package hotel

import (
	"testing"
	"time"
)

// The cancellation rule (T64): cancel at least 24 hours before arrival and
// everything paid is due back; later, or a no-show, and the hotel keeps
// what the rule says, never more than was paid. The amount is fixed when
// the booking is cancelled.
func TestCancellationRule(t *testing.T) {
	s := newScene(t, "101", "102", "103", "104", "105", "106")
	if r, _ := s.h.CancelRules(s.ctx); r.FreeHours != 24 || r.Keep != KeepPaid {
		t.Fatalf("the default rule: %+v", r)
	}
	// Arrival Mon 14 Dec at 14:00 (check-in time): free until Sun 13 Dec 14:00.
	early := s.book("101", "2026-12-14", "2026-12-16", 50_000_00)
	late := s.book("102", "2026-12-14", "2026-12-16", 50_000_00)
	unpaid := s.book("103", "2026-12-14", "2026-12-16", 0)
	partly := s.book("104", "2026-12-14", "2026-12-16", 10_000_00)

	q, err := s.h.CancelQuote(s.ctx, early.Ref)
	if err != nil || !q.Free || q.RefundKobo != 50_000_00 || q.FreeUntil != "2026-12-13T13:00:00Z" {
		t.Fatalf("quote two days before: %+v %v", q, err)
	}
	s.h.Cancel(s.ctx, early.Ref, "")
	if bal := s.balance(early.Ref); bal != -50_000_00 {
		t.Fatalf("cancelled in time: everything due back, balance %d", bal)
	}

	s.c.advance(28 * time.Hour) // Sun 13 Dec, 14:00 in Lagos: the free time is over
	if q, _ = s.h.CancelQuote(s.ctx, late.Ref); q.Free || q.KeptKobo != 50_000_00 || q.RefundKobo != 0 {
		t.Fatalf("quote 24 hours before: %+v", q)
	}
	for ref, want := range map[string]int64{late.Ref: 50_000_00, unpaid.Ref: 0, partly.Ref: 10_000_00} {
		b, err := s.h.Cancel(s.ctx, ref, "")
		if err != nil || b.CancelFeeKobo != want || s.balance(ref) != 0 {
			t.Errorf("late cancel %s: kept %d (want %d), balance %d, %v", ref, b.CancelFeeKobo, want, s.balance(ref), err)
		}
	}

	// Each hotel sets its own rule: keep one night instead, from now on.
	if _, err := s.h.SetCancelRules(s.ctx, CancelRules{FreeHours: 48, Keep: KeepFirstNight}); err != nil {
		t.Fatal(err)
	}
	if b, _ := s.h.GetBooking(s.ctx, late.Ref); b.CancelFeeKobo != 50_000_00 {
		t.Fatalf("a new rule changed an old cancellation: %d", b.CancelFeeKobo)
	}
	night := s.book("105", "2026-12-14", "2026-12-16", 50_000_00)
	b, _ := s.h.Cancel(s.ctx, night.Ref, "")
	if b.CancelFeeKobo != 25_000_00 || s.balance(night.Ref) != -25_000_00 {
		t.Fatalf("first night kept: %d, balance %d", b.CancelFeeKobo, s.balance(night.Ref))
	}

	// A no-show keeps the same, marked by hand or at Close the day.
	s.h.SetCancelRules(s.ctx, CancelRules{FreeHours: 24, Keep: KeepPaid})
	gone := s.book("106", "2026-12-14", "2026-12-15", 20_000_00)
	s.c.advance(48 * time.Hour) // Tue 15 Dec: Monday's guest never came
	if _, err := s.h.CloseDay(s.ctx, CloseDayRequest{Date: "2026-12-14", NoShows: []string{gone.Ref}, By: s.by}); err != nil {
		t.Fatal(err)
	}
	if b, _ := s.h.GetBooking(s.ctx, gone.Ref); b.Status != "no_show" || b.CancelFeeKobo != 20_000_00 || s.balance(gone.Ref) != 0 {
		t.Fatalf("no-show at Close the day: %+v balance %d", b, s.balance(gone.Ref))
	}

	for _, bad := range []CancelRules{{FreeHours: -1, Keep: KeepPaid}, {FreeHours: 24, Keep: "half"}, {FreeHours: 1000, Keep: KeepPaid}} {
		if _, err := s.h.SetCancelRules(s.ctx, bad); err == nil {
			t.Errorf("saved %+v", bad)
		}
	}
}

// No tax is added to what a hotel keeps from a cancelled booking: it is
// what the guest already paid, so the bill comes to nothing owed.
func TestKeptAmountHasNoTaxOnTop(t *testing.T) {
	s := newScene(t, "101")
	if _, err := s.h.SaveTax(s.ctx, Tax{Name: "VAT", RateBP: 750, AppliesTo: "rooms", Active: true}); err != nil {
		t.Fatal(err)
	}
	b := s.book("101", "2026-12-12", "2026-12-13", 26_875_00) // ₦25,000 + 7.5% VAT
	if bal := s.balance(b.Ref); bal != 0 {
		t.Fatalf("paid in full before cancelling: balance %d", bal)
	}
	got, _ := s.h.Cancel(s.ctx, b.Ref, "")
	if got.CancelFeeKobo != 25_000_00 || s.balance(b.Ref) != -1_875_00 {
		// Kept: never more than the room price; the VAT paid is due back.
		t.Fatalf("kept %d, balance %d", got.CancelFeeKobo, s.balance(b.Ref))
	}
}

// What the hotel kept reaches the VPS copy, so the owner sees it.
func TestKeptAmountReachesTheVPS(t *testing.T) {
	s := newScene(t, "101")
	b := s.book("101", "2026-12-12", "2026-12-13", 25_000_00)
	s.h.Cancel(s.ctx, b.Ref, "")
	dst := newTestHotel(t, s.c)
	changes, _ := s.h.ChangesAfter(s.ctx, 0, 1000)
	if _, err := dst.ApplyChanges(s.ctx, changes); err != nil {
		t.Fatal(err)
	}
	if got, _ := dst.GetBooking(s.ctx, b.Ref); got.CancelFeeKobo != 25_000_00 {
		t.Fatalf("VPS copy: %+v", got)
	}
	if r, _ := dst.CancelRules(s.ctx); r.FreeHours != 24 {
		t.Fatalf("VPS copy of the rule: %+v", r)
	}
}
