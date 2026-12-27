package guide

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"hms/internal/store"
)

// "Positions to check" started at every hotel that isn't registered, nearly
// all of them, and looked through the waiting positions once for each: seconds
// for a page, on a database SQLite knew nothing about (T153).
func TestPositionsToCheckStartFromThePositions(t *testing.T) {
	g := open(t)
	const n = 45
	for i := 1; i <= n; i++ {
		if _, err := g.DB.Exec(`INSERT INTO hotels(id,source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,created_at,updated_at) VALUES(?,'t',?,?,?,'Lagos','Ikeja','1 Road',1,'',0,'x','x')`, i, fmt.Sprint(i), fmt.Sprint("Hotel ", i), fmt.Sprint("hotel ", i)); err != nil {
			t.Fatal(err)
		}
		if _, err := g.DB.Exec(`INSERT INTO pins(hotel_id,lat_e6,lng_e6,source,class,street_ok,created_at) VALUES(?,?,3300000,'OpenStreetMap','high',1,'x')`, i, 6500000+i); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string) {
		plan, err := g.rows(ctx, `EXPLAIN QUERY PLAN SELECT count(*) FROM pins p JOIN hotels h ON h.id=p.hotel_id WHERE `+toCheck+` AND p.class='high'`)
		if err != nil || len(plan) == 0 {
			t.Fatal(plan, err)
		}
		if strings.Contains(fmt.Sprint(plan), "tenant_id=") {
			t.Errorf("%s: the list starts at every unregistered hotel: %v", when, plan)
		}
	}
	check("nothing counted")
	if err := store.Count(context.Background(), g.DB); err != nil {
		t.Fatal(err)
	}
	var kept int
	if g.DB.QueryRow(`SELECT count(*) FROM sqlite_stat1 WHERE tbl='pins'`).Scan(&kept); kept == 0 {
		t.Error("nothing was written down about the positions")
	}
	check("counted")

	// A page whose rows were all decided gives the last one there is, not a blank.
	l, err := g.LocateCandidates(ctx, "high", "Lagos", 9, 20)
	if err != nil || l["page"] != 3 || len(l["rows"].([]Row)) != n-40 {
		t.Errorf("past the end: page %v with %d rows, %v", l["page"], len(l["rows"].([]Row)), err)
	}
	r, err := g.PinsReady(ctx, "", 9, 20)
	if err != nil || r["page"] != 3 || len(r["rows"].([]Row)) != n-40 {
		t.Errorf("past the end: page %v with %d rows, %v", r["page"], len(r["rows"].([]Row)), err)
	}
}
