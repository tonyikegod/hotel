package cloud

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hms/internal/guide"
)

// Places the map knows and no hotel names (#278). Coordinates are roughly
// those of the real places; every hotel here is made up.
func groundServer(t *testing.T) *Server {
	t.Helper()
	s, _ := guideServer(t)
	type stay struct {
		name, state, city, address, lifecycle string
		has                                   int
	}
	id := int64(500)
	for _, h := range []stay{
		{"Example Coal Inn", "Enugu", "Enugu", "1 Example Road, New Haven", "published", 0},
		{"Example Milliken Lodge", "Enugu", "Enugu", "2 Example Road", "published", 1 << 0},
		{"Example Draft Stay", "Edo", "Ekpoma", "3 Example Road", "draft", 0},
		{"Example Archived Stay", "Edo", "Ekpoma", "4 Example Road", "archived", 0},
		{"Example Benin Hotel", "Edo", "Benin City", "5 Example Road", "published", 0},
		{"Example Warri Hotel", "Delta", "Warri", "6 Example Road", "published", 0},
		{"Example Ogun Hotel", "Ogun", "Abeokuta", "7 Example Road", "published", 0},
		{"Example Awka Hotel", "Anambra", "Awka", "8 Example Road", "published", 0},
		{"Example Airport Hotel", "Lagos", "Ikeja", "9 Airport Road", "published", 0},
		{"Example Gusau Hotel", "Zamfara", "Gusau", "10 Example Road", "published", 0},
	} {
		id++
		if _, err := s.guide.DB.Exec(`INSERT INTO hotels(id,source_hash,import_id,source,source_id,name,name_key,state,city,address,address_ok,lifecycle,facilities,created_at,updated_at) VALUES(?,'h',1,'g',?,?,?,?,?,?,1,?,?,'x','x')`,
			id, h.name, h.name, guide.Key(h.name), h.state, h.city, h.address, h.lifecycle, h.has); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.guide.KeepPlaces(context.Background(), "v", []guide.MapPlace{
		{Name: "Trans-Ekulu", Kind: "neighbourhood", Lat: 6.4747, Lng: 7.5033},
		{Name: "Ogui New Layout", Kind: "neighbourhood", Lat: 6.4400, Lng: 7.5050},
		{Name: "Ekpoma", Kind: "town", Lat: 6.7428, Lng: 6.1400},
		{Name: "Anka", Kind: "town", Lat: 12.1083, Lng: 5.9269},
		{Name: "Sabon Gari", Kind: "neighbourhood", Lat: 12.0120, Lng: 8.5380},
		{Name: "Sabon Gari", Kind: "neighbourhood", Lat: 11.1120, Lng: 7.7270},
		{Name: "Example Junction Motor Park", Kind: "bus_station", Lat: 6.5, Lng: 7.5},
		{Name: "PTI Junction", Kind: "bus_stop", Lat: 5.5670, Lng: 5.7900}, // the two sides of the road
		{Name: "PTI Junction", Kind: "bus_stop", Lat: 5.5672, Lng: 5.7903},
		{Name: "Trans-Ekulu Bus Stop", Kind: "bus_stop", Lat: 6.4700, Lng: 7.5000},
		{Name: "Murtala Muhammed International Airport", Kind: "aerodrome", Lat: 6.5774, Lng: 3.3212},
		{Name: "Warri Airport", Kind: "aerodrome", Lat: 5.5961, Lng: 5.8178},
		{Name: "Akanu Ibiam International Airport", Kind: "aerodrome", Lat: 6.4743, Lng: 7.5620},
	}); err != nil {
		t.Fatal(err)
	}
	s.guide.DB.Exec(`UPDATE meta SET v=v+1 WHERE k='rev'`)
	return s
}

// withBorders puts a small file of borders in place of the computer's own.
func withBorders(t *testing.T, x *indexedGeography) {
	t.Helper()
	was := indexedGeographyAt()
	indexedGeo = x
	t.Cleanup(func() { indexedGeo = was })
}

func found(t *testing.T, s *Server, q string) string {
	t.Helper()
	w := get(s, "/find?"+url.Values{"q": {q}}.Encode())
	if w.Code != 200 {
		t.Fatalf("%q: %d", q, w.Code)
	}
	_, page, _ := strings.Cut(w.Body.String(), "<main")
	page, _, _ = strings.Cut(page, "</main>")
	return page
}

func TestAPlaceWithoutHotels(t *testing.T) {
	s := groundServer(t)
	withBorders(t, nil)
	for _, q := range []string{"Hotel in Trans-Ekulu", "hotels around trans ekulu", "Transekulu", "hotel in Trans-Ekulu Enugu", "TRANS EKULU", "hotels in Trans Ekullu"} {
		page := found(t, s, q)
		if !strings.Contains(page, "<b>Trans-Ekulu</b>") || !strings.Contains(page, "No hotel we list says it is there") || !strings.Contains(page, "Hotels in Enugu") || !strings.Contains(page, "Example Coal Inn") {
			t.Errorf("%q: no place, or not the closest town's hotels under its own name", q)
		}
		if strings.Contains(page, "Check the spelling") || strings.Contains(page, "Example Ogun Hotel") {
			t.Errorf("%q: hotels elsewhere, or blamed the spelling", q)
		}
	}
	// A hotel name that holds the words is a name, not the place.
	if page := found(t, s, "Ekulu Lodge"); strings.Contains(page, "No hotel we list says it is there") {
		t.Error("a hotel's name was taken for a place")
	}
	// Hotels that aren't public are never counted, named or hinted at.
	page := found(t, s, "hotels in Ekpoma")
	if !strings.Contains(page, "<b>Ekpoma</b>") || strings.Contains(page, "Example Draft") || strings.Contains(page, "Example Archived") {
		t.Error("Ekpoma: missing, or a hotel that isn't public showed")
	}
}

// A real place is never swapped for another that is spelt nearly the same.
func TestARealPlaceIsNotPutRight(t *testing.T) {
	s := groundServer(t)
	withBorders(t, nil)
	for q, not := range map[string]string{"hotels in Ogui": "Example Ogun Hotel", "hotels in Anka": "Example Awka Hotel"} {
		page := found(t, s, q)
		if strings.Contains(page, not) || strings.Contains(page, "Nothing is spelt that way") || !strings.Contains(page, `class="note ground"`) {
			t.Errorf("%q was answered with %s", q, not)
		}
	}
	// It may still have been a slip, so the other one is offered, not chosen.
	if page := found(t, s, "hotels in Anka"); !strings.Contains(page, "Did you mean") || !strings.Contains(page, "Awka") {
		t.Error("Awka is not offered")
	}
}

func TestSeveralPlacesWithOneName(t *testing.T) {
	s := groundServer(t)
	withBorders(t, nil)
	page := found(t, s, "hotels in Sabon Gari")
	if !strings.Contains(page, "There is more than one Sabon Gari") || !strings.Contains(page, ">Sabon Gari, Kano<") || !strings.Contains(page, ">Sabon Gari, Kaduna<") || strings.Contains(page, `class="guide"`) {
		t.Error("nobody should choose between two places for the guest")
	}
	// Said to be in a state where the map has none.
	page = found(t, s, "hotels in Trans-Ekulu Lagos")
	if !strings.Contains(page, "Our map has no Trans-Ekulu in Lagos") {
		t.Error("a place in another state was not said to be elsewhere")
	}
}

func TestWhichAirport(t *testing.T) {
	s := groundServer(t)
	page := found(t, s, "Hotels close to the airport")
	if !strings.Contains(page, "Which airport?") || !strings.Contains(page, "Warri Airport") || strings.Contains(page, "Example Airport Hotel") {
		t.Error("the airport was guessed, or the list is missing")
	}
	page = found(t, s, "hotels near Warri airport")
	if !strings.Contains(page, "Example Warri Hotel") || strings.Contains(page, "Example Airport Hotel") || !strings.Contains(page, "These are hotels in Warri") {
		t.Error("near Warri Airport: not Warri's hotels, or hotels in Lagos")
	}
}

// The list is short and there are many airports, so the ones most people fly to
// can't fall off it for the letter they begin with. These are the map's names.
func TestBusyAirportsComeFirst(t *testing.T) {
	s := groundServer(t)
	var list []guide.MapPlace
	for _, x := range []struct {
		name     string
		lat, lng float64
	}{{"Asaba International Airport", 6.2042, 6.6653}, {"Bayelsa International Airport", 5.0, 6.1}, {"Chinua Achebe International Airport", 6.35, 6.85}, {"Dutse International Airport", 11.796, 9.312},
		{"Gateway International Airport", 6.95, 3.6}, {"General Tunde Idiagbon International Airport, Ilorin, Ilorin, Nigeria", 8.4402, 4.4939}, {"Gombe Lawanti International Airport", 10.2983, 10.9},
		{"Maiduguri International Airport", 11.8553, 13.0809}, {"Katsina Airport", 13.0078, 7.6604}, {"Sadiq Abubakar III International Airport", 12.9163, 5.2072}, {"Yola Airport", 9.2576, 12.4304}, {"Jos Airport", 9.6398, 8.869},
		{"Port Harcourt International Airport", 5.0155, 6.9496}, {"Nnamdi Azikiwe International Airport", 9.0068, 7.2632}, {"Murtala Muhammed International Airport", 6.5774, 3.3212}, {"Mallam Aminu Kano International Airport", 12.0476, 8.5246}} {
		list = append(list, guide.MapPlace{Name: x.name, Kind: "aerodrome", Lat: x.lat, Lng: x.lng})
	}
	if err := s.guide.KeepPlaces(context.Background(), "airports", list); err != nil {
		t.Fatal(err)
	}
	page, at := found(t, s, "Hotels close to the airport"), -1
	for _, want := range []string{">Murtala Muhammed International Airport, Lagos<", ">Nnamdi Azikiwe International Airport, Abuja<", ">Port Harcourt International Airport<", ">Mallam Aminu Kano International Airport<", ">General Tunde Idiagbon International Airport, Ilorin<"} {
		i := strings.Index(page, want)
		if i <= at {
			t.Errorf("%s is missing or out of its turn", want)
		}
		at = max(at, i)
	}
	// Each choice leads to its airport, not back to the question.
	if page := found(t, s, "near General Tunde Idiagbon International Airport"); strings.Contains(page, "Which airport?") || strings.Contains(page, "We don’t know where that is") {
		t.Error("a chosen airport was not understood")
	}
}

// What is asked for is kept. Nobody gets a hotel without the pool.
func TestFacilitiesAreKept(t *testing.T) {
	s := groundServer(t)
	withBorders(t, nil)
	pool := guide.Facilities[0].Key
	w := get(s, "/find?"+url.Values{"q": {"hotels in Trans-Ekulu"}, "has": {pool}}.Encode())
	if b := w.Body.String(); !strings.Contains(b, "Example Milliken Lodge") || strings.Contains(b, "Example Coal Inn") {
		t.Error("the closest town's hotels were not held to the facility")
	}
	w = get(s, "/find?"+url.Values{"q": {"hotels in Warri"}, "has": {pool}}.Encode())
	if b := w.Body.String(); strings.Contains(b, "Example Warri Hotel") || strings.Contains(b, "Example Milliken Lodge") || !strings.Contains(b, "No hotel here says it has that") {
		t.Error("Warri with a facility nobody gave: another hotel was put in its place")
	}
}

// Nigerians find their way by junctions and bus stops.
func TestNearAJunction(t *testing.T) {
	s := groundServer(t)
	withBorders(t, nil)
	for _, q := range []string{"Hotels near PTI Junction", "hotel close to pti junction warri", "hotels near PTI junction bus stop"} {
		page := found(t, s, q)
		if !strings.Contains(page, "PTI Junction") || !strings.Contains(page, "Example Warri Hotel") || strings.Contains(page, "Example Coal Inn") || strings.Contains(page, "km away") {
			t.Errorf("%q: not the closest town's hotels, or a distance nobody measured", q)
		}
	}
	if page := found(t, s, "hotels near Nowhere Junction"); !strings.Contains(page, "We don’t know where that is") || strings.Contains(page, `class="guide"`) {
		t.Error("an unknown junction was guessed, or blamed on the spelling")
	}
	if page := found(t, s, "hotels near Nowhere Junction Warri"); !strings.Contains(page, "We don’t know where that is in Warri") || !strings.Contains(page, "Example Warri Hotel") || strings.Contains(page, "Example Coal Inn") {
		t.Error("an unknown junction of a known town: not that town's hotels, or not said")
	}
	if page := found(t, s, "hotels near Nowhere Road"); strings.Contains(page, `class="guide"`) {
		t.Error("hotels that only share the word road were shown")
	}
	if page := found(t, s, "hotels near Trans-Ekulu"); !strings.Contains(page, "is a neighbourhood") {
		t.Error("a bus stop came before the neighbourhood it is called after")
	}
}

func TestSuggestKnowsPlaces(t *testing.T) {
	s := groundServer(t)
	withBorders(t, nil)
	var got []guide.Suggestion
	w := get(s, "/api/suggest?q=trans-ek")
	if json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got) != 1 || got[0].Name != "Trans-Ekulu" || !strings.Contains(got[0].Where, "near Enugu") && !strings.Contains(got[0].Where, "in Enugu") {
		t.Fatalf("trans-ek: %s", w.Body.String())
	}
	if page := get(s, got[0].URL); !strings.Contains(page.Body.String(), "<b>Trans-Ekulu</b>") {
		t.Error("the suggestion doesn't lead to the place")
	}
	if w := get(s, "/api/suggest?q=example+j"); strings.Contains(w.Body.String(), "Motor Park") {
		t.Errorf("a motor park is no town: %s", w.Body.String())
	}
}

