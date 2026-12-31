package cloud

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

// landingServer is a server whose directory holds n hotels in Lagos, each
// about 1.1 km further north, with the last one featured.
func landingServer(t *testing.T, n int) *Server {
	t.Helper()
	s, e := New(Config{DataDir: t.TempDir(), PublicURL: "https://ghms.ng", BaseDomain: "ghms.ng", Secret: strings.Repeat("x", 40)})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(s.Close)
	var list []listing
	for i := 1; i <= n; i++ {
		h := listing{ID: int64(i), Name: fmt.Sprintf("Inn %03d", i), Slug: fmt.Sprintf("inn%03d", i), Area: "Ikeja", City: "Lagos", State: "Lagos",
			Lat: 6.5 + float64(i)/100, Lng: 3.35, Price: int64(i) * 100000, enabled: true}
		h.URL = "/h/" + h.Slug + "/"
		h.Link = s.HotelURL(h.Slug)
		h.Cover, h.CoverBig = h.URL+"media/a-400.jpg", h.URL+"media/a-800.jpg"
		if i == n {
			h.windows = []window{{start: stamp(time.Now().Add(-time.Hour)), end: stamp(time.Now().Add(time.Hour))}}
		}
		list = append(list, h)
	}
	s.directory.list = list
	return s
}

