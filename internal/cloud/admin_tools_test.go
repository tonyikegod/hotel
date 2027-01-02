package cloud

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"hms/internal/auth"
	"hms/internal/guide"
)

// Tools for running the platform (T90).

func TestTileAtIsTileIDBackwards(t *testing.T) {
	for z := 0; z <= 6; z++ {
		for x := 0; x < 1<<z; x++ {
			for y := 0; y < 1<<z; y++ {
				if a, b := tileAt(z, tileID(z, x, y)); a != x || b != y {
					t.Fatalf("%d/%d/%d came back as %d/%d", z, x, y, a, b)
				}
			}
		}
	}
	if x, y := tileAt(15, tileID(15, 16689, 15780)); x != 16689 || y != 15780 {
		t.Error(x, y)
	}
}

// poiTile is a square with one named point in the layer we don't draw.
func poiTile(kind, name string, px, py uint64) []byte {
	num := func(b []byte, v uint64) []byte {
		for v >= 0x80 {
			b = append(b, byte(v)|0x80)
			v >>= 7
		}
		return append(b, byte(v))
	}
	f := appendField(nil, 2, []byte{0, 0, 1, 1})
	f = appendField(append(f, 3<<3, 1), 4, num(num([]byte{9}, px*2), py*2))
	l := appendField(nil, 1, []byte("pois"))
	l = appendField(l, 2, f)
	for _, k := range []string{"kind", "name"} {
		l = appendField(l, 3, []byte(k))
	}
	for _, v := range []string{kind, name} {
		l = appendField(l, 4, appendField(nil, 1, []byte(v)))
	}
	return appendField(nil, 3, append(l, 5<<3, 0x80, 0x20, 15<<3, 2))
}

func TestReadingPlacesFromTheMap(t *testing.T) {
	// Ikeja is in square 15/16689/15780. The middle of that square:
	b := zipped(poiTile("hospital", "LASUTH", 2048, 2048))
	l, err := poisOf(15, 16689, 15780, b)
	if err != nil || len(l) != 1 || l[0].Name != "LASUTH" || l[0].Kind != "hospital" || l[0].Lat < 6.57 || l[0].Lat > 6.62 || l[0].Lng < 3.35 || l[0].Lng > 3.37 {
		t.Fatal(l, err)
	}
	if l, err := poisOf(15, 16689, 15780, zipped(poiTile("hospital", "Next square", 4096, 10))); err != nil || len(l) != 0 {
		t.Error("a point of the next square must wait for that square", l, err)
	}
	// A hotel comes with the road beside it, not with one further off, and a
	// neighbourhood's name is kept (T109).
	num := func(v ...uint64) (b []byte) {
		for _, x := range v {
			b = binary.AppendUvarint(b, x)
		}
		return b
	}
	road := func(y uint64) []byte { // straight across the square
		return append(appendField(nil, 2, num(0, 0, 1, y/1000)), appendField(nil, 4, num(9, 0, y*2, 10, 4096*2, 0))...)
	}
	l2 := appendField(nil, 1, []byte("roads"))
	l2 = appendField(appendField(l2, 2, road(2100)), 2, road(4000)) // about 15 m and 580 m away
	l2 = appendField(appendField(l2, 3, []byte("kind")), 3, []byte("name"))
	for _, v := range []string{"major_road", "", "Allen Avenue", "Far Road", "Far Road"} {
		l2 = appendField(l2, 4, appendField(nil, 1, []byte(v)))
	}
	both := append(poiTile("hotel", "Palm Court", 2048, 2048), appendField(nil, 3, append(l2, 5<<3, 0x80, 0x20))...)
	if l, err := poisOf(15, 16689, 15780, zipped(both)); err != nil || len(l) != 1 || strings.Join(l[0].Streets, ",") != "Allen Avenue" {
		t.Error("the roads beside a hotel:", l, err)
	}
	place := bytes.Replace(poiTile("neighbourhood", "Opebi", 2048, 2048), []byte("pois"), []byte("places"), 1)
	place[1] += 2 // two letters longer
	place[3] += 2
	if l, err := poisOf(15, 16689, 15780, zipped(place)); err != nil || len(l) != 1 || l[0].Kind != "neighbourhood" || !l[0].Wanted() {
		t.Error("a neighbourhood:", l, err)
	}
	for n := range both {
		bad := append([]byte{}, both...)
		bad[n] ^= 0xff
		poisOf(15, 0, 0, zipped(bad))
		poisOf(15, 0, 0, zipped(both[:n]))
	}
	whole := poiTile("hospital", "LASUTH", 2048, 2048)
	for n := range whole { // never a panic, whatever is damaged
		bad := append([]byte{}, whole...)
		bad[n] ^= 0xff
		poisOf(15, 0, 0, zipped(bad))
		poisOf(15, 0, 0, zipped(whole[:n]))
	}
	s, _ := guideServer(t)
	path := filepath.Join(s.cfg.DataDir, "map", "nigeria.pmtiles")
	writeMap(t, path)
	if l, err := s.ourMap().Places(context.Background()); err != nil || len(l) != 0 { // its points are of no kind we keep
		t.Error(l, err)
	}
	s.readLandmarks(context.Background())
	if v, n, _ := s.guide.MapRead(context.Background()); v != s.ourMap().Version+mapReading || n != 0 {
		t.Error(v, n)
	}
}