// A reading right only to some kilometres names a state when the whole circle
// is in it, and never a neighbourhood, a hotel or a distance.
func TestRoughReadingGivesOnlyACertainState(t *testing.T) {
	s := groundServer(t)
	withBorders(t, geoFixture(t)) // Enugu is the square 7 to 8 by 6 to 7
	ask := func(lat, lng, accuracy, age string) (a nearReply) {
		t.Helper()
		w := post(s, "/api/nearest", url.Values{"lat": {lat}, "lng": {lng}, "accuracy": {accuracy}, "age_ms": {age}})
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &a) != nil {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		if !a.LocationUncertain || len(a.Hotels) != 0 || a.Around != nil || a.Location != nil {
			t.Fatalf("a rough reading named more than a state: %s", w.Body.String())
		}
		return
	}
	if a := ask("6.5", "7.5", "20000", "0"); a.Area == nil || a.Area.Name != "Enugu" {
		t.Errorf("20 km in the middle of a state: %+v", a.Area)
	}
	for _, x := range [][4]string{{"6.5", "7.05", "20000", "0"}, {"6.5", "7.5", "60000", "0"}, {"6.5", "7.5", "20000", "120001"}, {"6.5", "7.5", "NaN", "0"}, {"6.5", "8.5", "6000", "0"}} {
		if a := ask(x[0], x[1], x[2], x[3]); a.Area != nil {
			t.Errorf("%v: claimed %s", x, a.Area.Name)
		}
	}
}

