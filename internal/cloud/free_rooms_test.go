package cloud

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"hms/internal/guide"
	"hms/internal/hotel"
)

// T162: search by dates says who has a room, puts them first, leaves out
// hotels whose rooms can't sleep the party, and opens no hotel's database.
func TestSearchByDates(t *testing.T) {
	s := landingServer(t, 4)
	ctx := context.Background()
	in, out := s.now().AddDate(0, 0, 9).Format("2006-01-02"), s.now().AddDate(0, 0, 11).Format("2006-01-02")
	s.directory.RLock()
	list := s.directory.list
	s.directory.RUnlock()
	if len(list) < 4 {
		t.Fatal("want four hotels", len(list))
	}
	// Hotels 1 to 4 get one double each; the first also a suite. The second's
	// double is booked on the dates.
	add := func(i int, name string, sleeps int, kobo int64) hotel.RoomType {
		h, err := s.hotels.get(list[i].ID)
		if err != nil {
			t.Fatal(err)
		}
		rt, err := h.SaveRoomType(ctx, hotel.RoomType{Name: name, Capacity: sleeps, RateKobo: kobo, SellOnline: true})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.SaveRoom(ctx, hotel.Room{Number: name, RoomTypeID: rt.ID, Active: true, HKStatus: "clean"}); err != nil {
			t.Fatal(err)
		}
		return rt
	}
	search := func(extra string) (string, []listing) {
		q, _ := url.ParseQuery("check_in=" + in + "&check_out=" + out + "&" + extra)
		found, err := s.matches(q)
		if err != nil {
			t.Fatal(err)
		}
		words := ""
		for _, h := range found {
			for i := range list {
				if h.ID == list[i].ID {
					words += string(rune('1'+i)) + h.Fit.State + " "
				}
			}
		}
		return strings.TrimSpace(words), found
	}
	for i := range 4 {
		add(i, "Double", 2, 4_500_000)
	}
	add(0, "Suite", 4, 7_500_000)
	h2, _ := s.hotels.get(list[1].ID)
	types, _ := h2.ListRoomTypes(ctx, true)
	var double hotel.RoomType
	for _, x := range types {
		if x.Name == "Double" {
			double = x
		}
	}
	book := func(ref string) hotel.Booking {
		b, err := h2.Hold(ctx, hotel.HoldRequest{RequestID: ref, RoomTypeID: double.ID, CheckIn: in, CheckOut: out, Adults: 1, Guest: hotel.Guest{Name: "Example Guest", Phone: "08030000000"}}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	held := book("one")
	// Production allows only 200ms per pass. Under race instrumentation
	// more than one pass can be needed even for four hotels.
	deadline := time.Now().Add(10 * time.Second)
	for {
		s.refreshFreeRooms(ctx)
		ready := true
		for _, h := range list {
			if _, ok := s.openNights(h.ID); !ok {
				ready = false
				break
			}
		}
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("availability did not warm up")
		}
	}
	opened := s.hotels.opened.Load()

	got, found := search("adults=2")
	if got != "4free 1free 3free 2full" || found[0].Price != 4_500_000 {
		t.Fatal(got, found[0].Price)
	}
	// T166: once hotel 3 changes, nothing is said about it until it is read
	// again, nor when that read fails: a room just sold must not look free.
	s.freeRooms.mark(list[2].ID)
	if got, _ := search("adults=2"); strings.Contains(got, "3free") || !strings.Contains(got, "3") {
		t.Error("a changed hotel still said free:", got)
	}
	if got, _ := search("adults=2&free=on"); strings.Contains(got, "3") {
		t.Error("only free on my dates, with a hotel not known:", got)
	}
	s.refreshFreeRooms(ctx)
	if got, _ := search("adults=2"); got != "4free 1free 3free 2full" {
		t.Error("read again:", got)
	}
	if got, found := search("adults=3"); got != "1free" || found[0].Price != 7_500_000 {
		t.Error("the suite's own price for three:", got)
	}
	if got, _ := search("adults=2&free=on"); strings.Contains(got, "2") {
		t.Error("only free hotels were asked for:", got)
	}
	if got, _ := search("adults=2&sort=price_desc&max=50000"); got != "1free 3free 4free 2full" && !strings.HasSuffix(got, "2full") {
		t.Error("sold out hotels stay last in any order:", got)
	}
	if got, found := search("adults=5&rooms=2"); got != "1free" || found[0].Fit.Rooms != 2 || found[0].Price != 12_000_000 {
		t.Error("five guests in two rooms:", got)
	}
	page := get(s, "/find?check_in="+in+"&check_out="+out+"&adults=2").Body.String()
	for _, want := range []string{"3 hotels with rooms available", "Sold out on your dates", "Available from ", "Available on your dates", "2 adults"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if s.hotels.opened.Load() != opened {
		t.Error("a search opened a hotel's database")
	}
	// Without dates, or with dates gone by, nothing is said.
	for _, q := range []string{"/find", "/find?check_in=2020-01-01&check_out=2020-01-03", "/find?check_in=" + in + "&check_out=" + in, "/find?check_in=" + in + "&check_out=" + out + "&adults=x"} {
		if p := get(s, q).Body.String(); strings.Contains(p, "on your dates</span>") || strings.Contains(p, "with rooms available") {
			t.Error("says rooms are free without knowing:", q)
		}
	}
	// Facilities, paying online and free cancellation narrow it down, and each
	// filter can be taken off again.
	s.directory.Lock()
	s.directory.list[0].has, s.directory.list[2].has = guide.Bits([]string{"Free WiFi", "Swimming pool"}), guide.Bits([]string{"wifi"})
	s.directory.list[2].payOnline = true
	s.directory.Unlock()
	for q, want := range map[string]string{"has=wifi": "1free 3free", "has=wifi&has=pool": "1free", "pay=online": "3free", "cancel=on&has=wifi": "1free 3free"} {
		if got, _ := search("adults=2&" + q); got != want {
			t.Errorf("%s: %s, want %s", q, got, want)
		}
	}
	page = get(s, "/find?check_in="+in+"&check_out="+out+"&adults=2&has=wifi&has=pool&max=60000").Body.String()
	for _, want := range []string{"Remove filter: Wi-Fi", "Remove filter: Swimming pool", "Remove filter: Up to ₦60,000", "taxes included", "Free to cancel until", `aria-current="date"`, "has=pool&amp;"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	// Tonight can no longer be cancelled for nothing.
	tonight, tomorrow := lagosDate(s.now()), lagosDate(s.now().AddDate(0, 0, 1))
	q := url.Values{"check_in": {tonight}, "check_out": {tomorrow}, "cancel": {"on"}}
	if found, _ := s.matches(q); len(found) != 0 {
		t.Error("free cancellation tonight:", len(found))
	}
	// The days around: the one that's sold out at hotel 2 has one hotel fewer.
	w, _ := s.stayWanted(url.Values{"check_in": {in}, "check_out": {out}})
	days := s.nearbyDays("/find", url.Values{"check_in": {in}, "check_out": {out}, "page": {"3"}}, w, s.current())
	if len(days) != 7 || !days[3].Here || days[3].Free != 3 || days[0].Free != 4 || days[3].From != 9_000_000 || strings.Contains(days[0].URL, "page") {
		t.Errorf("%+v", days)
	}
	// A room let go is found again after the next round, only that hotel read.
	if _, err := h2.Release(ctx, held.Ref); err != nil {
		t.Fatal(err)
	}
	if !s.freeRooms.stale[list[1].ID] {
		t.Fatal("the change was not noticed")
	}
	s.refreshFreeRooms(ctx)
	if got, _ := search("adults=2"); strings.Contains(got, "full") {
		t.Error("still sold out:", got)
	}
}

// BenchmarkSearchByDates searches 2,000 listed hotels of 30 rooms each, all
// in one city, for two nights.
func BenchmarkSearchByDates(b *testing.B) {
	s, err := New(Config{DataDir: b.TempDir(), PublicURL: "https://ghms.ng", BaseDomain: "ghms.ng", Secret: strings.Repeat("x", 40)})
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	h, err := s.hotels.get(1)
	if err != nil {
		b.Fatal(err)
	}
	for i, name := range []string{"Double", "Suite"} {
		rt, err := h.SaveRoomType(ctx, hotel.RoomType{Name: name, Capacity: 2 + 2*i, RateKobo: 4_500_000, SellOnline: true})
		if err != nil {
			b.Fatal(err)
		}
		for r := range 15 {
			if _, err := h.SaveRoom(ctx, hotel.Room{Number: fmt.Sprint(name, r), RoomTypeID: rt.ID, Active: true, HKStatus: "clean"}); err != nil {
				b.Fatal(err)
			}
			for n := range 6 {
				in := s.now().AddDate(0, 0, n*7+r%4)
				if _, err := h.Hold(ctx, hotel.HoldRequest{RequestID: fmt.Sprint(i, "-", r, "-", n), RoomTypeID: rt.ID, CheckIn: in.Format("2006-01-02"), CheckOut: in.AddDate(0, 0, 3).Format("2006-01-02"),
					Adults: 1, Guest: hotel.Guest{Name: "Example Guest", Phone: "08030000000"}}, time.Hour); err != nil {
					b.Fatal(err)
				}
			}
		}
	}
	o, err := h.OpenNights(ctx)
	if err != nil {
		b.Fatal(err)
	}
	for i := range 2000 {
		id := int64(i + 1)
		s.directory.list = append(s.directory.list, listing{ID: id, Name: fmt.Sprintf("Inn %04d", i), City: "Ikeja", State: "Lagos", Price: 4_500_000, enabled: true})
		s.freeRooms.all[id] = o
	}
	base := url.Values{"state": {"Lagos"}}
	dated := url.Values{"state": {"Lagos"}, "check_in": {s.now().AddDate(0, 0, 9).Format("2006-01-02")}, "check_out": {s.now().AddDate(0, 0, 11).Format("2006-01-02")}, "adults": {"2"}}
	several := url.Values{"rooms": {"3"}, "adults": {"6"}}
	several["check_in"], several["check_out"] = dated["check_in"], dated["check_out"]
	for name, q := range map[string]url.Values{"no-dates": base, "dates": dated, "dates-3-rooms": several} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := s.matches(q); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
	b.Run("read-one-hotel", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := h.OpenNights(ctx); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// The busiest page of results stays within its size: 24 hotels, each with a
// price for the stay, the days around, and filters set. The boxes to compare
// hotels (T191) added 100 bytes a hotel, nearly nothing once compressed.
func TestDatedResultsAreSmall(t *testing.T) {
	s := landingServer(t, 60)
	ctx := context.Background()
	h, err := s.hotels.get(1)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := h.SaveRoomType(ctx, hotel.RoomType{Name: "Executive Double Room", Capacity: 2, RateKobo: 4_500_000, SellOnline: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.SaveRoom(ctx, hotel.Room{Number: "1", RoomTypeID: rt.ID, Active: true, HKStatus: "clean"}); err != nil {
		t.Fatal(err)
	}
	o, err := h.OpenNights(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := range s.directory.list {
		s.directory.list[i].has = 511
		s.freeRooms.all[s.directory.list[i].ID] = o
	}
	b := get(s, "/find?has=wifi,pool&free=on&check_in="+s.now().AddDate(0, 0, 9).Format("2006-01-02")+"&check_out="+s.now().AddDate(0, 0, 11).Format("2006-01-02")).Body
	if n := strings.Count(b.String(), "Available on your dates"); n != 24 || b.Len() > 56500 {
		t.Error(n, "hotels,", b.Len(), "bytes")
	}
	// One form reports a problem with any hotel on the page.
	if w := post(s, "/report", url.Values{"problem": {"Closed"}}); w.Code != 404 {
		t.Error("a report about no hotel:", w.Code)
	}
}

// Pause the availability reader after it starts a refresh and before it
// reaches SQLite. A guest must see unknown for the entire refresh.
func TestChangedAvailabilityStaysHiddenDuringRefresh(t *testing.T) {
	s := landingServer(t, 1)
	const id = 1
	ctx := t.Context()
	s.refreshFreeRooms(ctx)
	if _, ok := s.openNights(id); !ok {
		t.Fatal("missing initial snapshot")
	}
	s.freeRooms.mark(id)
	s.hotels.mu.Lock()
	entry := s.hotels.all[id]
	s.hotels.mu.Unlock()
	entry.mu.Lock()
	entry.used.Store(0)
	done := make(chan struct{})
	go func() { defer close(done); s.refreshFreeRooms(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for entry.used.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	started := entry.used.Load() != 0
	_, visible := s.openNights(id)
	// A second change arriving during the read must survive publication.
	s.freeRooms.mark(id)
	entry.mu.Unlock()
	<-done
	if !started {
		t.Fatal("reader did not reach hotel")
	}
	if visible {
		t.Error("old room snapshot visible during refresh")
	}
	if _, ok := s.openNights(id); ok {
		t.Error("second invalidation lost")
	}
	s.refreshFreeRooms(ctx)
	if _, ok := s.openNights(id); !ok {
		t.Error("fresh snapshot not published")
	}
}

// "Under ₦30,000" is looked for as ₦29,999 at most, and said as it was asked.
func TestPriceFilterSaysWhatWasAsked(t *testing.T) {
	s, _ := guideServer(t)
	for q, want := range map[string]string{"max=29999": "Remove filter: Under ₦30,000", "max=30000": "Remove filter: Up to ₦30,000", "max=29500": "Remove filter: Up to ₦29,500", "min=50000": "Remove filter: From ₦50,000"} {
		if b := get(s, "/find?q=lagos&"+q).Body.String(); !strings.Contains(b, want) {
			t.Errorf("%s: no %q", q, want)
		}
	}
}
