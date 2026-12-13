package hotel

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func refsOf(items []DayCloseItem) string {
	refs := make([]string, len(items))
	for i, it := range items {
		refs[i] = it.Ref
	}
	return strings.Join(refs, ",")
}

func TestDayClose(t *testing.T) {
	ctx := context.Background()
	// 10:00 in Lagos on Thursday 10 December.
	c := &clock{time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	rt := seed(t, h, "101", "102", "103", "104")
	rooms, _ := h.ListRooms(ctx)
	desk := Actor{Name: "Amaka"}
	book := func(room int, in, out, name string, now bool, deposit int64) Booking {
		t.Helper()
		d := DeskBooking{RoomID: rooms[room].ID, CheckIn: in, CheckOut: out, CheckInNow: now,
			Guest: Guest{Name: name, Phone: "0803000000" + string(rune('0'+room))}, By: desk}
		if deposit > 0 {
			d.DepositKobo, d.DepositMethod = deposit, "transfer"
		}
		b, err := h.CreateDeskBooking(ctx, d)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	stayer := book(0, "2026-12-10", "2026-12-11", "Chidi Okafor", true, 0)         // should leave on the 11th, doesn't
	noShow := book(1, "2026-12-11", "2026-12-13", "Amina Bello", false, 10_000_00) // never comes
	late := book(2, "2026-12-11", "2026-12-12", "Bisi Ojo", false, 0)              // still expected
	arrived := book(3, "2026-12-11", "2026-12-12", "Emeka Obi", false, 0)

	c.advance(24 * time.Hour) // Friday 11th
	if _, err := h.CheckIn(ctx, arrived.Ref); err != nil {
		t.Fatal(err)
	}
	h.AddFolioLine(ctx, arrived.Ref, FolioLine{Kind: "payment", Method: "cash", AmountKobo: 25_000_00}, desk)
	c.advance(24 * time.Hour) // Saturday 12th, 10:00

	// Nothing closed yet: the first day to close is yesterday.
	p, err := h.DayClosePreview(ctx)
	if err != nil || p.Date != "2026-12-11" || !p.Ready || p.Behind != 1 || p.LastClosed != "" {
		t.Fatalf("preview: %v %+v", err, p)
	}
	if got := refsOf(p.NotArrived); got != noShow.Ref+","+late.Ref {
		t.Fatalf("not arrived: %s", got)
	}
	if got := refsOf(p.Overstays); got != stayer.Ref || p.NotArrived[0].PaidKobo != 10_000_00 {
		t.Fatalf("overstays %s, deposit %d", got, p.NotArrived[0].PaidKobo)
	}

	for _, tc := range []struct{ date, code string }{
		{"2026-12-12", "bad_state"}, // today isn't over
		{"2026-12-10", "bad_state"}, // before the first day that can be closed
		{"12/11/2026", "invalid"},
	} {
		if _, err := h.CloseDay(ctx, CloseDayRequest{Date: tc.date, By: desk}); CodeOf(err) != tc.code {
			t.Fatalf("close %s: %v", tc.date, err)
		}
	}
	// A no-show the desk ticked that isn't on the list stops the whole close.
	if _, err := h.CloseDay(ctx, CloseDayRequest{Date: "2026-12-11", NoShows: []string{noShow.Ref, arrived.Ref}, By: desk}); CodeOf(err) != "conflict" {
		t.Fatalf("checked-in guest marked as no-show: %v", err)
	}
	if b, _ := h.GetBooking(ctx, noShow.Ref); b.Status != "confirmed" {
		t.Fatalf("refused close still marked a no-show: %s", b.Status)
	}

	closed, err := h.CloseDay(ctx, CloseDayRequest{Date: "2026-12-11", NoShows: []string{noShow.Ref}, By: desk})
	if err != nil {
		t.Fatal(err)
	}
	if refsOf(closed.NoShows) != noShow.Ref || refsOf(closed.NotArrived) != late.Ref || refsOf(closed.Overstays) != stayer.Ref ||
		closed.ClosedBy != "Amaka" || closed.Automatic {
		t.Fatalf("close: %+v", closed)
	}
	if b, _ := h.GetBooking(ctx, noShow.Ref); b.Status != "no_show" {
		t.Fatalf("no-show status: %s", b.Status)
	}
	if b, _ := h.GetBooking(ctx, late.Ref); b.Status != "confirmed" {
		t.Fatalf("guest still expected was changed: %s", b.Status)
	}
	// The frozen figures are the day's report, no-show included.
	rep, _ := h.Report(ctx, "2026-12-11", "2026-12-12")
	if !reflect.DeepEqual(closed.Totals, rep) || rep.NoShows != 1 || rep.Payments["cash"] != 25_000_00 {
		t.Fatalf("frozen totals\n%+v\nreport\n%+v", closed.Totals, rep)
	}
	stored, err := h.DayCloseFor(ctx, "2026-12-11")
	if err != nil || !reflect.DeepEqual(stored.Totals, rep) || refsOf(stored.NoShows) != noShow.Ref {
		t.Fatalf("stored close: %v %+v", err, stored)
	}
	if _, err := h.DayCloseFor(ctx, "2026-12-12"); err != ErrNotFound {
		t.Fatalf("open day: %v", err)
	}

	// Once only.
	if _, err := h.CloseDay(ctx, CloseDayRequest{Date: "2026-12-11", By: desk}); CodeOf(err) != "bad_state" {
		t.Fatalf("closed twice: %v", err)
	}
	if p, _ := h.DayClosePreview(ctx); p.Date != "2026-12-12" || p.Ready || p.LastClosed != "2026-12-11" || len(p.NotArrived) != 0 {
		t.Fatalf("preview after close: %+v", p)
	}
	// Two desks closing the same day at the same moment: one wins.
	c.advance(24 * time.Hour) // Sunday 13th
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := h.CloseDay(ctx, CloseDayRequest{Date: "2026-12-12", By: desk}); err == nil {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if wins != 1 {
		t.Fatalf("day closed %d times", wins)
	}

	// The clock goes back to the closed 12th: nothing more lands on it.
	c.t = time.Date(2026, 12, 12, 22, 0, 0, 0, time.UTC) // 23:00 in Lagos
	if _, err := h.AddFolioLine(ctx, arrived.Ref, FolioLine{Kind: "charge", Description: "Laundry", AmountKobo: 2_000_00}, desk); CodeOf(err) != "day_closed" {
		t.Fatalf("bill line on a closed day: %v", err)
	}
	bar, _ := h.SaveOutlet(ctx, Outlet{Name: "Bar", Active: true})
	beer, _ := h.SaveMenuItem(ctx, MenuItem{OutletID: bar.ID, Name: "Star", Category: "Beer", PriceKobo: 1_000_00, Active: true})
	o, _ := h.OpenOrder(ctx, bar.ID, "Table 1", desk)
	h.AddToOrder(ctx, o.Ref, beer.ID, 2, "", desk)
	if _, err := h.PayOrder(ctx, o.Ref, "cash", desk); CodeOf(err) != "day_closed" {
		t.Fatalf("bar sale on a closed day: %v", err)
	}
	// Money a guest already paid online is always recorded.
	hold, err := h.Hold(ctx, HoldRequest{RequestID: "web-1", RoomTypeID: rt.ID, CheckIn: "2026-12-20", CheckOut: "2026-12-21", Guest: guest}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Confirm(ctx, hold.Ref, "PSK-1", 25_000_00); err != nil {
		t.Fatalf("online payment refused: %v", err)
	}
	if f, _ := h.Folio(ctx, hold.Ref); f.PaymentsKobo != 25_000_00 {
		t.Fatalf("online payment: %+v", f)
	}
	c.t = time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
	if _, err := h.PayOrder(ctx, o.Ref, "cash", desk); err != nil {
		t.Fatalf("bar sale with the clock right: %v", err)
	}
}

func TestAutomaticDayClose(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101", "102")
	rooms, _ := h.ListRooms(ctx)
	expected, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-14",
		Guest: Guest{Name: "Bisi Ojo", Phone: "08031112222"}, DepositKobo: 5_000_00, DepositMethod: "transfer"})
	unpaid, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[1].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-13",
		Guest: Guest{Name: "Tunde Bello", Phone: "08034445555"}})

	for _, bad := range []string{"13:00", "2:00", "noon"} {
		if _, err := h.SetDayCloseSettings(ctx, DayCloseSettings{Auto: true, Time: bad}); CodeOf(err) != "invalid" {
			t.Fatalf("time %q accepted: %v", bad, err)
		}
	}
	if s, _ := h.DayCloseSettings(ctx); s.Auto || s.Time != "02:00" || !s.NoShowUnpaid {
		t.Fatalf("default settings: %+v", s)
	}
	// Off by default: nothing happens.
	c.t = time.Date(2026, 12, 13, 4, 0, 0, 0, time.UTC)
	if done, err := h.AutoClose(ctx); err != nil || len(done) != 0 {
		t.Fatalf("closed while switched off: %v %d", err, len(done))
	}
	if _, err := h.SetDayCloseSettings(ctx, DayCloseSettings{Auto: true, Time: "02:00", NoShowUnpaid: true}); err != nil {
		t.Fatal(err)
	}

	c.t = time.Date(2026, 12, 13, 0, 30, 0, 0, time.UTC) // 01:30 in Lagos: not yet
	if done, _ := h.AutoClose(ctx); len(done) != 0 {
		t.Fatalf("closed before its time: %d", len(done))
	}
	c.t = time.Date(2026, 12, 13, 1, 30, 0, 0, time.UTC) // 02:30
	done, err := h.AutoClose(ctx)
	if err != nil || len(done) != 1 || done[0].Date != "2026-12-12" || !done[0].Automatic || done[0].ClosedBy != "system" {
		t.Fatalf("automatic close: %v %+v", err, done)
	}
	// The guest who paid nothing is a no-show and their room is free again;
	// the guest who paid a deposit is left for the desk to decide.
	if refsOf(done[0].NotArrived) != expected.Ref || refsOf(done[0].NoShows) != unpaid.Ref {
		t.Fatalf("automatic close no-shows: %+v", done[0])
	}
	if b, _ := h.GetBooking(ctx, expected.Ref); b.Status != "confirmed" {
		t.Fatalf("automatic close changed a paid booking: %s", b.Status)
	}
	if b, _ := h.GetBooking(ctx, unpaid.Ref); b.Status != "no_show" {
		t.Fatalf("unpaid guest who didn't arrive: %s", b.Status)
	}
	if done[0].Totals.NoShows != 1 || !strings.Contains(done[0].AuditText(), unpaid.Ref) {
		t.Fatalf("no-show not in the close's figures: %+v", done[0].Totals)
	}
	if again, _ := h.AutoClose(ctx); len(again) != 0 {
		t.Fatalf("closed again: %d", len(again))
	}
	audit, _ := h.ListAudit(ctx, 10)
	if len(audit) == 0 || audit[0].Action != "day_closed" || audit[0].StaffName != "system" || !strings.Contains(audit[0].Details, "automatic") {
		t.Fatalf("audit: %+v", audit)
	}

	// The computer was off for three days: it catches up, in order.
	c.t = time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC)
	done, err = h.AutoClose(ctx)
	if err != nil || len(done) != 3 || done[0].Date != "2026-12-13" || done[2].Date != "2026-12-15" {
		t.Fatalf("catch up: %v %+v", err, done)
	}
	list, _ := h.DayCloses(ctx, 10)
	if len(list) != 4 || list[0].Date != "2026-12-15" || list[3].Date != "2026-12-12" {
		t.Fatalf("list: %+v", list)
	}

	// The VPS copy has every close, and the restore order covers the table.
	dst := newTestHotel(t, c)
	changes, _ := h.ChangesAfter(ctx, 0, 10000)
	if _, err := dst.ApplyChanges(ctx, changes); err != nil {
		t.Fatal(err)
	}
	if rc, err := dst.DayCloseFor(ctx, "2026-12-12"); err != nil || refsOf(rc.NotArrived) != expected.Ref || !rc.Automatic {
		t.Fatalf("replica close: %v %+v", err, rc)
	}
	if got, _ := dst.DayCloses(ctx, 10); len(got) != 4 {
		t.Fatalf("replica closes: %d", len(got))
	}
}

