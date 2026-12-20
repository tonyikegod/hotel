package e2e

import (
	"net/http"
	"strings"
	"testing"
)

// T102 over the real staff API: a receptionist can't put a guest into a
// room that isn't clean, whatever the request says, without a manager's PIN.
func TestRoomNotReadyNeedsManager(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "ready", "cloud")
	base := ts.URL + "/h/ready/staff"
	admin := staffLogin(t, base, "admin", "owner-password")
	admin.must("POST", "/api/v1/auth/pin", map[string]string{"password": "owner-password", "pin": "4821"})
	rt := admin.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2000000})
	room := func(no string) any {
		id := admin.must("POST", "/api/v1/rooms", map[string]any{"number": no, "room_type_id": rt["id"], "active": true})["id"]
		return id
	}
	r1, r2 := room("101"), room("102")
	admin.must("POST", "/api/v1/staff", map[string]any{"username": "amaka", "password": "first-amaka", "role": "frontdesk"})
	desk := staffLogin(t, base, "amaka", "first-amaka")
	desk.must("POST", "/api/v1/auth/password", map[string]string{"current": "first-amaka", "new": "amaka-secret-1"})
	desk = staffLogin(t, base, "amaka", "amaka-secret-1")
	today := desk.must("GET", "/api/v1/me", nil)["today"].(string)
	admin.must("POST", "/api/v1/rooms/"+jsonText(r1)+"/housekeeping", map[string]any{"status": "dirty"})

	book := func(extra map[string]any) (int, map[string]any) {
		body := map[string]any{"room_id": r1, "check_in": today, "check_out": addDate(t, today, 1), "guest": map[string]any{"name": "Yemi", "phone": "08039990000"}}
		for k, v := range extra {
			body[k] = v
		}
		return desk.call("POST", "/api/v1/bookings", body)
	}
	want := func(what string, status int, out map[string]any, code string) {
		t.Helper()
		if status < 400 || out["code"] != code {
			t.Fatalf("%s: %d %v", what, status, out)
		}
	}
	s, out := book(map[string]any{"check_in_now": true})
	want("walk-in", s, out, "room_not_ready")
	s, out = book(map[string]any{"check_in_now": true, "override_reason": "guest is ill"})
	want("reason but no manager", s, out, "approval_required")
	s, out = book(map[string]any{"check_in_now": true, "override_reason": "guest is ill", "approval": map[string]string{"username": "admin", "pin": "0000"}})
	want("wrong PIN", s, out, "approval_refused")
	// Made-up fields that look like a manager's decision are refused.
	for _, f := range []string{"override", "Override", "even_if_not_clean"} {
		if s, out = book(map[string]any{"check_in_now": true, f: true}); s != http.StatusBadRequest {
			t.Fatalf("made-up %s: %d %v", f, s, out)
		}
	}

	s, b := book(map[string]any{"arrived": true})
	if s != http.StatusOK || b["status"] != "confirmed" || b["arrived_at"] == nil {
		t.Fatalf("waiting guest: %d %v", s, b)
	}
	ref := b["ref"].(string)
	s, out = desk.call("POST", "/api/v1/bookings/"+ref+"/check-in", map[string]any{})
	want("booked guest", s, out, "room_not_ready")
	ok := desk.must("POST", "/api/v1/bookings/"+ref+"/check-in", map[string]any{"override_reason": "guest is ill", "approval": map[string]string{"username": "admin", "pin": "4821"}})
	if ok["status"] != "checked_in" {
		t.Fatalf("with the manager's PIN: %v", ok)
	}
	// Moving the guest to another room that isn't clean is the same.
	admin.must("POST", "/api/v1/rooms/"+jsonText(r2)+"/housekeeping", map[string]any{"status": "cleaning"})
	s, out = desk.call("POST", "/api/v1/bookings/"+ref+"/change", map[string]any{"room_id": r2})
	want("room change", s, out, "room_not_ready")

	log := jsonText(admin.must("GET", "/api/v1/audit?q=room_override", nil))
	if !strings.Contains(log, "guest is ill") || !strings.Contains(log, ref) || !strings.Contains(log, "Approved by") || strings.Contains(log, "4821") {
		t.Fatalf("activity log: %s", log)
	}
}
