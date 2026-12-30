package guide

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// T175 tooling, on a made-up directory: the same seed draws the same
// hotels, every stand and several states are in it, registered and hidden
// hotels never are, nothing is changed, and the report counts each hotel
// once with disagreements as inconclusive.
func TestPilotSampleAndReport(t *testing.T) {
	g := open(t)
	states := []string{"Lagos", "FCT", "Rivers", "Kano"}
	for i := 1; i <= 400; i++ {
		life := "published"
		if i%25 == 0 {
			life = "draft"
		}
		var lat any
		prec := ""
		switch i % 8 {
		case 0:
			lat, prec = 6500000+i, "building"
		case 1:
			lat, prec = 6500000+i, "street"
		}
		g.DB.Exec(`INSERT INTO hotels(id,source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,lifecycle,lat_e6,lng_e6,pin_precision,created_at,updated_at)
			VALUES(?,'t',?,?,?,?,'Town',?,1,'',0,?,?,?,?,'x','x')`, i, fmt.Sprint(i), fmt.Sprint("Hotel ", i), fmt.Sprint("hotel ", i), states[i%4], []string{"5 Road", "Road", ""}[i%3], life, lat, lat, prec)
		switch i % 8 {
		case 2:
			g.DB.Exec(`INSERT INTO pins(hotel_id,lat_e6,lng_e6,source,class,created_at) VALUES(?,1,1,'OpenStreetMap','high','x')`, i)
		case 3:
			g.DB.Exec(`INSERT INTO pins(hotel_id,lat_e6,lng_e6,source,class,created_at) VALUES(?,1,1,'OpenStreetMap','street','x')`, i)
		case 4: // two places: one hotel, conflict
			g.DB.Exec(`INSERT INTO pins(hotel_id,lat_e6,lng_e6,source,class,created_at) VALUES(?,1,1,'OpenStreetMap','high','x')`, i)
			g.DB.Exec(`INSERT INTO pins(hotel_id,lat_e6,lng_e6,source,class,created_at) VALUES(?,2,2,'Overture Places','high','x')`, i)
		case 5:
			g.DB.Exec(`INSERT INTO pins(hotel_id,lat_e6,lng_e6,source,class,created_at) VALUES(?,1,1,'Overture Places','weak','x')`, i)
		}
	}
	g.DB.Exec(`UPDATE hotels SET tenant_id=1 WHERE id=7`) // registered: not part of the directory pilot
	before := count(t, g, `SELECT count(*)*100000+sum(lat_e6 IS NOT NULL) FROM hotels`)
	pop, total, err := g.PilotPopulation(ctx)
	if err != nil || total != 400-16-1 {
		t.Fatal(total, err)
	}
	if pop[StandConflict] == 0 || pop[StandWeak] == 0 || pop[StandNone] == 0 || pop[StandProposedB] == 0 {
		t.Fatalf("every stand should be there: %v", pop)
	}
	a, err := g.PilotSample(ctx, 2026, 200)
	if err != nil || len(a) != 200 {
		t.Fatal(len(a), err)
	}
	b, _ := g.PilotSample(ctx, 2026, 200)
	c, _ := g.PilotSample(ctx, 7, 200)
	same, differ := true, false
	seen, stands, st := map[int64]bool{}, map[string]int{}, map[string]bool{}
	for i := range a {
		same = same && a[i].ID == b[i].ID
		differ = differ || a[i].ID != c[i].ID
		if seen[a[i].ID] || a[i].ID == 7 || a[i].ID%25 == 0 {
			t.Fatalf("hotel %d: twice, registered or not published", a[i].ID)
		}
		seen[a[i].ID] = true
		stands[a[i].Stand]++
		st[a[i].State] = true
	}
	if !same || !differ {
		t.Fatal("the same seed must draw the same hotels, another seed others")
	}
	if len(stands) != 7 || len(st) != 4 || stands[StandProposedB] < 25 {
		t.Fatalf("not spread: %v across %d states", stands, len(st))
	}
	if got := count(t, g, `SELECT count(*)*100000+sum(lat_e6 IS NOT NULL) FROM hotels`); got != before {
		t.Fatal("drawing a sample changed hotels")
	}

	var out bytes.Buffer
	if err := WritePilotSample(&out, a); err != nil || !strings.HasPrefix(out.String(), strings.Join(PilotColumns, ",")) || strings.Contains(out.String(), "+234") {
		t.Fatal(err, out.String()[:200])
	}
	// Two reviewers: they agree on the first building hotel, disagree on the second.
	var bs []PilotHotel
	for _, h := range a {
		if h.Stand == StandBuilding {
			bs = append(bs, h)
		}
	}
	file := func(who string, lines ...string) string {
		return "hotel_id,stand,reviewer,verdict,evidence\n" + strings.Join(lines, "\n") + "\n"
	}
	r1, err := ReadPilotReviews(strings.NewReader(file("ada",
		fmt.Sprintf("%d,building,ada,building,visit 30 Dec", bs[0].ID), fmt.Sprintf("%d,building,ada,building,photo", bs[1].ID),
		fmt.Sprintf("%d,building,ada,town,satellite", bs[2].ID))))
	if err != nil {
		t.Fatal(err)
	}
	r2, _ := ReadPilotReviews(strings.NewReader(file("tunde",
		fmt.Sprintf("%d,building,tunde,building,call", bs[0].ID), fmt.Sprintf("%d,building,tunde,street,", bs[1].ID))))
	if _, err := ReadPilotReviews(strings.NewReader(file("x", fmt.Sprintf("%d,building,x,yes,", bs[0].ID)))); err == nil {
		t.Fatal("a verdict that isn't one of the list must be refused")
	}
	rep := MakePilotReport(a, append(r1, r2...))
	if rep.Reviewed != 3 || rep.Agreement != (Ratio{1, 2}) || rep.Inconclusive != (Ratio{1, 3}) || rep.BuildingRight != (Ratio{1, 2}) || rep.FalseExact != (Ratio{1, 2}) || rep.WrongTown != (Ratio{1, 2}) || rep.WithoutEvidenceReferences != 1 {
		t.Fatalf("%+v", rep)
	}
	var md bytes.Buffer
	rep.Markdown(&md, pop, total, 2026)
	for _, want := range []string{"1 of 2 (50%)", "can't say", "seed 2026", "ada, tunde"} {
		if !strings.Contains(md.String(), want) {
			t.Errorf("report lacks %q", want)
		}
	}
}

