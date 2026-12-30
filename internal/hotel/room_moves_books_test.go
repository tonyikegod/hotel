package hotel

import (
	"context"
	"testing"
)

// roomIncome is each room type's income by day, from the hotel's journal for
// December.
func roomIncome(t *testing.T, h *Hotel) map[string]int64 {
	t.Helper()
	list, err := h.Journal(context.Background(), "2026-12-01", "2027-01-01", "", "stay")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int64{}
	for _, e := range list {
		for _, l := range e.Lines {
			if l.Key != "guests" {
				out[e.Date+" "+l.Account] -= l.Kobo
			}
		}
	}
	return out
}

// A guest who moves from a Standard to a Deluxe room earns each kind of room
// its own nights, and nights already in the books stay as they were.
func TestMoveKeepsEachRoomsIncome(t *testing.T) {
	w := newMoveWorld(t)
	b := w.book("101", 1, 6, true) // five nights at ₦25,000
	w.to(3)
	before := roomIncome(t, w.h)
	if _, err := w.move(b.Ref, "205", 3, "keep"); err != nil {
		t.Fatal(err)
	}
	w.to(5)
	after := roomIncome(t, w.h)
	for _, d := range []string{day(1), day(2)} {
		for k, v := range before {
			if k[:10] == d && after[k] != v {
				t.Errorf("%s was %d and is now %d: %v", k, v, after[k], after)
			}
		}
	}
	for _, d := range []string{day(3), day(4), day(5)} {
		if got := after[d+" Rooms - Deluxe"]; got != 25_000_00 {
			t.Errorf("Deluxe on %s earned %d: %v", d, got, after)
		}
	}
	inv, err := w.h.CreateInvoice(context.Background(), b.Ref, "", "Hotel", Actor{Name: "desk"})
	if err != nil {
		t.Fatal(err)
	}
	if r := inv.Snapshot.Folio.Rooms; len(r) != 2 || r[0].Number != "101" || r[1].Number != "205" || r[1].From != day(3) {
		t.Errorf("the invoice doesn't keep both rooms: %+v", r)
	}
}