func get(s *Server, path string, head ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "https://ghms.ng"+path, nil)
	for i := 0; i+1 < len(head); i += 2 {
		r.Header.Set(head[i], head[i+1])
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func post(s *Server, path string, v url.Values) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "https://ghms.ng"+path, strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func cardsOn(page string) int { return strings.Count(page, `class="stay" data-lat`) }

func TestResultsArePaged(t *testing.T) {
	s := landingServer(t, 86)
	for _, c := range []struct {
		path, want string
		cards      int
	}{
		{"/find", "1–24 of 86 hotels", 24},
		{"/find?page=2", "25–48 of 86 hotels", 24},
		{"/find?page=4", "73–86 of 86 hotels", 14},
		{"/hotels/Lagos?page=2", "25–48 of 86 hotels", 24},
		{"/hotels/Lagos/Lagos?page=4", "73–86 of 86 hotels", 14},
		{"/find?q=inn+086", "1 hotel", 1},
	} {
		w := get(s, c.path)
		if body := w.Body.String(); w.Code != 200 || !strings.Contains(body, c.want) || cardsOn(body) != c.cards || len(body) > 50000 {
			t.Errorf("%s: %d, %d cards, %d bytes, want %q and %d cards", c.path, w.Code, cardsOn(body), len(body), c.want, c.cards)
		}
	}
	// Moving between pages keeps the search; changing a filter starts at page 1.
	body := get(s, "/find?city=Lagos&sort=price&max=90000&check_in=2030-01-01&page=2").Body.String()
	for _, want := range []string{`rel="prev" href="/find?check_in=2030-01-01&amp;city=Lagos&amp;max=90000&amp;sort=price"`,
		`rel="next" href="/find?check_in=2030-01-01&amp;city=Lagos&amp;max=90000&amp;page=3&amp;sort=price"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page links lack %s", want)
		}
	}
	if form := body[strings.Index(body, `<form action="/find"`):strings.Index(body, "</form>")]; strings.Contains(form, `name="page"`) {
		t.Error("the filter form must not keep the page number")
	}
	// Past the end goes to the last page, never to an empty one.
	if w := get(s, "/find?page=99&sort=price"); w.Code != 302 || w.Header().Get("Location") != "/find?page=4&sort=price" {
		t.Errorf("past the end: %d %s", w.Code, w.Header().Get("Location"))
	}
	if w := get(s, "/find?page=x"); w.Code != 302 || w.Header().Get("Location") != "/find" {
		t.Errorf("bad page: %d %s", w.Code, w.Header().Get("Location"))
	}
	// Every page is its own page to a search engine; a search is not.
	if b := get(s, "/hotels/Lagos?page=2").Body.String(); !strings.Contains(b, `rel="canonical" href="https://ghms.ng/hotels/Lagos?page=2"`) {
		t.Error("page 2 of a place should be its own canonical page")
	}
	if b := get(s, "/find?q=inn&page=2").Body.String(); !strings.Contains(b, `content="noindex"`) {
		t.Error("search results aren't pages for a search engine")
	}
}

func TestPaginateNumbers(t *testing.T) {
	p, ok := paginate("/find", url.Values{}, 5, 20, 200)
	var got []string
	for _, l := range p.Links {
		got = append(got, fmt.Sprint(l.Num))
	}
	if !ok || strings.Join(got, " ") != "1 0 4 5 6 0 10" {
		t.Fatal(got)
	}
	if p, ok := paginate("/find", url.Values{}, 1, 20, 0); !ok || p.From != 0 || p.Pages != 1 || p.Next != "" {
		t.Fatalf("empty list: %+v", p)
	}
}

func TestSearchUnderstandsPlainWords(t *testing.T) {
	s := landingServer(t, 3)
	for q, want := range map[string]int{"hotels in Ikeja": 3, "Ikeja, Lagos": 3, "lagos ikeja": 3, "hotel near me": 3, "INN 002": 1, "Kano": 0} {
		if got, _ := s.matches(url.Values{"q": {q}}); len(got) != want {
			t.Errorf("%q: %d hotels, want %d", q, len(got), want)
		}
	}
	// A named place is found however far it is from the guest.
	if got, _ := s.matches(url.Values{"q": {"ikeja"}, "lat": {"12"}, "lng": {"8.5"}}); len(got) != 3 {
		t.Error("searching a place from far away should still find it")
	}
	if b := get(s, "/find?lat=12.00&lng=8.50").Body.String(); !strings.Contains(b, "No hotels within 25 km yet. These are the closest.") || cardsOn(b) != 3 {
		t.Error("with nothing near, show the closest and say so")
	}
}

func TestNearestHotelIsTheClosestAndStaysPrivate(t *testing.T) {
	s := landingServer(t, 30) // the featured one is the furthest
	w := post(s, "/api/nearest", url.Values{"lat": {"6.50812"}, "lng": {"3.35044"}})
	if b := w.Body.String(); w.Code != 200 || !strings.Contains(b, `"slug":"inn001"`) || !strings.Contains(b, `"m":215`) || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(b, "6.50812") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := get(s, "/api/nearest?lat=6.5&lng=3.3"); w.Code == 200 {
		t.Error("a position must never be in an address")
	}
	if w := post(s, "/api/nearest", url.Values{"lat": {"x"}}); w.Code != 400 {
		t.Error("bad position", w.Code)
	}
	// Around the guest: closest first, with the featured hotel labelled in place.
	list, _ := s.matches(url.Values{"lat": {"6.5"}, "lng": {"3.35"}, "km": {"100"}})
	if list[0].Slug != "inn001" || list[29].Slug != "inn030" || list[29].Label != "Featured" {
		t.Error("near me should be in order of distance")
	}
	// In a city list, featured hotels still come first, labelled.
	if list, _ = s.matches(url.Values{"city": {"Lagos"}}); list[0].Slug != "inn030" || list[0].Label != "Featured" {
		t.Error("a city list starts with featured hotels")
	}
	// A shared link is rounded before anything else happens.
	if w := get(s, "/find?lat=6.508123&lng=3.350441&sort=price"); w.Code != 302 || w.Header().Get("Location") != "/find?lat=6.51&lng=3.35&sort=price" {
		t.Error("precise link:", w.Code, w.Header().Get("Location"))
	}
	if w := post(landingServer(t, 0), "/api/nearest", url.Values{"lat": {"6.5"}, "lng": {"3.3"}}); w.Code != 200 || !strings.Contains(w.Body.String(), `"hotels":[]`) {
		t.Error("no hotels:", w.Code)
	}
}

func TestRoadRoute(t *testing.T) {
	s := landingServer(t, 2)
	ask := url.Values{"lat": {"6.508123"}, "lng": {"3.350441"}, "slug": {"inn002"}}
	if w := post(s, "/api/route", ask); w.Code != 404 {
		t.Error("no routing server:", w.Code)
	}
	if !strings.Contains(get(s, "/").Body.String(), `data-routing="false"`) {
		t.Error("the page should not ask for routes")
	}
	var asked string
	good := true
	osrm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Path
		if !good {
			io.WriteString(w, `{"code":"NoRoute"}`)
			return
		}
		io.WriteString(w, `{"code":"Ok","routes":[{"distance":3120.5,"duration":540,"geometry":{"coordinates":[[3.35,6.5],[3.36,6.51],[3.35,6.52]]}}]}`)
	}))
	defer osrm.Close()
	t.Setenv("HMS_ROUTE_URL", osrm.URL+"/")
	w := post(s, "/api/route", ask)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"meters":3120.5`) || asked != "/route/v1/driving/3.3504,6.5081;3.350000,6.520000" {
		t.Error(w.Code, w.Body.String(), asked)
	}
	if !strings.Contains(get(s, "/").Body.String(), `data-routing="true"`) {
		t.Error("the page should ask for routes")
	}
	good = false
	if w := post(s, "/api/route", ask); w.Code != 502 {
		t.Error("no road:", w.Code)
	}
	ask.Set("slug", "unlisted")
	if w := post(s, "/api/route", ask); w.Code != 404 {
		t.Error("only listed hotels:", w.Code)
	}
}

func TestRepeatVisitsDownloadOnlyChanges(t *testing.T) {
	s := landingServer(t, 8)
	first := get(s, "/")
	tag := first.Header().Get("ETag")
	if tag == "" || !strings.Contains(first.Header().Get("Cache-Control"), "no-cache") {
		t.Fatal("the page should be checked each visit", first.Header())
	}
	for _, have := range []string{tag, strings.TrimSuffix(tag, `"`) + `-gzip"`, `"other", ` + tag} {
		if w := get(s, "/", "If-None-Match", have); w.Code != 304 || w.Body.Len() != 0 {
			t.Errorf("%s: %d with %d bytes", have, w.Code, w.Body.Len())
		}
	}
	// A hotel that stops taking bookings shows on the very next visit.
	s.directory.list[0].enabled = false
	if w := get(s, "/", "If-None-Match", tag); w.Code != 200 || !strings.Contains(w.Body.String(), "Online booking is paused") {
		t.Error("a change must reach a repeat visitor", w.Code)
	}
	for _, m := range regexp.MustCompile(`(?:href|src)="(/platform_web/v/[^"]+)"`).FindAllStringSubmatch(first.Body.String(), -1) {
		if w := get(s, m[1]); w.Code != 200 || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("%s: %d %s", m[1], w.Code, w.Header().Get("Cache-Control"))
		}
	}
	// An address from before an update still works, but isn't kept.
	if w := get(s, "/platform_web/v/old/app.css"); w.Code != 200 || w.Header().Get("Cache-Control") != "no-cache" {
		t.Error("old build:", w.Code, w.Header().Get("Cache-Control"))
	}
	if w := get(s, "/platform_web/v/"+assetBuild+"/wizard.html"); w.Code != 404 || strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Error("templates are not files to download:", w.Code)
	}
	if w := get(s, "/signup"); w.Header().Get("Cache-Control") != "no-store" {
		t.Error("sign-up must never be kept")
	}
	sw := get(s, "/sw.js").Body.String()
	if !strings.Contains(sw, "build='"+assetBuild+"'") || strings.Contains(sw, "BUILD_ID") {
		t.Error("the offline helper should know its build")
	}
}

