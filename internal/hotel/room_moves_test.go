package hotel

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
	"time"
)

// Changing room from a date (T64, T176). Rooms cost ₦25,000 a night, and
// "Deluxe" ₦40,000. The clock starts on Tuesday 1 December 2026.

type moveWorld struct {
	*testing.T
	h     *Hotel
	c     *clock
	rooms map[string]int64
}

func newMoveWorld(t *testing.T) *moveWorld {
	t.Helper()
	w := &moveWorld{T: t, c: &clock{time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}, rooms: map[string]int64{}}
	w.h = newTestHotel(t, w.c)
	seed(t, w.h, "101", "102", "103")
	ctx := context.Background()
	rt, err := w.h.SaveRoomType(ctx, RoomType{Name: "Deluxe", RateKobo: 40_000_00, SellOnline: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.h.SaveRoom(ctx, Room{Number: "205", RoomTypeID: rt.ID, Active: true}); err != nil {
		t.Fatal(err)
	}
	list, _ := w.h.ListRooms(ctx)
	for _, r := range list {
		w.rooms[r.Number] = r.ID
	}
	return w
}

func day(n int) string { return fmt.Sprintf("2026-12-%02d", n) }

func (w *moveWorld) book(room string, in, out int, now bool) Booking {
	w.Helper()
	b, err := w.h.CreateDeskBooking(context.Background(), DeskBooking{RoomID: w.rooms[room], CheckIn: day(in), CheckOut: day(out), Guest: guest, CheckInNow: now})
	if err != nil {
		w.Fatal(err)
	}
	return b
}

func (w *moveWorld) canBook(room string, in, out int) bool {
	w.Helper()
	tx, err := w.h.db.Begin()
	if err != nil {
		w.Fatal(err)
	}
	defer tx.Rollback()
	ok, err := roomIsFree(tx, w.rooms[room], day(in), day(out), ts(w.h.now()), 0)
	if err != nil {
		w.Fatal(err)
	}
	// The list the desk chooses from must say the same.
	tx.Rollback()
	list, err := w.h.FreeRooms(context.Background(), day(in), day(out))
	if err != nil {
		w.Fatal(err)
	}
	listed := false
	for _, r := range list {
		listed = listed || r.Number == room
	}
	if listed != ok {
		w.Fatalf("room %s on %d to %d: free %v, listed %v", room, in, out, ok, listed)
	}
	return ok
}

func (w *moveWorld) move(ref, room string, from int, pricing string) (StayChange, error) {
	return w.h.ChangeStay(context.Background(), ref, StayChangeRequest{RoomID: w.rooms[room], From: day(from), Pricing: pricing, Reason: "AC broken", By: Actor{ID: 1, Name: "Amaka"}}, false)
}

// where is "101:1-4 205:4-6" and the room the guest is in now.
func (w *moveWorld) where(ref string) string {
	w.Helper()
	f, err := w.h.Folio(context.Background(), ref)
	if err != nil {
		w.Fatal(err)
	}
	s := ""
	for _, r := range f.Rooms {
		s += r.Number + ":" + strings.TrimLeft(r.From[8:], "0") + "-" + strings.TrimLeft(r.To[8:], "0") + " "
	}
	return s + "in " + f.Booking.RoomNumber
}

func (w *moveWorld) want(ref, where string, kobo int64) {
	w.Helper()
	b, _ := w.h.GetBooking(context.Background(), ref)
	if got := w.where(ref); got != where || b.TotalKobo != kobo {
		w.Fatalf("%s at %s, want %s at %s", got, nairaText(b.TotalKobo), where, nairaText(kobo))
	}
}

func (w *moveWorld) to(d int) { w.c.t = time.Date(2026, 12, d, 9, 0, 0, 0, time.UTC) }

func TestMovePlannedThenDone(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	b := w.book("101", 1, 6, true)
	if _, err := w.h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "payment", Method: "cash", AmountKobo: 50_000_00}, Actor{ID: 1}); err != nil {
		t.Fatal(err)
	}
	p, err := w.h.ChangeStay(ctx, b.Ref, StayChangeRequest{RoomID: w.rooms["205"], From: day(4)}, true)
	if err != nil || p.From != day(4) || p.NewTotalKobo != b.TotalKobo {
		t.Fatalf("preview: %+v %v", p, err)
	}
	w.want(b.Ref, "in 101", 125_000_00) // nothing saved
	if _, err := w.move(b.Ref, "205", 4, "keep"); err != nil {
		t.Fatal(err)
	}
	w.want(b.Ref, "101:1-4 205:4-6 in 101", 125_000_00) // same bill, still in 101
	if !w.canBook("101", 4, 6) || w.canBook("101", 3, 5) || !w.canBook("205", 1, 4) || w.canBook("205", 5, 6) {
		t.Fatal("the wrong nights are free")
	}
	// Online search and the desk count the same rooms.
	on, err := w.h.OpenNights(ctx)
	if err != nil || len(on.types) == 0 {
		t.Fatal(err)
	}
	if n, _ := w.h.FreeOfType(ctx, 1, day(4), day(5)); n != 3 {
		t.Fatalf("%d Standard rooms free after the move", n)
	}
	cal, _ := w.h.Calendar(ctx, day(1), 14)
	if len(cal.Stays) != 2 || cal.Stays[0].CheckOut != day(4) || cal.Stays[1].CheckIn != day(4) {
		t.Fatalf("calendar: %+v", cal.Stays)
	}
	// Sending it again changes nothing.
	if _, err := w.move(b.Ref, "205", 4, "keep"); CodeOf(err) != "invalid" || !strings.Contains(err.Error(), "nothing to change") {
		t.Fatal(err)
	}
	other := w.book("101", 4, 6, false) // sold to somebody else

	w.to(4)
	board, _ := w.h.RoomBoard(ctx)
	for _, r := range board {
		if r.Number == "101" && (r.Current == nil || r.Current.MoveTo != "205") || r.Number == "205" && r.State != "blocked" {
			t.Fatalf("board on the day: %+v", r)
		}
	}
	if _, err := w.h.CheckIn(ctx, other.Ref); CodeOf(err) != "room_occupied" {
		t.Fatal("the next guest went into an occupied room:", err)
	}
	if _, err := w.move(b.Ref, "205", 4, "keep"); err != nil {
		t.Fatal(err)
	}
	w.want(b.Ref, "101:1-4 205:4-6 in 205", 125_000_00)
	if roomHK(t, w.h, w.rooms["101"]) != "dirty" {
		t.Fatal("101 isn't to be cleaned")
	}
	f, _ := w.h.Folio(ctx, b.Ref)
	if f.PaymentsKobo != 50_000_00 || len(f.Lines) != 1 || len(f.Changes) != 2 || f.Changes[0].From != day(4) {
		t.Fatalf("bill: %+v", f)
	}
	// Longer: only 205 is asked. Shorter than the move: 205 is let go.
	if _, err := w.h.ChangeStay(ctx, b.Ref, StayChangeRequest{CheckOut: day(8)}, false); err != nil {
		t.Fatal(err)
	}
	w.want(b.Ref, "101:1-4 205:4-8 in 205", 205_000_00) // two more nights at 205's own price
	if _, err := w.h.CheckOut(ctx, b.Ref, true); err != nil {
		t.Fatal(err)
	}
	if !w.canBook("205", 4, 8) {
		t.Fatal("205 is still held after the guest left")
	}
}

