package cloud

import (
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"hms/internal/guide"
)

// The map at a big directory's size (T232):
//
//	HMS_MAPSPEED=20000 go test -run TestMapSpeed -v ./internal/cloud/
//
// Every answer is asked of the real server, as a browser or the console does.

// mapDirectory fills the guide with n made-up hotels around the real towns:
// one in five has a checked position, one in four a proposed one.
func mapDirectory(t testing.TB, s *Server, n int) {
	r := rand.New(rand.NewSource(3))
	tx, err := s.guide.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	do := func(q string, a ...any) {
		if _, err := tx.Exec(q, a...); err != nil {
			t.Fatal(q[:40], err)
		}
	}
	names := strings.Split("Royal,Golden,Palm,Harmony,Crystal,Emerald,Unity,Comfort,Imperial,Garden,Hillside,Lagoon,Crown,Heritage,Majestic,Pearl", ",")
	at := func(c cityPoint) (int64, int64) {
		return int64((c.Lat + r.NormFloat64()*.04) * 1e6), int64((c.Lng + r.NormFloat64()*.04) * 1e6)
	}
	for i := 1; i <= n; i++ {
		c := cities[r.Intn(len(cities))]
		if r.Intn(3) == 0 {
			c = cityPoint{"Lagos", "Ikeja", 6.59651, 3.34205}
		}
		name := names[r.Intn(16)] + " " + names[r.Intn(16)] + " Hotel " + strconv.Itoa(i)
		street := fmt.Sprintf("%d %s Road, %s", 1+r.Intn(200), names[r.Intn(16)], c.City)
		ok := i%7 != 0
		if !ok {
			street = c.City
		}
		var la, lo any
		exact := ""
		if i%5 == 0 && ok {
			a, b := at(c)
			la, lo, exact = a, b, []string{"building", "building", "street"}[i%3]
		}
		do(`INSERT INTO hotels(id,source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,lifecycle,lat_e6,lng_e6,pin_precision,created_at,updated_at) VALUES(?,'t',?,?,?,?,?,?,?,'',0,?,?,?,?,'x','x')`,
			i, strconv.Itoa(i), name, guide.Key(name), c.State, c.City, street, ok, []string{"published", "published", "published", "draft"}[i%4], la, lo, exact)
		if la != nil {
			do(`INSERT INTO pins(hotel_id,lat_e6,lng_e6,precision,source,status,decided_by,decided_at,created_at) VALUES(?,?,?,?,'t','approved','a@x','2026-12-01T00:00:00Z','x')`, i, la, lo, exact)
		} else if i%4 == 0 && ok {
			a, b := at(c)
			do(`INSERT INTO pins(hotel_id,lat_e6,lng_e6,precision,source,status,street_ok,class,created_at) VALUES(?,?,?,'building','t','candidate',?,'A','x')`, i, a, b, i%8 == 0)
		}
	}
	for i := range min(20000, 2*n) { // the map's own places
		c := cities[r.Intn(len(cities))]
		a, b := at(c)
		name := names[r.Intn(16)] + " " + []string{"Market", "Hospital", "Estate", "Bank", "Junction"}[r.Intn(5)]
		do(`INSERT INTO map_places(name,name_key,kind,hotel,lat_e6,lng_e6,streets) VALUES(?,?,?,?,?,?,'')`, name, guide.Key(name), []string{"marketplace", "hospital", "neighbourhood", "bank", "bus_station"}[r.Intn(5)], map[bool]int{true: 2, false: 0}[i%10 == 0], a, b)
	}
	do(`UPDATE meta SET v=v+1 WHERE k='rev'`)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	s.guide.DB.Exec(`ANALYZE`)
}

