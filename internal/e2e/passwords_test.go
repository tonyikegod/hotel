package e2e

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// T130: the reset link at a hotel's own address leads to the platform's
// reset; the owner changes their own password in the dashboard; and for a
// hotel with no hotel computer, the owner sets a temporary password for any
// staff login, the admin's too.
func TestPasswordsFromTheDashboard(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "pwhotel", "cloud")
	signup(t, ts.URL, "pwedge", "edge")

	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := noFollow.Get(ts.URL + "/h/pwhotel/signup/reset?x=1")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if loc := res.Header.Get("Location"); res.StatusCode != http.StatusFound || loc != ts.URL+"/signup/reset?x=1" {
		t.Fatalf("reset at a hotel's address: %d %q", res.StatusCode, loc)
	}

	// The owner's own password.
	o := ownerLogin(t, ts.URL, "pwhotel")
	if code, _ := o.call("POST", "/owner/api/password", map[string]string{"current": "wrong-one", "new": "a-new-password-1"}); code != http.StatusBadRequest {
		t.Fatalf("a wrong current password: %d", code)
	}
	old := o.token
	o.token = o.must("POST", "/owner/api/password", map[string]string{"current": "owner-password", "new": "a-new-password-1"})["token"].(string)
	o.must("GET", "/owner/api/status", nil)
	if code, _ := (&client{t: t, base: ts.URL, token: old}).call("GET", "/owner/api/status", nil); code != http.StatusUnauthorized {
		t.Fatalf("the old session should end: %d", code)
	}
	(&client{t: t, base: ts.URL}).must("POST", "/owner/api/login", map[string]string{"email": "pwhotel@example.com", "password": "a-new-password-1"})

	// A temporary password for the hotel's admin.
	list := o.must("GET", "/owner/api/staff", nil)
	staff := list["staff"].([]any)
	if list["here"] != true || len(staff) == 0 {
		t.Fatalf("staff: %v", list)
	}
	admin := staff[0].(map[string]any)
	id := jsonID(admin)
	if code, _ := o.call("POST", "/owner/api/staff/"+id+"/password", map[string]string{"password": "temporary-1", "mine": "owner-password"}); code != http.StatusBadRequest {
		t.Fatalf("without the owner's own password: %d", code)
	}
	o.must("POST", "/owner/api/staff/"+id+"/password", map[string]string{"password": "temporary-1", "mine": "a-new-password-1"})
	in := (&client{t: t, base: ts.URL + "/h/pwhotel/staff"}).must("POST", "/api/v1/auth/login", map[string]string{"username": admin["username"].(string), "password": "temporary-1"})
	if st := in["staff"].(map[string]any); st["must_change_password"] != true {
		t.Fatalf("the temporary password should have to be changed: %v", st)
	}
	if audit := o.must("GET", "/owner/api/audit", nil); !strings.Contains(fmt.Sprint(audit), "staff_password_set") {
		t.Fatalf("the owner's change should be in the activity log: %v", audit)
	}

	// A hotel computer keeps its staff passwords at the hotel.
	e := ownerLogin(t, ts.URL, "pwedge")
	if l := e.must("GET", "/owner/api/staff", nil); l["here"] != false {
		t.Fatalf("edge hotel: %v", l)
	}
	if code, _ := e.call("POST", "/owner/api/staff/1/password", map[string]string{"password": "temporary-1", "mine": "owner-password"}); code != http.StatusBadRequest {
		t.Fatalf("edge hotel staff password: %d", code)
	}
}
