package cloud

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"hms/internal/guide"
)

func TestConciergeIntent(t *testing.T) {
	cases := []struct{ q, role, facility string }{
		{"How much is a room?", "guest", ""},
		{"I need accomodation in Warri", "guest", ""},
		{"Do you have a swiming pool?", "guest", "pool"},
		{"Wedding hal and car park", "guest", "parking,events"},
		{"Hotel with AC and Wi-Fi", "guest", "wifi,ac"},
		{"Can I get constant light?", "guest", "power"},
		{"I need breakfast and drinks", "guest", "restaurant,bar"},
		{"I own a hotel with 25 rooms", "owner", ""},
		{"List my hotel with swimming pool", "owner", ""},
		{"I have paid but no booking confirmation", "support", ""},
		{"Looking for a hotel job", "jobs", ""},
		{"Hello please help me", "unknown", ""},
		{"How much?", "unknown", ""},
		{"I need my hotel room", "guest", ""},
		{"Pool table", "guest", ""},
	}
	for _, c := range cases {
		if got := classifyConcierge(c.q); got.Role != c.role || got.Facility != c.facility {
			t.Errorf("%q: %+v, want %s/%s", c.q, got, c.role, c.facility)
		}
	}
	// Every listed phrase is recognized, with at least 120 distinct hotel-service terms.
	seen := map[string]bool{}
	for _, group := range conciergePhrases {
		for _, word := range strings.Split(group.words, "|") {
			seen[word] = true
			if got := classifyConcierge(word); got.Role != "guest" {
				t.Errorf("unrecognized hotel phrase %q: %+v", word, got)
			}
		}
	}
	if len(seen) < 120 {
		t.Fatalf("only %d distinct phrases", len(seen))
	}
}

func TestConciergeLocalMatches(t *testing.T) {
	t.Setenv("HMS_DIRECTORY", "0")
	s := landingServer(t, 3)
	s.directory.Lock()
	s.directory.list[0].has = guide.Bits([]string{"Swimming pool"})
	s.directory.list[1].has = guide.Bits([]string{"Swimming pool"})
	s.directory.list[1].State = "Delta"
	s.directory.list[2].has = guide.Bits([]string{"Gym"})
	s.directory.Unlock()
	page := post(s, "/contact/concierge", url.Values{"question": {"swimming pool"}, "state": {"Lagos"}, "location": {"Ikeja"}})
	body := page.Body.String()
	if page.Code != 200 || !strings.Contains(body, "Inn 001") || strings.Contains(body, "Inn 002") || strings.Contains(body, "Inn 003") || !strings.Contains(body, "View hotel details") {
		t.Fatalf("location/amenity matching: %d, %s", page.Code, body)
	}
	if page.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("private enquiry must not be cached")
	}
	budget := post(s, "/contact/concierge", url.Values{"question": {"rooms"}, "state": {"Lagos"}, "location": {"Ikeja"}, "max": {"1500"}})
	if !strings.Contains(budget.Body.String(), "Inn 001") || strings.Contains(budget.Body.String(), "Inn 003") {
		t.Fatal("budget must constrain the known nightly rates")
	}
	invalid := post(s, "/contact/concierge", url.Values{"question": {"room"}, "state": {"Lagos"}, "check_in": {"2027-01-01"}})
	if !strings.Contains(invalid.Body.String(), "Choose valid check-in and check-out dates") {
		t.Fatal("partial date input should not silently ignore dates")
	}
	empty := post(s, "/contact/concierge", url.Values{"question": {"pool"}, "state": {"Lagos"}, "location": {"Unknown place"}})
	if strings.Contains(empty.Body.String(), "Inn 001") || !strings.Contains(empty.Body.String(), "No matching hotels") {
		t.Fatal("no silent expansion to an unrelated location")
	}
}

