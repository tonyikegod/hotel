package cloud

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHealthShowsWhatNeedsAttention(t *testing.T) {
	s, _ := guideServer(t)
	boss, rev := admin(t, s, "boss@x.example", "super"), admin(t, s, "rev@x.example", "reviewer")
	if n, _ := call(s, rev, "GET", "/health", nil); n != 403 && n != 401 {
		t.Errorf("a reviewer sees system health: %d", n)
	}
	s.log.With("part", "x").Error("sending failed", "err", "mail server said no")
	s.log.Info("all well")
	if _, err := s.control.db.Exec(`INSERT INTO tenants(id,slug,name,mode,created_at) VALUES(7,'inn','Inn','cloud',?)`, stamp(time.Now())); err != nil {
		t.Fatal(err)
	}
	if _, err := s.control.db.Exec(`INSERT INTO guest_outbox(tenant_id,purpose,dedupe,payload,next_at,created_at,updated_at) VALUES(7,'x','d1','{}','2099-01-01T00:00:00Z',?1,?1)`, stamp(time.Now().Add(-2*time.Hour))); err != nil {
		t.Fatal(err)
	}
	_, v := call(s, boss, "GET", "/health", nil)
	state := map[string]string{}
	for _, c := range v["checks"].([]any) {
		m := c.(map[string]any)
		state[m["name"].(string)] = m["state"].(string)
	}
	if state["Nightly backup"] != "bad" || state["Database"] != "ok" || state["Errors"] != "warn" || state["Messages to guests"] != "warn" || state["Payments"] != "ok" || strings.Contains(fmt.Sprint(v["errors"]), "health check") {
		t.Errorf("%v", state)
	}
	errs, _ := json.Marshal(v["errors"])
	if !strings.Contains(string(errs), "mail server said no") || strings.Contains(string(errs), "all well") {
		t.Errorf("kept: %s", errs)
	}
	if !strings.Contains(string(must(json.Marshal(v["switches"]))), `"name":"Hotel directory, open to the public","on":true`) {
		t.Error("the features should say what is on")
	}
}

func must(b []byte, _ error) []byte { return b }

// A crash in one page is an error for that visitor, and the private part of
// its address never reaches the log.
func TestACrashIsCaughtAndKept(t *testing.T) {
	s, _ := guideServer(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(http.ResponseWriter, *http.Request) { panic("boom") })
	s.mux = mux
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", "https://ghms.ng/r/SECRETTOKEN?q=private", nil))
	_, list := s.errs.since(time.Now().Add(-time.Minute))
	if w.Code != 500 || len(list) != 1 || !strings.Contains(list[0].Text, "boom") || strings.Contains(list[0].Text, "SECRET") || strings.Contains(list[0].Text, "private") || strings.Contains(list[0].Text, "goroutine") {
		t.Errorf("%d %v", w.Code, list)
	}
}

func TestSuggestionsAndSpellingOnThePages(t *testing.T) {
	s, _ := guideServer(t)
	s.directory.list = []listing{{ID: 9, Name: "Joined Palm Inn", Area: "Yaba", City: "Lagos", State: "Lagos", Link: "https://joined.ghms.ng/"}}
	var list []map[string]any
	w := get(s, "/api/suggest?q=pal")
	json.Unmarshal(w.Body.Bytes(), &list)
	if len(list) != 2 || list[0]["kind"] != "book" || list[1]["name"] != "Palm Court Hotel" || !strings.Contains(w.Header().Get("Cache-Control"), "max-age=60") {
		t.Errorf("%s", w.Body)
	}
	if b := get(s, "/api/suggest?q=lag").Body.String(); strings.Contains(b, "hotel/1/") || !strings.Contains(b, `"kind":"state"`) || !strings.Contains(b, "/directory/Lagos") {
		t.Errorf("places: %s", b)
	}
	// A state and a town of one name read differently (T160).
	if b := get(s, "/api/suggest?q=lag").Body.String(); !strings.Contains(b, `"name":"Lagos State","where":"Whole state · `) || strings.Contains(b, `"where":"Town in`) && !strings.Contains(b, `Town in Lagos State · `) {
		t.Errorf("state and town labels: %s", b)
	}
	for _, q := range []string{"p", "secret", "%22%2A", ""} { // 'secret' is in a draft's name
		if b := strings.TrimSpace(get(s, "/api/suggest?q="+q).Body.String()); b != "[]" {
			t.Errorf("%q suggests %s", q, b)
		}
	}
	if b := get(s, "/directory?q=plam+cort").Body.String(); !strings.Contains(b, "Showing <strong>palm court</strong>") || !strings.Contains(b, "Palm Court Hotel") {
		t.Error("two slips should still find the hotel, and say so")
	}
	if b := get(s, "/find?q=joind").Body.String(); !strings.Contains(b, "Joined Palm Inn") || !strings.Contains(b, "Showing <strong>joined</strong>") {
		t.Error("hotels that take bookings forgive spelling too")
	}
	// A report from the hotel's page waits for a person.
	if w := post(s, "/directory/report/1", map[string][]string{"why": {"closed"}, "note": {"shut"}}); w.Code != 200 || !strings.Contains(w.Body.String(), "Thank you") {
		t.Errorf("report: %d", w.Code)
	}
	if w := post(s, "/directory/report/3", map[string][]string{"why": {"closed"}}); w.Code != 404 {
		t.Errorf("a draft can be probed: %d", w.Code)
	}
	if w := post(s, "/directory/report/1", map[string][]string{}); w.Code != 400 {
		t.Errorf("no reason: %d", w.Code)
	}
	if !strings.Contains(get(s, "/directory/hotel/1/palm-court-hotel").Body.String(), "Something wrong here?") {
		t.Error("the page should take reports, and still be up")
	}
	_, v := call(s, admin(t, s, "rev@x.example", "reviewer"), "GET", "/guide/overview", nil)
	if v["reports_waiting"] != 1.0 {
		t.Errorf("waiting: %v", v["reports_waiting"])
	}
}

func TestTheSameHotelSigningUpAgain(t *testing.T) {
	s := landingServer(t, 2)
	add := func(slug, name string, lat, lng int) Tenant {
		res, err := s.control.db.Exec(`INSERT INTO tenants(slug,name,mode,state,lat_e6,lng_e6,created_at) VALUES(?,?,'cloud','Lagos',?,?,?)`, slug, name, lat, lng, stamp(time.Now()))
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		tn, err := s.control.TenantByID(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		return tn
	}
	tasks := func() (n int) {
		s.control.db.QueryRow(`SELECT count(*) FROM support_tasks WHERE author='sign-up'`).Scan(&n)
		return
	}
	s.seenBefore(context.Background(), add("zenith", "Zenith Inn", 6200000, 3100000))
	if tasks() != 0 {
		t.Fatal("the first one is nobody's repeat")
	}
	s.seenBefore(context.Background(), add("zenith2", "Zenith  INN", 6900000, 3900000))
	s.seenBefore(context.Background(), add("other", "Other House", 6200100, 3100100)) // about 15 m away
	s.seenBefore(context.Background(), add("far", "Far Place", 6500000, 3500000))
	if tasks() != 2 {
		t.Errorf("%d to check, want 2", tasks())
	}
}
