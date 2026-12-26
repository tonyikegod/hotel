package guide

import (
	"fmt"
	"strings"
	"testing"
)

// covered makes one public hotel for every outcome, and those that were
// counted twice or not at all before T148.
func covered(t *testing.T) *Store {
	t.Helper()
	g := open(t)
	do := func(q string, args ...any) {
		t.Helper()
		if _, err := g.DB.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	hotel := func(id int, state, life string, ok int, lat any, prec string) {
		do(`INSERT INTO hotels(id,source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,created_at,updated_at,lifecycle,lat_e6,lng_e6,pin_precision) VALUES(?,'t',?,?,?,?,'Ikeja','1 Road',?,'',0,'x','x',?,?,CASE WHEN ? IS NULL THEN NULL ELSE 3300000 END,?)`,
			id, fmt.Sprint(id), fmt.Sprint("Hotel ", id), fmt.Sprint("hotel ", id), state, ok, life, lat, lat, prec)
	}
	pin := func(hotel, lat int, source, class, status, prec string) {
		do(`INSERT INTO pins(hotel_id,lat_e6,lng_e6,source,class,run_id,created_at,status,precision) VALUES(?,?,3300000,?,?,1,'x',?,?)`, hotel, lat, source, class, status, prec)
	}
	do(`INSERT INTO locate_runs(id,label,status,asked_by,created_at) VALUES(1,'x','applied','x','x')`)
	hotel(1, "Lagos", "published", 1, nil, "") // two sources, two classes, one hotel
	pin(1, 6500001, "OpenStreetMap", ClassStreet, "candidate", "street")
	pin(1, 6500002, "Overture Places", ClassHigh, "candidate", "unknown")
	hotel(2, "Lagos", "published", 1, 6500003, "building") // placed; a street is left over
	pin(2, 6500003, "Overture Places", ClassHigh, "approved", "building")
	pin(2, 6500004, "OpenStreetMap", ClassStreet, "candidate", "street")
	hotel(3, "Lagos", "published", 1, 6500005, "street") // could still get its building
	pin(3, 6500005, "OpenStreetMap", ClassStreet, "approved", "street")
	pin(3, 6500006, "Overture Places", ClassHigh, "candidate", "unknown")
	hotel(4, "Delta", "published", 0, nil, "") // a proposal, but no street address
	pin(4, 6500007, "OpenStreetMap", ClassHigh, "candidate", "building")
	hotel(5, "Delta", "published", 1, nil, "")             // nothing proposed
	hotel(6, "", "published", 1, nil, "")                  // state not known
	hotel(7, "Delta", "published", 1, 6500008, "building") // a position nobody approved
	hotel(8, "Delta", "reviewed", 1, nil, "")              // not public
	hotel(9, "Delta", "archived", 1, nil, "")
	return g
}

func TestEveryHotelHasOneOutcome(t *testing.T) {
	g := covered(t)
	c, err := g.Coverage(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]int64{
		"":      {"hotels": 7, "audit": 1, "building": 1, "street": 1, "address": 1, "review": 1, "none": 2, "upgrade": 1},
		"Delta": {"hotels": 3, "audit": 1, "building": 0, "street": 0, "address": 1, "review": 0, "none": 1, "upgrade": 0},
		"Lagos": {"hotels": 3, "audit": 0, "building": 1, "street": 1, "address": 0, "review": 1, "none": 0, "upgrade": 1},
		NoState: {"hotels": 1, "audit": 0, "building": 0, "street": 0, "address": 0, "review": 0, "none": 1, "upgrade": 0},
	}
	check := func(name string, r Row) {
		t.Helper()
		var sum int64
		for _, o := range Outcomes {
			sum += r[o].(int64)
		}
		if sum != r["hotels"] {
			t.Errorf("%q: the outcomes add up to %d of %d hotels", name, sum, r["hotels"])
		}
		for k, n := range want[name] {
			if r[k] != n {
				t.Errorf("%q %s: %v, want %d", name, k, r[k], n)
			}
		}
	}
	check("", c["all"].(Row))
	states := c["states"].([]Row)
	if len(states) != 3 {
		t.Fatal(states)
	}
	for _, s := range states {
		check(s["state"].(string), s)
	}
	if c["goal"] != int64(BuildingGoal) || c["to_goal"] != int64(BuildingGoal-1) {
		t.Error(c["goal"], c["to_goal"])
	}
	// What the sources propose overlaps, so it is told apart from the hotels.
	var rows int64
	for _, s := range c["sources"].([]Row) {
		rows += s["proposals"].(int64)
	}
	if rows != 3 { // two for hotel 1, one for hotel 4; not those of placed hotels
		t.Error(rows, "proposals of hotels without a position")
	}
	other, err := g.Coverage(ctx, "other")
	if err != nil || other["all"].(Row)["hotels"] != int64(1) {
		t.Error(other, err)
	}
	if _, err := g.Coverage(ctx, "everything"); err == nil {
		t.Error("a scope that doesn't exist")
	}
	// Each number opens its list, and the list has as many.
	for _, st := range []string{"", "Lagos", "Delta", NoState} {
		for _, o := range Outcomes {
			l, err := g.CoverageHotels(ctx, "", o, st, 1, 1)
			if err != nil {
				t.Fatal(err)
			}
			if l["total"] != want[st][o] || len(l["rows"].([]Row)) != int(min(want[st][o], 1)) {
				t.Errorf("%q %s: %v listed, want %d", st, o, l["total"], want[st][o])
			}
		}
	}
	if l, err := g.CoverageHotels(ctx, "", "none", "", 2, 1); err != nil || len(l["rows"].([]Row)) != 1 {
		t.Error("the second page:", l, err)
	}
	if _, err := g.CoverageHotels(ctx, "", "x' OR 1=1", "", 1, 20); err == nil {
		t.Error("an outcome that doesn't exist")
	}
	plan, err := g.rows(ctx, `EXPLAIN QUERY PLAN `+coverageSQL("public"))
	if err != nil || len(plan) == 0 {
		t.Fatal(plan, err)
	}
	for _, p := range plan {
		if d := fmt.Sprint(p["detail"]); strings.Contains(d, "CORRELATED") {
			t.Errorf("the proposals are looked up again for each hotel: %s", d)
		}
	}
}

// The Map positions screen added the classes up, so a hotel with a street and
// a building proposed was two, and an approved one still waited in its state.
func TestWaitingCountsHotelsOnce(t *testing.T) {
	g := covered(t)
	p, err := g.LocateProgress(ctx)
	if err != nil || p["waiting_hotels"] != int64(2) { // 1 and 4
		t.Error(p["waiting_hotels"], err)
	}
	states, err := g.LocateStates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Row{}
	for _, s := range states {
		got[s["state"].(string)] = s
	}
	if l := got["Lagos"]; l["street"] != int64(1) || l["high"] != int64(1) {
		t.Error("placed hotels still wait in their state:", l)
	}
	if got[NoState] == nil {
		t.Error("the hotel without a state is not counted")
	}
}