// Phones indoors and most computers know where they are only to a kilometre or
// two. On 2 January 2027 they were told to go outside instead of being shown
// the hotels; they must get the hotels, without a neighbourhood claimed.
func TestARoughReadingStillFindsHotels(t *testing.T) {
	s := groundServer(t)
	withBorders(t, geoFixture(t))
	if _, err := s.guide.DB.Exec(`UPDATE hotels SET lat_e6=6455000,lng_e6=7500000 WHERE id=501`); err != nil {
		t.Fatal(err)
	}
	s.guide.DB.Exec(`UPDATE meta SET v=v+1 WHERE k='rev'`)
	for _, accuracy := range []string{"501", "1800", "5000", "5001", "9000"} {
		w := post(s, "/api/nearest", url.Values{"lat": {"6.4402"}, "lng": {"7.4943"}, "accuracy": {accuracy}, "age_ms": {"60000"}})
		var a nearReply
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &a) != nil {
			t.Fatalf("%s: %d %s", accuracy, w.Code, w.Body.String())
		}
		measured := len(accuracy) == 3 || accuracy <= "5000"
		if measured != (len(a.Hotels) == 1) || measured == a.LocationUncertain {
			t.Errorf("right to %s m: %d measured hotels, uncertain %v", accuracy, len(a.Hotels), a.LocationUncertain)
		}
		if a.Around == nil || a.Around.Name != "Enugu" || a.Location != nil {
			t.Errorf("right to %s m: no hotels of the closest town, or a neighbourhood claimed: %s", accuracy, w.Body.String())
		}
	}
}

