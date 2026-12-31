package guide

import (
	"context"
	"database/sql"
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
		var lat, lng any // some 160 m apart, all over the south
		at, by := 5_000_000+(i%4000)*1500, 3_100_000+(i/4000)*300_000
		prec := ""
		switch i % 20 {
		case 0, 1: // a checked building
			lat, lng, prec = at, by, "building"
		case 2, 3, 4: // the street only
			lat, lng, prec = at, by, "street"
		}
		if _, err := tx.Exec(`INSERT INTO hotels(id,source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,lifecycle,lat_e6,lng_e6,pin_precision,created_at,updated_at)
			VALUES(?,'t',?,?,?,?,?,'1 Road',1,'',0,?,?,?,?,'x','x')`, i, fmt.Sprint(i), fmt.Sprint("Hotel ", i), fmt.Sprint("hotel ", i), st, st+" town", life, lat, lng, prec); err != nil {
			t.Fatal(err)
		}
		if prec != "" && i%4 == 0 { // some that stand: one approval that agrees
			if _, err := tx.Exec(`INSERT INTO pins(hotel_id,lat_e6,lng_e6,source,class,run_id,status,precision,decided_by,decided_at,created_at) VALUES(?,?,?,'Pin desk','owner',0,'approved',?,'x','x','x')`, i, lat, lng, prec); err != nil {
				t.Fatal(err)
			}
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
				i, at+k*20, by+k*20, []string{"OpenStreetMap", "Overture Places", "hotel"}[k], classes[(i+k)%len(classes)], status); err != nil {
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
	size := 0
	if err := g.DB.QueryRow(outcomesSQL("public") + `SELECT count(*) FROM result WHERE outcome='building'`).Scan(&size); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d exact positions", size)
	if size > 0 {
		if _, err := g.StartAudit(ctx, "bench", NewAudit{Size: min(size, 628), Purpose: "Measured, not looked at"}); err != nil {
			t.Fatal(err)
		}
	}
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
		{"one hotel's location record", func() error { _, err := g.LocationRecords(ctx, []int64{int64(n / 2)}); return err }, ""},
		{"location records, 500 hotels", func() error {
			ids := make([]int64, 500)
			for i := range ids {
				ids[i] = int64(1 + i*(n/500))
			}
			_, err := g.LocationRecords(ctx, ids)
			return err
		}, ""},
		{"near me", func() error { _, err := g.Near(ctx, 6.5, 3.4, 24); return err }, ""},
		{"public map, all Nigeria", func() error { _, err := g.Areas(ctx, nil, "", 2, 4, 15, 14, 6); return err }, ""},
		{"public map, just after a change", func() error {
			if err := g.tx(ctx, true, func(*sql.Tx) error { return nil }); err != nil {
				return err
			}
			_, err := g.Areas(ctx, nil, "", 2, 4, 15, 14, 6)
			return err
		}, ""},
		{"public map, one town", func() error { _, err := g.Areas(ctx, nil, "Lagos", 3.2, 6.4, 3.6, 6.7, 12); return err }, ""},
		{"positions to look at again", func() error { _, err := g.PinDoubts(ctx); return err }, ""},
		{"may 99% be said", func() error { _, err := g.Certified(ctx); return err }, ""},
		{"audit, next position", func() error { _, err := g.AuditNext(ctx, "someone@ghms.ng"); return err }, ""},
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
		t.Logf("%-32s p50 %7s  p95 %7s  p99 %7s%s", r.name, at(.5).Round(time.Microsecond*100), at(.95).Round(time.Microsecond*100), at(.99).Round(time.Microsecond*100), note)
		if strings.Contains(note, "CORRELATED") {
			t.Errorf("%s looks proposals up again for each hotel", r.name)
		}
	}
}
