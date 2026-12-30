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
