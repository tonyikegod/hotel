package hotel

import (
	"context"
	"strings"
	"testing"
	"time"
)

// A cashier's shift counts what they took on bills and at the bar, by
// method; the expected cash is the float plus cash taken less cash paid
// back, and a difference needs a note (T16).
func TestShiftCloseOut(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 13, 7, 0, 0, 0, time.UTC)} // 08:00 in Lagos
	h := newTestHotel(t, c)
	seed(t, h, "101", "102")
	rooms, _ := h.ListRooms(ctx)
	funmiID, _ := h.CreateStaffNamed(ctx, "funmi", "Funmi Ade", "pass-funmi-123", "frontdesk")
	emekaID, _ := h.CreateStaffNamed(ctx, "emeka", "Emeka Obi", "pass-emeka-123", "pos")
	funmi, emeka := Actor{ID: funmiID, Name: "Funmi Ade"}, Actor{ID: emekaID, Name: "Emeka Obi"}

	// Money taken before the shift opens doesn't count.
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-13", CheckOut: "2026-12-15", Guest: guest, CheckInNow: true})
	if err != nil {
		t.Fatal(err)
	}
	h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "payment", Method: "cash", AmountKobo: 1_000_00}, funmi)

	c.advance(time.Minute)
	s, err := h.OpenShift(ctx, 20_000_00, funmi)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.OpenShift(ctx, 0, funmi); CodeOf(err) != "bad_state" || !strings.Contains(err.Error(), "08:01") {
		t.Fatalf("second open shift: %v", err)
	}
	if _, err := h.OpenShift(ctx, -1, emeka); CodeOf(err) != "invalid" {
		t.Fatalf("negative float: %v", err)
	}

	c.advance(time.Hour)
	pay := func(kind, method string, kobo int64, by Actor) {
		t.Helper()
		if _, err := h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: kind, Method: method, AmountKobo: kobo, Description: kind}, by); err != nil {
			t.Fatal(err)
		}
	}
	pay("payment", "cash", 30_000_00, funmi)
	pay("payment", "pos", 15_000_00, funmi)
	pay("payment", "transfer", 5_000_00, funmi)
	pay("refund", "cash", 2_500_00, funmi)
	pay("payment", "cash", 9_000_00, emeka) // someone else's: not in Funmi's drawer
	// A payment voided during the shift doesn't count.
	f, _ := h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "payment", Method: "cash", AmountKobo: 4_000_00}, funmi)
	if _, err := h.VoidFolioLine(ctx, b.Ref, f.Lines[len(f.Lines)-1].ID, "typed twice", Actor{Name: "Boss"}); err != nil {
		t.Fatal(err)
	}
	// A bar bill split between cash and the card terminal, taken by Funmi.
	bar, _ := h.SaveOutlet(ctx, Outlet{Name: "Bar", Active: true})
	beer, _ := h.SaveMenuItem(ctx, MenuItem{OutletID: bar.ID, Name: "Beer", PriceKobo: 1_500_00, Active: true})
	o, _ := h.OpenOrder(ctx, bar.ID, "Pool", funmi)
	h.AddToOrder(ctx, o.Ref, beer.ID, 4, "", funmi)
	if _, err := h.PaySplit(ctx, o.Ref, []SplitPart{{AmountKobo: 4_000_00, Method: "cash"}, {AmountKobo: 2_000_00, Method: "pos"}}, funmi); err != nil {
		t.Fatal(err)
	}

	cur, err := h.CurrentShift(ctx, funmiID)
	if err != nil || cur == nil || cur.ID != s.ID {
		t.Fatalf("current shift: %+v %v", cur, err)
	}
	// Cash: ₦20,000 float + ₦30,000 + ₦4,000 bar − ₦2,500 refund = ₦51,500.
	if cur.CashInKobo != 34_000_00 || cur.CashOutKobo != 2_500_00 || cur.POSKobo != 17_000_00 || cur.TransferKobo != 5_000_00 ||
		cur.ExpectedCashKobo != 51_500_00 {
		t.Fatalf("running totals: %+v", cur)
	}
	if none, _ := h.CurrentShift(ctx, emekaID); none != nil {
		t.Fatal("Emeka has no shift open")
	}

	// ₦500 short: a note is needed.
	c.advance(8 * time.Hour)
	short := ShiftClose{CountedCashKobo: 51_000_00}
	if _, err := h.CloseShift(ctx, s.ID, short, funmi); CodeOf(err) != "note_needed" || !strings.Contains(err.Error(), "₦500 short") {
		t.Fatalf("difference without a note: %v", err)
	}
	pos := int64(17_000_00)
	short.CountedPOSKobo, short.Note = &pos, "gave change twice"
	done, err := h.CloseShift(ctx, s.ID, short, funmi)
	if err != nil {
		t.Fatal(err)
	}
	if done.Open || done.CashDiffKobo != -500_00 || done.POSDiffKobo == nil || *done.POSDiffKobo != 0 || done.TransferDiffKobo != nil ||
		len(done.Payments) != 6 || done.ClosedBy != "Funmi Ade" {
		t.Fatalf("closed shift: %+v", done)
	}
	if _, err := h.CloseShift(ctx, s.ID, ShiftClose{CountedCashKobo: 51_500_00}, funmi); CodeOf(err) != "bad_state" {
		t.Fatalf("closing twice: %v", err)
	}

	// The handover never changes afterwards, even if a payment is voided.
	h.VoidFolioLine(ctx, b.Ref, f.Lines[len(f.Lines)-3].ID, "late correction", Actor{Name: "Boss"})
	later, _ := h.GetShift(ctx, s.ID, false)
	if later.ExpectedCashKobo != 51_500_00 || later.CashDiffKobo != -500_00 {
		t.Fatalf("closed shift changed: %+v", later)
	}
	// The activity log and the admins' bell both have it.
	audit, _ := h.ListAudit(ctx, 20)
	found := false
	for _, a := range audit {
		if a.Action == "shift_closed" && strings.Contains(a.Details, "short ₦500 (gave change twice)") {
			found = true
		}
	}
	if !found {
		t.Fatalf("audit: %+v", audit)
	}
	boss, _ := h.CreateStaffNamed(ctx, "ngozi", "", "pass-ngozi-123", "admin")
	bs, _ := h.GetStaff(ctx, boss)
	if n, _ := h.StaffNotifications(ctx, bs, 20); n.Unread != 1 || !strings.Contains(n.Items[0].Title, "Cash short on Funmi Ade's shift") {
		t.Fatalf("admin bell: %+v", n)
	}

	// A shift that balances closes without a note, and the list shows both.
	c.advance(time.Hour)
	e, _ := h.OpenShift(ctx, 0, emeka)
	if e2, err := h.CloseShift(ctx, e.ID, ShiftClose{CountedCashKobo: 0}, emeka); err != nil || e2.CashDiffKobo != 0 {
		t.Fatalf("balanced shift: %+v %v", e2, err)
	}
	list, err := h.ListShifts(ctx, "2026-12-13", "2026-12-14", 0)
	if err != nil || len(list) != 2 {
		t.Fatalf("list: %+v %v", list, err)
	}
	mine, _ := h.ListShifts(ctx, "2026-12-13", "2026-12-14", emekaID)
	if len(mine) != 1 || mine[0].StaffID != emekaID {
		t.Fatalf("own list: %+v", mine)
	}
}