// The hotel can leave every no-show to the desk; a close by hand marks only
// the guests the desk picks, as before (docs/decisions.md, decision 3).
func TestAutoCloseNoShowsCanBeSwitchedOff(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101", "102")
	rooms, _ := h.ListRooms(ctx)
	first, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-13", Guest: guest})
	second, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[1].ID, CheckIn: "2026-12-13", CheckOut: "2026-12-14", Guest: guest})

	// By hand, nothing picked: nobody becomes a no-show, paid or not.
	c.t = time.Date(2026, 12, 13, 8, 0, 0, 0, time.UTC)
	closed, err := h.CloseDay(ctx, CloseDayRequest{Date: "2026-12-12", By: Actor{Name: "Desk"}})
	if err != nil || len(closed.NoShows) != 0 || refsOf(closed.NotArrived) != first.Ref {
		t.Fatalf("close by hand: %v %+v", err, closed)
	}
	// Automatic, with the hotel's choice to leave no-shows to the desk.
	if _, err := h.SetDayCloseSettings(ctx, DayCloseSettings{Auto: true, Time: "02:00", NoShowUnpaid: false}); err != nil {
		t.Fatal(err)
	}
	if s, _ := h.DayCloseSettings(ctx); s.NoShowUnpaid {
		t.Fatal("the switch didn't stay off")
	}
	c.t = time.Date(2026, 12, 14, 2, 0, 0, 0, time.UTC)
	done, err := h.AutoClose(ctx)
	if err != nil || len(done) != 1 || len(done[0].NoShows) != 0 || refsOf(done[0].NotArrived) != first.Ref+","+second.Ref {
		t.Fatalf("automatic close with no-shows left to the desk: %v %+v", err, done)
	}
	for _, ref := range []string{first.Ref, second.Ref} {
		if b, _ := h.GetBooking(ctx, ref); b.Status != "confirmed" {
			t.Fatalf("%s became %s", ref, b.Status)
		}
	}
}

