package cloud

import (
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"hms/internal/guide"
)

// TestGroundNationwide asks for towns and villages of every state, most of
// them without a hotel we list, and counts what the search does. It must never
// name a wrong state. Without real borders it says less ("near Benin City").
//
// The whole country, with real borders, on a staging machine:
//
//	HMS_PLACES_CSV=places.csv HMS_GEOGRAPHY_DB=nigeria.db go test -run TestGroundNationwide -v ./internal/cloud
func TestGroundNationwide(t *testing.T) {
	file := os.Getenv("HMS_PLACES_CSV")
	whole := file != ""
	if !whole {
		file = "testdata/places.csv"
		if indexedGeographyAt() != nil {
			t.Skip("this computer has the real borders: give HMS_PLACES_CSV")
		}
	}
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.Comment, r.FieldsPerRecord = '#', -1
	rows, err := r.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	s, _ := guideServer(t)
	ctx := context.Background()
	s.guide.DB.Exec(`UPDATE hotels SET lifecycle='archived'`)
	n := 0
	for _, p := range guide.Places { // three hotels in each big town, none elsewhere
		for i := range 3 {
			n++
			name := fmt.Sprintf("Plain%d Hotel", n)
			if _, err := s.guide.DB.Exec(`INSERT INTO hotels(id,source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,lifecycle,facilities,thin,created_at,updated_at) VALUES(?,'n',?,?,?,?,?,?,1,'',0,'published',?,1,'x','x')`,
				9000+n, fmt.Sprint(n), name, guide.Key(name), p.State, p.City, fmt.Sprintf("%d Main Street", i+1), i); err != nil {
				t.Fatal(err)
			}
		}
	}
	var places []guide.MapPlace
	states := map[string]map[string]bool{}
	for _, x := range rows {
		lat, _ := strconv.ParseFloat(x[2], 64)
		lng, _ := strconv.ParseFloat(x[3], 64)
		people, _ := strconv.Atoi(x[4])
		kind := "village"
		if people > 30000 {
			kind = "town"
		}
		places = append(places, guide.MapPlace{Name: x[0], Kind: kind, Lat: lat, Lng: lng})
		k := guide.Key(x[0])
		if states[k] == nil {
			states[k] = map[string]bool{}
		}
		states[k][x[1]] = true
	}
	if err := s.guide.KeepPlaces(ctx, "test", places); err != nil {
		t.Fatal(err)
	}
	s.guide.DB.Exec(`UPDATE meta SET v=v+1 WHERE k='rev'`)

	// right: the state, or a question that offers it. near: "near Benin City",
	// no state claimed. none: nothing found. wrong: another state.
	judge := func(q, name, state string) string {
		p, err := s.guide.Numbered(ctx, guide.Find{Q: q, Limit: 12}, 1, 12)
		if err != nil {
			t.Fatal(err)
		}
		g := s.ground(ctx, q, p)
		if g == nil && p.Plan.Said != "" && len(p.Plan.Words) == 0 && p.Total > 0 {
			if p.Plan.State == state || p.Plan.State == "" {
				return "right"
			}
			for _, c := range p.Choices {
				if c.State == state {
					return "right"
				}
			}
			if p.Meant != "" && guide.Key(p.Meant) != guide.Key(name) {
				return "wrong, put right to " + p.Meant
			}
			return "wrong " + p.Plan.State
		}
		for _, c := range p.Choices {
			if c.State == state {
				return "right"
			}
		}
		switch {
		case g == nil:
			return "none"
		case len(g.Which) > 0:
			for _, x := range g.Which {
				if x.State == state {
					return "right"
				}
				if x.State == "" {
					return "near"
				}
			}
			return "wrong which " + g.Which[0].State
		case g.State == state:
			return "right"
		case g.State == "":
			return "near"
		case states[guide.Key(g.Name)][state]:
			return "right" // the same name elsewhere, and the map has only one of them
		}
		return "wrong " + g.State + " " + g.Name
	}
	say := func(what string, ask func(name, state string) string, allow float64) {
		t.Helper()
		got, in := map[string]int{}, map[string]map[string]int{}
		total, shown := 0, 0
		var took []time.Duration
		for _, x := range rows {
			q := ask(x[0], x[1])
			if q == "" {
				continue
			}
			total++
			at := time.Now()
			j := judge(q, x[0], x[1])
			if len(x) > 5 && x[5] == "0" && strings.HasPrefix(j, "wrong") {
				j = "disputed" // the list of towns and the map's borders put it in different states
			}
			took = append(took, time.Since(at))
			k, _, _ := strings.Cut(j, " ")
			k = strings.TrimSuffix(k, ",")
			got[k]++
			if in[x[1]] == nil {
				in[x[1]] = map[string]int{}
			}
			in[x[1]][k]++
			if (k == "wrong" || k == "none") && shown < 24 {
				shown++
				t.Logf("  %q, %s: %s", q, x[1], j)
			}
		}
		sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
		t.Logf("%s: %d questions in %d states: right %d, near %d, none %d, disputed %d, wrong %d. p50 %v, p95 %v, p99 %v", what, total, len(in), got["right"], got["near"], got["none"], got["disputed"], got["wrong"],
			took[total/2].Round(time.Microsecond), took[total*95/100].Round(time.Microsecond), took[total*99/100].Round(time.Microsecond))
		if float64(got["wrong"]) > allow*float64(total) {
			t.Errorf("%s: %d wrong", what, got["wrong"])
		}
		if len(in) != 37 && allow == 0 {
			t.Errorf("%s: only %d states", what, len(in))
		}
		if got["none"] > total/20 && allow == 0 {
			t.Errorf("%s: %d not found", what, got["none"])
		}
	}
	said := func(st string) string {
		if st == "FCT" {
			return "Abuja"
		}
		return st
	}
	say("the name", func(name, _ string) string { return "hotels in " + name }, 0)
	say("name and state", func(name, state string) string { return "hotel in " + name + " " + said(state) }, 0)
	say("a letter left out", func(name, _ string) string {
		if len(name) < 8 || strings.ContainsAny(name, " -") {
			return ""
		}
		return "hotels in " + string([]rune(name)[:4]) + string([]rune(name)[5:])
	}, .05)
}