// fakeAI stands in for the AI service. Tests never call the real one.
type fakeAI struct {
	mu     sync.Mutex
	status int
	asked  []map[string]any
	keys   []string
	answer func(string) string
}

func (f *fakeAI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, _ := io.ReadAll(r.Body)
	in := map[string]any{}
	json.Unmarshal(b, &in)
	f.asked, f.keys = append(f.asked, in), append(f.keys, r.Header.Get("x-api-key"))
	if f.status != 0 {
		w.WriteHeader(f.status)
		io.WriteString(w, `{"error":{"type":"x","message":"the key sk-secret was refused"}}`)
		return
	}
	msgs := in["messages"].([]any)
	if len(msgs) == 1 { // first a pause, as with a long search
		fmt.Fprint(w, `{"stop_reason":"pause_turn","content":[{"type":"server_tool_use","id":"1","name":"web_search","input":{"query":"x"}},{"type":"web_search_tool_result","tool_use_id":"1","content":[{"type":"web_search_result","url":"https://one.example/h","title":"One","encrypted_content":"keep-me"}]}],"usage":{"input_tokens":1000,"output_tokens":100,"server_tool_use":{"web_search_requests":1}}}`)
		return
	}
	text, _ := json.Marshal(f.answer(msgs[0].(map[string]any)["content"].(string)))
	fmt.Fprintf(w, `{"stop_reason":"end_turn","content":[{"type":"web_search_tool_result","tool_use_id":"2","content":{"type":"web_search_tool_result_error","error_code":"max_uses_exceeded"}},{"type":"text","text":"Here is what I found: {not this} "},{"type":"text","text":%s}],"usage":{"input_tokens":9000,"output_tokens":400,"server_tool_use":{"web_search_requests":1}}}`, text)
}