// A closed day's figures are final: a bill line from that day can't be
// voided; the mistake is corrected with a new line today
// (docs/decisions.md, decision 4).
func TestNoVoidsOnClosedDays(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101")
	rooms, _ := h.ListRooms(ctx)
	desk := Actor{Name: "Desk"}
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-15", Guest: guest, CheckInNow: true})
	if err != nil {
		t.Fatal(err)
	}
	f, _ := h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "charge", Description: "Laundry", AmountKobo: 3_000_00}, desk)
	laundry := f.Lines[len(f.Lines)-1].ID
	f, _ = h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "payment", Method: "cash", AmountKobo: 20_000_00}, desk)
	cash := f.Lines[len(f.Lines)-1].ID

	// Late in the evening of the 12th (22:30 in Lagos) a minibar charge goes on.
	c.t = time.Date(2026, 12, 12, 21, 30, 0, 0, time.UTC)
	f, _ = h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "charge", Description: "Minibar", AmountKobo: 1_500_00}, desk)
	minibar := f.Lines[len(f.Lines)-1].ID

	// The 12th is closed the next morning.
	c.t = time.Date(2026, 12, 13, 8, 0, 0, 0, time.UTC)
	if _, err := h.CloseDay(ctx, CloseDayRequest{Date: "2026-12-12", By: desk}); err != nil {
		t.Fatal(err)
	}
	for id, fix := range map[int64]string{laundry: "a discount", cash: "a refund", minibar: "a discount"} {
		_, err := h.VoidFolioLine(ctx, b.Ref, id, "wrong guest", desk)
		if CodeOf(err) != "day_closed" || !strings.Contains(err.Error(), "2026-12-12") || !strings.Contains(err.Error(), fix) {
			t.Fatalf("void of line %d on a closed day: %v", id, err)
		}
	}
	// The bill shows which lines are locked; nothing changed.
	f, _ = h.Folio(ctx, b.Ref)
	for _, l := range f.Lines {
		if !l.Locked || l.Voided {
			t.Fatalf("line %+v after the close", l)
		}
	}
	// The correction goes on today, and today's lines can still be voided.
	f, err = h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "discount", Description: "Laundry charged in error", AmountKobo: 3_000_00}, desk)
	if err != nil {
		t.Fatal(err)
	}
	today := f.Lines[len(f.Lines)-1]
	if today.Locked {
		t.Fatal("today's line is locked")
	}
	if f, err = h.VoidFolioLine(ctx, b.Ref, today.ID, "typed twice", desk); err != nil || !f.Lines[len(f.Lines)-1].Voided {
		t.Fatalf("void of today's line: %v", err)
	}
	// Unknown lines are still "not found", not "closed".
	if _, err := h.VoidFolioLine(ctx, b.Ref, 9999, "x", desk); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing line: %v", err)
	}
}
