package cloud

import (
	"regexp"
	"strconv"
	"testing"
)

func TestPinDeskInTheConsole(t *testing.T) {
	s, _ := consoleServer(t)
	rev, other := admin(t, s, "rev@x.example", "reviewer"), admin(t, s, "money@x.example", "finance")
	if code, _ := call(s, other, "POST", "/guide/pin-desk/next", map[string]any{}); code != 403 {
		t.Fatal(code)
	}
	if _, err := s.guide.DB.Exec(`INSERT INTO hotels(source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,created_at,updated_at) VALUES('t','desk','Desk Hotel','desk hotel','Lagos','Ikeja','1 Allen Avenue',1,'',0,'x','x')`); err != nil {
		t.Fatal(err)
	}
	code, r := call(s, rev, "POST", "/guide/pin-desk/next", map[string]any{"state": "Lagos"})
	h, _ := r["hotel"].(map[string]any)
	if code != 200 || h == nil || r["counts"].(map[string]any)["left_"].(float64) < 1 {
		t.Fatal(code, r)
	}
	path := "/guide/pin-desk/" + strconv.FormatInt(int64(h["id"].(float64)), 10)
	if code, _ := call(s, rev, "POST", path+"/place", map[string]any{"exact": "building", "how": "Called the hotel today"}); code != 400 {
		t.Fatal("no spot:", code)
	}
	if code, r := call(s, rev, "POST", path+"/place", map[string]any{"lat": 6.6044, "lng": 3.3555, "exact": "building", "how": "Called the hotel today"}); code != 200 {
		t.Fatal(code, r)
	}
	if code, _ := call(s, rev, "POST", path+"/leave", map[string]any{"why": "closed"}); code != 400 {
		t.Fatal("it was placed already:", code)
	}
	if code, _ := call(s, rev, "POST", "/guide/pin-desk/find", map[string]any{"q": "x"}); code != 400 {
		t.Fatal(code)
	}
}

// The console's scripts share one space for their names: the same name in two
// files stops the second file, and its screens stay empty.
func TestConsoleScriptsShareNoNames(t *testing.T) {
	top := regexp.MustCompile(`(?m)^(?:const|let|class|async function|function) +(\w+)`)
	seen := map[string]string{}
	for _, f := range []string{"admin.js", "guide.js", "tools.js", "locate.js", "site.js", "pindesk.js"} {
		b, err := adminWeb.ReadFile("admin_web/" + f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range top.FindAllStringSubmatch(string(b), -1) {
			if had := seen[m[1]]; had != "" {
				t.Errorf("%s is in %s and in %s", m[1], had, f)
			}
			seen[m[1]] = f
		}
	}
}

// The second check in the console: the approver never gets her own pin, a
// colleague does and agrees, finance can't, and an old screen is refused.
func TestSecondCheckInTheConsole(t *testing.T) {
	s, _ := consoleServer(t)
	ada, tunde, money := admin(t, s, "ada@x.example", "reviewer"), admin(t, s, "tunde@x.example", "reviewer"), admin(t, s, "money@x.example", "finance")
	if _, err := s.guide.DB.Exec(`INSERT INTO hotels(id,source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,lifecycle,lat_e6,lng_e6,pin_precision,created_at,updated_at)
		VALUES(900,'t','sc','Check Hotel','check hotel','Lagos','Ikeja','1 Allen Avenue',1,'',0,'published',6604400,3355500,'building','x','x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.guide.DB.Exec(`INSERT INTO pins(id,hotel_id,lat_e6,lng_e6,source,class,status,precision,decided_by,decided_at,review_note,created_at)
		VALUES(900,900,6604400,3355500,'Pin desk','owner','approved','building','ada@x.example','2026-12-20T09:00:00Z','Called the hotel','x')`); err != nil {
		t.Fatal(err)
	}
	if code, _ := call(s, money, "POST", "/guide/second-check/next", map[string]any{}); code != 403 {
		t.Fatal("finance:", code)
	}
	// The fixture's own exact pin (approved by someone else) comes first for
	// both; it is checked, then only Check Hotel is left.
	for _, who := range []string{ada, tunde} {
		_, r := call(s, who, "POST", "/guide/second-check/next", map[string]any{})
		p := r["pin"].(map[string]any)
		if p["name"] == "Check Hotel" {
			continue
		}
		if code, r := call(s, who, "POST", "/guide/second-check/"+strconv.FormatInt(int64(p["pin"].(float64)), 10), map[string]any{"at": p["decided_at"], "verdict": "unsure"}); code != 200 {
			t.Fatal(code, r)
		}
	}
	if _, r := call(s, ada, "POST", "/guide/second-check/next", map[string]any{}); r["pin"] != nil {
		t.Fatalf("the approver got her own pin: %v", r)
	}
	code, r := call(s, tunde, "POST", "/guide/second-check/next", map[string]any{})
	p, _ := r["pin"].(map[string]any)
	if code != 200 || p == nil || p["name"] != "Check Hotel" || p["decided_by"] != nil {
		t.Fatal(code, r)
	}
	if code, _ := call(s, tunde, "POST", "/guide/second-check/900", map[string]any{"at": "2026-01-01", "verdict": "agree"}); code != 400 {
		t.Fatal("an old screen:", code)
	}
	if code, r := call(s, tunde, "POST", "/guide/second-check/900", map[string]any{"at": p["decided_at"], "verdict": "agree", "note": "Saw the sign"}); code != 200 {
		t.Fatal(code, r)
	}
	if _, r := call(s, ada, "POST", "/guide/second-check/next", map[string]any{}); r["counts"].(map[string]any)["agreed"] != float64(1) {
		t.Fatalf("counts after: %v", r["counts"])
	}
}
