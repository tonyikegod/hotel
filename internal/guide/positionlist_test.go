package guide

import (
	"bytes"
	"encoding/csv"
	"strings"
	"testing"
)

// Every record is in the inventory once, with where its position came from;
// a proposal's position never is, and what speaks against a checked position
// is found: a changed address, two hotels at one spot, another state.
func TestPositionListAndDoubts(t *testing.T) {
	g := open(t)
	add := func(id int, life, state, name, prec string, lat, lng any, status string) {
		t.Helper()
		if _, err := g.DB.Exec(`INSERT INTO hotels(id,source,source_id,name,name_key,name_ok,state,city,address,address_ok,phone,source_hash,import_id,lifecycle,lat_e6,lng_e6,pin_precision,created_at,updated_at)
			VALUES(?,'hotels.ng',?,?,'x',1,?,'Town','5 Allen Avenue',1,'+2348030000000','',0,?,?,?,?,'x','x')`, id, id, name, state, life, lat, lng, prec); err != nil {
			t.Fatal(err)
		}
		if status != "" {
			if lat == nil {
				lat, lng = 6601111, 3352222
			}
			if _, err := g.DB.Exec(`INSERT INTO pins(id,hotel_id,lat_e6,lng_e6,source,class,run_id,status,precision,decided_by,decided_at,created_at) VALUES(?,?,?,?,'OpenStreetMap','high',1,?,'building','ada@ghms.ng','2026-12-01T10:00:00Z','x')`, id, id, lat, lng, status); err != nil {
				t.Fatal(err)
			}
		}
	}
	g.DB.Exec(`INSERT INTO locate_runs(id,label,map,status,asked_by,created_at) VALUES(1,'all','nigeria 2026-12-20','applied','x','x')`)
	add(1, "published", "Lagos", "=Palm Court", "building", 6600000, 3350000, "approved")
	add(2, "published", "Lagos", "Sea View", "building", 6600050, 3350050, "approved") // 8 m from hotel 1
	add(3, "published", "Lagos", "Moved Hotel", "building", 6610000, 3360000, "approved")
	add(4, "published", "Lagos", "In Abuja", "building", 9060000, 7490000, "approved") // Lagos, pinned in Abuja
	add(5, "published", "FCT", "Waiting", "", nil, nil, "candidate")
	add(6, "draft", "FCT", "Draft", "", nil, nil, "")
	add(7, "archived", "FCT", "Put away", "", nil, nil, "")
	g.DB.Exec(`UPDATE hotels SET address='9 Marina Road' WHERE id=3`)
	g.DB.Exec(`INSERT INTO reports(hotel_id,why,created_at) VALUES(2,'place','x')`)
	g.DB.Exec(`INSERT INTO pin_checks(pin_id,hotel_id,who,verdict,note,created_at) VALUES(1,1,'tunde','dispute','Across the road','2026-12-02T10:00:00Z')`)

	d, err := g.PinDoubts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	for _, x := range d {
		got += string(rune('0'+x.Hotel)) + x.Kind + " "
	}
	if got != "4place 1disputed 2reported 3address 2spot 1spot " {
		t.Error(got, d)
	}
	// A bad import puts many hotels on one point: each is named once.
	for i := 100; i < 400; i++ {
		add(i, "published", "Lagos", "Clump", "building", 6700000, 3400000, "approved")
	}
	if d, err := g.PinDoubts(ctx); err != nil || len(d) != 306 || !strings.Contains(d[305].Why, "and 298 more") {
		t.Fatal(len(d), err)
	}
	g.DB.Exec(`UPDATE hotels SET lifecycle='archived' WHERE id>=100`)
	var b bytes.Buffer
	n, err := g.WritePositions(ctx, &b)
	if err != nil || n != 6 {
		t.Fatal(n, err)
	}
	text := b.String()
	for _, secret := range []string{"ada", "tunde", "803", "6.601111", "Across"} {
		if strings.Contains(text, secret) {
			t.Error("the inventory holds", secret)
		}
	}
	rows, err := csv.NewReader(&b).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	line := func(i int) string { return strings.Join(rows[i][6:18], "|") }
	if rows[1][1] != "'=Palm Court" || line(1) != "yes|verified_building|6.600000|3.350000|OpenStreetMap|1|nigeria 2026-12-20|2026-12-01|disputed|disputed|0|" {
		t.Error(rows[1][1], line(1))
	}
	if line(3) != "yes|needs_audit|||OpenStreetMap|1|nigeria 2026-12-20|||address|0|" {
		t.Error(line(3))
	}
	if line(5) != "yes|pending|||||||||1|OpenStreetMap" {
		t.Error(line(5))
	}
	if line(6) != "no|not_public|||||||||0|" {
		t.Error(line(6))
	}
}
