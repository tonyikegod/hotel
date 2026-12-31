package guide

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hms/internal/geoindex"
	"hms/internal/osmpbf"
)

// The towns the finder's tests know: Warri is the middle of its test map.
func warri(t testing.TB) {
	old := Places
	Places = []Place{{"Delta", "Warri", 5.5167, 5.7500}, {"Delta", "Asaba", 6.1980, 6.7310}, {"Lagos", "Ikeja", 6.59651, 3.34205},
		{"Rivers", "Port Harcourt", 4.8156, 7.0498}, {"FCT", "Abuja", 9.05785, 7.49508}}
	t.Cleanup(func() { Places = old })
}

func tags(kv ...string) []osmpbf.Tag {
	var out []osmpbf.Tag
	for i := 0; i+1 < len(kv); i += 2 {
		out = append(out, osmpbf.Tag{K: kv[i], V: kv[i+1]})
	}
	return out
}

// testMap writes a small extract of Warri and indexes it.
func testMap(t testing.TB) *geoindex.Index {
	t.Helper()
	dir := t.TempDir()
	pbf := filepath.Join(dir, "warri.osm.pbf")
	f, err := os.Create(pbf)
	if err != nil {
		t.Fatal(err)
	}
	w := osmpbf.NewWriter(f)
	id := int64(0)
	node := func(lat, lng float64, kv ...string) int64 {
		id++
		w.Node(osmpbf.Node{ID: id, Lat: lat, Lng: lng, Tags: tags(kv...)})
		return id
	}
	type way struct {
		refs []int64
		tags []osmpbf.Tag
	}
	var ways []way
	street := func(name string, lat, lng float64, pieces int) {
		for p := 0; p < pieces; p++ {
			var refs []int64
			for i := 0; i < 3; i++ {
				refs = append(refs, node(lat+float64(p*2+i)*0.0008, lng))
			}
			ways = append(ways, way{refs, tags("highway", "residential", "name", name)})
		}
	}
	node(5.5167, 5.7500, "place", "city", "name", "Warri")
	node(5.5303, 5.7602, "tourism", "hotel", "name", "Hotel Excellence & Suites", "alt_name", "Excellence Hotel", "addr:street", "Okumagba Avenue", "website", "https://excellence.example")
	street("Okumagba Avenue", 5.5290, 5.7592, 2)
	node(5.5400, 5.7300, "tourism", "hotel", "name", "Royal Palace Hotel")
	node(5.5700, 5.7550, "tourism", "guest_house", "name", "Royal Palace Hotel")
	street("Airport Road", 5.5500, 5.7800, 3)
	street("Effurun-Sapele Road", 5.5600, 5.7700, 2)
	node(5.5605, 5.7701, "addr:street", "Effurun-Sapele Road", "addr:housenumber", "12")
	street("Market Road", 5.5000, 5.7400, 1)
	street("Market Road", 5.4500, 5.8000, 1) // the same name 10 km away
	street("Dr. Nnamdi Azikiwe Road", 5.5200, 5.7650, 2)
	node(5.5350, 5.7250, "place", "suburb", "name", "GRA")
	node(5.5450, 5.7450, "tourism", "hotel", "name", "Delta Bay Hotel") // a name only partly the same as "Delta Bay Royal Hotel"
	node(6.6000, 3.3600, "tourism", "hotel", "name", "Ikeja Grand Hotel")
	node(5.5160, 5.7495, "tourism", "hotel", "name", "Central Hotel") // inside the town's middle: refused
	for i, x := range ways {
		w.Way(osmpbf.Way{ID: int64(1000 + i), Refs: x.refs, Tags: x.tags})
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	out := filepath.Join(dir, "osm-index.db")
	if _, err := geoindex.Build(context.Background(), pbf, out, 2, nil); err != nil {
		t.Fatal(err)
	}
	x, err := geoindex.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { x.Close() })
	return x
}