func TestNearMeKeepsWhatWasAsked(t *testing.T) {
	s := groundServer(t)
	withBorders(t, nil)
	pool := guide.Facilities[0].Key
	ask := func(more url.Values) (int, string) {
		more.Set("lat", "6.4402")
		more.Set("lng", "7.4943")
		more.Set("accuracy", "20")
		more.Set("age_ms", "0")
		w := post(s, "/api/nearest", more)
		return w.Code, w.Body.String()
	}
	if code, b := ask(url.Values{}); code != 200 || !strings.Contains(b, "Example Coal Inn") {
		t.Fatalf("without filters: %d %s", code, b)
	}
	if code, b := ask(url.Values{"has": {pool}}); code != 200 || strings.Contains(b, "Example Coal Inn") || !strings.Contains(b, "Example Milliken Lodge") {
		t.Errorf("with a facility: %d %s", code, b)
	}
	for _, bad := range []string{"-1", "abc", "1e9", "NaN", "999999999999999999999"} {
		if code, _ := ask(url.Values{"max": {bad}}); code != 400 && code != 422 {
			t.Errorf("max=%s: %d", bad, code)
		}
	}
	n := nearWant{has: 1, max: 3000000}
	for _, x := range []struct {
		h    listing
		want bool
	}{{listing{has: 1, Price: 3000000}, true}, {listing{has: 3, Price: 1}, true}, {listing{has: 1, Price: 3000001}, false}, {listing{has: 1}, false}, {listing{has: 2, Price: 1}, false}} {
		if n.fits(x.h) != x.want {
			t.Errorf("%+v fits: %v", x.h, !x.want)
		}
	}
}