func TestMoveNowKeepsHistory(t *testing.T) {
	w := newMoveWorld(t)
	b := w.book("101", 1, 6, true)
	w.to(3)
	// The older way, without a date: past nights now stay in 101.
	if _, err := w.h.ChangeStay(context.Background(), b.Ref, StayChangeRequest{RoomID: w.rooms["102"]}, false); err != nil {
		t.Fatal(err)
	}
	w.want(b.Ref, "101:1-3 102:3-6 in 102", 125_000_00)
	// A third room later, and back out of that plan.
	if _, err := w.move(b.Ref, "205", 5, "keep"); err != nil {
		t.Fatal(err)
	}
	w.want(b.Ref, "101:1-3 102:3-5 205:5-6 in 102", 125_000_00)
	if _, err := w.move(b.Ref, "102", 5, "keep"); err != nil {
		t.Fatal(err)
	}
	w.want(b.Ref, "101:1-3 102:3-6 in 102", 125_000_00)
	if !w.canBook("205", 5, 6) {
		t.Fatal("the dropped plan still holds 205")
	}
	// Moved on the day of arrival: one room, no rows.
	c := w.book("103", 3, 5, true)
	if _, err := w.move(c.Ref, "205", 3, "keep"); err != nil {
		t.Fatal(err)
	}
	w.want(c.Ref, "in 205", 50_000_00)
}

