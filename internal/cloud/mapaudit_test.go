package cloud

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

// The audit in the console: who may draw, look and finish; what the person
// looking is told; and the files.
func TestMapAuditInTheConsole(t *testing.T) {
	s, _ := consoleServer(t)
	boss, rev, two, money := admin(t, s, "boss2@x.example", "super"), admin(t, s, "rev@x.example", "reviewer"), admin(t, s, "two@x.example", "reviewer"), admin(t, s, "money@x.example", "finance")
	for i := range 3 {
		id := 900 + i
		if _, err := s.guide.DB.Exec(`INSERT INTO hotels(id,source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,lifecycle,lat_e6,lng_e6,pin_precision,created_at,updated_at)
			VALUES(?,'t',?,?,'audit hotel','Lagos','Ikeja','1 Allen Avenue',1,'',0,'published',?,3355500,'building','x','x')`, id, fmt.Sprint("a", i), fmt.Sprint("Audit Hotel ", i), 6604400+i*1000); err != nil {
			t.Fatal(err)
		}
		if _, err := s.guide.DB.Exec(`INSERT INTO pins(id,hotel_id,lat_e6,lng_e6,source,class,status,precision,decided_by,decided_at,created_at) VALUES(?,?,?,3355500,'Pin desk','owner','approved','building','ada@x.example','2026-12-20T09:00:00Z','x')`, id, id, 6604400+i*1000); err != nil {
			t.Fatal(err)
		}
	}
	draw := map[string]any{"size": 3, "purpose": "Two people who placed none of these hotels", "left_out": "900\n 77"}
	for who, path := range map[string]string{rev: "/guide/map-audits", money: "/guide/map-audits/next"} {
		if code, _ := call(s, who, "POST", path, draw); code != 403 {
			t.Error(path, code)
		}
	}
	if code, r := call(s, boss, "POST", "/guide/map-audits", draw); code != 200 {
		t.Fatal(code, r)
	}
	if code, _ := call(s, rev, "GET", "/guide/positions-file", nil); code != 403 {
		t.Error("a reviewer took every record:", code)
	}
	_, r := call(s, rev, "GET", "/guide/map-audits", nil)
	if c := r["claim"].(map[string]any); c["holds"] != false || len(c["reasons"].([]any)) != 1 || c["exact"].(float64) < 3 {
		t.Error("before any audit is finished:", c)
	}
	for _, who := range []string{rev, two} {
		for range 3 {
			code, r := call(s, who, "POST", "/guide/map-audits/next", map[string]any{})
			p, _ := r["pin"].(map[string]any)
			if code != 200 || p == nil {
				t.Fatal(code, r)
			}
			if p["name"] == "Audit Hotel 0" {
				t.Error("one that was left out was drawn")
			}
			if strings.Contains(fmt.Sprint(r), "ada@x.example") || strings.Contains(fmt.Sprint(r), "Pin desk") {
				t.Error("the person looking is told who put it there", r)
			}
			path := fmt.Sprintf("/guide/map-audit-positions/%.0f", p["id"])
			if code, _ := call(s, who, "POST", path, map[string]any{"verdict": "right", "proof": "visit", "note": "Stood at the gate", "found": "6.9, 3.4"}); code != 400 {
				t.Error("right, but found 30 km away:", code)
			}
			if code, r := call(s, who, "POST", path, map[string]any{"verdict": "right", "proof": "visit", "note": "Stood at the gate of the hotel"}); code != 200 {
				t.Fatal(code, r)
			}
		}
		if _, r := call(s, who, "POST", "/guide/map-audits/next", map[string]any{}); r["pin"] != nil {
			t.Error("a fourth of three")
		}
	}
	if code, _ := call(s, rev, "POST", "/guide/map-audits/1/finish", map[string]any{"statement": "Rev and Two, who placed none of them"}); code != 403 {
		t.Error("a reviewer finished the audit:", code)
	}
	if _, err := s.guide.FinishAudit(context.Background(), "boss2@x.example", 1, "Rev and Two, who placed none of them", false); err != nil {
		t.Fatal(err)
	}
	_, r = call(s, rev, "GET", "/guide/map-audits", nil)
	res := r["rows"].([]any)[0].(map[string]any)["result"].(map[string]any)
	if res["right"] != 3.0 || res["shows_99"] != false || r["claim"].(map[string]any)["holds"] != false {
		t.Error("3 of 3 is not 99%:", res)
	}
	get := func(who, path string) *httptest.ResponseRecorder {
		return send(s, "GET", "/admin/api/guide"+path, nil, "Authorization", who)
	}
	if w := get(rev, "/map-audits/1/file"); w.Code != 200 || strings.Count(w.Body.String(), "\n") != 7 || strings.Contains(w.Body.String(), "@") {
		t.Error("the audit's file:", w.Code, w.Body.String())
	}
	if w := get(boss, "/positions-file"); w.Code != 200 || !strings.Contains(w.Body.String(), "Audit Hotel 1") || strings.Contains(w.Body.String(), "@") {
		t.Error("the inventory:", w.Code)
	}
	// Two hotels 111 m apart are no doubt; a changed address is.
	s.guide.DB.Exec(`UPDATE hotels SET address='77 Other Road' WHERE id=901`)
	if _, r := call(s, rev, "GET", "/guide/doubts?size=10", nil); !strings.Contains(fmt.Sprint(r["rows"]), "The address changed") {
		t.Error("doubts:", r)
	}
}
