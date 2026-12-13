package e2e

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hms/internal/edge"
)

func TestStaffPasswordsAndSessions(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv, err := edge.New(ctx, edge.Config{DataDir: t.TempDir(), AdminPassword: "admin-password"})
	if err != nil {
		t.Fatal(err)
	}
	srv.Start(ctx)
	web := httptest.NewServer(srv)
	defer web.Close()
	defer srv.Close()

	login := func(user, pass string) (*client, int, map[string]any) {
		c := &client{t: t, base: web.URL}
		status, out := c.call("POST", "/api/v1/auth/login", map[string]string{"username": user, "password": pass})
		if tok, ok := out["token"].(string); ok {
			c.token = tok
		}
		return c, status, out
	}
	works := func(c *client, path string) int {
		status, _ := c.call("GET", path, nil)
		return status
	}
	admin, _, _ := login("admin", "admin-password")
	amaka := admin.must("POST", "/api/v1/staff", map[string]any{"username": "amaka", "password": "first-password", "role": "frontdesk"})
	id := jsonID(amaka)

	// Two devices; changing the password on one signs the other out.
	phone, _, _ := login("amaka", "first-password")
	desk, _, _ := login("amaka", "first-password")
	if status, out := desk.call("POST", "/api/v1/auth/password", map[string]string{"current": "nope", "new": "second-password"}); status != http.StatusBadRequest {
		t.Fatalf("wrong current password: %d %v", status, out)
	}
	out := desk.must("POST", "/api/v1/auth/password", map[string]string{"current": "first-password", "new": "second-password"})
	desk.token = out["token"].(string)
	if works(phone, "/api/v1/today") != http.StatusUnauthorized || works(desk, "/api/v1/today") != http.StatusOK {
		t.Fatal("password change: the other device should be signed out and this one kept")
	}

	// An admin reset signs her out and makes her choose a new password
	// before she can do anything else.
	admin.must("POST", "/api/v1/staff/"+id, map[string]any{"full_name": "Amaka", "role": "frontdesk", "active": true, "password": "temp-password"})
	if works(desk, "/api/v1/today") != http.StatusUnauthorized {
		t.Fatal("admin reset did not end the session")
	}
	desk, status, out := login("amaka", "temp-password")
	if status != http.StatusOK || out["staff"].(map[string]any)["must_change_password"] != true {
		t.Fatalf("login after reset: %d %v", status, out)
	}
	if status, out := desk.call("GET", "/api/v1/today", nil); status != http.StatusForbidden || out["code"] != "password_change_required" {
		t.Fatalf("work before choosing a password: %d %v", status, out)
	}
	if works(desk, "/api/v1/me") != http.StatusOK {
		t.Fatal("/me must work before the password is changed")
	}
	out = desk.must("POST", "/api/v1/auth/password", map[string]string{"current": "temp-password", "new": "amakas-own-pass"})
	desk.token = out["token"].(string)
	if works(desk, "/api/v1/today") != http.StatusOK {
		t.Fatal("after choosing her own password she should be able to work")
	}

	// Five wrong passwords lock the login; an admin can unlock it.
	for i := 1; i <= 5; i++ {
		_, status, out := login("amaka", "guess")
		if status != http.StatusUnauthorized || (i == 5) != (out["code"] == "locked") {
			t.Fatalf("wrong password %d: %d %v", i, status, out)
		}
	}
	if _, status, out := login("amaka", "amakas-own-pass"); status != http.StatusUnauthorized || out["code"] != "locked" ||
		!strings.Contains(out["error"].(string), "ask an admin") {
		t.Fatalf("right password while locked: %d %v", status, out)
	}
	if status, _ := desk.call("POST", "/api/v1/staff/"+id+"/unlock", nil); status != http.StatusForbidden {
		t.Fatal("front desk unlocked a login")
	}
	admin.must("POST", "/api/v1/staff/"+id+"/unlock", nil)
	desk, status, _ = login("amaka", "amakas-own-pass")
	if status != http.StatusOK {
		t.Fatalf("login after unlock: %d", status)
	}

	// "Sign out everywhere", by the person or by an admin.
	desk.must("POST", "/api/v1/auth/sign-out-everywhere", nil)
	if works(desk, "/api/v1/today") != http.StatusUnauthorized {
		t.Fatal("sign out everywhere kept the session")
	}
	desk, _, _ = login("amaka", "amakas-own-pass")
	admin.must("POST", "/api/v1/staff/"+id+"/sign-out", nil)
	if works(desk, "/api/v1/today") != http.StatusUnauthorized {
		t.Fatal("admin sign-out kept the session")
	}

	// Every step is in the activity log; no password is.
	_, raw := admin.call("GET", "/api/v1/audit", nil)
	txt := jsonText(raw)
	for _, want := range []string{"password_changed", "login_locked", "login_unlocked", "signed_out_everywhere", "password reset"} {
		if !strings.Contains(txt, want) {
			t.Errorf("activity log is missing %q", want)
		}
	}
	for _, secret := range []string{"temp-password", "amakas-own-pass", "second-password"} {
		if strings.Contains(txt, secret) {
			t.Errorf("activity log contains a password")
		}
	}
	// The staff list shows the state, never the hash or token version.
	_, list := admin.call("GET", "/api/v1/staff", nil)
	if lt := jsonText(list); strings.Contains(lt, "pbkdf2") || strings.Contains(lt, "token_version") || !strings.Contains(lt, "must_change_password") {
		t.Fatalf("staff list: %s", lt)
	}
}