func TestLandingShowsBothActions(t *testing.T) {
	s := landingServer(t, 8)
	b := get(s, "/").Body.String()
	for _, want := range []string{">Find your perfect stay in Nigeria</h1>", `placeholder="Hotel or city"`, `aria-label="Near me. Use my location"`, `id="list"`, `href="/signup">List your hotel</a>`, `href="/demo">See the demo`, `href="/for-hotels"`,
		"Get your own hotel page, accept bookings, and run your hotel from one place.", "See all 8 hotels", `href="https://inn001.ghms.ng/?from=directory"`} {
		if !strings.Contains(b, want) {
			t.Errorf("home lacks %s", want)
		}
	}
	// T74: how it works is on the demo page only, so the others stay short.
	for _, p := range []string{"/", "/find"} {
		if strings.Contains(get(s, p).Body.String(), "screen-page.webp") {
			t.Errorf("%s shows the demo pictures", p)
		}
	}
	if d := get(s, "/demo").Body.String(); !strings.Contains(d, "screen-page.webp") || !strings.Contains(d, "Confirm your phone") || !strings.Contains(d, `action="/demo"`) {
		t.Error("the demo page should show the screens, the steps and the form")
	}
	if strings.Contains(b, asset("app.css")) {
		t.Error("the home page should not fetch styles for other pages")
	}
	if strings.Contains(b, "leaflet.js") || strings.Contains(b, "map-o") || strings.Contains(b, `rel="stylesheet"`) {
		t.Error("the map and a second style file must not be part of the first load")
	}
	// T150: the hero's picture is asked for before the styles are read.
	if !strings.Contains(b, `<link rel="preload" href="`+asset("images/hotel-night.svg")+`" as="image"`) || strings.Contains(get(s, "/demo").Body.String(), "hotel-night.svg") {
		t.Error("only the home page should load its picture early")
	}
	if strings.Contains(b, `class="reach"`) {
		t.Error("the hero counts a directory that is switched off")
	}
	if len(b) > 50000 {
		t.Errorf("home is %d bytes", len(b))
	}
	if m := get(s, "/sitemap.xml").Body.String(); !strings.Contains(m, "<loc>https://inn001.ghms.ng/</loc>") {
		t.Error("the sitemap should give each hotel's canonical address")
	}
}

