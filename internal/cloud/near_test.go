package cloud

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"hms/internal/guide"
)

// Hotels near a guest (T109).

// visitors stand in eight cities, at no hotel's door.
var visitors = []struct {
	city, state string
	lat, lng    float64
}{
	{"Warri", "Delta", 5.5167, 5.7500}, {"Asaba", "Delta", 6.2006, 6.7338}, {"Lagos", "Lagos", 6.5010, 3.3700}, {"Abuja", "FCT", 9.0579, 7.4951},
	{"Port Harcourt", "Rivers", 4.8156, 7.0498}, {"Benin City", "Edo", 6.3350, 5.6037}, {"Enugu", "Enugu", 6.4402, 7.4943}, {"Kano", "Kano", 12.0022, 8.5920},
}

func nearTo(t *testing.T, s *Server, lat, lng float64, page int) nearReply {
	t.Helper()
	w := post(s, "/api/nearest", url.Values{"lat": {fmt.Sprintf("%.5f", lat)}, "lng": {fmt.Sprintf("%.5f", lng)}, "page": {fmt.Sprint(page)}})
	var v nearReply
	if err := json.Unmarshal(w.Body.Bytes(), &v); w.Code != 200 || err != nil || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, err, w.Header(), w.Body)
	}
	return v
}

