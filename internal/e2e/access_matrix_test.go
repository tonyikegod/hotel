package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"hms/internal/staffapi"
)

// accessRoles are the six built-in roles, in the order the matrix lists them.
var accessRoles = []string{"admin", "frontdesk", "housekeeping", "pos", "kitchen", "store"}

// refused says whether the permission check (not the handler) turned the
// request away. Before T15 the check answered "your role cannot do this";
// since T15 it answers with the code "no_permission".
func refused(status int, body string) bool {
	if status != http.StatusForbidden {
		return false
	}
	var out struct {
		Code  string `json:"code"`
		Error string `json:"error"`
	}
	json.Unmarshal([]byte(body), &out)
	return out.Code == "no_permission" || out.Error == "your role cannot do this"
}

// TestRoleAccessMatrix runs every staff route against every built-in role and
// compares who gets in with testdata/access_matrix.txt, recorded before the
// roles became permission sets (T15). With the default roles nobody may gain
// or lose access to anything. To record a deliberate change, run with
// UPDATE_ACCESS_MATRIX=1 and explain it in the pull request.
func TestRoleAccessMatrix(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "matrix", "cloud")
	base := ts.URL + "/h/matrix/staff"
	admin := staffLogin(t, base, "admin", "owner-password")
	passwords := map[string]string{"admin": "owner-password"}
	for _, role := range accessRoles[1:] {
		admin.must("POST", "/api/v1/staff", map[string]any{"username": "m-" + role, "password": "first-" + role, "role": role})
		c := staffLogin(t, base, "m-"+role, "first-"+role)
		c.must("POST", "/api/v1/auth/password", map[string]string{"current": "first-" + role, "new": "matrix-" + role})
		passwords[role] = "matrix-" + role
	}
	user := func(role string) string {
		if role == "admin" {
			return "admin"
		}
		return "m-" + role
	}
	tokens := map[string]string{}
	login := func(role string) {
		tokens[role] = staffLogin(t, base, user(role), passwords[role]).token
	}
	for _, role := range accessRoles {
		login(role)
	}

	// Path values that match nothing, so a request that gets past the
	// check changes nothing that later requests depend on.
	fill := strings.NewReplacer("{ref}", "BK-NONE", "{id}", "999999", "{number}", "INV-NONE", "{date}", "2000-01-01",
		"{name}", "rooms", "{action}", "check-in", "{state}", "none", "{$}", "")
	public := map[string]bool{"GET /": true, "POST /api/v1/auth/login": true}
	// Routes that end the caller's own sessions are checked last.
	last := map[string]bool{"POST /api/v1/auth/sign-out-everywhere": true}
	routes := staffapi.Routes()
	sort.SliceStable(routes, func(i, j int) bool { return !last[routes[i]] && last[routes[j]] })

	var lines []string
	for _, route := range routes {
		if public[route] {
			continue
		}
		method, path, _ := strings.Cut(route, " ")
		var row []string
		for _, role := range accessRoles {
			res, body := send(t, method, base+fill.Replace(path), "", tokens[role], "", []byte(`{}`))
			if res.StatusCode == http.StatusUnauthorized { // a route above signed this user out
				login(role)
				res, body = send(t, method, base+fill.Replace(path), "", tokens[role], "", []byte(`{}`))
			}
			if res.StatusCode == http.StatusUnauthorized {
				t.Fatalf("%s: %s is signed out: %s", route, role, body)
			}
			mark := "+"
			if refused(res.StatusCode, body) {
				mark = "-"
			}
			row = append(row, mark+role)
		}
		lines = append(lines, route+"  "+strings.Join(row, " "))
	}
	sort.Strings(lines)
	got := strings.Join(lines, "\n") + "\n"
	if len(lines) < 120 {
		t.Fatalf("only %d routes; the route list looks wrong", len(lines))
	}

	file := filepath.Join("testdata", "access_matrix.txt")
	if os.Getenv("UPDATE_ACCESS_MATRIX") == "1" {
		os.MkdirAll("testdata", 0o755)
		if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("recorded %d routes", len(lines))
		return
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		wantLines := map[string]string{}
		for _, l := range strings.Split(strings.TrimSpace(string(want)), "\n") {
			r, _, _ := strings.Cut(l, "  ")
			wantLines[r] = l
		}
		for _, l := range lines {
			r, _, _ := strings.Cut(l, "  ")
			if w, ok := wantLines[r]; !ok {
				t.Errorf("new route not in the recorded matrix: %s", l)
			} else if w != l {
				t.Errorf("access changed:\n  was %s\n  now %s", w, l)
			}
			delete(wantLines, r)
		}
		for _, w := range wantLines {
			t.Errorf("route gone: %s", w)
		}
	}
}