func TestMapSpeed(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("HMS_MAPSPEED"))
	if n == 0 {
		t.Skip("set HMS_MAPSPEED to a number of hotels")
	}
	t.Setenv("HMS_DIRECTORY", "1")
	s, err := New(Config{DataDir: t.TempDir(), PublicURL: "https://ghms.ng", BaseDomain: "ghms.ng", Secret: strings.Repeat("x", 40)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	mapDirectory(t, s, n)
	if at := os.Getenv("HMS_MAPSERVE"); at != "" { // for tools/uicheck/map_view.py: the same hotels in a real browser
		s.cfg.PublicURL = "http://" + at
		writeMap(t, filepath.Join(s.cfg.DataDir, "map", "nigeria.pmtiles"))
		t.Fatal(http.ListenAndServe(at, s))
	}
	boss := admin(t, s, "boss@x.example", "super")
	r := rand.New(rand.NewSource(9))
	view := func(c cityPoint, z int) string {
		w := 360 / float64(int(1)<<z) * 1.6
		la, lo := c.Lat+r.Float64()*.02, c.Lng+r.Float64()*.02
		return fmt.Sprintf("w=%.2f&s=%.2f&e=%.2f&n=%.2f&z=%d", lo-w, la-w, lo+w, la+w, z)
	}
	lagos, abuja := cityPoint{"Lagos", "Ikeja", 6.59651, 3.34205}, cityPoint{"FCT", "Abuja", 9.05785, 7.49508}
	near := func(c cityPoint) func() *httptest.ResponseRecorder {
		return func() *httptest.ResponseRecorder {
			f := url.Values{"lat": {fmt.Sprintf("%.6f", c.Lat+r.Float64()*.03)}, "lng": {fmt.Sprintf("%.6f", c.Lng+r.Float64()*.03)}}
			q := httptest.NewRequest("POST", "https://ghms.ng/api/nearest", strings.NewReader(f.Encode()))
			q.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			q.RemoteAddr = fmt.Sprintf("10.%d.%d.%d:1", r.Intn(250), r.Intn(250), r.Intn(250))
			w := httptest.NewRecorder()
			s.ServeHTTP(w, q)
			return w
		}
	}
	page := func(path func() string) func() *httptest.ResponseRecorder {
		return func() *httptest.ResponseRecorder {
			q := httptest.NewRequest("GET", "https://ghms.ng"+path(), nil)
			q.RemoteAddr = fmt.Sprintf("10.%d.%d.%d:1", r.Intn(250), r.Intn(250), r.Intn(250))
			s.guideKept.Lock() // each view is worked out, not repeated
			s.guideKept.kept = map[string][]byte{}
			s.guideKept.Unlock()
			w := httptest.NewRecorder()
			s.ServeHTTP(w, q)
			return w
		}
	}
	desk := func(method, path string) func() *httptest.ResponseRecorder {
		return func() *httptest.ResponseRecorder {
			return send(s, method, "/admin/api/guide"+path, []byte("{}"), "Authorization", boss)
		}
	}
	for _, x := range []struct {
		name string
		ask  func() *httptest.ResponseRecorder
	}{
		{"nearest hotels, busy city", near(lagos)}, {"nearest hotels, quiet town", near(cityPoint{"Jigawa", "Dutse", 11.75618, 9.33896})}, {"nearest hotels, far from any", near(cityPoint{"Borno", "", 13.2, 13.4})},
		{"pins, country", page(func() string { return "/api/directory/pins?" + view(abuja, 8) })}, {"pins, city", page(func() string { return "/api/directory/pins?" + view(lagos, 12) })}, {"pins, streets", page(func() string { return "/api/directory/pins?" + view(lagos, 15) })},
		{"areas, country", page(func() string { return "/api/directory/areas?" + view(abuja, 6) })}, {"areas, city", page(func() string { return "/api/directory/areas?" + view(lagos, 12) })},
		{"console: positions", desk("GET", "/positions")}, {"console: ready to check", desk("GET", "/positions/ready")}, {"console: finder", desk("GET", "/locate")}, {"console: proposals", desk("GET", "/locate/candidates")},
		{"console: coverage", desk("GET", "/coverage")}, {"console: hotels of a grade", desk("GET", "/coverage/hotels?outcome=none")}, {"console: doubts", desk("GET", "/doubts")},
		{"console: pin desk, next", desk("POST", "/pin-desk/next")}, {"console: second check", desk("POST", "/second-check/next")}, {"console: audits", desk("GET", "/map-audits")},
		{"console: what we know", desk("GET", "/truth")}, {"console: a list of work", desk("GET", "/truth/work?kind=phone&state=Lagos")},
		{"a place by its name", page(func() string {
			return "/api/directory/places?q=" + []string{"palm", "royal+ma", "golden+hosp", "unity"}[r.Intn(4)] + "&state=Lagos"
		})}, {"hotels close to a place", page(func() string { return fmt.Sprintf("/api/directory/places/%d", 1+r.Intn(20000)) })},
	} {
		var took []time.Duration
		size, code := 0, 0
		for range 61 {
			at := time.Now()
			w := x.ask()
			took = append(took, time.Since(at))
			size, code = w.Body.Len(), w.Code
		}
		first := took[0]
		took = took[1:]
		sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
		ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
		t.Logf("%-30s %d first %7.1f  p50 %7.2f  p95 %7.2f  p99 %7.2f ms  %6d bytes", x.name, code, ms(first), ms(took[29]), ms(took[56]), ms(took[59]), size)
	}
}