func TestHotelChecker(t *testing.T) {
	s, _ := guideServer(t)
	ai := &fakeAI{answer: func(string) string {
		return `{"open":"open","name":{"value":"Some Hotel","url":"https://one.example/h"},"address":{"value":"9 New Road","url":"https://one.example/h"},"town":"","state":"","phones":[{"value":"08031234567","url":"https://one.example/h"},{"value":"08037654321","url":"https://invented.example"}],"emails":[],"website":{"value":"","url":""},"position":null,"note":"ok"}`
	}}
	srv := httptest.NewServer(ai)
	defer srv.Close()
	s.cfg.AIURL = srv.URL
	ctx := context.Background()
	boss, rev := admin(t, s, "b@x.example", "super"), admin(t, s, "r@x.example", "reviewer")
	if code, r := call(s, rev, "POST", "/guide/checks", map[string]any{"next": 2}); code != 400 {
		t.Fatal("without a key nothing can be asked", code, r)
	}
	const key = "sk-secret-key-0123456789-abcdef"
	if code, _ := call(s, rev, "POST", "/check-settings", map[string]any{"key": key, "running": true, "daily": 2}); code != 403 {
		t.Error("only a super administrator sets the key", code)
	}
	if code, r := call(s, boss, "POST", "/check-settings", map[string]any{"key": key, "running": true, "daily": 2}); code != 200 || r["has_key"] != true || strings.Contains(fmt.Sprint(r), key) {
		t.Fatal(code, r)
	}
	if code, r := call(s, rev, "POST", "/guide/checks", map[string]any{"next": 3}); code != 200 || r["queued"] != 3.0 {
		t.Fatal(code, r)
	}
	s.runChecks(ctx)
	_, c := call(s, rev, "GET", "/guide/check-counts", nil)
	if c["done"] != 2.0 || c["waiting"] != 1.0 || c["today"] != 2.0 {
		t.Fatal("two a day, the third waits for tomorrow:", c)
	}
	if c["cost_micro"] != float64(2*(2*10000+1000+250)) { // 2 searches, 10,000 tokens in and 500 out
		t.Error("cost", c["cost_micro"])
	}
	if strings.Contains(fmt.Sprint(c), "sk-") {
		t.Error("the key is in an answer")
	}
	_, l := call(s, rev, "GET", "/guide/checks?is=new", nil)
	x := l["rows"].([]any)[0].(map[string]any)["found"].(map[string]any)
	if len(x["phones"].([]any)) != 1 || x["dropped"] != 1.0 || len(x["pages"].([]any)) != 1 {
		t.Error("a claim without a page that was really found must go", x)
	}
	// Only what the directory shows anyway is sent, and the pause was answered with the same work.
	first := fmt.Sprint(ai.asked[0])
	if strings.Contains(first, "+234") || !strings.Contains(first, "web_search_20250305") || ai.keys[0] != key {
		t.Error("asked:", first)
	}
	if !strings.Contains(fmt.Sprint(ai.asked[1]), "keep-me") {
		t.Error("the paused search must be handed back as it was")
	}
	var n int
	s.control.db.QueryRow(`SELECT (SELECT count(*) FROM ai_settings WHERE instr(sealed,'secret')>0)+(SELECT count(*) FROM admin_audit WHERE instr(details,'secret')>0)`).Scan(&n)
	if n != 0 {
		t.Error("the key is readable on disk")
	}
	// Busy: it waits. Refused: it stops, and says why without the key.
	call(s, boss, "POST", "/check-settings", map[string]any{"running": true, "daily": 50})
	ai.status = 529
	s.runChecks(ctx)
	if set, _ := s.checkSettings(ctx); !set.Running || !strings.Contains(set.Problem, "busy") {
		t.Error(set)
	}
	ai.status = 401
	s.runChecks(ctx)
	if set, _ := s.checkSettings(ctx); set.Running || !strings.Contains(set.Problem, "refused the key") || strings.Contains(set.Problem, "sk-") {
		t.Error(set)
	}
	ai.status = 0
	call(s, boss, "POST", "/check-settings", map[string]any{"running": true, "daily": 50})
	s.runChecks(ctx)
	if c, _ := s.guide.CheckCounts(ctx, "2000"); c["done"] != int64(3) || c["waiting"] != int64(0) {
		t.Error("the same key goes on", c)
	}
	// Answers that can't be read stop it after five, not after a day.
	ai.answer = func(string) string { return "sorry" }
	before := len(ai.asked)
	ids := []int64{}
	for i := 0; i < 8; i++ {
		res, _ := s.guide.DB.Exec(`INSERT INTO hotels(source,source_id,name,name_key,source_hash,import_id,created_at,updated_at) VALUES('z',?,'Z','z','',0,'','')`, i)
		id, _ := res.LastInsertId()
		ids = append(ids, id)
	}
	s.guide.AskCheck(ctx, "a", ids)
	s.runChecks(ctx)
	if set, _ := s.checkSettings(ctx); set.Running || len(ai.asked)-before != 10 {
		t.Error("it must stop", set, len(ai.asked)-before)
	}
}

