package geoindex

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"

	"hms/internal/osmpbf"
)

func tag(kv ...string) []osmpbf.Tag {
	var out []osmpbf.Tag
	for i := 0; i+1 < len(kv); i += 2 {
		out = append(out, osmpbf.Tag{K: kv[i], V: kv[i+1]})
	}
	return out
}

func writeSample(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "sample.osm.pbf")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	w := osmpbf.NewWriter(f)
	// a hotel drawn as a point, and points of other ways
	w.Node(osmpbf.Node{ID: 1, Lat: 5.5170, Lng: 5.7500, Tags: tag("tourism", "hotel", "name", "Hotel Excellence & Suites", "alt_name", "Excellence Hotel;Excel Inn", "addr:street", "Okumagba Avenue", "website", "https://excellence.example")})
	for i := int64(0); i < 5; i++ { // a building outline, closed
		w.Node(osmpbf.Node{ID: 10 + i, Lat: 5.5200 + float64(i%2)*0.0002, Lng: 5.7600 + float64(i/2%2)*0.0002})
	}
	for i := int64(0); i < 6; i++ { // two pieces of one street
		w.Node(osmpbf.Node{ID: 20 + i, Lat: 5.5100 + float64(i)*0.001, Lng: 5.7400})
	}
	w.Node(osmpbf.Node{ID: 30, Lat: 5.5150, Lng: 5.7410, Tags: tag("addr:street", "Okumagba Ave.", "addr:housenumber", "12")})
	w.Node(osmpbf.Node{ID: 31, Lat: 5.5300, Lng: 5.7300, Tags: tag("place", "suburb", "name", "GRA")})
	w.Node(osmpbf.Node{ID: 32, Lat: 5.5160, Lng: 5.7500, Tags: tag("place", "city", "name", "Warri")})
	w.Node(osmpbf.Node{ID: 33, Lat: 5.5100, Lng: 5.7450, Tags: tag("amenity", "bank", "name", "First Bank")})
	w.Node(osmpbf.Node{ID: 34, Lat: 5.4800, Lng: 5.7200})                                   // the LGA's label point
	w.Node(osmpbf.Node{ID: 35, Lat: 5.5000, Lng: 5.7000, Tags: tag("highway", "bus_stop")}) // tagged, but nothing we keep
	w.Way(osmpbf.Way{ID: 100, Refs: []int64{10, 11, 12, 13, 10}, Tags: tag("building", "hotel", "name", "Palm Royal Hotel")})
	w.Way(osmpbf.Way{ID: 101, Refs: []int64{20, 21, 22}, Tags: tag("highway", "residential", "name", "Okumagba Avenue")})
	w.Way(osmpbf.Way{ID: 102, Refs: []int64{22, 23, 24, 25}, Tags: tag("highway", "residential", "name", "Okumagba Avenue")})
	w.Way(osmpbf.Way{ID: 103, Refs: []int64{999}, Tags: tag("highway", "primary", "name", "Lost Road")}) // its point is outside the extract
	w.Relation(osmpbf.Relation{ID: 200, Tags: tag("boundary", "administrative", "admin_level", "6", "name", "Warri South"), Members: []osmpbf.Member{{Type: "way", Role: "outer", ID: 101}, {Type: "node", Role: "label", ID: 34}}})
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	return p
}

func TestBuildAndSearch(t *testing.T) {
	ctx := context.Background()
	pbf := writeSample(t)
	out := filepath.Join(t.TempDir(), "osm-index.db")
	st, err := Build(ctx, pbf, out, 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if st.Stays != 2 || st.Streets != 2 || st.Addresses != 1 || st.Areas != 1 || st.Towns != 1 || st.LGAs != 1 || st.Landmarks != 1 {
		t.Fatalf("found %s", st)
	}
	x, err := Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	if x.Meta["source"] != "sample.osm.pbf" || len(x.Meta["source_sha256"]) != 64 {
		t.Fatalf("meta %v", x.Meta)
	}
	got, err := x.Named(ctx, []string{"stay"}, []string{"excel"}, Box{}, 10)
	if err != nil || len(got) != 1 || got[0].Name != "Hotel Excellence & Suites" || got[0].Website != "https://excellence.example" || got[0].URL() != "https://www.openstreetmap.org/node/1" {
		t.Fatalf("by another name: %+v %v", got, err)
	}
	got, _ = x.Named(ctx, []string{"stay"}, []string{"palm"}, Around(5.52, 5.76, 1), 10)
	if len(got) != 1 || math.Abs(got[0].Lat-5.5201) > 1e-4 || math.Abs(got[0].Lng-5.7601) > 1e-4 {
		t.Fatalf("an outline is placed at its middle: %+v", got)
	}
	if got, _ := x.Named(ctx, []string{"stay"}, []string{"palm"}, Around(9.05, 7.49, 5), 10); len(got) != 0 {
		t.Fatalf("a box far away still found %+v", got)
	}
	streets, _ := x.Street(ctx, StreetKey("No. 12 Okumagba Ave"), Box{}, 10)
	if len(streets) != 2 {
		t.Fatalf("street pieces %+v", streets)
	}
	if a, _ := x.Addresses(ctx, StreetKey("okumagba avenue"), "12", Box{}, 5); len(a) != 1 || a[0].Lat != 5.515 {
		t.Fatalf("address %+v", a)
	}
	if l, _ := x.Named(ctx, []string{"lga"}, Telling("Warri South"), Box{}, 5); len(l) != 1 || l[0].Lat != 5.48 {
		t.Fatalf("lga %+v", l)
	}
	if _, err := os.Stat(out + ".building"); !os.IsNotExist(err) {
		t.Fatal("the unfinished file was left behind")
	}
}

func TestWords(t *testing.T) {
	for in, want := range map[string]string{
		"Hotel Excellence & Suites Ltd": "excellence",
		"The Guest House":               "guest house",
		"Ọ̀ṣun Palace":                  "osun palace",
		"Mama's Place":                  "mamas",
	} {
		if got := NameKey(in); got != want {
			t.Errorf("NameKey(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"No 5, Okumagba Ave.":    "okumagba avenue",
		"12B Ikwerre Rd":         "ikwerre road",
		"Plot 4 Adeola Odeku St": "adeola odeku street",
		"off Airport Road":       "airport road",
	} {
		if got := StreetKey(in); got != want {
			t.Errorf("StreetKey(%q) = %q, want %q", in, got, want)
		}
	}
}
