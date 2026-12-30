package guide

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hms/internal/geoindex"
	"hms/internal/osmpbf"
)

// More of the address cases the Agent 1 brief lists (scenarios 1–9), on a
// small map of their own: a hotel of the same name in another state, a
// famous hotel named only as a landmark, a missing state, a missing street
// number, a street that shares its name with a town, and one record that
// fits two places. None may become a building pin it hasn't earned.
func TestLocateMoreAddressCases(t *testing.T) {
	warri(t)
	x := caseMap(t)
	for _, c := range []struct {
		name, address, city, state string
		class                      string
		lat, lng                   float64 // the position, when one is right
		not                        []float64
	}{
		// 4: the map's Harmony Hotel is in Lagos; ours is in Port Harcourt.
		{name: "Harmony Hotel", address: "12 Rumuola Road, Port Harcourt", city: "Port Harcourt", state: "Rivers", class: ClassStreet, lat: 4.8408, lng: 7.0000, not: []float64{6.5000, 3.3500}},
		// 5: "opposite Sheraton Hotel" is a landmark, not this hotel.
		{name: "Bright Inn", address: "5 Allen Avenue, opposite Sheraton Hotel, Ikeja", city: "Ikeja", state: "Lagos", class: ClassStreet, lat: 6.6008, lng: 3.3500, not: []float64{6.5900, 3.3400}},
		// 8: no state and no street: nothing to stand on.
		{name: "Quiet Lodge", address: "Nigeria", city: "", state: "", class: ClassUnmatched},
		// 1 and 9: a street number missing still gives the street, never more.
		{name: "Corner Suites", address: "Allen Avenue, Ikeja", city: "Ikeja", state: "Lagos", class: ClassStreet, lat: 6.6008, lng: 3.3500},
		// 3: a street named like a town is the street in the hotel's own town.
		{name: "Ibadan Road Guest House", address: "7 Ibadan Road, Ikeja", city: "Ikeja", state: "Lagos", class: ClassStreet, lat: 6.6108, lng: 3.3600, not: []float64{7.3800, 3.9000}},
	} {
		f, err := Locate(ctx, x, Seeking{ID: 1, Name: c.name, Address: c.address, City: c.city, State: c.state}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if f.Class != c.class {
			t.Errorf("%s: %s (%s), want %s", c.name, f.Class, f.Evidence, c.class)
			continue
		}
		if c.class == ClassHigh {
			t.Errorf("%s: a test case should never need a building pin here", c.name)
		}
		if c.lat != 0 && (math.Abs(f.Lat-c.lat) > 1e-4 || math.Abs(f.Lng-c.lng) > 1e-4) {
			t.Errorf("%s: at %.4f,%.4f, want %.4f,%.4f", c.name, f.Lat, f.Lng, c.lat, c.lng)
		}
		if len(c.not) == 2 && math.Abs(f.Lat-c.not[0]) < 1e-3 && math.Abs(f.Lng-c.not[1]) < 1e-3 {
			t.Errorf("%s: placed on the wrong place %.4f,%.4f (%s)", c.name, f.Lat, f.Lng, f.Evidence)
		}
		if c.class == ClassUnmatched && (f.Lat != 0 || f.Lng != 0) {
			t.Errorf("%s: unmatched but given a position", c.name)
		}
	}
	// 1: the record's own words are never changed by reading them.
	s := Seeking{ID: 2, Name: "Bright Inn", Address: "Address: 5 Allen Avenue,  opposite Sheraton Hotel, Ikeja", City: "Ikeja", State: "Lagos"}
	before := s
	if _, err := Locate(ctx, x, s, nil); err != nil {
		t.Fatal(err)
	}
	if s != before || !strings.HasPrefix(s.Address, "Address: ") {
		t.Fatal("locating changed the record it read")
	}
}

func caseMap(t *testing.T) *geoindex.Index {
	t.Helper()
	dir := t.TempDir()
	pbf := filepath.Join(dir, "cases.osm.pbf")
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
	street := func(lat, lng float64, kv ...string) {
		var refs []int64
		for i := 0; i < 3; i++ {
			refs = append(refs, node(lat+float64(i)*0.0008, lng))
		}
		ways = append(ways, osmpbf.Way{ID: int64(1000 + len(ways)), Refs: refs, Tags: append(tags("highway", "residential"), tags(kv...)...)})
	}
	node(6.6000, 3.3500, "place", "suburb", "name", "Ikeja")
	node(4.8200, 7.0100, "place", "city", "name", "Port Harcourt")
	node(7.3800, 3.9000, "place", "city", "name", "Ibadan")
	node(6.5000, 3.3500, "tourism", "hotel", "name", "Harmony Hotel")
	node(6.5900, 3.3400, "tourism", "hotel", "name", "Sheraton Hotel")
	street(6.6000, 3.3500, "name", "Allen Avenue")
	street(6.6100, 3.3600, "name", "Ibadan Road")
	street(4.8400, 7.0000, "name", "Rumuola Road")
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
