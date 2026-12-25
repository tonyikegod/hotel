package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hms/internal/guide"
	"hms/internal/osmpbf"
)

// The whole path an operator takes: index on one server, run, check by
// hand, carry the results over, try, apply and take back on the other.
func TestLocateCommands(t *testing.T) {
	dir := t.TempDir()
	pbf := filepath.Join(dir, "nigeria.osm.pbf")
	f, err := os.Create(pbf)
	if err != nil {
		t.Fatal(err)
	}
	w := osmpbf.NewWriter(f)
	w.Node(osmpbf.Node{ID: 1, Lat: 5.5300, Lng: 5.7600, Tags: []osmpbf.Tag{{K: "tourism", V: "hotel"}, {K: "name", V: "Hotel Excellence"}}})
	w.Node(osmpbf.Node{ID: 2, Lat: 6.6100, Lng: 3.3600, Tags: []osmpbf.Tag{{K: "tourism", V: "hotel"}, {K: "name", V: "Allen Court Hotel"}}})
	w.Close()
	f.Close()
	index := filepath.Join(dir, "osm-index.db")
	if err := runLocate([]string{"index", "-pbf", pbf, "-out", index}); err != nil {
		t.Fatal(err)
	}

	scraper, vps := filepath.Join(dir, "scraper"), filepath.Join(dir, "vps")
	for _, d := range []string{vps} {
		g, err := guide.Open(filepath.Join(d, "guide"))
		if err != nil {
			t.Fatal(err)
		}
		for i, h := range [][3]string{{"Hotel Excellence", "Delta", "Warri"}, {"Allen Court Hotel", "Lagos", "Ikeja"}, {"Nowhere Lodge", "Rivers", "Port Harcourt"}} {
			if _, err := g.DB.Exec(`INSERT INTO hotels(id,source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,created_at,updated_at) VALUES(?,'t',?,?,?,?,?,'1 Some Street',1,'',0,'x','x')`,
				i+1, h[0], h[0], guide.Key(h[0]), h[1], h[2]); err != nil {
				t.Fatal(err)
			}
		}
		g.Close()
	}
	// The directory goes to the scraper as a copy.
	if err := runLocate([]string{"copy", "-data", vps, "-out", filepath.Join(dir, "guide-copy.db")}); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(scraper, "guide"), 0o750)
	if err := os.Rename(filepath.Join(dir, "guide-copy.db"), filepath.Join(scraper, "guide", "guide.db")); err != nil {
		t.Fatal(err)
	}
	steps := [][]string{
		{"start", "-data", scraper, "-pilot"},
		{"run", "-data", scraper, "-index", index, "-workers", "2"},
		{"status", "-data", scraper},
		{"status", "-data", scraper, "-json"},
		{"sample", "-data", scraper, "-run", "1", "-out", filepath.Join(dir, "sample.csv")},
		{"compare", "-data", scraper, "-run", "1", "-index", index, "-file", "../../internal/guide/testdata/overture.geojsonseq", "-out", filepath.Join(dir, "compare.csv")},
		{"overture", "-data", scraper, "-index", index, "-file", "../../internal/guide/testdata/overture.geojsonseq"},
		{"export", "-data", scraper, "-run", "1", "-out", filepath.Join(dir, "results.jsonl")},
		{"import", "-data", vps, "-file", filepath.Join(dir, "results.jsonl")},
		{"apply", "-data", vps, "-run", "1", "-dry-run"},
		{"apply", "-data", vps, "-run", "1"},
	}
	for _, s := range steps {
		if err := runLocate(s); err != nil {
			t.Fatalf("%v: %v", s, err)
		}
	}
	csv, _ := os.ReadFile(filepath.Join(dir, "sample.csv"))
	lines := strings.Split(strings.TrimSpace(string(csv)), "\n")
	for i := 1; i < len(lines); i++ {
		lines[i] += "yes"
	}
	os.WriteFile(filepath.Join(dir, "checked.csv"), []byte(strings.Join(lines, "\n")+"\n"), 0o600)
	if err := runLocate([]string{"accuracy", "-file", filepath.Join(dir, "checked.csv")}); err != nil {
		t.Fatal(err)
	}
	g, err := guide.Open(filepath.Join(vps, "guide"))
	if err != nil {
		t.Fatal(err)
	}
	var pins int
	g.DB.QueryRow(`SELECT count(*) FROM pins WHERE class='high' AND status='candidate'`).Scan(&pins)
	g.Close()
	if pins != 2 {
		t.Fatalf("%d high-confidence candidates on the VPS, want 2", pins)
	}
	if err := runLocate([]string{"undo", "-data", vps, "-run", "1"}); err != nil {
		t.Fatal(err)
	}
	if m, _ := filepath.Glob(filepath.Join(vps, "guide", "backups", "before-locate-run-1-*.db")); len(m) != 1 {
		t.Fatal("no copy of the directory from before applying")
	}
}
