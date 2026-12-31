package guide

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

// Every record is counted once, every number is a part of what it says, and
// a hotel is in just the lists of work it belongs in.
func TestWhatWeKnow(t *testing.T) {
	g, ctx := open(t), context.Background()
	g.Now = func() time.Time { return time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC) }
	do := func(q string, a ...any) {
		t.Helper()
		if _, err := g.DB.Exec(q, a...); err != nil {
			t.Fatal(err, q)
		}
	}
	add := func(id int, state, town, life string, ok bool, phone string) {
		do(`INSERT INTO hotels(id,source,source_id,name,name_key,state,city,lga,address,address_ok,phone,source_hash,import_id,lifecycle,created_at,updated_at) VALUES(?,'t',?,'Hotel '||?,'hotel',?,?,'Ikeja LGA',?||' Allen Avenue',?,?,'',0,?,'x','x')`, id, id, id, state, town, map[bool]int{true: 70, false: id}[id == 1 || id == 3 || id == 4], ok, phone, life)
	}
	pin := func(id, hotel int, lat int, status, exact, by, at, how string) {
		do(`INSERT INTO pins(id,hotel_id,lat_e6,lng_e6,source,status,precision,decided_by,decided_at,review_note,created_at) VALUES(?,?,?,3351234,'t',?,?,?,?,?,'x')`, id, hotel, lat, status, exact, by, at, how)
		if status == "approved" {
			do(`UPDATE hotels SET lat_e6=?,lng_e6=3351234,pin_precision=? WHERE id=?`, lat, exact, hotel)
		}
	}
	for i := 1; i <= 8; i++ {
		add(i, "Lagos", map[bool]string{true: "Ikeja", false: "ikeja"}[i%2 == 0], "published", i != 6, map[bool]string{true: "+2348031234567"}[i < 3])
	}
	add(9, "Kano", "", "published", true, "")
	add(10, "Lagos", "Ikeja", "draft", true, "")
	add(11, "Lagos", "Ikeja", "archived", true, "")
	pin(1, 1, 6601234, "approved", "building", "ada", "2026-12-01T00:00:00Z", "Called the hotel")
	pin(2, 2, 6602234, "approved", "building", "ada", "2025-11-01T00:00:00Z", "Called the hotel") // more than a year ago
	pin(3, 3, 6603234, "approved", "street", "ada", "2026-12-01T00:00:00Z", "Saw the street")
	pin(4, 3, 6603334, "candidate", "building", "", "", "")
	pin(5, 4, 6604234, "approved", "building", "", "", "") // nobody can say who
	pin(6, 5, 6605234, "candidate", "building", "", "", "")
	pin(7, 7, 6607000, "approved", "building", "ada", "2026-12-01T00:00:00Z", "Called the hotel")
	do(`UPDATE pins SET lng_e6=3351000 WHERE id=7`)
	do(`UPDATE hotels SET lng_e6=3351000 WHERE id=7`) // rounded, and called the building
	do(`UPDATE hotels SET lat_e6=6608234,lng_e6=3351234,pin_precision='building' WHERE id=8`)
	do(`INSERT INTO pin_checks(pin_id,hotel_id,who,verdict,note,created_at) VALUES(1,1,'tunde','agree','','2026-12-02T00:00:00Z')`)
	do(`INSERT INTO duplicates(a,b,reason,created_at) VALUES(4,5,'x','x'),(5,6,'x','x'),(6,10,'x','x')`)
	do(`INSERT INTO observed_rooms(hotel_id,name,rate_kobo,import_id) VALUES(1,'Deluxe',2500000,1)`)

	all, err := g.TruthOf(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	a := all.All
	if a.Hotels != 9 || a.Least != 7 || a.Building != 4 || a.Street != 1 || a.Audit != 1 || a.Review != 1 || a.Address != 1 || a.None != 1 || a.Two != 1 || a.Phone != 2 || a.Photo != 0 || a.Rate != 1 || all.Waiting != 1 || all.Put != 1 {
		t.Errorf("%+v waiting %d put %d", a, all.Waiting, all.Put)
	}
	if len(all.Rows) != 37 {
		t.Error("states without a hotel are left out:", len(all.Rows))
	}
	for _, r := range all.Rows {
		if r.Building+r.Street+r.Audit+r.Review+r.Address+r.None != r.Hotels || r.Least > r.Hotels || r.Two > r.Building {
			t.Errorf("doesn't add up: %+v", r)
		}
	}
	lagos, err := g.TruthOf(ctx, "Lagos", "")
	if err != nil || len(lagos.Rows) != 1 || lagos.Rows[0].Hotels != 8 { // Ikeja and ikeja are one town
		t.Error(lagos.Rows, err)
	}
	if by, err := g.TruthOf(ctx, "Kano", "town"); err != nil || by.Rows[0].Name != NotSaid {
		t.Error(by, err)
	}
	if by, _ := g.TruthOf(ctx, "Lagos", "lga"); by.Rows[0].Name != "Ikeja LGA" {
		t.Error(by)
	}
	if _, err := g.TruthOf(ctx, "Atlantis", ""); err == nil {
		t.Error("a state that isn't one")
	}
	for kind, want := range map[string]string{"wrong": "7", "audit": "8", "town": "", "doubles": "4 5 6", "shared": "1 3 4", "proof": "4", "waiting": "5", "upgrade": "3", "second": "2 4 7", "old": "2", "phone": "9 3 4 5 6 7 8", "address": "6", "none": "9", "photo": "9 1 2 3 4 5 6 7 8"} {
		w, err := g.Work(ctx, kind, "", "", 1, 50)
		if err != nil {
			t.Fatal(kind, err)
		}
		got := []string{}
		for _, x := range w["rows"].([]WorkLine) {
			got = append(got, strings.TrimPrefix(x.Name, "Hotel "))
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("%s has %q, want %q", kind, s, want)
		}
		if n := all.All.Work[kind]; n != len(got) {
			t.Errorf("%s says %d and lists %d", kind, n, len(got))
		}
	}
	if w, _ := g.Work(ctx, "phone", "Kano", NotSaid, 1, 50); w["total"] != 1 {
		t.Error("a hotel without a town can't be found:", w)
	}
	if _, err := g.Work(ctx, "nonsense", "", "", 1, 50); err == nil {
		t.Error("a list that isn't one")
	}
	var b bytes.Buffer
	if err := g.WriteWork(ctx, &b, "wrong", "Lagos", "ikeja"); err != nil || strings.Count(b.String(), "\n") != 2 || !strings.Contains(b.String(), "rounded") || strings.Contains(b.String(), "ada") || strings.Contains(b.String(), "803") {
		t.Error(b.String(), err)
	}
	b.Reset()
	if WriteTruth(&b, all); !strings.Contains(b.String(), "| All | 9 | 7 | 4 (44%) | 1 (25%) |") {
		t.Error(b.String())
	}
	// One decision, and the numbers are new.
	if err := g.CorrectPin(ctx, "ada", PinChoice{ID: 7}, false, "The gate is on another road"); err != nil {
		t.Fatal(err)
	}
	if now, _ := g.TruthOf(ctx, "", ""); now.All.Building != 3 || now.All.Work["wrong"] != 0 {
		t.Errorf("old numbers: %+v", now.All)
	}
}

