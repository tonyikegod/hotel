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
