package guide

import (
	"strings"
	"sync"
	"testing"
)

// The second check: never the approver, never twice by one person, refused
// on an old screen, a dispute needs words and waits for a third person, a
// guest's "the map is wrong" comes first, and the contract says where each
// pin stands. Nothing moves or hides a pin.
func TestSecondCheck(t *testing.T) {
	g := open(t)
	for i := int64(1); i <= 3; i++ {
		lat := 6600000 + i
		g.DB.Exec(`INSERT INTO hotels(id,source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,lifecycle,lat_e6,lng_e6,pin_precision,created_at,updated_at)
			VALUES(?,'t',?,'Hotel','hotel','Lagos','Ikeja','5 Allen Avenue',1,'',0,'published',?,?,'building','x','x')`, i, i, lat, lat)
		g.DB.Exec(`INSERT INTO pins(id,hotel_id,lat_e6,lng_e6,source,class,status,precision,decided_by,decided_at,created_at) VALUES(?,?,?,?,'Pin desk','owner','approved','building','ada@ghms.ng',?,'x')`,
			i, i, lat, lat, "2026-12-0"+string(rune('0'+i))+"T10:00:00Z")
	}
	g.DB.Exec(`INSERT INTO reports(hotel_id,why,note,created_at) VALUES(3,'place','The pin is on the market','x')`)

	// The approver gets nothing to check: all three are hers.
	if r, err := g.NextCheck(ctx, "ada@ghms.ng", ""); err != nil || r != nil {
		t.Fatalf("the approver was given her own pin: %v %v", r, err)
	}
	if err := g.CheckPinAgain(ctx, "ada@ghms.ng", 1, "2026-12-01T10:00:00Z", "agree", ""); err == nil || !strings.Contains(err.Error(), "someone else") {
		t.Fatalf("the approver checked her own pin: %v", err)
	}
	// Someone else: the reported hotel first, without the approver's name.
	r, err := g.NextCheck(ctx, "tunde@ghms.ng", "")
	if err != nil || r == nil || r["hotel"] != int64(3) || r["reported"] != int64(1) || r["decided_by"] != nil {
		t.Fatalf("first to check: %v %v", r, err)
	}
	if err := g.CheckPinAgain(ctx, "tunde@ghms.ng", 3, "2026-12-03T10:00:00Z", "dispute", "short"); err == nil {
		t.Fatal("a dispute needs what was found")
	}
	if err := g.CheckPinAgain(ctx, "tunde@ghms.ng", 3, "old screen", "agree", ""); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("an old screen: %v", err)
	}
	if err := g.CheckPinAgain(ctx, "tunde@ghms.ng", 3, "2026-12-03T10:00:00Z", "dispute", "The hotel is across the road, by the filling station"); err != nil {
		t.Fatal(err)
	}
	if err := g.CheckPinAgain(ctx, "tunde@ghms.ng", 3, "2026-12-03T10:00:00Z", "agree", ""); err == nil {
		t.Fatal("one person, one verdict")
	}
	// Tunde has 1 and 2 left; the disputed one goes to a third person first.
	if r, _ := g.NextCheck(ctx, "tunde@ghms.ng", ""); r["hotel"] != int64(1) {
		t.Fatalf("next for tunde: %v", r)
	}
	if r, _ := g.NextCheck(ctx, "kemi@ghms.ng", ""); r["hotel"] != int64(3) || !strings.Contains(r["why"].(string), "filling station") {
		t.Fatalf("a third person should see the dispute first, with what was found: %v", r)
	}
	// Two people at once on the same pin: both verdicts count, once each.
	var wg sync.WaitGroup
	for _, who := range []string{"kemi@ghms.ng", "bisi@ghms.ng"} {
		wg.Add(1)
		go func() { defer wg.Done(); g.CheckPinAgain(ctx, who, 1, "2026-12-01T10:00:00Z", "agree", "") }()
	}
	wg.Wait()
	g.CheckPinAgain(ctx, "kemi@ghms.ng", 3, "2026-12-03T10:00:00Z", "agree", "")
	g.CheckPinAgain(ctx, "bisi@ghms.ng", 3, "2026-12-03T10:00:00Z", "agree", "Saw the sign from the road")

	recs, _ := g.LocationRecords(ctx, []int64{1, 2, 3})
	if recs[1].SecondCheck != CheckAgreed || recs[2].SecondCheck != CheckNone || recs[3].SecondCheck != CheckAgreed {
		t.Fatalf("second checks: %s %s %s", recs[1].SecondCheck, recs[2].SecondCheck, recs[3].SecondCheck)
	}
	for _, r := range recs {
		if !r.Exact {
			t.Fatal("a check never hides a pin")
		}
	}
	n, err := g.SecondCheckCounts(ctx, "tunde@ghms.ng")
	if err != nil || n["exact"] != int64(3) || n["agreed"] != int64(2) || n["one_person"] != int64(1) || n["reports"] != int64(1) {
		t.Fatalf("counts: %v %v", n, err)
	}
	// Moved: a new pin, its checks start again.
	g.DB.Exec(`UPDATE pins SET status='rejected' WHERE id=1`)
	g.DB.Exec(`UPDATE hotels SET lat_e6=6609999,lng_e6=6609999 WHERE id=1`)
	g.DB.Exec(`INSERT INTO pins(id,hotel_id,lat_e6,lng_e6,source,class,status,precision,decided_by,decided_at,created_at) VALUES(9,1,6609999,6609999,'Pin desk','owner','approved','building','kemi@ghms.ng','2026-12-09T10:00:00Z','x')`)
	if recs, _ := g.LocationRecords(ctx, []int64{1}); recs[1].SecondCheck != CheckNone {
		t.Fatalf("a moved pin keeps the old checks: %s", recs[1].SecondCheck)
	}
	if err := g.CheckPinAgain(ctx, "tunde@ghms.ng", 1, "2026-12-01T10:00:00Z", "agree", ""); err == nil {
		t.Fatal("the old pin can't be checked any more")
	}
	if count(t, g, `SELECT count(*) FROM audit WHERE action LIKE 'pin_%'`) < 5 {
		t.Fatal("checks must be in the log")
	}
}
