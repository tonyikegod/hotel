package hotel

import (
	"fmt"
	"math/rand/v2"
	"testing"
	"time"
)

// The summary must say what the database says, for any stay, whatever has
// happened to the rooms: bookings, holds that run out, guests in the room,
// overstays, rooms out of order or off sale, other sites' calendars.
func TestOpenNightsAgreeWithAvailability(t *testing.T) {
	h, c, double, suite := roomsHotel(t)
	for i := range 6 {
		if _, err := h.SaveRoom(ctx, Room{Number: fmt.Sprint(110 + i), RoomTypeID: double.ID, Active: i != 5, HKStatus: "clean"}); err != nil {
			t.Fatal(err)
		}
	}
	rnd := rand.New(rand.NewPCG(1, 2))
	day := func(n int) string { return c.t.In(lagosLoc).AddDate(0, 0, n).Format(dateLayout) }
	check := func(when string) {
		t.Helper()
		o, err := h.OpenNights(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for range 60 {
			a := rnd.IntN(20)
			in, out := day(a), day(a+1+rnd.IntN(5))
			list, err := h.Availability(ctx, in, out, true)
			if err != nil {
				t.Fatal(err)
			}
			for guests := 1; guests <= 4; guests++ {
				want := 0
				for _, x := range list {
					if x.Capacity >= guests {
						want += x.Free
					}
				}
				got := o.Fit(StayWanted{in, out, guests, 0, 1})
				least := int64(0)
				for _, x := range list {
					if x.Capacity >= guests && x.Free > 0 && (least == 0 || x.GrandKobo < least) {
						least = x.GrandKobo
					}
				}
				if got.Rooms == 1 && got.TotalKobo != least {
					t.Fatalf("%s: %s to %s for %d: %d kobo from memory, the hotel asks %d", when, in, out, guests, got.TotalKobo, least)
				}
				if got.Rooms == 1 && got.Left != want || got.Rooms != 1 && want != 0 {
					t.Fatalf("%s: %s to %s for %d: summary %+v, database %d free", when, in, out, guests, got, want)
				}
			}
		}
	}
	check("empty")
	// Weekend prices, seasons for one kind and for all, up and down, and a tax
	// that starts later: the totals must still be the hotel's own.
	for i, rt := range []RoomType{double, suite} {
		rt.WeekendRateKobo = rt.RateKobo + int64(i+1)*333_300
		if _, err := h.SaveRoomType(ctx, rt); err != nil {
			t.Fatal(err)
		}
	}
	for _, x := range []Season{{Name: "All up", StartDate: day(3), EndDate: day(9), AdjustPct: 17}, {Name: "Doubles", StartDate: day(6), EndDate: day(7), RoomTypeID: &double.ID, RateKobo: 9_100_000},
		{Name: "Off", StartDate: day(1), EndDate: day(12), RoomTypeID: &suite.ID, AdjustPct: -50}, {Name: "Later", StartDate: day(8), EndDate: day(15), AdjustPct: -13}} {
		x.Active = true
		if _, err := h.SaveSeason(ctx, x); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.SaveTax(ctx, Tax{Name: "Tourism levy", RateBP: 333, AppliesTo: "all", Active: true, EffectiveFrom: day(5)}); err != nil {
		t.Fatal(err)
	}
	check("prices")
	for i := range 25 {
		a := rnd.IntN(12)
		kind := double.ID
		if i%5 == 0 {
			kind = suite.ID
		}
		b, err := h.Hold(ctx, HoldRequest{RequestID: fmt.Sprint("r", i), RoomTypeID: kind, CheckIn: day(a), CheckOut: day(a + 1 + rnd.IntN(4)),
			Guest: Guest{Name: "Example Guest", Phone: "08030000000"}, Adults: 1}, 15*time.Minute)
		if CodeOf(err) == "sold_out" {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if i%3 != 0 {
			if _, err := h.Confirm(ctx, b.Ref, "pay_at_hotel", 0); err != nil {
				t.Fatal(err)
			}
			if b.CheckIn == day(0) {
				if _, err := h.db.Exec(`UPDATE bookings SET status='checked_in' WHERE ref=?`, b.Ref); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if _, err := h.db.Exec(`UPDATE rooms SET hk_status='out_of_order' WHERE number='111'`); err != nil {
		t.Fatal(err)
	}
	check("booked")
	o, _ := h.OpenNights(ctx)
	if o.Due.IsZero() || o.Due.After(c.t.Add(15*time.Minute)) {
		t.Fatal("holds run out, so it should be read again by then:", o.Due)
	}
	for _, d := range []time.Duration{16 * time.Minute, 20 * time.Hour, 26 * time.Hour, 49 * time.Hour} {
		c.advance(d)
		check(d.String())
	}
}

func TestOpenNightsForParties(t *testing.T) {
	h, _, double, suite := roomsHotel(t) // two doubles (sleep 2), one suite (4)
	fit := func(adults, children, rooms int) string {
		o, err := h.OpenNights(ctx)
		if err != nil {
			t.Fatal(err)
		}
		f := o.Fit(StayWanted{"2026-12-10", "2026-12-12", adults, children, rooms})
		return fmt.Sprintf("%s %d %d", f.State, f.Rooms, f.RateKobo/100) // two nights, 7.5% tax
	}
	for _, x := range []struct {
		adults, children, rooms int
		want                    string
	}{
		{1, 0, 1, "free 1 45000"},
		{2, 2, 1, "free 1 75000"},
		{2, 0, 2, "free 2 90000"},
		{5, 0, 1, "free 2 120000"}, // no room sleeps five: the suite and a double
		{6, 2, 1, "free 3 165000"},
		{1, 4, 1, "small 0 0"}, // one adult can't have two rooms
		{9, 0, 1, "small 0 0"},
		{4, 0, 4, "small 0 0"}, // three rooms in all
	} {
		if got := fit(x.adults, x.children, x.rooms); got != x.want {
			t.Errorf("%d adults, %d children, %d rooms: %s, want %s", x.adults, x.children, x.rooms, got, x.want)
		}
	}
	if _, err := h.HoldRooms(ctx, wantRooms("a", 32_250_000, RoomWanted{RoomTypeID: double.ID, Adults: 1, Children: 0}, RoomWanted{RoomTypeID: suite.ID, Adults: 1, Children: 0}), time.Hour); err != nil && CodeOf(err) != "conflict" {
		t.Fatal(err)
	}
	if _, err := h.HoldRooms(ctx, wantRooms("b", 25_800_000, RoomWanted{RoomTypeID: double.ID, Adults: 1, Children: 0}, RoomWanted{RoomTypeID: suite.ID, Adults: 1, Children: 0}), time.Hour); err != nil {
		t.Fatal(err)
	}
	if got := fit(3, 0, 1); got != "full 0 0" {
		t.Error("the suite is taken and one double can't sleep three:", got)
	}
	o, _ := h.OpenNights(ctx)
	if in, out := o.Next(StayWanted{"2026-12-10", "2026-12-12", 3, 0, 1}); in != "2026-12-12" || out != "2026-12-14" {
		t.Error("free again", in, out)
	}
}

func BenchmarkOpenNightsFit(b *testing.B) {
	o := OpenNights{types: []openType{{capacity: 2, rate: 4_500_000}, {capacity: 4, rate: 7_500_000}}}
	for i := range o.types {
		for r := range 15 {
			var taken []nights
			for n := range 12 {
				at := uint16(2500 + r%5 + n*7)
				taken = append(taken, nights{at, at + 3})
			}
			o.types[i].rooms = append(o.types[i].rooms, taken)
		}
	}
	w := StayWanted{dayDate(2550), dayDate(2552), 2, 0, 1}
	b.ReportAllocs()
	for b.Loop() {
		o.Fit(w)
	}
}