// A point that can't be a gate is refused as the building, and may still be
// the street.
func TestAPointThatIsNoBuilding(t *testing.T) {
	g, ctx := open(t), context.Background()
	for i := 1; i <= 5; i++ {
		if _, err := g.DB.Exec(`INSERT INTO hotels(id,source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,lifecycle,created_at,updated_at) VALUES(?,'t',?,'Hotel','hotel','Lagos','Ikeja','1 Allen Avenue',1,'',0,'published','x','x')`, i, i); err != nil {
			t.Fatal(err)
		}
	}
	pin := func(id, hotel, lat, lng int) {
		if _, err := g.DB.Exec(`INSERT INTO pins(id,hotel_id,lat_e6,lng_e6,source,created_at) VALUES(?,?,?,?,'t','x')`, id, hotel, lat, lng); err != nil {
			t.Fatal(err)
		}
	}
	g.DB.Exec(`INSERT INTO map_places(name,name_key,kind,hotel,lat_e6,lng_e6) VALUES('Opebi','opebi','neighbourhood',2,6588123,3361456)`)
	pin(1, 1, 6601000, 3351000)
	pin(2, 2, 6588153, 3361436) // 4 m from the middle of Opebi
	for i := 3; i <= 5; i++ {
		pin(i, i, 6612345, 3354321)
	}
	for id, why := range map[int64]string{1: "rounded", 2: "middle of Opebi", 3: "2 other hotels"} {
		if err := g.DecidePin(ctx, "ada", id, true, "building", "Called the hotel today"); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%d: %v", id, err)
		}
	}
	if err := g.DecidePin(ctx, "ada", 1, true, "street", "Saw the street sign"); err != nil {
		t.Error(err)
	}
	g.DecidePin(ctx, "ada", 5, false, "", "Not this hotel") // two are left: an annexe may share a gate
	if err := g.DecidePin(ctx, "ada", 3, true, "building", "Called the hotel today"); err != nil {
		t.Error(err)
	}
	// A position that nobody said is the building is never shown as exact.
	g.DB.Exec(`UPDATE hotels SET lat_e6=6655555,lng_e6=3355555,pin_precision='' WHERE id=4`)
	h, err := g.CardsAt(ctx, []Measured{{ID: 4}})
	if err != nil || len(h) != 1 || !h[0].Roughly {
		t.Error(h, err)
	}
	pins, err := g.Pins(ctx, 3.3, 6.65, 3.4, 6.66, 16)
	if err != nil || len(pins) != 1 || !pins[0].Roughly {
		t.Error(pins, err)
	}
}