// cityHotels adds n public hotels around a visitor. Every third has only a
// proposed position, and every seventh none at all.
func cityHotels(t *testing.T, s *Server, r *rand.Rand, city, state string, lat, lng float64, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		spread := []float64{.004, .02, .06, .2}[i%4]
		a, b := lat+(r.Float64()*2-1)*spread, lng+(r.Float64()*2-1)*spread
		name := fmt.Sprintf("%s Inn %03d", city, i)
		res, err := s.guide.DB.Exec(`INSERT INTO hotels(source_hash,import_id,source,source_id,name,name_key,state,city,address,address_ok,lifecycle,created_at,updated_at) VALUES('h',1,'t',?,?,?,?,?,?,1,'published','x','x')`,
			city+name, name, strings.ToLower(name), state, city, fmt.Sprintf("%d Example Road, %s", i+1, city))
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		if i%7 == 6 {
			continue
		}
		if i%3 == 2 {
			s.guide.DB.Exec(`INSERT INTO pins(hotel_id,lat_e6,lng_e6,source,created_at) VALUES(?,?,?,'t','x')`, id, int64(a*1e6), int64(b*1e6))
			continue
		}
		if _, err := s.guide.DB.Exec(`UPDATE hotels SET lat_e6=?,lng_e6=?,pin_precision='building' WHERE id=?`, int64(a*1e6), int64(b*1e6), id); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNearIsInTrueOrderInEightCities(t *testing.T) {
	s, _ := guideServer(t)
	r := rand.New(rand.NewSource(109))
	for _, v := range visitors {
		cityHotels(t, s, r, v.city, v.state, v.lat, v.lng, 60)
	}
	now := time.Now()
	for i, v := range visitors { // each city has two that take bookings; the further one is featured
		for j, off := range []float64{.011, .031} {
			h := listing{ID: int64(10*i + j + 1), Name: fmt.Sprintf("%s Joined %d", v.city, j), Slug: fmt.Sprintf("joined%d%d", i, j), Area: "Centre", City: v.city, State: v.state, Lat: v.lat + off, Lng: v.lng, Price: 1500000, enabled: j == 0}
			h.Link = s.HotelURL(h.Slug)
			if j == 1 {
				h.windows = []window{{start: stamp(now.Add(-time.Hour)), end: stamp(now.Add(time.Hour))}}
			}
			s.directory.list = append(s.directory.list, h)
		}
	}
	for _, v := range visitors {
		// The truth, worked out the slow way over every approved position.
		type far struct {
			name string
			km   float64
		}
		var want []far
		rows, err := s.guide.DB.Query(`SELECT name,lat_e6,lng_e6 FROM hotels WHERE lifecycle='published' AND lat_e6 IS NOT NULL`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var x far
			var a, b float64
			rows.Scan(&x.name, &a, &b)
			x.km = haversine(v.lat, v.lng, a/1e6, b/1e6)
			want = append(want, x)
		}
		rows.Close()
		for _, h := range s.directory.list {
			want = append(want, far{h.Name, haversine(v.lat, v.lng, h.Lat, h.Lng)})
		}
		sort.Slice(want, func(i, j int) bool { return want[i].km < want[j].km })
		for len(want) > 0 && want[len(want)-1].km > nearMost {
			want = want[:len(want)-1]
		}
		var got []nearHotel
		widest := 0.
		for page := 1; ; page++ {
			a := nearTo(t, s, v.lat, v.lng, page)
			if a.Within < widest || page == 1 && (a.Around == nil || a.Around.Name != v.city || a.Area == nil) {
				t.Errorf("%s page %d: %+v", v.city, page, a)
			}
			widest = a.Within
			for _, h := range a.Hotels {
				if float64(h.Metres) > a.Within*1000+1 {
					t.Errorf("%s: %s is %d m away, not within %v km", v.city, h.Name, h.Metres, a.Within)
				}
			}
			got = append(got, a.Hotels...)
			if !a.More || page > 20 {
				break
			}
		}
		if len(got) != len(want) || len(got) < 35 {
			t.Fatalf("%s: %d hotels, want %d", v.city, len(got), len(want))
		}
		for i, h := range got {
			if h.Name != want[i].name || i > 0 && h.Metres < got[i-1].Metres || h.Metres < 1 {
				t.Fatalf("%s, number %d: %s at %d m, want %s at %.3f km", v.city, i+1, h.Name, h.Metres, want[i].name, want[i].km)
			}
			joined := strings.Contains(h.Name, "Joined")
			if h.Book != joined || h.Open != strings.HasSuffix(h.Name, "Joined 0") || h.Featured != strings.HasSuffix(h.Name, "Joined 1") || !joined && (h.Price != 0 || h.Slug != "" || !strings.HasPrefix(h.URL, "/directory/hotel/")) {
				t.Errorf("%s: wrong label or a booking button: %+v", v.city, h)
			}
		}
	}
}

// A hotel nobody has placed on the map is found by its address, and never
// comes with a distance or a position.
func TestNearWithoutPositions(t *testing.T) {
	s, _ := guideServer(t)
	for i, area := range []string{"Effurun", "Effurun", "Effurun", "Ekpan", "Effurun"} {
		name := fmt.Sprintf("River Lodge %d", i)
		if _, err := s.guide.DB.Exec(`INSERT INTO hotels(source_hash,import_id,source,source_id,name,name_key,state,city,address,address_ok,lifecycle,created_at,updated_at) VALUES('h',1,'t',?,?,?,'Delta','Warri',?,1,'published','x','x')`, name, name, strings.ToLower(name), fmt.Sprintf("%d Sample Road, %s", i, area)); err != nil {
			t.Fatal(err)
		}
	}
	s.guide.DB.Exec(`INSERT INTO pins(hotel_id,lat_e6,lng_e6,source,created_at) SELECT id,5540000,5780000,'t','x' FROM hotels WHERE state='Delta'`) // proposed only
	a := nearTo(t, s, 5.5550, 5.7800, 1)
	if a.Around == nil || a.Around.Name != "Warri" || a.Around.Total != 5 {
		t.Fatalf("the town, when the map's neighbourhoods aren't read: %+v", a.Around)
	}
	if err := s.guide.KeepPlaces(context.Background(), "v", []guide.MapPlace{{Name: "Effurun", Kind: "neighbourhood", Lat: 5.5560, Lng: 5.7820}, {Name: "GRA", Kind: "neighbourhood", Lat: 5.5551, Lng: 5.7801}, {Name: "Ekpan", Kind: "neighbourhood", Lat: 5.5700, Lng: 5.7600}}); err != nil {
		t.Fatal(err)
	}
	w := post(s, "/api/nearest", url.Values{"lat": {"5.5550"}, "lng": {"5.7800"}}).Body.String()
	a = nearTo(t, s, 5.5550, 5.7800, 1)
	if a.Around == nil || a.Around.Name != "Effurun" || a.Around.Total != 4 || len(a.Around.Hotels) != 4 || a.Around.URL != "/directory/Delta?q=effurun+warri" {
		t.Fatalf("their neighbourhood: %+v", a.Around)
	}
	for _, h := range a.Around.Hotels {
		if h.Metres != 0 || h.Lat != 0 || h.Book {
			t.Errorf("nobody checked where this is: %+v", h)
		}
	}
	if strings.Contains(w, "5.54") || strings.Contains(w, "5.555") {
		t.Error("a proposed position, or the visitor's own, is in the answer:", w)
	}
	if p := get(s, a.Around.URL).Body.String(); !strings.Contains(p, "River Lodge 0") || strings.Contains(p, "River Lodge 3") {
		t.Error("the link should show the same hotels")
	}
	// The only measured hotel is in Lagos: told as it is, and not as "near".
	if len(a.Hotels) != 1 || a.Hotels[0].Metres < 250000 || a.More {
		t.Errorf("%+v", a.Hotels)
	}
	if a := nearTo(t, s, 51.5, -.12, 1); !a.Abroad || len(a.Hotels) != 0 || a.Around != nil {
		t.Errorf("London: %+v", a)
	}
}

// The browser supplies accuracy and age. Inventory must never determine the
// visitor's neighbourhood: the fallback is a broad, estimated town.
func TestNearAccuracyUsesTownBeforeStock(t *testing.T) {
	s, _ := guideServer(t)
	for i, area := range []string{"Trans Ekulu", "New Haven", "New Haven", "New Haven"} {
		name := fmt.Sprintf("Example Enugu Stay %d", i)
		if _, err := s.guide.DB.Exec(`INSERT INTO hotels(source_hash,import_id,source,source_id,name,name_key,state,city,address,address_ok,lifecycle,created_at,updated_at) VALUES('h',1,'t',?,?,?,'Enugu','Enugu',?,1,'published','x','x')`, name, name, strings.ToLower(name), area); err != nil {
			t.Fatal(err)
		}
	}
	// Synthetic centre pins deliberately exercise the old inventory-dependent
	// fall-through. They do not describe real neighbourhood boundaries.
	if err := s.guide.KeepPlaces(context.Background(), "v", []guide.MapPlace{{Name: "Trans Ekulu", Kind: "neighbourhood", Lat: 6.44132, Lng: 7.49883}, {Name: "New Haven", Kind: "neighbourhood", Lat: 6.442, Lng: 7.499}}); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		accuracy, age string
		wantTown      bool
	}{
		{"20", "1000", true},
		{"500", "0", true},
		{"501", "1000", true},
		{"1800", "1000", true},
		{"12001", "1000", false},
		{"20", "120001", false},
		{"NaN", "0", false},
		{"0", "0", false},
		{"20", "invalid", false},
	} {
		w := post(s, "/api/nearest", url.Values{"lat": {"6.44132"}, "lng": {"7.49883"}, "accuracy": {tt.accuracy}, "age_ms": {tt.age}})
		var a nearReply
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &a) != nil || !a.AreaAware {
			t.Fatalf("accuracy %s age %s: %d %s", tt.accuracy, tt.age, w.Code, w.Body.String())
		}
		if tt.wantTown {
			if a.Around == nil || a.Around.Name != "Enugu" || a.Around.Total != 4 {
				t.Fatalf("expected broad Enugu suggestion, not another neighbourhood: %+v", a.Around)
			}
		} else if a.Around != nil || a.Area != nil || len(a.Hotels) != 0 || !a.LocationUncertain {
			t.Fatalf("invalid or stale reading must not identify or rank hotels: %+v", a)
		}
	}
}