// The certification audit draws only checked building pins, leaves out the
// pilot's hotels, names its cohort, and counts unsure as not right: 299 of
// 299 meets 99%, 298 right and one unsure doesn't.
func TestCertificationCohortAndPrecision(t *testing.T) {
	g := open(t)
	for i := 1; i <= 700; i++ {
		var lat any
		prec := ""
		if i%2 == 0 {
			lat, prec = 6500000+i, "building"
		}
		g.DB.Exec(`INSERT INTO hotels(id,source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,lifecycle,lat_e6,lng_e6,pin_precision,created_at,updated_at)
			VALUES(?,'t',?,?,?,'Lagos','Ikeja','5 Road',1,'',0,'published',?,?,?,'x','x')`, i, fmt.Sprint(i), fmt.Sprint("Hotel ", i), fmt.Sprint("hotel ", i), lat, lat, prec)
		if lat != nil && i != 4 { // hotel 4's position has no approval behind it: needs an audit, not in the cohort
			g.DB.Exec(`INSERT INTO pins(hotel_id,lat_e6,lng_e6,source,class,status,precision,created_at) VALUES(?,?,?,'OpenStreetMap','high','approved','building','x')`, i, lat, lat)
		}
	}
	pilot := map[int64]bool{2: true, 6: true, 10: true}
	a, fp, pop, err := g.PilotCohort(ctx, 9, 299, pilot)
	if err != nil || len(a) != 299 || pop != 350-1-3 {
		t.Fatal(len(a), pop, err)
	}
	b, fp2, _, _ := g.PilotCohort(ctx, 9, 299, pilot)
	for i := range a {
		if a[i].ID%2 != 0 || a[i].ID == 4 || pilot[a[i].ID] || a[i].Stand != StandBuilding || a[i].ID != b[i].ID {
			t.Fatalf("hotel %d should not be in the cohort, or the draw changed", a[i].ID)
		}
	}
	if fp == "" || fp != fp2 {
		t.Fatal("the cohort fingerprint must be stable")
	}
	g.DB.Exec(`UPDATE hotels SET lat_e6=lat_e6+1 WHERE id=8`)
	g.DB.Exec(`UPDATE pins SET lat_e6=lat_e6+1 WHERE hotel_id=8`)
	if _, fp3, _, _ := g.PilotCohort(ctx, 9, 299, pilot); fp3 == fp {
		t.Fatal("a moved pin must change the fingerprint")
	}
	all := func(last string) []PilotReview {
		var rs []PilotReview
		for i, h := range a {
			v := "building"
			if i == len(a)-1 {
				v = last
			}
			rs = append(rs, PilotReview{Hotel: h.ID, Stand: h.Stand, Reviewer: "ada", Verdict: v, Evidence: "visit"})
		}
		return rs
	}
	if p := AuditPrecision(a, all("building")); !p.Meets99 || p.Strict != (Ratio{299, 299}) || p.Lower < .99 {
		t.Fatalf("299 of 299: %+v", p)
	}
	if p := AuditPrecision(a, all("unsure")); p.Meets99 || p.Strict != (Ratio{298, 299}) || p.Decided != (Ratio{298, 298}) || p.NeededForFailures != 473 {
		t.Fatalf("one unsure: %+v", p)
	}
	if p := AuditPrecision(a, all("wrong")); p.Meets99 || p.Strict.Of != 298 {
		t.Fatalf("one wrong: %+v", p)
	}
	if p := AuditPrecision(a, all("building")[:290]); p.Meets99 || p.Strict != (Ratio{290, 299}) {
		t.Fatalf("not all reviewed: %+v", p)
	}
}
