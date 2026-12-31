package cloud

import (
	"encoding/json"
	"strings"
	"testing"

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