// Without the file of borders, and with a broken one, search still answers.
func TestDamagedBorders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broken.db")
	os.WriteFile(path, []byte(strings.Repeat("not a database ", 400)), 0o600)
	if x, err := openIndexedGeography(path); err == nil || x != nil {
		t.Fatal("a broken file was opened")
	}
	s := groundServer(t)
	shut := geoFixture(t)
	shut.db.Close() // as when the disk fails later
	withBorders(t, shut)
	if page := found(t, s, "hotels in Trans-Ekulu"); !strings.Contains(page, "<b>Trans-Ekulu</b>") {
		t.Error("search stopped with the borders")
	}
	w := post(s, "/api/nearest", url.Values{"lat": {"6.5"}, "lng": {"7.5"}, "accuracy": {"20"}, "age_ms": {"0"}})
	if w.Code != 200 {
		t.Errorf("near me: %d", w.Code)
	}
}

func TestStateNamesOfTheMaps(t *testing.T) {
	for said, want := range map[string]string{"Federal Capital Territory": "FCT", "Abuja Federal Capital Territory": "FCT", "FCT, Abuja": "FCT", "Nassarawa": "Nasarawa", "Enugu State": "Enugu", "Akwa Ibom": "Akwa Ibom", "Centre": "", "": ""} {
		if got := mappedState(said); got != want {
			t.Errorf("%q: %q", said, got)
		}
	}
}

// Names of the bigger list answer only when the file has its table of names.
func TestNamesOfTheBiggerList(t *testing.T) {
	x := geoFixture(t)
	if got := x.named(context.Background(), "examplesettlement"); got != nil {
		t.Fatalf("no table: %v", got)
	}
	s := groundServer(t)
	var no int
	var main, from string
	if err := x.db.QueryRow(`PRAGMA database_list`).Scan(&no, &main, &from); err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "names.db")
	os.WriteFile(path, file, 0o600)
	db := openForTest(t, path)
	if _, err := db.Exec(`CREATE TABLE point_names(key TEXT,id INTEGER,PRIMARY KEY(key,id)) WITHOUT ROWID; INSERT INTO point_names VALUES('examplesettlement',1); INSERT INTO meta VALUES('names_version','1')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	y, err := openIndexedGeography(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { y.db.Close() })
	withBorders(t, y)
	page := found(t, s, "hotels in Example Settlement")
	if !strings.Contains(page, "<b>Example Settlement</b> is a village in") && !strings.Contains(page, "<b>Example Settlement</b> is a place in") || !strings.Contains(page, "Enugu") {
		t.Error("a village of the bigger list was not found")
	}
}

func openForTest(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	return db
}
