package cloud

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"hms/internal/guide"
)

func TestTripSearchLink(t *testing.T) {
	s := landingServer(t, 3)
	w := get(s, "/find?q="+url.QueryEscape("Hotels in Ikeja under ₦2,000"))
	if w.Code != 302 {
		t.Fatalf("no structured search, status %d", w.Code)
	}
	u, err := url.Parse(w.Header().Get("Location"))
	if err != nil || u.Path != "/find" || u.Query().Get("max") != "1999" || u.Query().Get("q") != "Ikeja" {
		t.Fatal(u, err)
	}
	next := get(s, u.String())
	if next.Code != 200 {
		t.Fatal(next.Code)
	}
	list, err := s.matches(u.Query())
	if err != nil || len(list) != 1 || list[0].ID != 1 {
		t.Fatal(list, err)
	}
}

func TestTripIntent(t *testing.T) {
	now := time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC)
	for _, tc := range []struct{ words, extra, want string }{
		{"Hotels in Enugu with a pool and parking under ₦50k tonight", "has=wifi", "/find?check_in=2027-01-01&check_out=2027-01-02&has=wifi%2Cpool%2Cparking&max=49999&q=Enugu"},
		{"Hotel in New Haven for 2 adults this weekend", "adults=1", "/find?adults=2&check_in=2027-01-01&check_out=2027-01-03&q=New+Haven"},
		{"Hotels in Owerri tomorrow up to NGN 35,000", "sort=price", "/find?check_in=2027-01-02&check_out=2027-01-03&max=35000&q=Owerri&sort=price"},
		{"Ikeja tonight for 3 nights", "", "/find?check_in=2027-01-01&check_out=2027-01-04&q=Ikeja"},
		{"Enugu for 2 adults and 1 child tomorrow", "children=0", "/find?adults=2&check_in=2027-01-02&check_out=2027-01-03&children=1&q=Enugu"},
		{"Lekki with parking", "", "/find?has=parking&q=Lekki"},
		{"Hotels in Aba for 2 nights tomorrow", "", "/find?check_in=2027-01-02&check_out=2027-01-04&q=Aba"},
		{"Ikeja for 366 nights tonight", "", ""}, {"Ikeja for 2 nights", "", ""},
		{"Abuja this weekend for 4 nights", "", ""}, {"Hotel Paradise Tonight", "", "/find?check_in=2027-01-01&check_out=2027-01-02&q=Hotel+Paradise"},
		{"New Haven tomorrow", "", "/find?check_in=2027-01-02&check_out=2027-01-03&q=New+Haven"}, {"Enugu for 2 adults and 1 child", "children=3", ""},
		{"Hotels in Lekki with power backup", "", "/find?has=power&q=Lekki"},
		{"Hotels in Aba for 2 adults for 1 adult", "", ""}, {"Hotels in Aba under 1", "", ""},
		{"Hotels in Aba under 12k", "q=other", ""}, {"Hotels in Aba", "", ""},
		{"Hotel Tonight", "", "/find?check_in=2027-01-01&check_out=2027-01-02&q=Hotel"}, {"Hotel in Enugu tonight", "check_in=2027-02-01", ""},
		{"Hotels in Aba with spa", "", ""}, {"hotels in Lagos under 40k", "max=70000", ""},
		{"Hotels in Aba below 40k", "min=40000", ""}, {"Hotels in Aba below 1,23", "", ""},
		{"Hotels in Aba for 3 adults", "adults=2", ""}, {"Hotels in Aba for 42 adults", "", ""},
		{"Hotels in Aba with pool", "lat=6&lng=3", ""}, {"Hotels in Abuja under 9000000000000000000k", "", ""},
	} {
		q, _ := url.ParseQuery(tc.extra)
		q.Add("q", tc.words)
		if got := tripLink(q, guide.ReadTrip(tc.words, now.In(lagos()), nil)); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.words, got, tc.want)
		}
	}
}

func TestTripRequiresAdultForEachRoom(t *testing.T) {
	s := landingServer(t, 3)
	page := get(s, "/find?q=Ikeja&adults=1&rooms=2").Body.String()
	if !strings.Contains(page, "Each room needs at least one adult") || !strings.Contains(page, "Edit guests and rooms") {
		t.Fatal("missing correction for a room without an adult")
	}
	if strings.Contains(get(s, "/find?q=Ikeja&adults=2&rooms=2").Body.String(), "Each room needs at least one adult") {
		t.Fatal("valid room count rejected")
	}
}

// TestTripKeepsNames: a hotel that takes bookings and has a date in its name
// is that hotel, and its page of results asks for no dates.
func TestTripKeepsNames(t *testing.T) {
	s := landingServer(t, 3)
	s.directory.list[0].Name = "Hotel Tonight"
	s.directory.list[1].Name = "Two Nights Inn"
	for words, want := range map[string]string{
		"Hotel Tonight": "", "two nights inn": "",
		"Hotel Tonight tomorrow": "check_in", "Two Nights Inn Ikeja for 2 adults": "adults=2",
	} {
		w := get(s, "/find?q="+url.QueryEscape(words))
		if to := w.Header().Get("Location"); want == "" && w.Code != 200 || want != "" && !strings.Contains(to, want) {
			t.Errorf("%s: %d %s", words, w.Code, to)
		}
	}
	page := get(s, "/find?q=Two+Nights+Inn").Body.String()
	if strings.Contains(page, "Choose your check-in") || !strings.Contains(page, "Two Nights Inn") {
		t.Error("the name was read as a stay")
	}
}

// TestTripSaysWhatIsMissing: nothing is made up, and the page says so. Typed
// dates in the form then complete the question.
func TestTripSaysWhatIsMissing(t *testing.T) {
	s := landingServer(t, 3)
	for words, want := range map[string]string{
		"ikeja for 3 nights": "You said 3 nights", "ikeja next week": "dates in “next week”", "ikeja 31 february": "dates in “31 february”",
		"ikeja under 20": "price “under 20”", "ikeja for 50 people": "For a big group",
	} {
		w := get(s, "/find?q="+url.QueryEscape(words))
		page := w.Body.String()
		if w.Code != 200 || !strings.Contains(page, want) || !strings.Contains(page, "Inn 001") {
			t.Errorf("%s: %d, %q not said, or no hotels", words, w.Code, want)
		}
	}
	in := lagosDate(time.Now().AddDate(0, 0, 3))
	if to := get(s, "/find?q=ikeja+for+3+nights&check_in="+in).Header().Get("Location"); !strings.Contains(to, "check_out="+lagosDate(time.Now().AddDate(0, 0, 6))) {
		t.Error("nights not added to the chosen day:", to)
	}
	// a price is kept beside dates that can't be read, and both are said once
	to := get(s, "/find?q="+url.QueryEscape("ikeja next week under 20k")).Header().Get("Location")
	if !strings.Contains(to, "max=19999") {
		t.Fatal(to)
	}
	if w := get(s, to); w.Code != 200 || !strings.Contains(w.Body.String(), "next week") {
		t.Error("lost what could not be read", w.Code)
	}
}
