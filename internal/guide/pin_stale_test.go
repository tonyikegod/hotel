package guide

import (
	"strings"
	"testing"
	"time"
)

// A checked position is checked for an address. When the street or the state
// of the record changes, the position waits for a person again: it is no
// longer exact anywhere, nobody is sent there, and approving it again starts
// the second check afresh. Writing the same address another way changes
// nothing, and neither does correcting how a town's name is spelled.
func TestACheckedPositionIsForItsAddress(t *testing.T) {
	g := open(t)
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	g.Now = func() time.Time { now = now.Add(time.Minute); return now }
	seed := func(id int64, address string) {
		lat := 6600120 + id*1000
		if _, err := g.DB.Exec(`INSERT INTO hotels(id,source,source_id,name,name_key,name_ok,state,city,address,address_ok,source_hash,import_id,lifecycle,lat_e6,lng_e6,pin_precision,created_at,updated_at)
			VALUES(?,'t',?,'Palm Court Hotel','palm court hotel',1,'Lagos','Ikeja',?,1,'',0,'published',?,3350000,'building','x','x')`, id, id, address, lat); err != nil {
			t.Fatal(err)
		}
		if _, err := g.DB.Exec(`INSERT INTO pins(id,hotel_id,lat_e6,lng_e6,source,class,status,precision,decided_by,decided_at,created_at) VALUES(?,?,?,3350000,'Pin desk','owner','approved','building','ada@ghms.ng','2026-12-01T10:00:00Z','x')`, id, id, lat); err != nil {
			t.Fatal(err)
		}
	}
	seed(1, "5 Allen Avenue")
	seed(2, "5 Allen Avenue")
	if err := g.CheckPinAgain(ctx, "tunde@ghms.ng", 1, "2026-12-01T10:00:00Z", "agree", "Saw the sign from the road"); err != nil {
		t.Fatal(err)
	}
	grade := func(id int64) LocationRecord {
		t.Helper()
		r, err := g.LocationRecords(ctx, []int64{id})
		if err != nil {
			t.Fatal(err)
		}
		return r[id]
	}
	edit := func(id int64, city, address string) {
		t.Helper()
		if err := g.Edit(ctx, "ada@ghms.ng", id, Edit{Name: "Palm Court Hotel", State: "Lagos", City: city, Address: address}); err != nil {
			t.Fatal(err)
		}
	}
	edit(1, "Ikeja", "5, Allen  Avenue.")
	if r := grade(1); r.Grade != GradeBuilding || r.SecondCheck != CheckAgreed {
		t.Fatalf("the same address written another way: %+v", r)
	}
	edit(1, "Ikeja", "12 Opebi Road")
	if r := grade(1); r.Grade != GradeAudit || r.Exact || r.Lat != nil {
		t.Fatalf("exact for an address it was never checked for: %+v", r)
	}
	if _, _, err := g.At(ctx, 1); err == nil {
		t.Error("guests are still sent to the old address")
	}
	if c, err := scanCard(g.DB.QueryRow(`SELECT ` + cardCols + ` FROM hotels WHERE id=1`)); err != nil || !c.Roughly {
		t.Errorf("the public page still calls it exact: %v", err)
	}
	if r := grade(2); r.Grade != GradeBuilding {
		t.Fatalf("another hotel changed: %+v", r)
	}
	edit(2, "Surulere", "5 Allen Avenue") // another part of town
	if r := grade(2); r.Grade != GradeAudit {
		t.Fatalf("another town, the same pin: %+v", r)
	}

	// Looked at again and still right: exact again, on one person's word.
	if err := g.CorrectPin(ctx, "ada@ghms.ng", PinChoice{ID: 1, Exact: "building"}, true, "Called the hotel: the gate is on Opebi Road, the pin is right"); err != nil {
		t.Fatal(err)
	}
	r := grade(1)
	if r.Grade != GradeBuilding || r.SecondCheck != CheckNone {
		t.Fatalf("approved again: %+v", r)
	}
	if err := g.CheckPinAgain(ctx, "tunde@ghms.ng", 1, "2026-12-01T10:00:00Z", "agree", ""); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("an old screen: %v", err)
	}
	if err := g.CheckPinAgain(ctx, "tunde@ghms.ng", 1, r.VerifiedAt, "agree", "Drove past, the sign is there"); err != nil {
		t.Fatalf("the same person may check the new approval: %v", err)
	}
	if r := grade(1); r.SecondCheck != CheckAgreed {
		t.Fatalf("after the new check: %+v", r)
	}
}