// An independently detected ward is useful even where the town is
// only recorded as Enugu. The hotel address does not decide the ward.
func TestNearUsesMappedWardBeforeBroadTown(t *testing.T) {
	s, _ := guideServer(t)
	for i, area := range []string{"Trans Ekulu", "Emene", "New Haven"} {
		name := fmt.Sprintf("Ward test stay %d", i)
		if _, err := s.guide.DB.Exec(`INSERT INTO hotels(source_hash,import_id,source,source_id,name,name_key,state,city,address,address_ok,lifecycle,created_at,updated_at) VALUES('h',1,'t',?,?,?,'Enugu','Enugu',?,1,'published','x','x')`, name, name, strings.ToLower(name), area); err != nil {
			t.Fatal(err)
		}
	}
	for _, ward := range []string{"Trans Ekulu", "Emene"} {
		out := s.hotelsAroundMapped(context.Background(), &mappedLocation{State: "Enugu", Town: "Enugu", LocalAdmin: ward}, 0)
		if out == nil || out.Name != ward || out.Total != 1 {
			t.Fatalf("expected the mapped ward %q, got %+v", ward, out)
		}
	}
}

// The road reaches directory hotels too, but only to an approved position,
// and only when the road really starts and ends at the two places.
func TestRoadToDirectoryHotels(t *testing.T) {
	s, _ := guideServer(t)
	asked, snap := "", "12.5"
	osrm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Path
		io.WriteString(w, `{"code":"Ok","waypoints":[{"distance":3},{"distance":`+snap+`}],"routes":[{"distance":900,"duration":120,"geometry":{"coordinates":[[3.35,6.6],[3.3512,6.6012]]}}]}`)
	}))
	defer osrm.Close()
	t.Setenv("HMS_ROUTE_URL", osrm.URL)
	ask := url.Values{"lat": {"6.6"}, "lng": {"3.35"}, "id": {"1"}}
	if w := post(s, "/api/route", ask); w.Code != 200 || asked != "/route/v1/driving/3.3500,6.6000;3.351200,6.601200" || w.Header().Get("Cache-Control") != "no-store" {
		t.Error(w.Code, asked)
	}
	snap = "4200"
	if w := post(s, "/api/route", ask); w.Code != 502 {
		t.Error("that road ends 4 km from the hotel:", w.Code)
	}
	asked = ""
	for _, id := range []string{"2", "3", "99", "-1", "x"} { // 2 is only a proposal, 3 is a draft
		ask.Set("id", id)
		if w := post(s, "/api/route", ask); w.Code != 404 || asked != "" {
			t.Errorf("hotel %s: %d %s", id, w.Code, asked)
		}
	}
}