func TestMovePrices(t *testing.T) {
	for pricing, want := range map[string]int64{"keep": 125_000_00, "list": 75_000_00 + 2*40_000_00, "rate": 75_000_00 + 2*30_000_00} {
		w := newMoveWorld(t)
		b := w.book("101", 1, 6, true)
		if _, err := w.h.ChangeStay(context.Background(), b.Ref, StayChangeRequest{RoomID: w.rooms["205"], From: day(4), Pricing: pricing, RateKobo: 30_000_00}, false); err != nil {
			t.Fatal(pricing, err)
		}
		w.want(b.Ref, "101:1-4 205:4-6 in 101", want)
		w.to(4) // doing what was planned costs nothing more
		if _, err := w.move(b.Ref, "205", 4, "keep"); err != nil {
			t.Fatal(err)
		}
		w.want(b.Ref, "101:1-4 205:4-6 in 205", want)
	}
}

func TestMoveRefused(t *testing.T) {
	w := newMoveWorld(t)
	b := w.book("101", 1, 6, true)
	w.book("205", 5, 7, false)
	w.h.db.Exec(`UPDATE rooms SET hk_status='out_of_order' WHERE number='103'`)
	w.to(2)
	for name, c := range map[string]struct {
		room string
		from int
		say  string
	}{
		"taken on one night": {"205", 4, "already booked"}, "out of order": {"103", 4, "out of order"}, "in the past": {"102", 1, "in the past"},
		"on the day of leaving": {"102", 6, "before the day of leaving"}, "the same room": {"101", 4, "nothing to change"},
	} {
		if _, err := w.move(b.Ref, c.room, c.from, "keep"); err == nil || !strings.Contains(err.Error(), c.say) {
			t.Errorf("%s: %v", name, err)
		}
	}
	w.want(b.Ref, "in 101", 125_000_00)
	var n int
	w.h.db.QueryRow(`SELECT (SELECT count(*) FROM booking_rooms)+(SELECT count(*) FROM stay_changes)`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d rows left by refused moves", n)
	}
	w.h.CheckOut(context.Background(), b.Ref, true)
	if _, err := w.move(b.Ref, "102", 4, "keep"); CodeOf(err) != "bad_state" {
		t.Fatal("moved a guest who left:", err)
	}
}

// A guest who comes after their first room's nights goes to the second.
func TestLateArrivalAfterTheMove(t *testing.T) {
	w := newMoveWorld(t)
	b := w.book("101", 2, 6, false)
	if _, err := w.move(b.Ref, "102", 4, "keep"); err != nil {
		t.Fatal(err)
	}
	w.want(b.Ref, "101:2-4 102:4-6 in 101", 100_000_00)
	w.to(4)
	if _, err := w.h.CheckIn(context.Background(), b.Ref); err != nil {
		t.Fatal(err)
	}
	w.want(b.Ref, "101:2-4 102:4-6 in 102", 100_000_00)
	// Cancelling a planned one lets every night go.
	c := w.book("205", 10, 14, false)
	if _, err := w.move(c.Ref, "103", 12, "keep"); err != nil {
		t.Fatal(err)
	}
	w.h.Cancel(context.Background(), c.Ref, "")
	if !w.canBook("205", 10, 14) || !w.canBook("103", 10, 14) {
		t.Fatal("a cancelled stay still holds a room")
	}
}

// The plan's day passes and nobody moved: the nights slept count where the
// guest was.
func TestMoveDoneLate(t *testing.T) {
	w := newMoveWorld(t)
	b := w.book("101", 1, 7, true)
	if _, err := w.move(b.Ref, "205", 3, "keep"); err != nil {
		t.Fatal(err)
	}
	w.to(5)
	if _, err := w.move(b.Ref, "205", 5, "keep"); err != nil {
		t.Fatal(err)
	}
	w.want(b.Ref, "101:1-5 205:5-7 in 205", 150_000_00)
}

