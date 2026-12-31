package guide

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"path/filepath"
	"reflect"
	"sort"
	"sync"
	"sync/atomic"
	"testing"

	"hms/internal/store"
)

// A kept answer is never older than the last change, whoever made it.
func TestKeptAnswersFollowTheFile(t *testing.T) {
	g, ctx := many(t, 5), context.Background()
	var asked atomic.Int32
	ask := func(key string) int {
		n, err := keep(ctx, g, key, func(ctx context.Context) (n int, err error) {
			asked.Add(1)
			err = g.DB.QueryRowContext(ctx, `SELECT count(*) FROM hotels WHERE city='New town'`).Scan(&n)
			return
		})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	ask("a")
	if ask("a"); asked.Load() != 1 {
		t.Fatal("asked again though nothing changed")
	}
	if _, err := g.DB.Exec(`UPDATE hotels SET city='New town' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if n := ask("a"); n != 1 {
		t.Error("our own change isn't seen:", n)
	}
	other, err := store.Open(filepath.Join(g.Dir, "guide.db")) // as "hms locate apply" does, beside the website
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.Exec(`UPDATE hotels SET city='New town' WHERE id=2`); err != nil {
		t.Fatal(err)
	}
	if n := ask("a"); n != 2 {
		t.Error("another program's change isn't seen:", n)
	}
	// A failure isn't kept, and a visitor who leaves doesn't break the next.
	gone, leave := context.WithCancel(ctx)
	leave()
	if _, err := keep(gone, g, "b", func(ctx context.Context) (int, error) { return 0, ctx.Err() }); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	if n := ask("b"); n != 2 {
		t.Error(n)
	}
	// Many at once: one works it out.
	asked.Store(0)
	var all sync.WaitGroup
	for range 40 {
		all.Add(1)
		go func() { defer all.Done(); ask("c") }()
	}
	if all.Wait(); asked.Load() != 1 {
		t.Error("worked out", asked.Load(), "times")
	}
	for i := range 3 * mostKept {
		ask(fmt.Sprint("many ", i))
	}
	if len(g.kept) > mostKept {
		t.Error("keeps", len(g.kept))
	}
}

// What the memory gives is what the records say, also after a pin is taken
// back, a hotel is hidden or moved.
func TestSpotsAreTheRecords(t *testing.T) {
	g, ctx, r := many(t, 400), context.Background(), rand.New(rand.NewSource(1))
	do := func(q string, a ...any) {
		t.Helper()
		if _, err := g.DB.Exec(q, a...); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 400; i++ {
		do(`UPDATE hotels SET lifecycle='published',lat_e6=?,lng_e6=?,pin_precision=? WHERE id=?`, int64(6.5e6)+r.Int63n(200000), int64(3.3e6)+r.Int63n(200000), []string{"building", "street"}[i%2], i)
	}
	do(`UPDATE hotels SET lat_e6=6600000,lng_e6=3400000 WHERE id IN (7,8)`) // on the line between squares, and two in one place
	same := func(when string) {
		t.Helper()
		for range 40 {
			lat, lng, km := 6.45+r.Float64()*.3, 3.25+r.Float64()*.3, []float64{.5, 3, 12, 60}[r.Intn(4)]
			rows, err := g.rows(ctx, `SELECT id,lat_e6,lng_e6 FROM hotels WHERE `+live+` AND lat_e6 IS NOT NULL`)
			if err != nil {
				t.Fatal(err)
			}
			want := []Measured{}
			for _, x := range rows {
				if d := Km(lat, lng, float64(x["lat_e6"].(int64))/1e6, float64(x["lng_e6"].(int64))/1e6); d <= km {
					want = append(want, Measured{x["id"].(int64), d})
				}
			}
			sort.Slice(want, func(i, j int) bool {
				return want[i].Km < want[j].Km || want[i].Km == want[j].Km && want[i].ID < want[j].ID
			})
			got, err := g.Spots(ctx, lat, lng, km)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("%s: within %g km of %g,%g: %d hotels, want %d (%v)", when, km, lat, lng, len(got), len(want), err)
			}
		}
		n := count(t, g, `SELECT count(*) FROM hotels WHERE `+live+` AND lat_e6 IS NOT NULL`)
		for _, z := range []int{8, 12, 14} { // every one is in a number or a pin
			pins, err := g.Pins(ctx, 3, 6, 4, 7, z)
			if err != nil {
				t.Fatal(err)
			}
			sum := 0
			for _, p := range pins {
				if sum += p.N; p.N == 1 && p.Roughly != (p.ID%2 == 1) {
					t.Errorf("%s: hotel %d's pin is said to be exact: %v", when, p.ID, !p.Roughly)
				}
			}
			if sum != n {
				t.Errorf("%s: zoom %d shows %d of %d", when, z, sum, n)
			}
		}
	}
	shown := func(id int64) bool {
		pins, err := g.Pins(ctx, 3.29, 6.49, 3.51, 6.71, 18)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range pins {
			if p.ID == id {
				return true
			}
		}
		return false
	}
	same("at first")
	do(`UPDATE hotels SET lat_e6=NULL,lng_e6=NULL WHERE id>60`)
	same("after most pins were taken back")
	if !shown(9) {
		t.Fatal("hotel 9 has no pin")
	}
	do(`UPDATE hotels SET lifecycle='archived' WHERE id=9`)
	if same("after one was hidden"); shown(9) {
		t.Error("a hidden hotel has a pin")
	}
}

// Groups stay as they are while the map is moved.
func TestGroupsDoNotChangeWithTheView(t *testing.T) {
	g, ctx, r := many(t, 300), context.Background(), rand.New(rand.NewSource(2))
	for i := 1; i <= 300; i++ {
		g.DB.Exec(`UPDATE hotels SET lifecycle='published',lat_e6=?,lng_e6=?,pin_precision='building' WHERE id=?`, int64(6.5e6)+r.Int63n(90000), int64(3.3e6)+r.Int63n(90000), i)
	}
	a, _ := g.Pins(ctx, 3.29, 6.49, 3.40, 6.60, 12)
	b, _ := g.Pins(ctx, 3.25, 6.45, 3.50, 6.62, 12)
	if len(a) < 5 || !reflect.DeepEqual(a, b) {
		t.Errorf("%d marks, then %d", len(a), len(b))
	}
}

func TestFindPlace(t *testing.T) {
	g, ctx := many(t, 1), context.Background()
	for i, p := range []struct {
		name, kind string
		hotel      int
		lat, lng   float64
	}{{"Palm Junction", "bus_station", 0, 6.60, 3.34}, {"Murtala Muhammed International Airport", "aerodrome", 0, 6.577, 3.321}, {"University of Lagos", "university", 0, 6.519, 3.398},
		{"University of Lagos", "university", 0, 6.520, 3.399}, {"Palm Hotel", "hotel", 1, 6.6, 3.3}, {"Palm Estate", "neighbourhood", 2, 9.06, 7.49}, {"Airport Road Market", "marketplace", 0, 6.33, 5.62},
		{"Market", "marketplace", 0, 6.6, 3.35}, {"Murtala Park", "park", 0, 13.6, 9.9}, {"Muhammadu Buhari Stadium", "stadium", 0, 6.61, 3.36}} {
		if _, err := g.DB.Exec(`INSERT INTO map_places(name,name_key,kind,hotel,lat_e6,lng_e6) VALUES(?,?,?,?,?,?)`, p.name, Key(p.name), p.kind, p.hotel, int64(p.lat*1e6), int64(p.lng*1e6)); err != nil {
			t.Fatal(i, err)
		}
	}
	for _, c := range []struct{ q, state, want string }{
		{"airport", "", "Murtala Muhammed International Airport, Airport Road Market"},
		{"murtala air", "", "Murtala Muhammed International Airport"},
		{"murtala mohammed", "", "Murtala Muhammed International Airport"}, // the map writes it another way
		{"murtala moham", "Lagos", "Murtala Muhammed International Airport"},
		{"univarsity of lagos", "", "University of Lagos"},
		{"murtala", "", "Murtala Muhammed International Airport, Murtala Park"}, // the one far from every town last
		{"market", "", "Airport Road Market"},                                   // one called just that helps nobody
		{"stadion of kano", "", ""},
		{"UNIVERSITY of lag", "", "University of Lagos"}, // drawn twice, said once
		{"palm", "", "Palm Junction, Palm Estate"},       // a place to stay is no landmark
		{"palm", "FCT", "Palm Estate, Palm Junction"},    // the state being looked at first
		{"alm", "", ""}, {"p", "", ""}, {"", "", ""}, {"%", "", ""}, {"' OR 1=1", "", ""}, {"a b c d e f g", "", ""},
	} {
		got, err := g.FindPlace(ctx, c.q, c.state)
		if err != nil || got == nil {
			t.Fatal(c.q, err)
		}
		said := ""
		for i, p := range got {
			if i > 0 {
				said += ", "
			}
			said += p.Name
		}
		if said != c.want {
			t.Errorf("%q in %q gives %q, want %q", c.q, c.state, said, c.want)
		}
	}
	got, _ := g.FindPlace(ctx, "murtala", "")
	if got[0].Kind == "" || got[0].Where != "near Ikeja, Lagos" {
		t.Error(got)
	}
	name, lat, _, err := g.PlaceAt(ctx, got[0].ID)
	if err != nil || name != got[0].Name || lat != 6.577 {
		t.Error(name, lat, err)
	}
	if _, _, _, err := g.PlaceAt(ctx, 5); !errors.Is(err, ErrNotFound) {
		t.Error("a hotel of the map can be asked for by number:", err)
	}
}