// A position right only to the street may say "about 2 km", but nobody is led
// to it as if it were the gate (T140).
func TestStreetOnlyPositionIsNotAPlaceToGoTo(t *testing.T) {
	s, _ := guideServer(t)
	page := func() string {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("GET", s.mustURL(t, 1), nil))
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		return w.Body.String()
	}
	if p := page(); !strings.Contains(p, "maps/dir/") || !strings.Contains(p, "GeoCoordinates") {
		t.Fatal("an exact position gives directions")
	}
	if _, err := s.guide.DB.Exec(`UPDATE hotels SET pin_precision='street' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	p := page()
	if strings.Contains(p, "GeoCoordinates") || !strings.Contains(p, "not the exact building") || !strings.Contains(p, "Find on Google Maps") || strings.Contains(p, "destination=6.601200,3.351200") || strings.Contains(p, "query%3D6.6") {
		t.Error("a street's position is shown as the hotel's own")
	}
	if a := nearTo(t, s, 6.6, 3.35, 1); len(a.Hotels) == 0 || !a.Hotels[0].Roughly {
		t.Errorf("it is still found nearby, as about there: %+v", a.Hotels)
	}
	t.Setenv("HMS_ROUTE_URL", "http://127.0.0.1:1")
	if w := post(s, "/api/route", url.Values{"lat": {"6.6"}, "lng": {"3.35"}, "id": {"1"}}); w.Code != 404 {
		t.Error("a road to the middle of a street:", w.Code)
	}
}

func (s *Server) mustURL(t *testing.T, id int64) string {
	t.Helper()
	c, err := s.guide.CardsAt(context.Background(), []guide.Measured{{ID: id}})
	if err != nil || len(c) != 1 {
		t.Fatal(c, err)
	}
	return c[0].URL
}

// The map shows every public hotel, as a number where its place is not known.
func TestMapCountsAreas(t *testing.T) {
	s, _ := guideServer(t)
	for path, want := range map[string]string{"/directory": `data-start="6"`, "/directory/Lagos": `data-state="Lagos"`} {
		w := get(s, path)
		if b := w.Body.String(); w.Code != 200 || !strings.Contains(b, want) || !strings.Contains(b, `id="g-map"`) || !strings.Contains(b, "It is not the place of a hotel") || strings.Contains(b, "no value") {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	if b := get(s, "/directory?q=zzzz").Body.String(); strings.Contains(b, `id="g-map"`) {
		t.Error("a search has no map")
	}
	var v guide.AreaView
	w := get(s, "/api/directory/areas?w=2&s=4&e=15&n=14&z=6")
	if err := json.Unmarshal(w.Body.Bytes(), &v); w.Code != 200 || err != nil {
		t.Fatal(w.Code, err)
	}
	n, all := 0, 0
	for _, m := range v.Marks {
		n += m.N
	}
	count, _ := s.guide.Count(context.Background())
	for _, c := range count {
		all += c
	}
	if n != all || n == 0 {
		t.Errorf("%d of %d hotels are on the map", n, all)
	}
	if w := get(s, "/api/directory/areas?w=2&s=4&e=x&n=14&z=6"); w.Code != 400 {
		t.Error(w.Code)
	}
}

// Without this header no browser may even ask for a position. A page that
// depends on the visitor is never kept by a cache others use.
func TestPagesMayAskForAPosition(t *testing.T) {
	s, _ := guideServer(t)
	for _, p := range []string{"/", "/find", "/find?lat=6.60&lng=3.35", "/directory", "/directory/Lagos", "/directory/hotel/1/palm-court-hotel", "/hotels/Lagos", "/signup"} {
		w := get(s, p, "Cookie", "near=1")
		h := w.Header()
		if w.Code != 200 || !strings.Contains(h.Get("Permissions-Policy"), "geolocation=(self)") || h.Get("Strict-Transport-Security") == "" {
			t.Errorf("%s: %d %v", p, w.Code, h)
		}
		if c := h.Get("Cache-Control"); strings.Contains(c, "public") || !strings.Contains(c, "private") && !strings.Contains(c, "no-store") {
			t.Errorf("%s may be kept for others: %q", p, c)
		}
	}
	for _, p := range []string{"/", "/find", "/directory", "/directory/Lagos"} {
		b := get(s, p).Body.String()
		if strings.Count(b, `id="near"`) != 1 || strings.Count(b, asset("near.js")) != 1 || strings.Count(b, `id="hint"`) != 1 {
			t.Errorf("%s lacks the location button, its script or its words", p)
		}
	}
	js := get(s, asset("near.js")).Body.String()
	for _, no := range []string{"localStorage", "setInterval", "watchPosition"} {
		if strings.Contains(js, no) {
			t.Errorf("the script must not use %s", no)
		}
	}
	// A refresh shows the answer it had (T147), kept in the tab only, and the
	// page says so.
	for _, need := range []string{"sessionStorage.setItem('nearby'", "sessionStorage.removeItem('nearby')", "Only this browser tab remembers it"} {
		if !strings.Contains(js, need) {
			t.Errorf("the script lacks %s", need)
		}
	}
	if b := get(s, "/").Body.String(); !strings.Contains(b, "only this browser tab does") {
		t.Error("the home page must say where the position stays")
	}
	if b := get(s, "/privacy").Body.String(); !strings.Contains(b, "Your browser tab remembers it") {
		t.Error("so must the privacy page")
	}
}

func TestPositionsInTheConsole(t *testing.T) {
	s, _ := guideServer(t)
	rev := admin(t, s, "rev@x.example", "reviewer")
	var v struct {
		All    map[string]float64
		States []map[string]any
	}
	w := send(s, "GET", "/admin/api/guide/positions", nil, "Authorization", rev)
	json.Unmarshal(w.Body.Bytes(), &v)
	if w.Code != 200 || v.All["records"] != 3 || v.All["verified"] != 1 || v.All["eligible"] != 1 || v.All["candidate"] != 1 || v.All["neither"] != 1 || len(v.States) != 2 {
		t.Error(w.Code, w.Body)
	}
	if w := get(s, "/admin/api/guide/positions"); w.Code != 401 {
		t.Error("candidates are private:", w.Code)
	}
}

// T110: WhatsApp opens with the hotel's place and page ready to send. A place
// nobody has approved is never sent as if it were known.
func TestShareOnWhatsApp(t *testing.T) {
	s, _ := guideServer(t)
	said := func(path string) string {
		b := html.UnescapeString(get(s, path).Body.String())
		m := regexp.MustCompile(`https://wa\.me/\?text=([^"]+)"`).FindStringSubmatch(b)
		if m == nil {
			t.Fatal(path, "can't be shared")
		}
		v, err := url.QueryUnescape(m[1])
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := said("/directory/hotel/1/palm-court-hotel"); v != "*Palm Court Hotel*\n12 Example Close, Ikeja, Lagos\nMap: https://www.google.com/maps/search/?api=1&query=6.601200,3.351200\nMore: https://ghms.ng/directory/hotel/1/palm-court-hotel" {
		t.Errorf("%q", v)
	}
	if v := said("/directory/hotel/2/hill-view-inn"); strings.Contains(v, "Map:") || strings.Contains(v, "3.36") {
		t.Errorf("a proposed position was shared: %q", v)
	}
	if v := shareHotel("A & B *Inn*", "1 Road", 0, 0, "https://x/?a=1"); v != "https://wa.me/?text=%2AA+%26+B+Inn%2A%0A1+Road%0AMore%3A+https%3A%2F%2Fx%2F%3Fa%3D1" {
		t.Error(v)
	}
}

