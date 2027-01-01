package cloud

import (
	"context"
	"math"
	"math/rand"
	"os"
	"sort"
	"strings"
	"testing"
	"time"
)

// This test is deliberately skipped in ordinary CI: operators may point it
// at the real, read-only staging index without bundling national datasets.
func TestVPSGeography(t *testing.T) {
	path := os.Getenv("HMS_GEOGRAPHY_TEST_DB")
	if path == "" {
		t.Skip("set HMS_GEOGRAPHY_TEST_DB to a staging index")
	}
	ix, err := openIndexedGeography(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ix.db.Close()
	if !ix.fast {
		t.Fatal("binary acceleration not enabled")
	}
	var maxID int64
	if err := ix.db.QueryRow("SELECT max(id) FROM points").Scan(&maxID); err != nil || maxID < 300 {
		t.Fatalf("insufficient points: %d, %v", maxID, err)
	}
	type coordinate struct{ lat, lng float64 }
	rng := rand.New(rand.NewSource(42))
	var samples []coordinate
	seen := make(map[int64]bool)
	for attempts := 0; attempts < 3000 && len(samples) < 300; attempts++ {
		id := rng.Int63n(maxID) + 1
		if seen[id] {
			continue
		}
		seen[id] = true
		var p coordinate
		if err := ix.db.QueryRow("SELECT lat,lng FROM points WHERE id=?", id).Scan(&p.lat, &p.lng); err == nil {
			samples = append(samples, p)
		}
	}
	if len(samples) != 300 {
		t.Fatal("could not sample 300 distinct geographic points")
	}
	for pass := 1; pass <= 2; pass++ {
		var times []float64
		var resolved, unresolved, failed int
		for _, p := range samples {
			start := time.Now()
			loc, err := ix.locate(context.Background(), p.lat, p.lng, 50)
			times = append(times, float64(time.Since(start))/float64(time.Millisecond))
			if err != nil {
				failed++
			} else if loc == nil {
				unresolved++
			} else {
				resolved++
			}
		}
		sort.Float64s(times)
		t.Logf("PASS %d: 300 complete Go lookups median %.3f ms p95 %.3f ms max %.3f ms; resolved %d unresolved %d errors %d; geometry cache %.1f MiB",
			pass, times[len(times)/2], times[284], times[len(times)-1], resolved, unresolved, failed, float64(ix.bytes)/(1<<20))
		if failed > 0 {
			t.Errorf("pass %d: %d lookup errors", pass, failed)
		}
	}

	// Choose sample coordinates from the downloaded named polygons, not from
	// a visitor's personal position. Probe the actual resolver at each.
	rows, err := ix.db.Query(`SELECT r.id,r.rank,r.name,b.west,b.south,b.east,b.north
		FROM named_region_boxes b CROSS JOIN regions r ON r.id=b.id
		WHERE r.rank=4 AND (lower(r.name) LIKE '%ekulu%' OR lower(r.name) LIKE '%new haven%')`)
	if err != nil {
		t.Fatal(err)
	}
	var probes []indexedRegion
	for rows.Next() {
		var r indexedRegion
		if err := rows.Scan(&r.id, &r.rank, &r.name, &r.west, &r.south, &r.east, &r.north); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		probes = append(probes, r)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		t.Fatal(err)
	}
	var trans, haven int
	for _, r := range probes {
		name := boundaryName(r.name)
		if name != "trans ekulu" && name != "new haven layout" && name != "new haven" {
			continue
		}
		r.polygons, err = ix.geometry(context.Background(), r.id, r.rank)
		if err != nil {
			t.Fatal(err)
		}
		reported := false
		for i := 1; i < 10 && !reported; i++ {
			for j := 1; j < 10 && !reported; j++ {
				lat := r.south + (r.north-r.south)*float64(i)/10
				lng := r.west + (r.east-r.west)*float64(j)/10
				if certain, _ := r.at(lat, lng, 23, 110000*math.Cos(lat*math.Pi/180)); !certain {
					continue
				}
				loc, err := ix.locate(context.Background(), lat, lng, 20)
				if err != nil {
					t.Fatal(err)
				}
				if loc == nil {
					continue
				}
				label := boundaryName(loc.Neighbourhood)
				if strings.Contains(label, name) || (name == "new haven" && strings.Contains(label, "new haven")) {
					t.Logf("SOURCE POLYGON PROBE: %q -> %+v", r.name, loc)
					if strings.Contains(name, "ekulu") {
						trans++
					} else {
						haven++
					}
					reported = true
				}
			}
		}
		if !reported {
			t.Logf("SOURCE POLYGON PROBE: %q no unambiguous matching neighbourhood at sampled interior coordinates", r.name)
		}
	}
	if trans == 0 || haven == 0 {
		t.Errorf("expected at least one resolved sample per named area, Trans-Ekulu=%d, New Haven=%d", trans, haven)
	}
}