// The VPS copy, and a new computer made from it, know both rooms.
func TestMovesReachTheCopy(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	b := w.book("101", 1, 6, true)
	w.move(b.Ref, "205", 4, "keep")
	w.move(b.Ref, "102", 5, "keep")
	w.move(b.Ref, "205", 5, "keep") // drops and adds rows
	copyDB := newTestHotel(t, w.c)
	list, err := w.h.ChangesAfter(ctx, 0, 10000)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 { // sent twice
		if _, err := copyDB.ApplyChanges(ctx, list); err != nil {
			t.Fatal(err)
		}
	}
	snap, last, err := copyDB.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fresh := newTestHotel(t, w.c)
	if err := fresh.Restore(ctx, snap, last); err != nil {
		t.Fatal(err)
	}
	for name, h := range map[string]*Hotel{"copy": copyDB, "new computer": fresh} {
		o := &moveWorld{T: t, h: h, c: w.c, rooms: w.rooms}
		if got := o.where(b.Ref); got != "101:1-4 205:4-6 in 101" {
			t.Errorf("%s: %s", name, got)
		}
		if !o.canBook("101", 4, 6) || o.canBook("205", 4, 5) || !o.canBook("102", 5, 6) {
			t.Errorf("%s has the wrong nights free", name)
		}
	}
}

// Eight months of 1,300 random bookings, moves, changes, arrivals, departures,
// cancellations and days gone by: no night is ever sold twice, and every stay
// has one room each night.
func TestMovesAtRandom(t *testing.T) {
	done := map[string]int{}
	for month := range uint64(8) {
		randomMoves(t, month, done)
	}
	for _, what := range []string{"book", "move", "change", "check in", "check out", "cancel"} {
		if done[what] < 40 {
			t.Errorf("only %d of %q worked: the test proves little", done[what], what)
		}
	}
	t.Log(done)
}

func randomMoves(t *testing.T, month uint64, done map[string]int) {
	w := newMoveWorld(t)
	ctx := context.Background()
	r := rand.New(rand.NewPCG(176, month))
	names := []string{"101", "102", "103", "205"}
	var refs []string
	today := 1
	note := func(what string, err error) {
		if err == nil {
			done[what]++
		} else if CodeOf(err) == "" {
			t.Fatal(what, err)
		}
	}
	for i := range 1300 {
		in := min(27, today+r.IntN(6))
		out := min(28, in+1+r.IntN(6))
		room := w.rooms[names[r.IntN(4)]]
		ref := ""
		if len(refs) > 0 {
			ref = refs[r.IntN(len(refs))]
		}
		switch r.IntN(10) {
		case 0, 1, 2:
			b, err := w.h.CreateDeskBooking(ctx, DeskBooking{RoomID: room, CheckIn: day(in), CheckOut: day(out), Guest: guest, CheckInNow: in == today && r.IntN(2) == 0})
			note("book", err)
			if err == nil {
				refs = append(refs, b.Ref)
			}
		case 3, 4:
			_, err := w.h.ChangeStay(ctx, ref, StayChangeRequest{RoomID: room, From: day(in), Pricing: []string{"keep", "list"}[r.IntN(2)]}, false)
			note("move", err)
		case 5:
			_, err := w.h.ChangeStay(ctx, ref, StayChangeRequest{CheckOut: day(out), RoomID: []int64{0, room}[r.IntN(2)]}, false)
			note("change", err)
		case 6:
			w.h.db.Exec(`UPDATE rooms SET hk_status='clean' WHERE hk_status='dirty'`)
			_, err := w.h.CheckIn(ctx, ref)
			note("check in", err)
		case 7:
			_, err := w.h.CheckOut(ctx, ref, true)
			note("check out", err)
		case 8:
			if today < 24 && r.IntN(6) == 0 {
				today++
				w.to(today)
			}
		case 9:
			_, err := w.h.Cancel(ctx, ref, "changed plans")
			note("cancel", err)
		}
		// A night sold twice stays sold twice, so looking after every tenth
		// step finds it too, and the suite stays well inside its time limit.
		if i%10 != 9 {
			continue
		}
		var twice, holes, wrong int
		if err := w.h.db.QueryRow(`SELECT
			(SELECT count(*) FROM stay_rooms x JOIN stay_rooms y ON x.room_id=y.room_id AND x.id<y.id AND x.check_in<y.check_out AND y.check_in<x.check_out
				WHERE x.status IN ('confirmed','checked_in') AND y.status IN ('confirmed','checked_in') AND min(x.check_out,y.check_out)>?),
			(SELECT count(*) FROM bookings b WHERE (SELECT sum(julianday(s.check_out)-julianday(s.check_in)) FROM stay_rooms s WHERE s.id=b.id)<>julianday(b.check_out)-julianday(b.check_in)
				OR (SELECT min(s.check_in) FROM stay_rooms s WHERE s.id=b.id)<>b.check_in OR (SELECT max(s.check_out) FROM stay_rooms s WHERE s.id=b.id)<>b.check_out),
			(SELECT count(*) FROM bookings x JOIN bookings y ON x.room_id=y.room_id AND x.id<y.id WHERE x.status='checked_in' AND y.status='checked_in')`, day(today)).Scan(&twice, &holes, &wrong); err != nil {
			t.Fatal(err)
		}
		if twice+holes+wrong > 0 {
			t.Fatalf("by step %d: %d nights sold twice, %d stays with holes, %d rooms with two guests", i, twice, holes, wrong)
		}
	}
}

