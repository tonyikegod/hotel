package guide

import (
	"fmt"
	"strings"
	"testing"
)

// With thousands of proposals waiting, the Map positions screen looked them
// all up again for each hotel and never seemed to load (T146).
func TestPositionScreensStayQuick(t *testing.T) {
	g := open(t)
	const n = 400
	tx, err := g.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	classes := []string{ClassHigh, ClassStreet, ClassArea, ClassConflict}
	tx.Exec(`INSERT INTO locate_runs(id,label,status,asked_by,created_at) VALUES(1,'x','applied','x','x')`)
	for i := 1; i <= n; i++ {
		if _, err := tx.Exec(`INSERT INTO hotels(id,source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,created_at,updated_at) VALUES(?,'t',?,?,?,?,'Ikeja','1 Road',1,'',0,'x','x')`,
			i, fmt.Sprint(i), fmt.Sprint("Hotel ", i), fmt.Sprint("hotel ", i), []string{"Lagos", "Delta"}[i%2]); err != nil {
			t.Fatal(err)
		}
		if i%4 != 3 { // a quarter was not found
			if _, err := tx.Exec(`INSERT INTO pins(hotel_id,lat_e6,lng_e6,source,class,run_id,created_at) VALUES(?,?,3300000,'OpenStreetMap',?,1,'x')`, i, 6500000+i, classes[i%4]); err != nil {
				t.Fatal(err)
			}
			tx.Exec(`INSERT INTO locate_items(run_id,hotel_id,status,class) VALUES(1,?,'done',?)`, i, classes[i%4])
		} else {
			tx.Exec(`INSERT INTO locate_items(run_id,hotel_id,status,class) VALUES(1,?,'done','unmatched')`, i)
		}
	}
	// a second position for one hotel is still one hotel
	tx.Exec(`INSERT INTO pins(hotel_id,lat_e6,lng_e6,source,class,run_id,created_at) VALUES(4,1,1,'Overture Places','high',1,'x')`)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	// How SQLite will do it, not how long it takes: a busy machine is slow with
	// anything. "Correlated" is a search done again for each hotel.
	plan, err := g.rows(ctx, `EXPLAIN QUERY PLAN `+statesSQL)
	if err != nil || len(plan) == 0 {
		t.Fatal(plan, err)
	}
	for _, p := range plan {
		if d := fmt.Sprint(p["detail"]); strings.Contains(d, "CORRELATED") {
			t.Errorf("the states look the proposals up again for each hotel: %s", d)
		}
	}
	for _, name := range []string{"pins", "contacts", "images"} {
		if strings.Contains(queues[name], "h.id") {
			t.Errorf("the %q list looks what waits up again for each hotel", name)
		}
	}
	states, err := g.LocateStates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][5]int64{"Lagos": {n / 2, n / 4, 0, n / 4, 0}, "Delta": {n / 2, 0, n / 4, 0, n / 4}}
	for _, s := range states {
		if got := [5]int64{s["hotels"].(int64), s["high"].(int64), s["street"].(int64), s["area"].(int64), s["unmatched"].(int64)}; got != want[s["state"].(string)] {
			t.Errorf("%s: %v, want %v", s["state"], got, want[s["state"].(string)])
		}
	}
	if len(states) != 2 {
		t.Error(len(states), "states")
	}
	if _, err := g.LocateProgress(ctx); err != nil {
		t.Error(err)
	}
	if l, err := g.LocateCandidates(ctx, "", "", 1, 50); err != nil || l["rows"].([]Row)[0]["hotel_id"] != int64(4) || l["rows"].([]Row)[0]["positions"] != int64(2) {
		t.Error(err)
	}
}
