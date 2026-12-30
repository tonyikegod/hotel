package cloud

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"hms/internal/hotel"
)

// cells reads one row of the comparison, as a guest would.
func cells(t *testing.T, page, row string) string {
	t.Helper()
	_, after, ok := strings.Cut(page, `<th scope="row"><span>`+row+`</span></th>`)
	if !ok {
		t.Fatalf("no row %q", row)
	}
	line, _, _ := strings.Cut(after, "</tr>")
	line = strings.ReplaceAll(line, "</td>", "|")
	return strings.Join(strings.Fields(strings.ReplaceAll(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(line, " "), "|", " | ")), " ")
}

func TestCompareHotels(t *testing.T) {
	s := landingServer(t, 6)
	ctx := context.Background()
	in, out := s.now().AddDate(0, 0, 9).Format("2006-01-02"), s.now().AddDate(0, 0, 11).Format("2006-01-02")
	open := func(id int64, name string, sleeps int, kobo int64, sold bool) {
		h, err := s.hotels.get(id)
		if err != nil {
			t.Fatal(err)
		}
		rt, err := h.SaveRoomType(ctx, hotel.RoomType{Name: name, Capacity: sleeps, RateKobo: kobo, SellOnline: true})
		if err != nil {
			t.Fatal(err)
		}
		r, err := h.SaveRoom(ctx, hotel.Room{Number: "1", RoomTypeID: rt.ID, Active: true, HKStatus: "clean"})
		if err != nil {
			t.Fatal(err)
		}
		if sold {
			if _, err := h.CreateDeskBooking(ctx, hotel.DeskBooking{RoomID: r.ID, CheckIn: in, CheckOut: out, Guest: hotel.Guest{Name: "Ada", Phone: "08030000000"}}); err != nil {
				t.Fatal(err)
			}
		}
		o, err := h.OpenNights(ctx)
		if err != nil {
			t.Fatal(err)
		}
		s.freeRooms.mu.Lock()
		s.freeRooms.all[id] = o
		delete(s.freeRooms.stale, id)
		s.freeRooms.mu.Unlock()
	}
	open(1, "Double", 2, 4_500_000, false)
	open(2, "Double", 2, 3_000_000, true) // sold out
	open(3, "Single", 1, 1_000_000, false)
	// 4 hasn't been read yet: not known.
	l := s.directory.list
	l[0].has, l[1].has, l[0].payOnline = 1|2, 2, true
	l[0].Rating, l[0].Reviews, l[1].Reviews = 4.5, 12, 1
	l[3].Price = 0
	l[4].enabled = false // online booking paused
	dates := "&check_in=" + in + "&check_out=" + out + "&adults=2"

	p := get(s, "/compare?h=inn001&h=inn002&h=inn003&h=inn004"+dates).Body.String()
	for _, x := range [][2]string{
		{"On your dates", "✓ Room available | Sold out Free from " + shortDay(out) + " | No room for your party | We can’t say now |"},
		{"Whole stay, taxes included", "₦90,000 Double | Not known | Not known | Not known |"},
		{"Card payment online", "✓ Yes | No, pay the hotel | No, pay the hotel | No, pay the hotel |"},
		{"Guest rating", "4.5 out of 5 12 reviews | Too few reviews | No reviews yet | No reviews yet |"},
		{"Wi-Fi", "✓ Yes | Not listed | Not listed | Not listed |"},
		{"Swimming pool", "✓ Yes | ✓ Yes | Not listed | Not listed |"},
		{"Lowest room price a night, before taxes", "₦1,000 | ₦2,000 | ₦3,000 | Ask the hotel |"},
	} {
		row, want := x[0], x[1]
		if got := cells(t, p, row); got != want {
			t.Errorf("%s:\n got %s\nwant %s", row, got, want)
		}
	}
	if strings.Contains(p, "Gym") || strings.Contains(p, "₦0") {
		t.Error("a facility nobody has, or a price of nothing, is shown")
	}
	if !strings.Contains(p, "noindex") || !strings.Contains(p, "adults=2") {
		t.Error("the page should stay out of search engines and keep the dates in its links")
	}
	// The same total as the results page and the hotel's own page.
	if f := get(s, "/find?q=inn&check_in="+in+"&check_out="+out+"&adults=2").Body.String(); !strings.Contains(f, "₦90,000") || strings.Count(f, `name="h"`) == 0 {
		t.Error("the results should show the same total, and boxes to tick")
	}
	if p := get(s, "/compare?h=inn001&h=inn005"+dates).Body.String(); !strings.HasSuffix(cells(t, p, "On your dates"), "Online booking is paused |") {
		t.Error(cells(t, p, "On your dates"))
	}
	// Without dates there is no total and nothing is called free.
	if p := get(s, "/compare?h=inn001&h=inn002").Body.String(); strings.Contains(p, "On your dates") || strings.Contains(p, "Room available") || !strings.Contains(p, "Show prices for my dates") {
		t.Error("without dates nothing may be called free")
	}
	for _, x := range [][2]string{
		{"/compare", "Tick two to four hotels"},
		{"/compare?h=inn001", "at least one more hotel"},
		{"/compare?h=inn001&h=inn001&h=", "at least one more hotel"},
		{"/compare?h=inn001&h=inn002&h=nobody", "One of the hotels you ticked"},
		{"/compare?h=inn001&h=inn002&h=inn003&h=inn004&h=inn005", "first four you ticked"},
		{"/compare?h=inn001&h=inn002&check_in=2020-01-01&check_out=2020", "Those dates can’t be used"},
		{"/compare?h=%3Cscript%3E&h=inn001", "at least one more hotel"},
	} {
		path, want := x[0], x[1]
		w := get(s, path)
		if b := w.Body.String(); w.Code != 200 || !strings.Contains(b, want) || strings.Contains(b, "<script>&") {
			t.Errorf("%s: %d, should say %q", path, w.Code, want)
		}
	}
}