func TestPlatformTools(t *testing.T) {
	s, boss := consoleServer(t)
	ctx := context.Background()
	s.lookAtFigures(ctx, true)
	s.control.db.Exec(`UPDATE billing_settings SET price_per_room_kobo=50000,minimum_kobo=500000`)
	s.control.EnsureSubscriptions(ctx, 30)
	s.control.db.Exec(`INSERT OR REPLACE INTO hotel_figures(tenant_id,rooms,read_at) SELECT id,20,'' FROM tenants WHERE id<=10`)
	rev, sup := admin(t, s, "r@x.example", "reviewer"), admin(t, s, "s@x.example", "support")

	// search
	names := func(tok, q string) string {
		_, r := call(s, tok, "GET", "/search?q="+q, nil)
		out := ""
		for _, g := range r["groups"].([]any) {
			out += g.(map[string]any)["name"].(string) + ";"
		}
		return out
	}
	if g := names(boss, "console"); !strings.Contains(g, "Registered hotels") {
		t.Error(g)
	}
	if g := names(rev, "console"); strings.Contains(g, "Registered hotels") || strings.Contains(g, "Follow-ups") {
		t.Error("a reviewer sees registered hotels:", g)
	}
	if g := names(sup, "o3@example.com"); g != "Registered hotels;" {
		t.Error(g)
	}

	// notes
	if code, r := call(s, sup, "POST", "/notes", map[string]any{"kind": "hotel", "ref": 3, "label": "VIP", "note": "Likes calls at noon"}); code != 200 {
		t.Fatal(code, r)
	}
	if code, _ := call(s, sup, "POST", "/notes", map[string]any{"kind": "record", "ref": 1, "note": "x"}); code != 400 {
		t.Error("support may not write on records", code)
	}
	if _, r := call(s, sup, "GET", "/notes?kind=hotel&ref=3", nil); r["total"] != 1.0 {
		t.Error(r)
	}
	if _, r := call(s, rev, "GET", "/notes", nil); r["total"] != 0.0 || len(r["labels"].([]any)) != 0 {
		t.Error("a reviewer sees notes on registered hotels", r)
	}
	if code, _ := call(s, rev, "POST", "/notes/1/remove", nil); code == 200 {
		t.Error("a reviewer removed it")
	}
	if code, _ := call(s, sup, "POST", "/notes/1/remove", nil); code != 200 {
		t.Error(code)
	}

	// saved lists: each admin their own, and only places in the console
	for route, want := range map[string]int{"#/hotels?filter=trial&state=Lagos": 200, "#/photos?q=a%27b": 200, "javascript:alert(1)": 400, "https://evil.example": 400, `#/hotels?q="><script>`: 400} {
		if code, _ := call(s, boss, "POST", "/views", map[string]any{"name": "One " + route[:5], "route": route}); code != want {
			t.Errorf("%s gave %d", route, code)
		}
	}
	if w := send(s, "GET", "/admin/api/views", nil, "Authorization", sup); strings.TrimSpace(w.Body.String()) != "[]" {
		t.Error("somebody else's lists", w.Body)
	}

	// notices
	today := lagosDate(s.now())
	notice := map[string]any{"title": "Maintenance", "body": "On Sunday from 2 to 3 in the night.", "audience": "trial", "from": today, "to": addDays(today, 2)}
	if code, _ := call(s, sup, "POST", "/notices", notice); code != 403 {
		t.Error("only a super administrator writes to owners", code)
	}
	if code, r := call(s, boss, "POST", "/notices", notice); code != 200 {
		t.Fatal(code, r)
	}
	notice["to"] = "2020-01-01"
	if code, _ := call(s, boss, "POST", "/notices", notice); code != 400 {
		t.Error("it is over before it begins", code)
	}
	sees := func(tenant int64) string {
		var owner int64
		s.control.db.QueryRow(`SELECT id FROM owners WHERE tenant_id=?`, tenant).Scan(&owner)
		w := send(s, "GET", "/owner/api/notices", nil, "Authorization", "Bearer "+s.signer.Sign(auth.Claims{Kind: "owner", UserID: owner, TenantID: tenant}, time.Hour))
		return w.Body.String()
	}
	var trial, paid int64
	s.control.db.QueryRow(`SELECT min(id) FROM tenants WHERE billing_state='trial'`).Scan(&trial)
	s.control.db.QueryRow(`SELECT min(id) FROM tenants WHERE billing_state='active'`).Scan(&paid)
	if !strings.Contains(sees(trial), "Maintenance") || strings.Contains(sees(paid), "Maintenance") || strings.Contains(sees(trial), "x.example") {
		t.Error("the wrong owners see it:", sees(trial), sees(paid))
	}
	if code, _ := call(s, boss, "POST", "/notices/1/end", nil); code != 200 || strings.Contains(sees(trial), "Maintenance") {
		t.Error("it must be gone", code)
	}

	// income: ten hotels of 20 rooms; only trials and paying ones count
	_, in := call(s, boss, "GET", "/income", nil)
	var hotels int
	s.control.db.QueryRow(`SELECT count(*) FROM tenants WHERE id<=10 AND billing_state IN ('trial','active')`).Scan(&hotels)
	m := in["months"].([]any)[2].(map[string]any)
	if len(in["months"].([]any)) != 6 || m["hotels"] != float64(hotels) || m["paying"].(float64)+m["trial"].(float64) != float64(hotels*20*50000) {
		t.Error(m, hotels)
	}

	// setup: the sums and the lists agree
	_, st := call(s, boss, "GET", "/setup?all=1", nil)
	for i, x := range st["steps"].([]any) {
		_, l := call(s, boss, "GET", fmt.Sprintf("/setup?all=1&step=%d", i), nil)
		if x.(map[string]any)["done"].(float64)+l["total"].(float64) != 60 {
			t.Error(x, l["total"])
		}
	}

	// team, month, what we hold, and the records file
	if _, r := call(s, boss, "GET", "/team?days=7", nil); len(r["people"].([]any)) == 0 {
		t.Error(r)
	}
	_, r := call(s, boss, "GET", "/month", nil)
	if r["now"].(map[string]any)["hotels_joined"] != 60.0 || r["before"].(map[string]any)["hotels_joined"] != 0.0 {
		t.Error(r)
	}
	if code, _ := call(s, boss, "GET", "/month?month=2999-01", nil); code != 400 {
		t.Error("a month to come")
	}
	if _, r := call(s, boss, "GET", "/held", nil); len(r["platform"].([]any)) < 20 || len(r["directory"].([]any)) < 10 || len(r["space"].([]any)) == 0 {
		t.Error(r)
	}
	w := send(s, "GET", "/admin/api/guide/records.csv", nil, "Authorization", rev)
	if w.Code != 200 || strings.Count(w.Body.String(), "\n") < 2 || !strings.Contains(w.Body.String(), "Complete (of 100)") {
		t.Error(w.Code, w.Body)
	}
	if code, _ := call(s, rev, "GET", "/guide/records.csv?queue=nonsense", nil); code != 400 {
		t.Error(code)
	}
}

func TestLandmarksOnThePublicPage(t *testing.T) {
	s, _ := guideServer(t)
	ctx := context.Background()
	const id = 2 // published, with no position
	s.guide.KeepPlaces(ctx, "v", []guide.MapPlace{{Name: "General <Hospital>", Kind: "hospital", Lat: 6.6, Lng: 3.35}})
	page := func() string { h, _ := s.guide.Get(ctx, id); return get(s, h.URL).Body.String() }
	if strings.Contains(page(), "What is near") {
		t.Error("without an approved position nothing is near")
	}
	if _, err := s.guide.DB.Exec(`UPDATE hotels SET lat_e6=6604000,lng_e6=3350000,pin_precision='building',updated_at='2030-01-01T00:00:00Z' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	s.guide.DB.Exec(`UPDATE meta SET v=v+1`)
	if b := page(); !strings.Contains(b, "General &lt;Hospital&gt;") || !strings.Contains(b, "450 m") || !strings.Contains(b, "OpenStreetMap") {
		t.Error("the landmark is missing")
	}
}
