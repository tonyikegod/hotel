package cloud

import (
	"context"
	"strings"
	"testing"

	"hms/internal/hotel"
)

// withRooms puts a hotel that takes online bookings in the directory, with one
// free double room at ₦45,000.
func withRooms(t *testing.T, s *Server, l listing) {
	t.Helper()
	ctx := context.Background()
	h, err := s.hotels.get(l.ID)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := h.SaveRoomType(ctx, hotel.RoomType{Name: "Double", Capacity: 2, RateKobo: 4_500_000, SellOnline: true})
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
	l.enabled, l.Cover, l.CoverBig = true, "/x.jpg", "/x.jpg"
	s.directory.Lock()
	s.directory.list = append(s.directory.list, l)
	s.directory.Unlock()
	s.freeRooms.mu.Lock()
	s.freeRooms.all[l.ID] = o
	delete(s.freeRooms.stale, l.ID)
	s.freeRooms.mu.Unlock()
}

const palm = "/directory/hotel/1/palm-court-hotel"

func days(s *Server, from, to int) string {
	now := s.now().In(lagos())
	return "check_in=" + lagosDate(now.AddDate(0, 0, from)) + "&check_out=" + lagosDate(now.AddDate(0, 0, to))
}

func has(t *testing.T, what, body string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(body, w) {
			t.Errorf("%s lacks %q", what, w)
		}
	}
}

// A hotel that isn't connected is never a dead end: the guest gets a message
// ready to send, and is never told that they booked.
func TestAListedHotelCanBeAsked(t *testing.T) {
	s, sms := guideServer(t)
	b := get(s, palm).Body.String()
	has(t, "the page", b, "You can’t book this hotel online yet", "When do you want to stay?", `name="check_in"`, `href="#ask">Ask for a room`)
	if strings.Contains(b, "wa.me/234") || strings.Contains(b, "noindex") || strings.Contains(b, "Book online now") {
		t.Error("nothing to send before there are dates, and no hotel to book that isn't there")
	}
	w := get(s, palm+"?"+days(s, 3, 5)+"&adults=2&children=1&rooms=2")
	b = w.Body.String()
	has(t, "the answer", b, "https://wa.me/2348031110001?text=Hello%20Palm%20Court%20Hotel", "sms:&#43;2348031110001?", "2%20nights", "2%20adults%2c%201%20child", "2%20rooms",
		"https%3a%2f%2fghms.ng%2fdirectory%2fhotel%2f1", "This is a question, not a booking", "noindex", "See other hotels for these dates")
	for _, no := range []string{"ZgotmplZ", "Book now", "booked", "Available on your dates", "25,000"} {
		if strings.Contains(b, no) {
			t.Errorf("the answer shows %q", no)
		}
	}
	if len(sms.text) != 0 {
		t.Error("we never write to a listed hotel ourselves")
	}
	for _, q := range []string{days(s, 5, 3), days(s, -3, 2), "check_in=x&check_out=y", days(s, 1, 2) + "&adults=99", "check_in=%3Cscript%3E&check_out="} {
		b = get(s, palm+"?"+q).Body.String()
		if !strings.Contains(b, "Those dates can’t be used") || strings.Contains(b, "wa.me/234") || strings.Contains(b, "<script>&") {
			t.Errorf("%s: wrong dates must be said", q)
		}
	}
	// No number: nothing to send it to, and we say so.
	b = get(s, "/directory/hotel/2/hill-view-inn?"+days(s, 3, 5)).Body.String()
	has(t, "a hotel without a number", b, "We haven’t confirmed its phone number", "See other hotels for these dates")
	if strings.Contains(b, "wa.me/234") || strings.Contains(b, "sms:") {
		t.Error("a message to nobody")
	}
}

// Hotels that can be booked now are offered by distance and only with a room
// for the whole stay. Far, full, paused and unknown ones are not.
func TestBookInsteadIsTrue(t *testing.T) {
	s, _ := guideServer(t)
	at := func(id int64, name string, lat, lng float64) listing {
		return listing{ID: id, Name: name, Slug: "s" + name[:2], Area: "GRA", City: "Ikeja", State: "Lagos", Link: "https://x.ghms.ng/", Lat: lat, Lng: lng}
	}
	withRooms(t, s, at(11, "Second Near", 6.63, 3.36))
	withRooms(t, s, at(12, "First Near", 6.602, 3.352))
	withRooms(t, s, at(13, "Far Away", 7.3, 3.9))
	paused := at(14, "Paused Inn", 6.6012, 3.3512)
	s.directory.list = append(s.directory.list, paused, func() listing { x := at(15, "Unknown Rooms", 6.6012, 3.3512); x.enabled = true; return x }())

	b := get(s, palm+"?"+days(s, 3, 5)+"&adults=2").Body.String()
	has(t, "the page", b, "Book online now close by", "Available on your dates", "First Near", "Second Near", "₦90,000", "check_in=", "Book another hotel online")
	if strings.Index(b, "First Near") > strings.Index(b, "Second Near") {
		t.Error("the closest comes first")
	}
	for _, no := range []string{"Far Away", "Paused Inn", "Unknown Rooms"} {
		if strings.Contains(b, no) {
			t.Errorf("%s is offered", no)
		}
	}
	// The party doesn't fit, so none is offered.
	if b = get(s, palm+"?"+days(s, 3, 5)+"&adults=9").Body.String(); strings.Contains(b, "Book online now") {
		t.Error("a hotel too small for the party is offered")
	}
	// The exact place of hotel 2 isn't checked: same town, and no distance.
	b = get(s, "/directory/hotel/2/hill-view-inn?"+days(s, 3, 5)).Body.String()
	has(t, "a hotel without a checked place", b, "Book online now in ")
	if strings.Contains(b, "km</p>") {
		t.Error("a distance from a place nobody checked")
	}
}

// The dates of a search go along to a listed hotel, so they are typed once.
func TestSearchDatesReachAListedHotel(t *testing.T) {
	s, _ := guideServer(t)
	q := days(s, 3, 5)
	b := get(s, "/find?q=Ikeja&adults=2&"+q).Body.String()
	want := palm + "?adults=2&amp;" + strings.ReplaceAll(q, "&", "&amp;")
	has(t, "the results", b, want)
	if strings.Contains(b, `data-path="`+palm+"?") {
		t.Error("a saved hotel is kept without dates")
	}
	if b = get(s, "/find?q=Ikeja").Body.String(); strings.Contains(b, palm+"?") || !strings.Contains(b, palm) {
		t.Error("no dates, nothing to take along")
	}
}

// How often guests ask is counted for the hotel, without who or when they stay.
func TestAskingIsCounted(t *testing.T) {
	s, _ := guideServer(t)
	if w := send(s, "POST", "/api/directory/tap/1/asked", nil, "User-Agent", "Mozilla/5.0 (Linux; Android 14) Mobile Safari"); w.Code != 204 {
		t.Fatal(w.Code)
	}
	s.saveVisits(context.Background())
	today := lagosDate(s.now())
	list, err := s.guide.HotelVisits(context.Background(), today, today, "asked", "", 0, 5)
	if err != nil || len(list) != 1 || list[0]["asked"] != int64(1) {
		t.Errorf("%v %v", list, err)
	}
}