func TestConciergePrecision(t *testing.T) {
	t.Setenv("HMS_DIRECTORY", "0")
	s := landingServer(t, 4)
	s.directory.Lock()
	for i := range s.directory.list {
		s.directory.list[i].Verified = true
		s.directory.list[i].has = guide.Bits([]string{"Swimming pool"})
	}
	s.directory.list[1].Lat = 6.9        // outside 5 km
	s.directory.list[2].Verified = false // never give a precise distance
	s.directory.list[3].enabled = false  // paused, not instant-bookable
	s.directory.Unlock()
	query := url.Values{"question": {"swimming pool"}, "lat": {"6.51"}, "lng": {"3.35"}, "radius": {"5"}, "bookable": {"1"}}
	body := post(s, "/contact/concierge", query).Body.String()
	if !strings.Contains(body, "Inn 001") || !strings.Contains(body, "0.0 km straight-line") || strings.Contains(body, "Inn 002") || strings.Contains(body, "Inn 003") || strings.Contains(body, "Inn 004") {
		t.Fatal("radius, verified coordinates and open booking must all be respected")
	}
	query.Del("bookable")
	body = post(s, "/contact/concierge", query).Body.String()
	if !strings.Contains(body, "Inn 004") || !strings.Contains(body, "Local alternatives — contact to confirm") {
		t.Fatal("paused hotel must be separated")
	}
	query.Set("radius", "99")
	body = post(s, "/contact/concierge", query).Body.String()
	if !strings.Contains(body, "Choose a valid location in Nigeria") || strings.Contains(body, "Inn 001") {
		t.Fatal("invalid radius must not widen the search")
	}
	body = post(s, "/contact/concierge", url.Values{"question": {"room in Ikeja under ₦2,500"}}).Body.String()
	if !strings.Contains(body, "Is this your intended destination") || !strings.Contains(body, `value="Ikeja"`) || !strings.Contains(body, `value="2499"`) || strings.Contains(body, "Inn 001") {
		t.Fatal("inferred town and budget must be shown for confirmation first")
	}
	for _, tc := range []struct {
		q, max string
		note   bool
	}{
		{"room under 25k", "24999", false},
		{"room budget of NGN 40,000", "40000", false},
		{"rooms for 2 adults", "", false},
		{"room below ₦20,000", "19999", false},
		{"room no pass 30k", "30000", false},
		{"room under thirty thousand", "29999", false},
		{"room between 20k and 40k", "40000", true},
		{"room above 30k", "", true},
		{"room under twenty", "", true},
	} {
		max, note := conciergePrice(guide.ReadTrip(tc.q, time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC), nil))
		if max != tc.max || (note != "") != tc.note {
			t.Errorf("budget %q = %q, %q; want %q, note=%v", tc.q, max, note, tc.max, tc.note)
		}
	}
	if i := classifyConcierge("hotel without a swimming pool"); i.Facility != "" || !i.NeedsConfirmation {
		t.Errorf("negation cannot mean a required pool: %+v", i)
	}
	if i := classifyConcierge("hotel with jacuzzi"); !i.NeedsConfirmation {
		t.Fatal("unsupported amenity must be disclosed")
	}
}

func TestConciergeDirectoryPlace(t *testing.T) {
	if conciergeDirectoryPlace("Warri", guide.Card{City: "Sapele", Address: "12 Warri Road, Sapele, Delta"}) {
		t.Fatal("a road named after a town does not put a hotel in that town")
	}
	if !conciergeDirectoryPlace("Ikeja", guide.Card{City: "Lagos", Address: "10 Allen Avenue, Ikeja, Lagos"}) {
		t.Fatal("a complete locality in the address should match")
	}
}

func TestConciergeNigerianEnquiries(t *testing.T) {
	cases := []struct{ q, role, facility string }{
		{"Money don comot but no confirmation", "support", ""},
		{"I get hotel and need booking software", "owner", ""},
		{"I dey find work for hotel", "jobs", ""},
		{"Hotel wey get steady electricity", "guest", "power"},
		{"Where I fit sleep in Warri", "guest", ""},
		{"Hotel with Wi-Fi but no need for pool", "guest", "wifi"},
	}
	for _, c := range cases {
		got := classifyConcierge(c.q)
		if got.Role != c.role || got.Facility != c.facility {
			t.Errorf("%q: %+v, want %s/%s", c.q, got, c.role, c.facility)
		}
	}
	for q, want := range map[string]string{
		"hotel not more than ₦25.5k":  "25500",
		"hotel max NGN 45000":         "45000",
		"hotel up to 3 adults":        "",
		"room under 25k for 2 adults": "24999",
	} {
		if got, _ := conciergePrice(guide.ReadTrip(q, time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC), nil)); got != want {
			t.Errorf("budget %q = %q, want %q", q, got, want)
		}
	}
	if conciergePlaceMatches("Ike", "Ikeja") {
		t.Fatal("partial town names must not be exact matches")
	}
}
