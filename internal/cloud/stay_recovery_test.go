package cloud

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"hms/internal/guide"
	"hms/internal/hotel"
)

func TestStayRecoveryStrictMatches(t *testing.T) {
	s := landingServer(t, 9)
	ctx := context.Background()
	source := s.directory.list[0]
	in := s.today()
	start, _ := time.Parse("2006-01-02", in)
	out := start.AddDate(0, 0, 3).Format("2006-01-02")
	w := hotel.StayWanted{CheckIn: in, CheckOut: out, Adults: 2, Children: 1, Rooms: 1}
	bits, _ := guide.Wanted([]string{"pool,wifi,power"})
	for i := range s.directory.list {
		h := &s.directory.list[i]
		h.has = bits
		h.Lat = source.Lat + .01*float64(i%3)
		if i == 5 {
			h.Lat = source.Lat + .032 // 3.56 km: must be excluded
		}
		if i == 6 {
			h.has, _ = guide.Wanted([]string{"wifi,power"}) // no pool
		}
		if i == 7 {
			h.enabled = false // paused
		}
		if i == 8 {
			h.edge = true // unreachable
		}
		if i == 4 {
			h.Lat = source.Lat + .0314 // 3.49 km: must be included
		}
		db, err := s.hotels.get(h.ID)
		if err != nil {
			t.Fatal(err)
		}
		capacity := 3
		if i == 3 {
			capacity = 2
		}
		rt, err := db.SaveRoomType(ctx, hotel.RoomType{Name: "Deluxe", Capacity: capacity, RateKobo: 2_000_000, SellOnline: true})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.SaveRoom(ctx, hotel.Room{Number: "101", RoomTypeID: rt.ID, Active: true}); err != nil {
			t.Fatal(err)
		}
		// Source and hotel 3 are occupied for even one night of the stay.
		if i == 0 || i == 2 {
			_, err = db.Hold(ctx, hotel.HoldRequest{RequestID: "occupied", RoomTypeID: rt.ID, CheckIn: start.AddDate(0, 0, 1).Format("2006-01-02"), CheckOut: out, Adults: 1, Guest: hotel.Guest{Name: "Guest", Phone: "08030000000"}}, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
		}
		o, err := db.OpenNights(ctx)
		if err != nil {
			t.Fatal(err)
		}
		s.freeRooms.all[h.ID] = o
		delete(s.freeRooms.stale, h.ID)
	}
	got := s.recoverStay(source.ID, w, nil, true)
	if got == nil || len(got.Alternatives) != 2 || got.Alternatives[0].Name != "Inn 002" || got.Alternatives[1].Name != "Inn 005" {
		t.Fatalf("wrong recommendations: %+v", got)
	}
	if !got.NearbyKnown || len(got.Required) != 3 || len(got.Dates) != 1 || got.Dates[0].When != "Arrive later" || got.Dates[0].In != out || got.Dates[0].Out != start.AddDate(0, 0, 6).Format("2006-01-02") || got.Dates[0].Total != 6_000_000 || got.AnyURL != "" {
		t.Fatalf("full-stay recovery: %+v", got)
	}
	for _, a := range got.Alternatives {
		u, err := url.Parse(a.URL)
		if err != nil {
			t.Fatal(err)
		}
		q := u.Query()
		if q.Get("check_in") != in || q.Get("check_out") != out || q.Get("adults") != "2" || q.Get("children") != "1" || q.Get("rooms") != "1" || q.Get("has") != "wifi,pool,power" || a.Fit.TotalKobo != 6_000_000 {
			t.Errorf("wrong stay: %+v", a)
		}
	}
	// In-room Wi-Fi is more specific than a generic Wi-Fi listing.
	s.directory.list[0].recoveryFacts = recoveryFactBits("wifi yes,breakfast yes")
	s.directory.list[1].recoveryFacts = recoveryFactBits("wifi yes,breakfast paid")
	s.directory.list[4].recoveryFacts = recoveryFactBits("wifi yes,breakfast yes")
	if got := s.recoverStay(source.ID, w, nil, true); len(got.Alternatives) != 1 || got.Alternatives[0].Name != "Inn 005" {
		t.Fatalf("detailed hotel facts not respected: %+v", got)
	}
	s.directory.list[0].recoveryFacts = 0
	s.freeRooms.mark(s.directory.list[1].ID)
	if got := s.recoverStay(source.ID, w, nil, true); len(got.Alternatives) != 1 || got.Alternatives[0].Name != "Inn 005" {
		t.Fatalf("stale hotel not excluded: %+v", got)
	}
	if got := s.recoverStay(source.ID, w, []string{"gym"}, true); len(got.Alternatives) != 0 || got.AnyURL == "" || strings.Contains(got.AnyURL, "has=") || !strings.Contains(got.AnyURL, "check_in="+in) || !strings.Contains(got.SearchURL, "gym") {
		t.Fatalf("requested facility lost, or no way on without it: %+v", got)
	}
	if got := s.recoverStay(source.ID, w, nil, false); len(got.Dates) != 0 {
		t.Fatalf("paused source offered future booking: %+v", got)
	}
	if got := s.recoverStay(s.directory.list[4].ID, w, nil, true); got != nil {
		t.Fatalf("available hotel diverted: %+v", got)
	}
	// A nearby result cannot be called exact unless both pins are verified.
	s.directory.list[0].Verified = false
	s.directory.list[4].Verified = true
	if got := s.recoverStay(source.ID, w, nil, true); len(got.Alternatives) != 1 || !got.Alternatives[0].Approximate {
		t.Fatalf("unverified source must disclose approximate distance: %+v", got)
	}
	s.directory.list[0].Lat, s.directory.list[0].Lng = 0, 0
	if got := s.recoverStay(source.ID, w, nil, true); got == nil || got.NearbyKnown || len(got.Alternatives) != 0 || len(got.Dates) != 1 || !strings.Contains(got.SearchURL, "has=wifi%2Cpool%2Cpower") {
		t.Fatalf("missing pin must still allow later dates and an explicit wider search: %+v", got)
	}
	s.directory.list[0].Lat, s.directory.list[0].Lng = source.Lat, source.Lng
	page := get(s, "/find?check_in="+in+"&check_out="+out+"&adults=2&children=1&has=pool").Body.String()
	if !strings.Contains(page, "Find nearby hotels") || !strings.Contains(page, "has=pool") {
		t.Fatal("dated search doesn't link to recovery with facilities preserved")
	}
}

// The closest earlier stay is offered too, never one that has begun already,
// and a distance is no more exact than two pins on a map.
func TestStayRecoveryEarlierDatesAndDistance(t *testing.T) {
	s := landingServer(t, 1)
	ctx, h := context.Background(), &s.directory.list[0]
	db, err := s.hotels.get(h.ID)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := db.SaveRoomType(ctx, hotel.RoomType{Name: "Deluxe", Capacity: 2, RateKobo: 2_000_000, SellOnline: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SaveRoom(ctx, hotel.Room{Number: "101", RoomTypeID: rt.ID, Active: true}); err != nil {
		t.Fatal(err)
	}
	start, _ := time.Parse("2006-01-02", s.today())
	day := func(n int) string { return start.AddDate(0, 0, n).Format("2006-01-02") }
	if _, err := db.Hold(ctx, hotel.HoldRequest{RequestID: "taken", RoomTypeID: rt.ID, CheckIn: day(5), CheckOut: day(8), Adults: 1, Guest: hotel.Guest{Name: "Guest", Phone: "08030000000"}}, time.Hour); err != nil {
		t.Fatal(err)
	}
	o, err := db.OpenNights(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.freeRooms.all[h.ID] = o
	delete(s.freeRooms.stale, h.ID)
	for _, c := range []struct {
		in, out     int
		early, late int // the day each offered stay starts; -1: none
	}{{6, 8, 3, 8}, {5, 7, 3, 8}, {4, 9, 0, 8}, {2, 8, -1, 8}} {
		got := s.recoverStay(h.ID, hotel.StayWanted{CheckIn: day(c.in), CheckOut: day(c.out), Adults: 2, Rooms: 1}, nil, true)
		if got == nil {
			t.Fatal("no way out of a sold-out stay")
		}
		var want []recoveryDates
		nights := c.out - c.in
		if c.early >= 0 {
			want = append(want, recoveryDates{When: "Arrive earlier", In: day(c.early), Out: day(c.early + nights)})
		}
		want = append(want, recoveryDates{When: "Arrive later", In: day(c.late), Out: day(c.late + nights)})
		if len(got.Dates) != len(want) {
			t.Fatalf("day %d to %d: %+v", c.in, c.out, got.Dates)
		}
		for i, d := range got.Dates {
			if d.When != want[i].When || d.In != want[i].In || d.Out != want[i].Out || d.Rooms != 1 || d.Total != int64(nights)*2_000_000 || !strings.Contains(d.URL, "check_in="+d.In) || !strings.Contains(d.URL, "check_out="+d.Out) {
				t.Errorf("day %d to %d: %+v, want %+v", c.in, c.out, d, want[i])
			}
		}
	}
	for km, want := range map[float64]string{0: "under 100 m", .09: "under 100 m", .1: "0.1 km", 1.114: "1.1 km", 3.49: "3.5 km"} {
		if got := recoveryDistance(km, false); got != want {
			t.Errorf("%g km is said as %q, want %q", km, got, want)
		}
	}
	if got := recoveryDistance(1.114, true) + ", " + recoveryDistance(.05, true); got != "about 1.1 km, under 100 m" {
		t.Error(got)
	}
}
