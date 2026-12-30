package guide

import (
	"bytes"
	"encoding/csv"
	"os"
	"strconv"
	"strings"
	"testing"
)

// testdata/overture.geojsonseq is made with the official overturemaps tool's
// own writer (2.2.0) from made-up places.

func TestOvertureRun(t *testing.T) {
	warri(t)
	x, g := testMap(t), open(t)
	exc := hotel(t, g, "Hotel Excellence & Suites", "Delta", "Warri", "No 15 Okumagba Avenue") // on both; the number differs
	blue := hotel(t, g, "Blue Moon Hotel", "Delta", "Warri", "3 Airport Rd")
	quiet := hotel(t, g, "Quiet Hotel", "Delta", "Warri", "GRA") // the name alone
	nowhere := hotel(t, g, "Nowhere Hotel", "Delta", "Warri", "")
	file, err := os.ReadFile("testdata/overture.geojsonseq")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := g.StartLocate(ctx, "a", LocateScope{}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.LocateOverture(ctx, x, "a", LocateScope{}, "o", bytes.NewReader(file)); err == nil {
		t.Fatal("two runs at once")
	}
	runAll(t, g, x)
	if _, err := g.ApplyLocate(ctx, "a", 1, false); err != nil { // our own map's proposals wait: the other source looks all the same
		t.Fatal(err)
	}
	before := snapshot(t, g)
	rep, err := g.LocateOverture(ctx, x, "a", LocateScope{}, "o.geojsonseq", bytes.NewReader(file))
	if err != nil || rep.Run != 2 || rep.Hotels != 4 || rep.Fits[FitGood] != 2 || rep.Fits[FitName] != 1 || rep.Agree != 2 || rep.Against != 0 {
		t.Fatalf("%+v %v", rep, err)
	}
	if count(t, g, `SELECT count(*) FROM pins WHERE source='Overture Places'`) != 0 {
		t.Fatal("proposed before it was applied")
	}
	done, err := g.ApplyLocate(ctx, "a", 2, false)
	if err != nil || done.Added[ClassHigh] != 2 || done.Added[ClassWeak] != 1 || done.Unmatched != 1 {
		t.Fatalf("%+v %v", done, err)
	}
	if snapshot(t, g) != before || count(t, g, `SELECT count(*) FROM pins WHERE hotel_id=? AND source='Overture Places'`, nowhere) != 0 ||
		count(t, g, `SELECT count(*) FROM pins WHERE hotel_id=? AND class='weak' AND precision='unknown' AND evidence LIKE '%Only the name is the same%'`, quiet) != 1 {
		t.Fatal("not the expected proposals, or a record changed")
	}
	if count(t, g, `SELECT count(*) FROM pins WHERE hotel_id=? AND run_id=2 AND source='Overture Places' AND precision='unknown' AND class='high' AND evidence LIKE '%number is 15 in our address and 5 in theirs%' AND evidence LIKE '%same place%' AND evidence LIKE '%id a1%'`, exc) != 1 {
		t.Fatal("the evidence is not complete")
	}

	// A person must say what they saw; then the other proposals stop waiting.
	var a, b int64
	g.DB.QueryRow(`SELECT id FROM pins WHERE hotel_id=? AND run_id=2`, exc).Scan(&a)
	g.DB.QueryRow(`SELECT id FROM pins WHERE hotel_id=? AND run_id=2`, blue).Scan(&b)
	if n, probs, err := g.DecidePins(ctx, "r", []PinChoice{{ID: a}}, true, "Compared with the satellite view"); err != nil || n != 0 || len(probs) != 1 {
		t.Fatal("approved without saying how exact it is:", n, probs, err)
	}
	if _, _, err := g.DecidePins(ctx, "r", []PinChoice{{ID: a, Exact: "area"}}, true, "Compared with the satellite view"); err == nil {
		t.Fatal("an area was accepted")
	}
	if n, probs, err := g.DecidePins(ctx, "r", []PinChoice{{ID: a, Exact: "building"}}, true, "Compared with the satellite view"); err != nil || n != 1 {
		t.Fatal(n, probs, err)
	}
	if n, _, err := g.DecidePins(ctx, "r", []PinChoice{{ID: b, Exact: "street"}}, true, "Compared with the satellite view"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE id=? AND pin_precision='building'`, exc) != 1 || count(t, g, `SELECT count(*) FROM hotels WHERE id=? AND pin_precision='street'`, blue) != 1 {
		t.Fatal("how exact they are was not kept")
	}
	list, err := g.LocateCandidates(ctx, "", "", 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list["rows"].([]Row) {
		if r["hotel_id"] == exc || r["hotel_id"] == blue {
			t.Error("still waits though a person approved a position:", r)
		}
	}
	// Taking one source back leaves the other and what a person decided.
	mine := count(t, g, `SELECT count(*) FROM pins WHERE run_id=1`)
	if removed, kept, err := g.UndoLocate(ctx, "a", 2); err != nil || removed != 1 || kept != 2 || count(t, g, `SELECT count(*) FROM pins WHERE run_id=1`) != mine {
		t.Fatal(removed, kept, err)
	}
	// The source travels with the results.
	var out bytes.Buffer
	if _, err := g.ExportLocate(ctx, 1, &out); err != nil || !strings.Contains(out.String(), `"source":"OpenStreetMap"`) {
		t.Fatal(err)
	}
}

// Fits with thin proof wait apart from the good ones (T143).
func TestOvertureCloserLook(t *testing.T) {
	warri(t)
	g := open(t)
	twin := hotel(t, g, "Twin Hotel", "Delta", "Warri", "Warri")                 // two places have the name
	quiet := hotel(t, g, "Quiet Hotel", "Delta", "Warri", "GRA")                 // one, and our own map has it there too
	rest := hotel(t, g, "Resting Hotel", "Delta", "Warri", "4 Deco Road")        // closed for now: still left out
	shared := hotel(t, g, "Shared Hotel", "Delta", "Warri", "10 Unknown Street") // one, and our own map has its street
	g.DB.Exec(`INSERT INTO locate_runs(id,label,status,asked_by,created_at) VALUES(1,'x','done','x','x')`)
	g.DB.Exec(`INSERT INTO locate_items(run_id,hotel_id,status,class,lat_e6,lng_e6) VALUES(1,?,'done','high',5540100,5760100),(1,?,'done','street',5535000,5705000)`, quiet, shared)
	file, _ := os.ReadFile("testdata/overture.geojsonseq")
	rep, err := g.LocateOverture(ctx, nil, "a", LocateScope{}, "o", bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	done, err := g.ApplyLocate(ctx, "a", rep.Run, false)
	if err != nil || done.Added[ClassHigh] != 1 || done.Added[ClassWeak] != 3 || done.Added["weak_hotels"] != 2 || done.Unmatched != 1 || !strings.Contains(done.String(), "2 hotels with thin proof") {
		t.Fatalf("%+v %v", done, err)
	}
	if count(t, g, `SELECT count(*) FROM pins WHERE hotel_id=? AND class='weak'`, twin) != 2 || count(t, g, `SELECT count(*) FROM pins WHERE hotel_id=? AND class='high' AND score=80`, quiet) != 1 ||
		count(t, g, `SELECT count(*) FROM pins WHERE hotel_id=?`, rest) != 0 || count(t, g, `SELECT count(*) FROM pins WHERE hotel_id=? AND class='weak' AND score=50`, shared) != 1 {
		t.Fatal("not the expected classes")
	}
	list, err := g.LocateCandidates(ctx, ClassWeak, "", 1, 50)
	if err != nil || list["total"] != int64(3) || list["rows"].([]Row)[0]["hotel_id"] != shared {
		t.Fatal(list, err)
	}
	id := list["rows"].([]Row)[0]["id"].(int64)
	if n, probs, _ := g.DecidePins(ctx, "r", []PinChoice{{ID: id}}, true, "Called the hotel today"); n != 0 || len(probs) != 1 {
		t.Fatal("approved without saying what was seen")
	}
	if n, _, err := g.DecidePins(ctx, "r", []PinChoice{{ID: id, Exact: "building"}}, true, "Called the hotel today"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}

// Where our own map puts the hotel somewhere else, a person has to choose.
func TestOvertureAgainstOurMap(t *testing.T) {
	warri(t)
	g := open(t)
	id := hotel(t, g, "Blue Moon Hotel", "Delta", "Warri", "3 Airport Rd")
	g.DB.Exec(`INSERT INTO locate_runs(id,label,status,asked_by,created_at) VALUES(1,'x','done','x','x')`)
	g.DB.Exec(`INSERT INTO locate_items(run_id,hotel_id,status,class,lat_e6,lng_e6) VALUES(1,?,'done','high',5600000,5700000)`, id)
	file, _ := os.ReadFile("testdata/overture.geojsonseq")
	rep, err := g.LocateOverture(ctx, nil, "a", LocateScope{}, "o", bytes.NewReader(file))
	if err != nil || rep.Against != 1 || count(t, g, `SELECT count(*) FROM locate_items WHERE run_id=2 AND class='conflict' AND lat_e6 IS NULL AND others LIKE '%Overture Places%'`) != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
}

func TestCompareOverture(t *testing.T) {
	warri(t)
	x, g := testMap(t), open(t)
	want := map[int64]string{}
	add := func(name, state, city, address, phone, class string) int64 {
		id := hotel(t, g, name, state, city, address)
		if phone != "" {
			g.DB.Exec(`UPDATE hotels SET phone=? WHERE id=?`, phone, id)
		}
		want[id] = class
		return id
	}
	exc := add("Hotel Excellence & Suites", "Delta", "Warri", "No 5 Okumagba Avenue", "", FitGood) // name and street
	add("Blue Moon Hotel", "Delta", "Warri", "3 Some Close", "+2348031234567", FitGood)            // name and phone, by its other name
	add("Quiet Hotel", "Delta", "Warri", "GRA", "", FitName)
	add("Twin Hotel", "Delta", "Warri", "Warri", "", FitSeveral)
	add("Closed Hotel", "Delta", "Warri", "3 Deco Road", "", FitNone) // closed for good
	add("Resting Hotel", "Delta", "Warri", "4 Deco Road", "", FitDoubt)
	add("Ikeja Grand Hotel", "Delta", "Warri", "Allen Avenue", "", FitNone) // that one is in Lagos
	add("Lome Hotel", "Lagos", "Ikeja", "", "", FitNone)                    // that one is in Togo
	add("Stack Hotel", "Delta", "Warri", "9 Stack Road", "", FitDoubt)      // five places have that very point
	add("Hotel Supplies", "Delta", "Warri", "", "", FitNone)                // a shop
	add("Shared Hotel", "Delta", "Warri", "", "+2348039999999", FitName)    // two of our hotels give that number
	add("Other Hotel", "Delta", "Warri", "", "+2348039999999", FitNone)
	add("Annex House Hotel Annex 2", "Delta", "Warri", "7 Annex Street", "", FitNone) // another branch

	run, _, err := g.StartLocate(ctx, "a", LocateScope{})
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile("testdata/overture.geojsonseq")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := g.CompareOverture(ctx, x, run, bytes.NewReader(file), &out); err == nil {
		t.Fatal("compared a run that has not finished")
	}
	runAll(t, g, x)
	before, pins := snapshot(t, g), count(t, g, `SELECT count(*) FROM pins`)
	out.Reset()
	rep, err := g.CompareOverture(ctx, x, run, bytes.NewReader(file), &out)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&out).ReadAll()
	if err != nil || len(rows) != len(want)+1 {
		t.Fatal(len(rows), err)
	}
	for _, r := range rows[1:] {
		var id int64
		for i := range want {
			if r[0] == strconv.FormatInt(i, 10) {
				id = i
			}
		}
		if r[7] != want[id] {
			t.Errorf("%s: %s (%s), want %s", r[1], r[7], r[8], want[id])
		}
		if id == exc && (r[5] != ClassHigh || r[12] != "0.0" || r[14] != "meta, Foursquare" || r[15] != "a1" || !strings.Contains(r[8], "the same street")) {
			t.Errorf("%q", r)
		}
	}
	if rep.Read != 16 || rep.Total.Good != 2 || rep.Total.New != 1 || rep.Total.Agree != 1 || rep.States["Delta"].Good != 2 || !strings.Contains(rep.String(), "Nothing was changed") {
		t.Errorf("%+v %+v\n%s", rep, rep.Total, rep)
	}
	if snapshot(t, g) != before || count(t, g, `SELECT count(*) FROM pins`) != pins {
		t.Error("comparing changed the directory")
	}
	if _, err := g.CompareOverture(ctx, nil, run, strings.NewReader(`{"type":"FeatureCollection","features":[`+"\n"), &out); err == nil || !strings.Contains(err.Error(), "geojsonseq") {
		t.Error("the wrong format should say what to do:", err)
	}
}

// Scenario 17: an Overture line with a broken or missing point, a shape
// instead of a point, or a point outside Nigeria is skipped; it never becomes
// a proposal. A line that isn't JSON stops the run with its line number.
func TestOvertureSkipsBrokenGeometry(t *testing.T) {
	file := strings.Join([]string{
		`{"type":"Feature","geometry":{"type":"Point","coordinates":[3.35]},"properties":{"names":{"primary":"Half Point Hotel"},"basic_category":"hotel"}}`,
		`{"type":"Feature","geometry":{"type":"Polygon","coordinates":[[[3.3,6.6],[3.4,6.6],[3.4,6.7],[3.3,6.6]]]},"properties":{"names":{"primary":"Shape Hotel"},"basic_category":"hotel"}}`,
		`{"type":"Feature","geometry":{"type":"Point","coordinates":[-0.12,51.5]},"properties":{"names":{"primary":"London Hotel"},"basic_category":"hotel"}}`,
		`{"type":"Feature","geometry":null,"properties":{"names":{"primary":"No Place Hotel"},"basic_category":"hotel"}}`,
		`{"type":"Feature","geometry":{"type":"Point","coordinates":[3.3515,6.6018]},"properties":{"names":{"primary":"Good Point Hotel"},"basic_category":"hotel"}}`,
	}, "\n")
	places, _, err := readOverture(strings.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	if len(places) != 1 || places[0].name != "Good Point Hotel" {
		names := []string{}
		for _, p := range places {
			names = append(names, p.name)
		}
		t.Fatalf("kept %v, want only Good Point Hotel", names)
	}
	if _, _, err := readOverture(strings.NewReader(file + "\nnot json at all")); err == nil || !strings.Contains(err.Error(), "line 6") {
		t.Fatalf("a broken line: %v", err)
	}
}