// T112: the big picture on the home page is never a hotel chosen without
// knowing where the visitor is; near.js puts the hotels near them there.
func TestHomePictureWaitsForTheVisitor(t *testing.T) {
	s, _ := guideServer(t)
	s.directory.list = []listing{{ID: 9, Name: "Far Away Inn", Slug: "far", Area: "Gusau", City: "Gusau", Lat: 12.17, Lng: 6.66, Cover: "/x.jpg", Verified: true, enabled: true}}
	b := get(s, "/").Body.String()
	_, fig, _ := strings.Cut(b, `<figure class="near-show">`)
	fig, _, _ = strings.Cut(fig, "</figure>")
	if fig != `<img src="`+asset("images/hotel-night.svg")+`" width="840" height="560" alt="" fetchpriority="high">` {
		t.Error("the home picture shows a hotel before we know where the visitor is:", fig)
	}
}

// A new visit must not ask for location. Keep the explicit Near me path.
func TestNearbyStartsOnHome(t *testing.T) {
	s, _ := guideServer(t)
	js := get(s, asset("near.js")).Body.String()
	if !strings.Contains(js, "if(!home)return") || !strings.Contains(js, "locate(false)") || !strings.Contains(js, "near.onclick=()=>locate(true)") {
		t.Error("home must start nearby discovery automatically, with a manual retry")
	}
	if !strings.Contains(js, "near-permission-requested") || !strings.Contains(js, "p?.state==='denied'") {
		t.Error("automatic discovery must respect the browser permission and avoid repeated prompts")
	}
	css, err := platform.ReadFile("platform_web/near.css")
	if err != nil {
		t.Fatal(err)
	}
	pill := regexp.MustCompile(`\.near-show\.looking:before\{[^}]*\}`).FindString(string(css))
	if !strings.Contains(pill, "color:#") || !strings.Contains(pill, "background:#fff") {
		t.Errorf("the finding pill needs dark words on its white: %s", pill)
	}
	if !strings.Contains(string(css), "prefers-reduced-motion:no-preference") || !strings.Contains(string(css), "@keyframes n-rise") {
		t.Error("the hotels should rise in, and only without reduced motion")
	}
}