// The busiest comparison, for a phone on a slow line.
func TestComparePageIsSmall(t *testing.T) {
	s := landingServer(t, 4)
	for i := range s.directory.list {
		s.directory.list[i].has = 511
	}
	if n := get(s, "/compare?h=inn001&h=inn002&h=inn003&h=inn004").Body.Len(); n > 40<<10 {
		t.Error(n, "bytes")
	} else {
		t.Log(fmt.Sprint(n, " bytes before compression"))
	}
}

// Several rooms for a larger party: every hotel is priced for the same rooms,
// guests and nights, and the total is the one the hotel's own search gives.
func TestCompareSeveralRooms(t *testing.T) {
	s := landingServer(t, 3)
	ctx := context.Background()
	in, out := s.now().AddDate(0, 0, 9).Format("2006-01-02"), s.now().AddDate(0, 0, 12).Format("2006-01-02")
	for id, rooms := range map[int64]int{1: 2, 2: 1, 3: 3} {
		h, err := s.hotels.get(id)
		if err != nil {
			t.Fatal(err)
		}
		rt, err := h.SaveRoomType(ctx, hotel.RoomType{Name: "Double", Capacity: 2, RateKobo: id * 1_000_000, SellOnline: true})
		if err != nil {
			t.Fatal(err)
		}
		for n := range rooms {
			if _, err := h.SaveRoom(ctx, hotel.Room{Number: fmt.Sprint(n + 1), RoomTypeID: rt.ID, Active: true, HKStatus: "clean"}); err != nil {
				t.Fatal(err)
			}
		}
		o, err := h.OpenNights(ctx)
		if err != nil {
			t.Fatal(err)
		}
		s.freeRooms.mu.Lock()
		s.freeRooms.all[id] = o
		delete(s.freeRooms.stale, id)
		s.freeRooms.mu.Unlock()
	}
	ask := "&check_in=" + in + "&check_out=" + out + "&adults=4&rooms=2"
	p := get(s, "/compare?h=inn001&h=inn002&h=inn003"+ask).Body.String()
	if got := cells(t, p, "Whole stay, taxes included"); got != "₦60,000 2 rooms | Not known | ₦180,000 2 rooms |" {
		t.Error(got)
	}
	if strings.Count(p, "rooms=2") < 3 || !strings.Contains(p, "adults=4") {
		t.Error("the party must go with every link")
	}
	if f := get(s, "/find?q=inn"+ask).Body.String(); !strings.Contains(f, "₦60,000") || !strings.Contains(f, "₦180,000") {
		t.Error("the results show other totals")
	}
}
