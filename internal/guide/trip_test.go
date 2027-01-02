package guide

import (
	"strings"
	"testing"
	"time"
)

var tripNow = time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC) // a Wednesday

func TestReadTrip(t *testing.T) {
	for _, c := range []struct {
		q    string
		want Trip
	}{
		{"Uyo", Trip{Rest: "Uyo"}},
		{"uyo 2 adults 1 child 5-8 jan under 40k", Trip{Rest: "uyo", Adults: 2, Children: 1, In: "2027-01-05", Out: "2027-01-08", Max: 39999}},
		{"uyo 30 dec to 2 jan", Trip{Rest: "uyo", In: "2026-12-30", Out: "2027-01-02"}},
		{"uyo 30 december", Trip{Rest: "uyo", In: "2026-12-30", Out: "2026-12-31"}}, // today
		{"uyo 29 december", Trip{Rest: "uyo", In: "2027-12-29", Out: "2027-12-30"}}, // yesterday has gone
		{"uyo 29 february", Trip{Rest: "uyo", In: "2028-02-29", Out: "2028-03-01"}},
		{"uyo 29/12/2026", Trip{Rest: "uyo", OddDate: "29/12/2026"}},
		{"uyo wednesday", Trip{Rest: "uyo", In: "2026-12-30", Out: "2026-12-31"}},
		{"uyo friday to sunday", Trip{Rest: "uyo", In: "2027-01-01", Out: "2027-01-03"}},
		{"uyo tonight and tomorrow and friday", Trip{Rest: "uyo", OddDate: "tonight and tomorrow and friday"}},
		{"uyo next friday", Trip{Rest: "uyo", OddDate: "next friday"}}, // this one or the one after?
		{"uyo for 3 days from friday", Trip{Rest: "uyo", OddDate: "from friday for 3 days"}},
		{"uyo for 3 nights", Trip{Rest: "uyo", Nights: 3}},
		{"uyo 5 jan to 8 jan for 2 nights", Trip{Rest: "uyo", OddDate: "5 jan to 8 jan for 2 nights"}},
		{"uyo tomorrow for 400 nights", Trip{Rest: "uyo", OddDate: "tomorrow for 400 nights"}},
		{"uyo 20-40k", Trip{Rest: "uyo", Min: 20000, Max: 40000}},
		{"uyo 40k to 20k", Trip{Rest: "uyo", OddPrice: "40k to 20k"}},
		{"uyo ₦15,000 a night", Trip{Rest: "uyo", Max: 15000}},
		{"uyo at least 50k", Trip{Rest: "uyo", Min: 50000}},
		{"uyo 50k and above", Trip{Rest: "uyo", Min: 50000}}, {"uyo 30k upwards", Trip{Rest: "uyo", Min: 30000}}, // never the most (T249)
		{"benin 20k", Trip{Rest: "benin", Max: 20000}}, {"uyo under twenty five thousand", Trip{Rest: "uyo", Max: 24999}}, {"uyo not pass 15000", Trip{Rest: "uyo", Max: 15000}},
		{"uyo for the weekend", Trip{Rest: "uyo", In: "2027-01-01", Out: "2027-01-03"}}, {"uyo tommorow", Trip{Rest: "uyo", In: "2026-12-31", Out: "2027-01-01"}},
		{"uyo for 3 of us", Trip{Rest: "uyo", Adults: 3}}, {"uyo for two couples", Trip{Rest: "uyo", Adults: 4}},
		{"uyo under 25", Trip{Rest: "uyo", OddPrice: "under 25"}},
		{"2 room apartment lekki", Trip{Rest: "2 room apartment lekki"}}, // a flat, not two rooms
		{"3 rooms lekki", Trip{Rest: "lekki", Rooms: 3, Adults: 3}},
		{"uyo 2 adults for 3 adults", Trip{Rest: "uyo", OddParty: "for 3 adults"}},
		{"uyo 50 guests", Trip{Rest: "uyo", Group: 50}},
		{"Room 419 hotel", Trip{Rest: "Room 419 hotel"}}, {"5th avenue festac", Trip{Rest: "5th avenue festac"}}, {"12 Aba Road", Trip{Rest: "12 Aba Road"}},
		{"3-3 onitsha", Trip{Rest: "3-3 onitsha"}}, {"area 11 garki", Trip{Rest: "area 11 garki"}}, {"1004 estate", Trip{Rest: "1004 estate"}},
	} {
		got := ReadTrip(c.q, tripNow, nil)
		c.want.Changed = got.Changed
		if got.odds = nil; got.Rest != c.want.Rest || got.In != c.want.In || got.Out != c.want.Out || got.Nights != c.want.Nights || got.Adults != c.want.Adults || got.Children != c.want.Children ||
			got.Rooms != c.want.Rooms || got.Min != c.want.Min || got.Max != c.want.Max || got.OddDate != c.want.OddDate || got.OddPrice != c.want.OddPrice || got.OddParty != c.want.OddParty || got.Group != c.want.Group {
			t.Errorf("%s:\n got %+v\nwant %+v", c.q, got, c.want)
		}
	}
	// Lagos is an hour ahead: at 23:30 UTC tonight is already the next day.
	if got := ReadTrip("uyo tonight", tripNow.Add(14*time.Hour+30*time.Minute).In(time.FixedZone("WAT", 3600)), nil); got.In != "2026-12-31" {
		t.Error(got.In)
	}
}

func FuzzReadTrip(f *testing.F) {
	for _, s := range []string{"uyo 5-8 jan under 40k", "₦₦₦ 99999999999k", "2 2 2 rooms nights adults", "\x01\x02 tonight", "31/31/2027 to 0/0", "for for for 2", strings.Repeat("5 jan to ", 40), "\xff\xfe 20k", "a a a a week"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, q string) {
		if len(q) > 240 {
			return
		}
		x := ReadTrip(q, tripNow, func(k string) bool { return k == "two nights inn" })
		if (x.In == "") != (x.Out == "") || x.In != "" && (x.Out <= x.In || x.In < "2026-12-30") {
			t.Fatalf("%q: %+v", q, x)
		}
		if x.Adults < 0 || x.Adults > 20 || x.Rooms > 5 || x.Children > 20 || x.Min < 0 || x.Max < 0 || x.Max > 0 && x.Min > x.Max {
			t.Fatalf("%q: %+v", q, x)
		}
		// read again, the words left never fill in more: a page can't send
		// its visitor round in circles
		if y := ReadTrip(x.Rest, tripNow, nil); len(x.Rest) > len(q)+8 || y.In != "" && x.In != "" && strings.Contains(q, x.Rest) && y.Rest == x.Rest {
			t.Fatalf("%q left %q", q, x.Rest)
		}
	})
}