// The dates picked in search reach the hotel's page; before, they were lost.
func TestDatesReachTheHotel(t *testing.T) {
	b := get(landingServer(t, 1), "/find?check_in=2030-01-01&check_out=2030-01-03").Body.String()
	if n := strings.Count(b, `href="https://inn001.ghms.ng/?from=directory&amp;check_in=2030-01-01&amp;check_out=2030-01-03"`); n != 2 {
		t.Fatalf("%d links carry the dates, want the photo and the button", n)
	}
}

// T76: a browser that already lets us see its location gets the nearest
// hotel's space from the start, unless there is no hotel to show in it.
func TestHomeLeavesRoomForTheNearestHotel(t *testing.T) {
	const room = `aria-labelledby="nearest-title" class="waiting"`
	s := landingServer(t, 2)
	if strings.Contains(get(s, "/").Body.String(), room) {
		t.Error("no cookie: the section must stay hidden")
	}
	if !strings.Contains(get(s, "/", "Cookie", "near=1").Body.String(), room) {
		t.Error("the section must wait in view")
	}
	if strings.Contains(get(landingServer(t, 0), "/", "Cookie", "near=1").Body.String(), room) {
		t.Error("no hotels: nothing to wait for")
	}
	for file, own := range map[string]bool{"map-own.js": true, "map-outside.js": false} {
		w := get(s, asset(file))
		b := w.Body.String()
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/javascript") || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") ||
			strings.Contains(b, "var protomapsL") != own || !strings.Contains(b, "window.drawNear=") {
			t.Errorf("%s: %d %v", file, w.Code, w.Header())
		}
	}
}

func TestGuestSearchChoices(t *testing.T) {
	s := landingServer(t, 4)
	s.directory.list[0].Price = 0
	s.directory.list[1].Rating, s.directory.list[1].Reviews = 4.8, 8
	s.directory.list[2].Rating, s.directory.list[2].Reviews = 4.4, 9
	s.directory.list[1].Area = "Victoria Island"
	for q, want := range map[string]string{
		"sort=price":                   "inn002 inn003 inn004 inn001",
		"sort=price_desc":              "inn004 inn003 inn002 inn001",
		"sort=name":                    "inn001 inn002 inn003 inn004",
		"rating=4&sort=rating":         "inn002 inn003",
		"min=2000&max=3000&rating=4.5": "inn002",
		"max=2000":                     "inn002", "q=VI": "inn002",
		"lat=6.50&lng=3.35&km=2": "inn001",
	} {
		v, _ := url.ParseQuery(q)
		list, err := s.matches(v)
		var got []string
		for _, h := range list {
			got = append(got, h.Slug)
		}
		if err != nil || strings.Join(got, " ") != want {
			t.Errorf("%s = %v, %v", q, got, err)
		}
	}
	for _, q := range []string{"min=-1", "min=200&max=100", "rating=NaN", "rating=6"} {
		v, _ := url.ParseQuery(q)
		if _, err := s.matches(v); err == nil {
			t.Errorf("accepted %s", q)
		}
	}
	body := get(s, "/find?min=2000&rating=4.5").Body.String()
	if !strings.Contains(body, "8 reviews") || cardsOn(body) != 1 {
		t.Fatal("rating and review count not rendered")
	}
	if got := pageURL("/find", url.Values{"rating": {"4.5"}, "min": {"2000"}, "sort": {"rating"}}, 2); got != "/find?min=2000&page=2&rating=4.5&sort=rating" {
		t.Fatal(got)
	}
}

func TestGuestFormKeepsDetailsAndHotelStyle(t *testing.T) {
	s := landingServer(t, 1)
	if _, err := s.control.CreateTenant(context.Background(), SignupInput{Name: "Garden", Slug: "garden", Email: "garden@example.com", Password: "long-password", Mode: "cloud"}); err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"ghms.ng", "garden.ghms.ng"} {
		r := httptest.NewRequest(http.MethodGet, "https://"+host+asset("hotel.css"), nil)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/css") || !strings.Contains(w.Body.String(), ".review-cost") || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("style unavailable at %s: %d", host, w.Code)
		}
	}
	for _, field := range []string{"adults", "children", "check_in", "check_out"} {
		if !strings.Contains(get(s, "/").Body.String(), `name="`+field+`"`) {
			t.Error("missing on home", field)
		}
	}
	if page := get(s, "/find?adults=2&children=1&check_in=2030-01-01&check_out=2030-01-02").Body.String(); strings.Count(page, "from=directory&amp;adults=2&amp;check_in=2030-01-01&amp;check_out=2030-01-02&amp;children=1") != 2 {
		t.Error("guest counts must reach the property from both card links")
	}
	if page := get(s, "/find?min=900&max=100").Body.String(); !strings.Contains(page, "Check your filters") || cardsOn(page) > 0 {
		t.Error("invalid range lost")
	}
}
