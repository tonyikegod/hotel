package guide

import (
	"bytes"
	"encoding/csv"
	"os"
	"strconv"
	"strings"
	"testing"
)

// The file is made with the official overturemaps tool's own writer (2.2.0)
// from made-up places.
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