// At one desk a guest is moved, checked in, checked out and cancelled at the
// same moment while others take the rooms. Whoever comes first wins, and what
// is left makes sense: run with -race.
func TestMoveRaces(t *testing.T) {
	ctx := context.Background()
	ended := map[string]int{}
	for round := range 15 {
		w := newMoveWorld(t)
		b := w.book("101", 1, 5, false)
		start, all := make(chan struct{}), sync.WaitGroup{}
		race := func(what string, f func() error) {
			all.Add(1)
			go func() {
				defer all.Done()
				<-start
				if err := f(); err != nil && CodeOf(err) == "" {
					t.Errorf("%s: %v", what, err)
				}
			}()
		}
		race("move", func() error { _, err := w.move(b.Ref, "205", 1+round%3, "keep"); return err })
		race("move elsewhere", func() error { _, err := w.move(b.Ref, "102", 2, "list"); return err })
		race("check in", func() error { _, err := w.h.CheckIn(ctx, b.Ref); return err })
		race("cancel", func() error { _, err := w.h.Cancel(ctx, b.Ref, "changed plans"); return err })
		for _, room := range []string{"102", "205"} {
			race("book", func() error {
				_, err := w.h.CreateDeskBooking(ctx, DeskBooking{RoomID: w.rooms[room], CheckIn: day(2), CheckOut: day(4), Guest: guest})
				return err
			})
		}
		close(start)
		all.Wait()
		var status string
		var twice, holes int
		if err := w.h.db.QueryRow(`SELECT (SELECT status FROM bookings WHERE ref = ?1),
			(SELECT count(*) FROM stay_rooms x JOIN stay_rooms y ON x.room_id=y.room_id AND x.id<y.id AND x.check_in<y.check_out AND y.check_in<x.check_out
				WHERE x.status IN ('confirmed','checked_in') AND y.status IN ('confirmed','checked_in')),
			(SELECT sum(julianday(check_out)-julianday(check_in)) <> 4 FROM stay_rooms WHERE ref = ?1)`, b.Ref).Scan(&status, &twice, &holes); err != nil {
			t.Fatal(err)
		}
		ended[status]++
		if twice+holes > 0 || status != "checked_in" && status != "cancelled" {
			t.Fatalf("round %d: %s, %d nights sold twice, holes %d", round, status, twice, holes)
		}
		// Cancelled and here at once can't both have been said to the desk.
		if status == "cancelled" {
			if _, err := w.h.CheckIn(ctx, b.Ref); err == nil {
				t.Fatal("a cancelled guest was checked in")
			}
		}
	}
	t.Log(ended)
}
