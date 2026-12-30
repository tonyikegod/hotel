package guide

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"hms/internal/store"
)

// TestMapConsoleSpeed measures the map screens on a directory the size of
// ghms.ng's and twice that (T146). It is slow, so it runs only when asked:
//
//	HMS_MAPBENCH=11000,20000 go test -run TestMapConsoleSpeed -v ./internal/guide/
//
// For each size it seeds hotels across states (about 70% published), one
// to three proposals for most, some decided (approved, rejected) and a
// building or street pin for a share, then times each read 30 times and
// prints p50, p95 and p99 with the query plan's notes. Numbers depend on the
// machine and driver; the plan notes ("SCAN", "CORRELATED") do not.
func TestMapConsoleSpeed(t *testing.T) {
	sizes := os.Getenv("HMS_MAPBENCH")
	if sizes == "" {
		t.Skip("set HMS_MAPBENCH=11000,20000 to measure")
	}
	for _, s := range strings.Split(sizes, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || n < 100 {
			t.Fatalf("size %q", s)
		}
		t.Run(fmt.Sprint(n), func(t *testing.T) { mapBench(t, n) })
	}
}

func mapBench(t *testing.T, n int) {
	g := open(t)
	states := []string{"Lagos", "FCT", "Rivers", "Delta", "Oyo", "Kano", "Enugu", "Edo", "Kaduna", "Anambra"}
	classes := []string{ClassHigh, ClassStreet, ClassArea, ClassConflict, ClassWeak}
	tx, err := g.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	tx.Exec(`INSERT INTO locate_runs(id,label,status,asked_by,created_at) VALUES(1,'bench','applied','x','x')`)
	pins := 0
	for i := 1; i <= n; i++ {
		st := states[i%len(states)]
		life := "published"
		if i%10 >= 7 {
			life = "draft"
		}
		var lat any
		prec := ""
		switch i % 20 {
		case 0, 1: // a checked building
			lat, prec = 6500000+i, "building"
		case 2, 3, 4: // the street only
			lat, prec = 6500000+i, "street"
		}
		if _, err := tx.Exec(`INSERT INTO hotels(id,source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,lifecycle,lat_e6,lng_e6,pin_precision,created_at,updated_at)
			VALUES(?,'t',?,?,?,?,?,'1 Road',1,'',0,?,?,?,?,'x','x')`, i, fmt.Sprint(i), fmt.Sprint("Hotel ", i), fmt.Sprint("hotel ", i), st, st+" town", life, lat, lat, prec); err != nil {
			t.Fatal(err)
		}
		for k := 0; k < i%4; k++ { // 0 to 3 proposals
			status := "candidate"
			switch (i + k) % 9 {
			case 0:
				status = "rejected"
			case 1:
				status = "approved"
			}
			if _, err := tx.Exec(`INSERT INTO pins(hotel_id,lat_e6,lng_e6,source,class,run_id,status,created_at) VALUES(?,?,?,?,?,1,?,'x')`,
				i, 6400000+i*3+k, 3300000+k, []string{"OpenStreetMap", "Overture Places", "hotel"}[k], classes[(i+k)%len(classes)], status); err != nil {
				t.Fatal(err)
			}
			pins++
		}
		tx.Exec(`INSERT INTO locate_items(run_id,hotel_id,status,class) VALUES(1,?,'done',?)`, i, classes[i%len(classes)])
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := store.Count(context.Background(), g.DB); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d hotels, %d proposals", n, pins)
	type read struct {
		name string
		do   func() error
		plan string
	}
	reads := []read{
		{"states", func() error { _, err := g.LocateStates(ctx); return err }, statesSQL},
		{"candidates, first page", func() error { _, err := g.LocateCandidates(ctx, "", "", 1, 50); return err }, ""},
		{"candidates, high in Lagos", func() error { _, err := g.LocateCandidates(ctx, ClassHigh, "Lagos", 1, 50); return err }, ""},
		{"candidates, page 40", func() error { _, err := g.LocateCandidates(ctx, "", "", 40, 50); return err }, ""},
		{"ready to check", func() error { _, err := g.PinsReady(ctx, "", 1, 50); return err }, ""},
		{"coverage, public", func() error { _, err := g.Coverage(ctx, "public"); return err }, coverageSQL("public")},
		{"coverage list, not located", func() error {
			_, err := g.CoverageHotels(ctx, "public", Outcomes[len(Outcomes)-1], "", 1, 50)
			return err
		}, ""},
		{"pin desk, next hotel", func() error { _, err := g.DeskNext(ctx, "bench@ghms.ng", ""); return err }, ""},
	}
	for _, r := range reads {
		var took []time.Duration
		for i := 0; i < 30; i++ {
			start := time.Now()
			if err := r.do(); err != nil {
				t.Fatalf("%s: %v", r.name, err)
			}
			took = append(took, time.Since(start))
		}
		sort.Slice(took, func(a, b int) bool { return took[a] < took[b] })
		at := func(p float64) time.Duration { return took[int(p*float64(len(took)-1))] }
		note := ""
		if r.plan != "" {
			plan, _ := g.rows(ctx, `EXPLAIN QUERY PLAN `+r.plan)
			for _, p := range plan {
				if d := fmt.Sprint(p["detail"]); strings.Contains(d, "CORRELATED") || strings.HasPrefix(d, "SCAN") {
					note += " [" + d + "]"
				}
			}
		}
		t.Logf("%-28s p50 %7s  p95 %7s  p99 %7s%s", r.name, at(.5).Round(time.Microsecond*100), at(.95).Round(time.Microsecond*100), at(.99).Round(time.Microsecond*100), note)
		if strings.Contains(note, "CORRELATED") {
			t.Errorf("%s looks proposals up again for each hotel", r.name)
		}
	}
}