// TestCompactHomeSearch (T182): the home search shows one line; dates and
// guests open with a small button, and still show without JavaScript. The
// choose-your-area box under a "location off" line had white words on its
// light panel, like the finding pill: it has its own text colour now.
func TestCompactHomeSearch(t *testing.T) {
	s, _ := guideServer(t)
	b := get(s, "/").Body.String()
	for _, need := range []string{`class="row trip compact"`, `class="trip-more" aria-expanded="false" aria-controls="trip-dates"`, `<noscript><style>.trip.compact .trip-dates{display:grid}`, `id="trip-dates"`} {
		if !strings.Contains(b, need) {
			t.Errorf("home page lacks %s", need)
		}
	}
	css, _ := platform.ReadFile("platform_web/near.css")
	if pick := regexp.MustCompile(`\.n-pick\{[^}]*\}`).FindString(string(css)); !strings.Contains(pick, "color:") {
		t.Errorf("the choose-your-area box takes the hero's white words: %s", pick)
	}
}

func TestDiscoveryLocationUncertaintySuppressesDistances(t *testing.T) {
	s, _ := guideServer(t)
	for _, reading := range []struct{ accuracy, age string }{{"12001", "0"}, {"10", "120001"}, {"NaN", "0"}} {
		w := post(s, "/api/nearest", url.Values{"lat": {"6.6"}, "lng": {"3.35"}, "accuracy": {reading.accuracy}, "age_ms": {reading.age}})
		var got nearReply
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || !got.LocationUncertain || len(got.Hotels) != 0 || got.Around != nil || got.Location != nil {
			t.Fatalf("uncertain location returned discovery claims: %d %s", w.Code, w.Body.String())
		}
	}
}