func TestLocateClasses(t *testing.T) {
	warri(t)
	x := testMap(t)
	for _, c := range []struct {
		name, address, city string
		class               string
		lat, lng            float64 // 0: no position
		others              int
	}{
		{"Hotel Excellence & Suites", "No 5 Okumagba Avenue", "Warri", ClassHigh, 5.5303, 5.7602, 0},
		{"Excellence Hotel Ltd", "Okumagba Ave., Warri", "Warri", ClassHigh, 5.5303, 5.7602, 0},
		{"Hotel Excellence", "", "Warri", ClassHigh, 5.5303, 5.7602, 0},                            // the same name, nothing against it
		{"Hotel Excellence", "10 Market Road, Warri", "Warri", ClassConflict, 0, 0, 1},             // the map gives another street
		{"Royal Palace Hotel", "Warri", "Warri", ClassConflict, 0, 0, 2},                           // two of that name, 3 km apart
		{"Sunrise Inn", "12, Effurun-Sapele Road, Warri", "Warri", ClassStreet, 5.5605, 5.7701, 0}, // the house number is on the map
		{"Blue Moon Hotel", "3 Airport Rd, Warri", "Warri", ClassStreet, -1, -1, 0},
		{"Titled Hotel", "9 Nnamdi Azikwe Rd, Warri", "Warri", ClassStreet, -1, -1, 0}, // the map says "Dr. Nnamdi Azikiwe Road"
		{"Other Hotel", "9 Azikiwe Rd, Warri", "Warri", ClassUnmatched, 0, 0, 0},       // which may be another road
		{"Green Lodge", "7 Market Road", "Warri", ClassConflict, 0, 0, 2},
		{"Quiet Hotel", "Off Okere Road, GRA", "Warri", ClassArea, 5.5350, 5.7250, 0},
		{"Nowhere Hotel", "Warri", "Warri", ClassUnmatched, 0, 0, 0},
		{"Ikeja Grand Hotel", "Warri", "Warri", ClassUnmatched, 0, 0, 0}, // the one on the map is in Lagos
		{"Central Hotel", "Warri", "Warri", ClassUnmatched, 0, 0, 0},     // the town's middle is never a hotel's place
		{"Delta Bay Royal Hotel", "", "Warri", ClassUnmatched, 0, 0, 1},  // partly the same name: shown to a person, not proposed
	} {
		f, err := Locate(ctx, x, Seeking{ID: 1, Name: c.name, Address: c.address, City: c.city, State: "Delta"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if f.Class != c.class || len(f.Others) != c.others {
			t.Errorf("%s, %q: %s with %d others (%s), want %s with %d", c.name, c.address, f.Class, len(f.Others), f.Evidence, c.class, c.others)
			continue
		}
		switch {
		case c.lat > 0 && (math.Abs(f.Lat-c.lat) > 1e-4 || math.Abs(f.Lng-c.lng) > 1e-4):
			t.Errorf("%s: at %.5f,%.5f, want %.5f,%.5f", c.name, f.Lat, f.Lng, c.lat, c.lng)
		case c.lat == 0 && f.Lat != 0:
			t.Errorf("%s: a %s result has a position", c.name, f.Class)
		case f.Lat != 0 && Km(f.Lat, f.Lng, 5.5167, 5.7500) < 0.2:
			t.Errorf("%s: placed in the middle of the town", c.name)
		}
		if f.Class == ClassHigh && (f.Precision != "building" || !strings.Contains(f.Evidence, "openstreetmap.org/node/")) {
			t.Errorf("%s: %+v", c.name, f)
		}
		if f.Class == ClassStreet && f.Precision != "street" || f.Class == ClassArea && f.Precision != "area" {
			t.Errorf("%s: precision %q for %s", c.name, f.Precision, f.Class)
		}
	}
	// a web check that agrees adds to the evidence; one far away is a conflict
	near := []MapSpot{{Lat: 5.5301, Lng: 5.7601, Label: "Web check: excellence.example"}}
	if f, _ := Locate(ctx, x, Seeking{Name: "Excellence Hotel", City: "Warri", State: "Delta"}, near); f.Class != ClassHigh || !strings.Contains(f.Evidence, "web check") {
		t.Errorf("agreeing web check: %+v", f)
	}
	far := []MapSpot{{Lat: 5.6000, Lng: 5.8000, Label: "Web check: elsewhere.example"}}
	if f, _ := Locate(ctx, x, Seeking{Name: "Excellence Hotel", City: "Warri", State: "Delta"}, far); f.Class != ClassConflict || len(f.Others) != 2 {
		t.Errorf("disagreeing web check: %+v", f)
	}
}

// What the first real pilot got wrong (25 December 2026, T139).
func TestLocatePilotMistakes(t *testing.T) {
	warri(t)
	x := pilotMap(t)
	for _, c := range []struct {
		name, address, city, state string
		class                      string
		lat, lng                   float64
		says                       string
	}{
		// "Abuja" at the end of an address is not Suleja, which the map says was once called Abuja.
		{"Siman Suites Hotel", "Plot 2163 Area 11, Malumfashi Close, Garki, Abuja, Nigeria", "Garki", "FCT", ClassArea, 9.0300, 7.4900, "Garki"},
		{"Cozy Residence", "3 Ibrahim Bukar Crescent, Abuja, Nigeria", "Katampe", "FCT", ClassUnmatched, 0, 0, ""},
		{"Capital Rest", "Abuja, FCT, Nigeria", "Abuja", "FCT", ClassUnmatched, 0, 0, ""},
		// the only Sanyaolu Street on the map is in another part of Lagos
		{"Number Eleven Hotels", "11 Sanyaolu Street Oregun , Ikeja Lagos, Nigeria", "Oregun", "Lagos", ClassConflict, 0, 0, "km from Oregun"},
		{"Bariga Rest", "11 Sanyaolu Street, Lagos, Nigeria", "Nowhere Town", "Lagos", ClassStreet, 6.5328, 3.3950, "could not check that it is in Nowhere Town"},
		// two streets of the name: the one in the hotel's part of town
		{"Unity Hotel", "4 Unity Close, Oregun, Lagos", "Oregun", "Lagos", ClassStreet, 6.6058, 3.3710, "Unity Close"},
		// its own street is not on the map; the second street only says where about
		{"Jolie Suites", "3, Kunle Ogunade close behind Conoil filling station, International airport road, Lagos, Nigeria", "Ikeja", "Lagos", ClassArea, 6.5638, 3.3210, "own street is not on the map"},
		// a hotel of the same name in another part of the city
		{"Harmony Hotel", "Lagos", "Oregun", "Lagos", ClassConflict, 0, 0, "may be another one"},
		// the same name on a street of the same name, in another part of the city
		{"Peace Hotel", "2 Unity Close, Oregun", "Oregun", "Lagos", ClassConflict, 0, 0, "may be another one"},
		// a main hotel is not its annex, and the annex is found when the map has both
		{"Crystal Hotel Annex", "Port Harcourt", "Port Harcourt", "Rivers", ClassConflict, 0, 0, "another branch"},
		{"Crystal Hotel 2", "Port Harcourt", "Port Harcourt", "Rivers", ClassUnmatched, 0, 0, ""},
		{"Crystal Hotel", "Port Harcourt", "Port Harcourt", "Rivers", ClassHigh, 4.8300, 7.0300, "Crystal Hotel"},
		{"Topaz Hotel Annexe", "Port Harcourt", "Port Harcourt", "Rivers", ClassHigh, 4.8400, 7.0400, "Topaz Hotel Annex"},
		{"Topaz Hotel", "Port Harcourt", "Port Harcourt", "Rivers", ClassHigh, 4.8000, 7.0400, "Topaz Hotel"},
		// streets that were missed
		{"Golden Garden Hotel", "Address: 63 Ken Saro Wiwa Road By Mummy B Junction, Port Harcourt", "Port Harcourt", "Rivers", ClassStreet, 4.8208, 7.0100, "Ken Saro-Wiwa Road"},
		{"Old Name Hotel", "63 Stadium Road, Port Harcourt", "Port Harcourt", "Rivers", ClassStreet, 4.8208, 7.0100, "Ken Saro-Wiwa Road"},
		{"Hotel De Marpat", "4 NTA-Apara Link Road, Port Harcourt", "Port Harcourt", "Rivers", ClassStreet, 4.8508, 6.9700, "NTA - Apara Link Road"},
		{"Da-Amigo Hotel", "Asaba-Agbor Hwy, Nigeria, Delta", "Asaba", "Delta", ClassStreet, 6.2208, 6.7000, "Asaba-Agbor Expressway"},
	} {
		f, err := Locate(ctx, x, Seeking{ID: 1, Name: c.name, Address: c.address, City: c.city, State: c.state}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if f.Class != c.class || math.Abs(f.Lat-c.lat) > 1e-4 || math.Abs(f.Lng-c.lng) > 1e-4 || !strings.Contains(f.Evidence, c.says) {
			t.Errorf("%s: %s at %.4f,%.4f (%s), want %s at %.4f,%.4f saying %q", c.name, f.Class, f.Lat, f.Lng, f.Evidence, c.class, c.lat, c.lng, c.says)
		}
	}
}

// pilotMap is the places and streets of the pilot's mistakes.
func pilotMap(t *testing.T) *geoindex.Index {
	t.Helper()
	dir := t.TempDir()
	pbf := filepath.Join(dir, "pilot.osm.pbf")
	f, err := os.Create(pbf)
	if err != nil {
		t.Fatal(err)
	}
	w := osmpbf.NewWriter(f)
	id := int64(0)
	node := func(lat, lng float64, kv ...string) int64 {
		id++
		w.Node(osmpbf.Node{ID: id, Lat: lat, Lng: lng, Tags: tags(kv...)})
		return id
	}
	var ways []osmpbf.Way
	street := func(lat, lng float64, kv ...string) { // its place is lat+0.0008
		var refs []int64
		for i := 0; i < 3; i++ {
			refs = append(refs, node(lat+float64(i)*0.0008, lng))
		}
		ways = append(ways, osmpbf.Way{ID: int64(1000 + len(ways)), Refs: refs, Tags: append(tags("highway", "residential"), tags(kv...)...)})
	}
	node(9.175833, 7.180833, "place", "village", "name", "Suleja", "old_name", "Abuja")
	node(9.0300, 7.4900, "place", "suburb", "name", "Garki")
	node(6.6030, 3.3700, "place", "suburb", "name", "Oregun")
	node(6.5000, 3.3500, "tourism", "hotel", "name", "Harmony Hotel")
	node(6.5008, 3.3602, "tourism", "hotel", "name", "Peace Hotel", "addr:street", "Unity Close")
	node(4.8300, 7.0300, "tourism", "hotel", "name", "Crystal Hotel")
	node(4.8000, 7.0400, "tourism", "hotel", "name", "Topaz Hotel")
	node(4.8400, 7.0400, "tourism", "hotel", "name", "Topaz Hotel Annex")
	street(6.5320, 3.3950, "name", "Sanyaolu Street")
	street(6.6050, 3.3710, "name", "Unity Close")
	street(6.5000, 3.3600, "name", "Unity Close")
	street(6.5630, 3.3210, "name", "International Airport Road")
	street(4.8200, 7.0100, "name", "Ken Saro-Wiwa Road", "old_name", "Stadium Road")
	street(4.8500, 6.9700, "name", "NTA - Apara Link Road")
	street(6.2200, 6.7000, "name", "Asaba-Agbor Expressway")
	for _, x := range ways {
		w.Way(x)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	out := filepath.Join(dir, "osm-index.db")
	if _, err := geoindex.Build(context.Background(), pbf, out, 2, nil); err != nil {
		t.Fatal(err)
	}
	x, err := geoindex.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { x.Close() })
	return x
}

func TestAddressParts(t *testing.T) {
	ps := parts("No 5, Okumagba Avenue, off Airport Rd, opposite First Bank, GRA")
	if ps[0].street != "okumagba avenue" || ps[0].number != "5" || ps[0].near {
		t.Fatalf("%+v", ps)
	}
	got := map[string]bool{}
	for _, p := range ps {
		got[fmt.Sprint(p.street, "|", p.near)] = true
	}
	if !got["airport road|true"] || !got["|true"] {
		t.Fatalf("%+v", ps)
	}
	if p := parts("12B Ikwerre Rd beside Total filling station")[0]; p.street != "ikwerre road" || p.number != "12b" {
		t.Fatalf("%+v", p)
	}
}

func TestBranch(t *testing.T) {
	for in, want := range map[string]string{"Royal Hotel": "", "Royal Hotel Annexe": "annex", "Royal Hotel II": "2", "Royal Hotel 2": "2",
		"Royal Annex 2": "annex 2", "Chelsea Hotel (Wuse 2)": "", "Mayfair Hotels, Wuse 2": "", "4 Seasons Hotel": ""} {
		if got := branch(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

func TestStreetOfAPart(t *testing.T) {
	for in, want := range map[string]string{
		"Address: 63 Ken Saro Wiwa Road":       "ken saro wiwa road|63",
		"Along Sapele/Agbor Expressway":        "sapele agbor expressway|",
		"Block 21 Fatai Idowu Arobieke Street": "fatai idowu arobieke street|",
		"4 NTA-Apara Link Road":                "nta apara link road|4",
		"KM 2 DSC Expressway":                  "dsc expressway|",
		"4th Avenue":                           "4th avenue|",
		"6921 Road":                            "|6921",
		"No. 82 Ralph Shodeinde Street":        "ralph shodeinde street|82",
		"Road":                                 "|",
	} {
		p := readPart(strings.Join(geoindex.Words(in), " "), false)
		if got := p.street + "|" + p.number; got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

// hotel puts a record in the directory the way an import would.
func hotel(t *testing.T, g *Store, name, state, city, address string) int64 {
	t.Helper()
	return put(t, g, name, state, city, address)
}

func runAll(t *testing.T, g *Store, x *geoindex.Index) {
	t.Helper()
	if _, err := g.LocateWork(ctx, x, 3, 0); err != nil {
		t.Fatal(err)
	}
}

func TestLocateRunAppliesSafelyAndUndoes(t *testing.T) {
	warri(t)
	x, g := testMap(t), open(t)
	exc := hotel(t, g, "Hotel Excellence & Suites", "Delta", "Warri", "No 5 Okumagba Avenue")
	sun := hotel(t, g, "Sunrise Inn", "Delta", "Warri", "12 Effurun-Sapele Road")
	royal := hotel(t, g, "Royal Palace Hotel", "Delta", "Warri", "Warri")
	nowhere := hotel(t, g, "Nowhere Hotel", "Delta", "Warri", "")
	quiet := hotel(t, g, "Quiet Hotel", "Delta", "Warri", "GRA")
	changed := hotel(t, g, "Blue Moon Hotel", "Delta", "Warri", "3 Airport Rd")
	approved := hotel(t, g, "Excellence Hotel", "Delta", "Warri", "Okumagba Avenue")
	archived := hotel(t, g, "Archived Hotel", "Delta", "Warri", "")
	g.DB.Exec(`UPDATE hotels SET lifecycle='archived' WHERE id=?`, archived)
	g.DB.Exec(`UPDATE hotels SET cover='photo.jpg',lifecycle='published',claim_state='pending',phone='+2348030000000' WHERE id=?`, exc)
	before := snapshot(t, g)

	run, n, err := g.StartLocate(ctx, "admin@ghms.ng", LocateScope{Workers: 2})
	if err != nil || n != 7 {
		t.Fatalf("run %d of %d hotels: %v", run, n, err)
	}
	if _, _, err := g.StartLocate(ctx, "admin@ghms.ng", LocateScope{}); err == nil {
		t.Fatal("a second run started while one is open")
	}
	// A worker takes some hotels and the server stops before it keeps them.
	if got, err := g.claim(ctx, run, 4); err != nil || len(got) != 4 {
		t.Fatal(got, err)
	}
	g.Now = func() time.Time { return time.Now().Add(10 * time.Minute) }
	runAll(t, g, x)
	p, err := g.LocateProgress(ctx)
	if err != nil {
		t.Fatal(err)
	}
	last := p["runs"].([]Row)[0]
	if last["status"] != "done" || last["done"] != int64(7) || last["failed"] != int64(0) || last["high"] != int64(2) || last["street"] != int64(2) || last["area"] != int64(1) || last["conflict"] != int64(1) || last["unmatched"] != int64(1) {
		t.Fatalf("after the restart: %v", last)
	}
	if count(t, g, `SELECT count(*) FROM pins`) != 0 {
		t.Fatal("a run proposed positions before it was applied")
	}

	// Things change between the run and applying it.
	g.DB.Exec(`UPDATE hotels SET address='9 Market Road' WHERE id=?`, changed)
	g.DB.Exec(`INSERT INTO pins(hotel_id,lat_e6,lng_e6,source,precision,status,created_at) VALUES(?,5530100,5760100,'a person','building','approved','x')`, approved)
	g.DB.Exec(`UPDATE hotels SET lat_e6=5530100,lng_e6=5760100,pin_precision='building' WHERE id=?`, approved)
	before = snapshot(t, g)

	dry, err := g.ApplyLocate(ctx, "admin@ghms.ng", run, true)
	if err != nil || dry.Added[ClassHigh] != 1 || dry.Added[ClassStreet] != 1 || dry.Added[ClassArea] != 1 || dry.Added[ClassConflict] != 2 || dry.Unmatched != 1 ||
		dry.Skipped["the name or address changed since it was looked for"] != 1 || dry.Skipped["a person approved a position since"] != 1 || dry.Backup != "" {
		t.Fatalf("trial: %+v %v", dry, err)
	}
	if count(t, g, `SELECT count(*) FROM pins WHERE run_id>0`) != 0 {
		t.Fatal("a trial saved something")
	}
	rep, err := g.ApplyLocate(ctx, "admin@ghms.ng", run, false)
	if err != nil || rep.Added[ClassHigh] != 1 || rep.Backup == "" {
		t.Fatalf("%+v %v", rep, err)
	}
	if _, err := os.Stat(rep.Backup); err != nil {
		t.Fatal("no copy from before:", err)
	}
	if after := snapshot(t, g); after != before {
		t.Fatalf("applying changed the records themselves:\n%s\n%s", before, after)
	}
	if count(t, g, `SELECT count(*) FROM pins WHERE run_id=? AND status='candidate'`, run) != 5 ||
		count(t, g, `SELECT count(*) FROM pins WHERE hotel_id=? AND class='high' AND precision='building' AND source='OpenStreetMap'`, exc) != 1 ||
		count(t, g, `SELECT count(*) FROM pins WHERE hotel_id=? AND class='street'`, sun) != 1 ||
		count(t, g, `SELECT count(*) FROM pins WHERE hotel_id=? AND class='conflict'`, royal) != 2 ||
		count(t, g, `SELECT count(*) FROM pins WHERE hotel_id IN (?,?)`, nowhere, archived) != 0 ||
		count(t, g, `SELECT count(*) FROM hotels WHERE lat_e6 IS NOT NULL`) != 1 {
		t.Fatal("not the expected candidates")
	}
	if _, err := g.ApplyLocate(ctx, "admin@ghms.ng", run, false); err == nil {
		t.Fatal("applied twice")
	}
	if count(t, g, `SELECT count(*) FROM audit WHERE action='locate_applied'`) != 1 {
		t.Fatal("not in the history")
	}

	// A person reviews: the area can't be approved, the hotel match can.
	list, err := g.LocateCandidates(ctx, "", "Delta", 1, 50)
	if err != nil || list["total"] != int64(5) || list["rows"].([]Row)[0]["class"] != ClassHigh {
		t.Fatalf("%v %v", list, err)
	}
	var high, area int64
	g.DB.QueryRow(`SELECT id FROM pins WHERE hotel_id=? AND class='high'`, exc).Scan(&high)
	g.DB.QueryRow(`SELECT id FROM pins WHERE hotel_id=? AND class='area'`, quiet).Scan(&area)
	if _, _, err := g.DecidePins(ctx, "reviewer", []PinChoice{{ID: high}}, true, "ok"); err == nil {
		t.Fatal("approved without saying how it was checked")
	}
	done, probs, err := g.DecidePins(ctx, "reviewer", []PinChoice{{ID: high, Exact: "building"}, {ID: area}}, true, "Compared with the satellite view and the hotel's website")
	if err != nil || done != 1 || len(probs) != 1 {
		t.Fatal(done, probs, err)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE id=? AND lat_e6=5530300 AND pin_precision='building'`, exc) != 1 {
		t.Fatal("the approved position is not the hotel's")
	}

	// Taking the run back keeps what a person decided.
	removed, kept, err := g.UndoLocate(ctx, "admin@ghms.ng", run)
	if err != nil || removed != 4 || kept != 1 {
		t.Fatal(removed, kept, err)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE id=? AND lat_e6 IS NOT NULL`, exc) != 1 {
		t.Fatal("taking a run back removed an approved position")
	}
}

// snapshot is everything of the records a run must leave alone.
func snapshot(t *testing.T, g *Store) string {
	t.Helper()
	rows, err := g.DB.Query(`SELECT id,name,address,city,state,lifecycle,claim_state,cover,phone,coalesce(lat_e6,0),pin_precision,updated_at FROM hotels ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		v := make([]any, 12)
		p := make([]any, 12)
		for i := range v {
			p[i] = &v[i]
		}
		rows.Scan(p...)
		fmt.Fprintln(&b, v...)
	}
	return b.String()
}

func TestLocateRetriesThenGivesUp(t *testing.T) {
	warri(t)
	x, g := testMap(t), open(t)
	hotel(t, g, "Sunrise Inn", "Delta", "Warri", "12 Effurun-Sapele Road")
	run, _, err := g.StartLocate(ctx, "a", LocateScope{})
	if err != nil {
		t.Fatal(err)
	}
	x.Close() // every search now fails
	runAll(t, g, x)
	if count(t, g, `SELECT count(*) FROM locate_items WHERE run_id=? AND status='failed' AND tries=3 AND error!=''`, run) != 1 ||
		count(t, g, `SELECT count(*) FROM locate_runs WHERE id=? AND status='done'`, run) != 1 {
		t.Fatal("a hotel that keeps failing should be given up after 3 tries, with the reason")
	}
}

func TestLocatePauseStopAndPilot(t *testing.T) {
	warri(t)
	x, g := testMap(t), open(t)
	for _, st := range []string{"Delta", "Lagos", "FCT", "Rivers", "Kano"} {
		for i := 0; i < 60; i++ {
			hotel(t, g, fmt.Sprintf("Hotel %s %d", st, i), st, "", fmt.Sprintf("%d Some Street", i))
		}
	}
	run, n, err := g.StartLocate(ctx, "a", LocateScope{Pilot: true})
	if err != nil || n != 200 || count(t, g, `SELECT count(*) FROM locate_items i JOIN hotels h ON h.id=i.hotel_id WHERE i.run_id=? AND h.state='Kano'`, run) != 0 {
		t.Fatal(n, err)
	}
	if err := g.PauseLocate(ctx, "a", true); err != nil {
		t.Fatal(err)
	}
	if done, _ := g.LocateWork(ctx, x, 2, 0); done != 0 {
		t.Fatal("a paused run was worked on")
	}
	if err := g.PauseLocate(ctx, "a", false); err != nil {
		t.Fatal(err)
	}
	if err := g.StopLocate(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if count(t, g, `SELECT count(*) FROM locate_items WHERE run_id=? AND status='failed'`, run) != 200 {
		t.Fatal("stopping should leave every hotel not reached as not done")
	}
	if _, _, err := g.StartLocate(ctx, "a", LocateScope{State: "Kano"}); err != nil {
		t.Fatal("after a stop a new run can start:", err)
	}
}

func TestLocateResultsMoveBetweenServers(t *testing.T) {
	warri(t)
	x, scraper, main := testMap(t), open(t), open(t)
	for _, g := range []*Store{scraper, main} {
		hotel(t, g, "Hotel Excellence & Suites", "Delta", "Warri", "No 5 Okumagba Avenue")
		hotel(t, g, "Sunrise Inn", "Delta", "Warri", "12 Effurun-Sapele Road")
	}
	hotel(t, scraper, "Only On The Scraper", "Delta", "Warri", "3 Airport Rd")
	main.DB.Exec(`UPDATE hotels SET name='Sunrise Inn Annex' WHERE id=2`) // renamed on the main server meanwhile
	run, _, err := scraper.StartLocate(ctx, "a", LocateScope{})
	if err != nil {
		t.Fatal(err)
	}
	runAll(t, scraper, x)
	var file bytes.Buffer
	if n, err := scraper.ExportLocate(ctx, run, &file); err != nil || n != 3 {
		t.Fatal(n, err)
	}
	file.WriteString(`{"hotel_id":1,"status":"done","class":"high","lat":51.5,"lng":0.1}` + "\n") // twice, and outside Nigeria
	in, bad, err := main.ImportLocate(ctx, "admin", "results.jsonl", &file)
	if err != nil || bad["no such hotel here"] != 1 || bad["the same hotel twice"] != 1 {
		t.Fatal(in, bad, err)
	}
	rep, err := main.ApplyLocate(ctx, "admin", in, false)
	if err != nil || rep.Added[ClassHigh] != 1 || rep.Skipped["the name or address changed since it was looked for"] != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
	if _, _, err := main.ImportLocate(ctx, "admin", "x", strings.NewReader("not json\n")); err == nil {
		t.Fatal("a file of something else was read")
	}
}

// BenchmarkLocate measures one hotel against a map of a big city's size.
func BenchmarkLocate(b *testing.B) {
	warri(b)
	dir := b.TempDir()
	pbf := filepath.Join(dir, "big.osm.pbf")
	f, _ := os.Create(pbf)
	w := osmpbf.NewWriter(f)
	id := int64(0)
	var ways []osmpbf.Way
	for i := 0; i < 60000; i++ { // street pieces, spread over Delta
		lat, lng := 5.3+float64(i%300)*0.003, 5.5+float64(i/300)*0.004
		var refs []int64
		for k := 0; k < 3; k++ {
			id++
			w.Node(osmpbf.Node{ID: id, Lat: lat + float64(k)*0.0005, Lng: lng})
			refs = append(refs, id)
		}
		ways = append(ways, osmpbf.Way{ID: int64(i + 1), Refs: refs, Tags: tags("highway", "residential", "name", fmt.Sprintf("Street %d Road", i%5000))})
	}
	for i := 0; i < 5000; i++ {
		id++
		w.Node(osmpbf.Node{ID: id, Lat: 5.3 + float64(i%70)*0.01, Lng: 5.5 + float64(i/70)*0.01, Tags: tags("tourism", "hotel", "name", fmt.Sprintf("Grand %d Hotel", i))})
	}
	for _, x := range ways {
		w.Way(x)
	}
	w.Close()
	f.Close()
	out := filepath.Join(dir, "big.db")
	if _, err := geoindex.Build(context.Background(), pbf, out, 2, nil); err != nil {
		b.Fatal(err)
	}
	x, err := geoindex.Open(out)
	if err != nil {
		b.Fatal(err)
	}
	defer x.Close()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Locate(ctx, x, Seeking{Name: fmt.Sprintf("Grand %d Hotel", i%5000), Address: fmt.Sprintf("4 Street %d Road", i%5000), City: "Warri", State: "Delta"}, nil)
	}
}
