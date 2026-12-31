package cloud

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hms/internal/guide"
)

// One answer holds what two did (T232), and places are found by name.
func TestMapViewIsOneAnswer(t *testing.T) {
	s, _ := guideServer(t)
	json1 := func(path string, v any) {
		t.Helper()
		w := get(s, path)
		if w.Code != 200 || !strings.Contains(w.Header().Get("Cache-Control"), "max-age=60") {
			t.Fatalf("%s: %d %v", path, w.Code, w.Header())
		}
		if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
			t.Fatal(err)
		}
	}
	for _, z := range []string{"6", "12"} {
		q := "?w=2&s=4&e=15&n=14&state=Lagos&z=" + z
		var both struct {
			guide.AreaView
			Pins []guide.Pin `json:"pins"`
		}
		var areas guide.AreaView
		pins := []guide.Pin{}
		json1("/api/directory/view"+q, &both)
		json1("/api/directory/areas"+q, &areas)
		if z == "12" {
			json1("/api/directory/pins"+q, &pins)
			if len(pins) != 1 {
				t.Error("pins:", pins)
			}
		}
		a, _ := json.Marshal(both)
		b, _ := json.Marshal(struct {
			guide.AreaView
			Pins []guide.Pin `json:"pins"`
		}{areas, pins})
		if string(a) != string(b) {
			t.Errorf("zoom %s: %s, want %s", z, a, b)
		}
		if strings.Contains(string(a), "Secret") {
			t.Error("a draft is on the map")
		}
	}
	for _, bad := range []string{"/api/directory/view?w=2&s=4&e=x&n=14&z=6", "/api/directory/view"} {
		if w := get(s, bad); w.Code != 400 {
			t.Error(bad, w.Code)
		}
	}
	if _, err := s.guide.DB.Exec(`INSERT INTO map_places(name,name_key,kind,hotel,lat_e6,lng_e6) VALUES('Sample Airport','sample airport','aerodrome',0,6605000,3355000),('Far Stadium','far stadium','stadium',0,12000000,8500000)`); err != nil {
		t.Fatal(err)
	}
	var found []guide.FoundPlace
	json1("/api/directory/places?q=air&state=Lagos", &found)
	if len(found) != 1 || found[0].Name != "Sample Airport" {
		t.Fatal(found)
	}
	var near struct {
		Name   string
		Hotels []nearHotel
	}
	json1("/api/directory/places/1", &near)
	if near.Name != "Sample Airport" || len(near.Hotels) != 1 || near.Hotels[0].Name != "Palm Court Hotel" || near.Hotels[0].Metres < 300 || near.Hotels[0].Metres > 700 {
		t.Error(near)
	}
	json1("/api/directory/places/2", &near)
	if len(near.Hotels) != 0 {
		t.Error("a hotel hours away is called close:", near)
	}
	if w := get(s, "/api/directory/places/99"); w.Code != 404 {
		t.Error(w.Code)
	}
	// With no checked place at all, those that say they are there, and no
	// distance is made up (T234).
	if _, err := s.guide.DB.Exec(`INSERT INTO map_places(name,name_key,kind,hotel,lat_e6,lng_e6) VALUES('Ikeja','ikeja','town',2,6601000,3351000)`); err != nil {
		t.Fatal(err)
	}
	s.guide.DB.Exec(`UPDATE hotels SET lat_e6=NULL,lng_e6=NULL,pin_precision=''`)
	s.guide.DB.Exec(`UPDATE meta SET v=v+1 WHERE k='rev'`)
	var by struct {
		Hotels []nearHotel
		Around *nearAround
	}
	json1("/api/directory/places/1", &by)
	if len(by.Hotels) != 0 || by.Around == nil || by.Around.Name != "Ikeja" || by.Around.Total != 2 || by.Around.Hotels[0].Metres != 0 || by.Around.Hotels[0].Lat != 0 {
		t.Errorf("%+v %+v", by.Hotels, by.Around)
	}
	by.Around = nil
	if json1("/api/directory/places/2", &by); by.Around != nil {
		t.Errorf("a stadium in Kano: %+v", by.Around)
	}
	s.guide.DB.Exec(`UPDATE hotels SET lat_e6=6601200,lng_e6=3351200,pin_precision='building' WHERE id=1`)
	// Taken off the map, it is gone at once.
	if _, err := s.guide.DB.Exec(`UPDATE hotels SET lifecycle='archived' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	s.guide.DB.Exec(`UPDATE meta SET v=v+1 WHERE k='rev'`)
	if b := get(s, "/api/directory/view?w=2&s=4&e=15&n=14&z=12").Body.String(); strings.Contains(b, "Palm Court") {
		t.Error("a hidden hotel is on the map:", b)
	}
	t.Setenv("HMS_DIRECTORY", "")
	for _, p := range []string{"/api/directory/view?w=2&s=4&e=15&n=14&z=12", "/api/directory/places?q=air", "/api/directory/places/1"} {
		if w := get(s, p); w.Code != 404 {
			t.Error("the directory is off, but", p, "answers", w.Code)
		}
	}
}

// Guests look at the map while people hide, move and place hotels and an
// import writes (T233). What was hidden before a question was asked is never
// in its answer, and what is kept stays small.
func TestMapWhileTheDirectoryChanges(t *testing.T) {
	t.Setenv("HMS_DIRECTORY", "1")
	s, err := New(Config{DataDir: t.TempDir(), PublicURL: "https://ghms.ng", BaseDomain: "ghms.ng", Secret: strings.Repeat("x", 40)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	mapDirectory(t, s, 1500)
	var ids []int64
	rows, err := s.guide.DB.Query(`SELECT id FROM hotels WHERE lifecycle='published' AND lat_e6 IS NOT NULL AND state='Lagos' ORDER BY id LIMIT 40`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) < 40 {
		t.Fatal("too few hotels to try with:", len(ids))
	}
	var hidden sync.Map // hidden for good, once the change was written
	var stop atomic.Bool
	var wait sync.WaitGroup
	paths := []string{"/api/directory/view?w=2.5&s=5.8&e=4.5&n=7.2&z=17", "/api/directory/pins?w=2.5&s=5.8&e=4.5&n=7.2&z=17", "/api/directory/places/1", "/api/directory/view?w=3.2&s=6.4&e=3.5&n=6.7&z=12&state=Lagos"}
	asked := atomic.Int64{}
	for n := range 6 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for i := n; !stop.Load(); i++ {
				gone := map[string]bool{}
				hidden.Range(func(id, _ any) bool { gone[fmt.Sprintf(`"id":%d,`, id)] = true; return true })
				q := httptest.NewRequest("GET", "https://ghms.ng"+paths[i%len(paths)], nil)
				q.RemoteAddr = fmt.Sprintf("10.9.%d.%d:1", n, i%250)
				w := httptest.NewRecorder()
				s.ServeHTTP(w, q)
				if w.Code != 200 {
					t.Errorf("%s: %d %s", paths[i%len(paths)], w.Code, w.Body)
					return
				}
				b := w.Body.String()
				for id := range gone {
					if strings.Contains(b, id) {
						t.Errorf("%s shows a hidden hotel: %s", paths[i%len(paths)], id)
						return
					}
				}
				asked.Add(1)
			}
		}()
	}
	defer func() { stop.Store(true); wait.Wait() }()
	for i, id := range ids {
		tx, err := s.guide.DB.Begin()
		if err != nil {
			t.Fatal(err)
		}
		_, e1 := tx.Exec(`UPDATE hotels SET lifecycle='archived' WHERE id=?`, id)
		_, e2 := tx.Exec(`UPDATE hotels SET lat_e6=lat_e6+137 WHERE id=?`, ids[(i+20)%40]) // another moves a little
		_, e3 := tx.Exec(`UPDATE meta SET v=v+1 WHERE k='rev'`)
		if err := errors.Join(e1, e2, e3, tx.Commit()); err != nil {
			t.Fatal(err)
		}
		hidden.Store(id, true)
		// Not a pause of some milliseconds: a slow machine would ask nothing in it.
		for want, end := asked.Load()+3, time.Now().Add(time.Minute); asked.Load() < want && !t.Failed(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("no answers for a minute")
			}
		}
	}
	stop.Store(true)
	wait.Wait()
	if asked.Load() < 3*int64(len(ids)) {
		t.Error("only", asked.Load(), "questions were asked meanwhile")
	}
	s.guideKept.Lock()
	n := len(s.guideKept.kept)
	s.guideKept.Unlock()
	if n > 501 {
		t.Error("answers kept without end:", n)
	}
}

// Nonsense for a view is refused and never kept; it is no error of ours.
func TestMapViewsThatMakeNoSense(t *testing.T) {
	s, _ := guideServer(t)
	for _, q := range []string{"w=NaN&s=4&e=15&n=14&z=6", "w=2&s=4&e=Inf&n=14&z=6", "w=-Inf&s=4&e=Inf&n=14&z=6", "w=15&s=4&e=2&n=14&z=6", "w=2&s=14&e=15&n=4&z=6", "w=2&s=4&e=15&n=14&z=0", "w=2&s=4&e=15&n=14&z=21", "w=2&s=4&e=15&n=14&z=-1", "w=2&s=4&e=15&n=14", "w=1e308&s=4&e=1e309&n=14&z=6", "w=2&s=4&e=15&n=14&z=6.5", "w=&s=&e=&n=&z="} {
		for _, p := range []string{"view", "pins", "areas"} {
			if w := get(s, "/api/directory/"+p+"?"+q); w.Code != 400 {
				t.Errorf("%s?%s: %d %s", p, q, w.Code, w.Body)
			} else if w.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("%s?%s: a refusal may be kept", p, q)
			}
		}
	}
	for _, q := range []string{"w=-180&s=-90&e=180&n=90&z=1", "w=-1e9&s=-1e9&e=1e9&n=1e9&z=20"} { // the whole world, and more
		if w := get(s, "/api/directory/view?"+q); w.Code != 200 && w.Code != 400 {
			t.Errorf("%s: %d %s", q, w.Code, w.Body)
		}
	}
	for _, p := range []string{"/api/directory/places/0", "/api/directory/places/-1", "/api/directory/places/x", "/api/directory/places/99999999999999999999"} {
		if w := get(s, p); w.Code != 404 && w.Code != 400 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
}
