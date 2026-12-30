package guide

import (
	"testing"
)

// The location contract (Agent D, v1): one grade per hotel, a precise
// position only when a person approved the building and it still agrees,
// nothing for hotels that aren't public, and a new revision whenever the
// record changes, so no reader can keep a revoked pin.
func TestLocationRecordContract(t *testing.T) {
	g := open(t)
	add := func(id int64, life, state string, addressOK int, lat any, prec string) {
		if _, err := g.DB.Exec(`INSERT INTO hotels(id,source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,lifecycle,lat_e6,lng_e6,pin_precision,created_at,updated_at)
			VALUES(?,'t',?,?,?,?,'Ikeja','5 Allen Avenue',?,'',0,?,?,?,?,'x','x')`, id, id, "Hotel", "hotel", state, addressOK, life, lat, lat, prec); err != nil {
			t.Fatal(err)
		}
	}
	pin := func(hotel int64, lat int64, status, prec string) {
		if _, err := g.DB.Exec(`INSERT INTO pins(hotel_id,lat_e6,lng_e6,source,class,status,precision,decided_at,created_at) VALUES(?,?,?,'OpenStreetMap','high',?,?,'2026-12-01T10:00:00Z','x')`, hotel, lat, lat, status, prec); err != nil {
			t.Fatal(err)
		}
	}
	add(1, "published", "Lagos", 1, 6601234, "building") // checked building
	pin(1, 6601234, "approved", "building")
	add(2, "published", "Lagos", 1, 6612345, "street") // checked street
	pin(2, 6612345, "approved", "street")
	add(3, "published", "Lagos", 1, 6620000, "building") // stored, but nothing backs it: an old pin
	add(4, "published", "Lagos", 1, nil, "")             // waiting
	pin(4, 6630000, "candidate", "building")
	add(5, "published", "", 0, nil, "")              // no address, no state
	add(6, "published", "Lagos", 1, nil, "")         // nothing
	add(7, "draft", "Lagos", 1, 6640000, "building") // not public
	pin(7, 6640000, "approved", "building")

	recs, err := g.LocationRecords(ctx, []int64{1, 2, 3, 4, 5, 6, 7, 99})
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64]string{1: GradeBuilding, 2: GradeStreet, 3: GradeAudit, 4: GradePending, 5: GradeNoAddress, 6: GradeUnlocated, 7: GradePrivate}
	if len(recs) != 7 {
		t.Fatalf("%d records, want 7 (99 doesn't exist)", len(recs))
	}
	for id, grade := range want {
		r := recs[id]
		if r.Grade != grade || r.V != ContractVersion || r.Label == "" && grade != GradePrivate {
			t.Errorf("hotel %d: %+v, want %s", id, r, grade)
		}
		if r.Exact != (grade == GradeBuilding) || (r.Lat != nil) != (grade == GradeBuilding) {
			t.Errorf("hotel %d (%s): exact %v, position %v", id, grade, r.Exact, r.Lat)
		}
		if (r.ApproxLat != nil) != (grade == GradeStreet) {
			t.Errorf("hotel %d (%s): approximate position %v", id, grade, r.ApproxLat)
		}
	}
	if r := recs[1]; *r.Lat != 6.601234 || r.VerifiedAt != "2026-12-01T10:00:00Z" {
		t.Errorf("building: %v %s", *r.Lat, r.VerifiedAt)
	}
	if r := recs[2]; *r.ApproxLat != 6.612 {
		t.Errorf("a street position must be rounded: %v", *r.ApproxLat)
	}
	if recs[5].State != NoState || recs[7].Public || recs[7].Proposals != 0 {
		t.Error("unknown state or private record")
	}

	// Revoked: the record changes revision and loses its position at once.
	before := recs[1].Revision
	g.DB.Exec(`UPDATE hotels SET lat_e6=NULL,lng_e6=NULL,pin_precision='' WHERE id=1`)
	g.DB.Exec(`UPDATE pins SET status='rejected' WHERE hotel_id=1`)
	after, _ := g.LocationRecords(ctx, []int64{1})
	if after[1].Revision == before || after[1].Exact || after[1].Lat != nil {
		t.Fatalf("revoked pin still in the record: %+v", after[1])
	}
	// Unpublished: no position, not public.
	g.DB.Exec(`UPDATE hotels SET lifecycle='archived' WHERE id=2`)
	if r, _ := g.LocationRecords(ctx, []int64{2}); r[2].Public || r[2].ApproxLat != nil {
		t.Fatalf("archived hotel: %+v", r[2])
	}
	big := make([]int64, MaxLocationRecords+1)
	if _, err := g.LocationRecords(ctx, big); err == nil {
		t.Fatal("too many at once")
	}
}
