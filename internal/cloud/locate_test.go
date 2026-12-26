package cloud

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"hms/internal/geoindex"
	"hms/internal/osmpbf"
)

// The position finder from the console (T111): a super administrator starts,
// tries and applies a run; a reviewer approves what was proposed.
func TestPositionFinderInTheConsole(t *testing.T) {
	s, boss := consoleServer(t)
	rev := admin(t, s, "rev@x.example", "reviewer")
	if code, r := call(s, boss, "GET", "/guide/locate", nil); code != 200 || r["map_problem"] == "" {
		t.Fatal("without an index the page must say so:", code, r)
	}
	if code, _ := call(s, boss, "POST", "/guide/locate/start", map[string]any{"state": "Delta"}); code != 400 {
		t.Fatal("a run can't start without the map:", code)
	}
	// The index made from a small extract of Warri, copied to the VPS.
	pbf := filepath.Join(t.TempDir(), "warri.osm.pbf")
	f, _ := os.Create(pbf)
	w := osmpbf.NewWriter(f)
	w.Node(osmpbf.Node{ID: 1, Lat: 5.5300, Lng: 5.7600, Tags: []osmpbf.Tag{{K: "tourism", V: "hotel"}, {K: "name", V: "Hotel Excellence"}}})
	w.Close()
	f.Close()
	if _, err := geoindex.Build(context.Background(), pbf, filepath.Join(s.guide.Dir, "osm-index.db"), 1, nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Hotel Excellence", "Nowhere Lodge"} {
		if _, err := s.guide.DB.Exec(`INSERT INTO hotels(source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,created_at,updated_at) VALUES('t',?,?,?,'Delta','Warri','1 Okumagba Avenue',1,'',0,'x','x')`, name, name, name); err != nil {
			t.Fatal(err)
		}
	}
	if code, _ := call(s, rev, "POST", "/guide/locate/start", map[string]any{"state": "Delta"}); code != 403 {
		t.Fatal("only a super administrator starts a run:", code)
	}
	code, r := call(s, boss, "POST", "/guide/locate/start", map[string]any{"state": "Delta", "workers": 2})
	if code != 200 || r["hotels"] != float64(2) {
		t.Fatal(code, r)
	}
	x, problem := s.locateMap()
	if x == nil {
		t.Fatal(problem)
	}
	if _, err := s.guide.LocateWork(context.Background(), x, 2, 0); err != nil {
		t.Fatal(err)
	}
	_, r = call(s, rev, "GET", "/guide/locate", nil)
	runs := r["runs"].([]any)
	last := runs[0].(map[string]any)
	if last["status"] != "done" || last["high"] != float64(1) || last["unmatched"] != float64(1) || r["map"] == nil || len(r["states"].([]any)) == 0 {
		t.Fatal(r)
	}
	id := "/guide/locate/" + strconv.FormatInt(int64(last["id"].(float64)), 10)
	if code, r := call(s, boss, "POST", id+"/trial", nil); code != 200 || r["dry"] != true || r["added"].(map[string]any)["high"] != float64(1) {
		t.Fatal(code, r)
	}
	if code, r := call(s, boss, "POST", id+"/apply", nil); code != 200 || r["backup"] == "" {
		t.Fatal(code, r)
	}
	_, list := call(s, rev, "GET", "/guide/locate/candidates?class=high", nil)
	rows := list["rows"].([]any)
	if len(rows) != 1 {
		t.Fatal(list)
	}
	pin := rows[0].(map[string]any)
	if code, _ := call(s, rev, "POST", "/guide/locate/decide", map[string]any{"ids": []any{pin["id"]}, "approve": true, "exact": "building", "evidence": "From a page opened before the update"}); code != 400 {
		t.Fatal("a decision that doesn't say what the person saw:", code)
	}
	_, r = call(s, boss, "GET", "/guide/locate", nil)
	before := r["verified"].(float64)
	if code, r := call(s, rev, "POST", "/guide/locate/decide", map[string]any{"pins": []any{map[string]any{"id": pin["id"], "version": pin["version"], "exact": "building"}}, "approve": true, "evidence": "Matched the satellite view and the hotel's sign"}); code != 200 || r["done"] != float64(1) {
		t.Fatal(code, r)
	}
	if _, r := call(s, boss, "GET", "/guide/locate", nil); r["verified"] != before+1 {
		t.Fatal("the approved position must count as verified:", r["verified"])
	}
	if code, r := call(s, boss, "POST", id+"/undo", nil); code != 200 || r["kept"] != float64(1) {
		t.Fatal(code, r)
	}
}
