package e2e

import (
	"net/http"
	"strings"
	"testing"
)

// A hotel makes its own role, gives one person extra permissions, and asks
// for a supervisor's PIN on big voids, all through the staff API (T15).
func TestCustomRolesAndSupervisorApproval(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "perms", "cloud")
	base := ts.URL + "/h/perms/staff"
	admin := staffLogin(t, base, "admin", "owner-password")

	rt := admin.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000})
	room := admin.must("POST", "/api/v1/rooms", map[string]any{"number": "101", "room_type_id": rt["id"], "active": true})
	today := admin.must("GET", "/api/v1/me", nil)["today"].(string)
	b := admin.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": today, "check_out": addDate(t, today, 1),
		"check_in_now": true, "guest": map[string]any{"name": "Kemi Ade", "phone": "08031112222"}})
	ref := b["ref"].(string)
	lineID := func(desc string, kobo int) any {
		f := admin.must("POST", "/api/v1/bookings/"+ref+"/folio", map[string]any{"kind": "charge", "description": desc, "amount_kobo": kobo})
		lines := f["lines"].([]any)
		return lines[len(lines)-1].(map[string]any)["id"]
	}
	laundry, minibar := lineID("Laundry", 1000000), lineID("Minibar", 200000)

	// Night auditor: the front desk's permissions plus voids, minus new bookings.
	defaults := admin.must("GET", "/api/v1/permissions", nil)["defaults"].(map[string]any)["frontdesk"].([]any)
	perms := []any{"folio.void"}
	for _, p := range defaults {
		if p != "booking.manage" {
			perms = append(perms, p)
		}
	}
	role := admin.must("POST", "/api/v1/roles", map[string]any{"name": "Night auditor", "base": "frontdesk", "perms": perms})
	if role["code"] != "night-auditor" {
		t.Fatalf("role %v", role)
	}
	staff := admin.must("POST", "/api/v1/staff", map[string]any{"username": "tunde", "password": "first-tunde", "role": "night-auditor"})
	tunde := staffLogin(t, base, "tunde", "first-tunde")
	tunde.must("POST", "/api/v1/auth/password", map[string]string{"current": "first-tunde", "new": "tunde-secret-1"})
	tunde = staffLogin(t, base, "tunde", "tunde-secret-1")
	me := tunde.must("GET", "/api/v1/me", nil)["staff"].(map[string]any)
	if me["base"] != "frontdesk" || me["role_name"] != "Night auditor" || !strings.Contains(jsonText(me["perms"]), "folio.void") {
		t.Fatalf("me %v", me)
	}
	status, out := tunde.call("POST", "/api/v1/bookings", map[string]any{})
	if status != http.StatusForbidden || out["code"] != "no_permission" || out["permission"] != "booking.manage" {
		t.Fatalf("taken-away permission: %d %v", status, out)
	}

	// Voids over ₦5,000 need a supervisor; the owner sets a PIN.
	admin.must("POST", "/api/v1/settings/approvals", map[string]any{"void_limit_kobo": 500000, "discount_limit_kobo": nil})
	admin.must("POST", "/api/v1/auth/pin", map[string]string{"password": "owner-password", "pin": "4821"})
	voidURL := func(id any) string { return "/api/v1/bookings/" + ref + "/folio/" + jsonText(id) + "/void" }
	status, out = tunde.call("POST", voidURL(laundry), map[string]any{"reason": "charged twice"})
	if status != http.StatusForbidden || out["code"] != "approval_required" || !strings.Contains(out["error"].(string), "₦5,000") {
		t.Fatalf("void over the limit: %d %v", status, out)
	}
	status, out = tunde.call("POST", voidURL(laundry), map[string]any{"reason": "charged twice", "approval": map[string]string{"username": "admin", "pin": "1111"}})
	if status != http.StatusForbidden || out["code"] != "approval_refused" {
		t.Fatalf("wrong PIN: %d %v", status, out)
	}
	tunde.must("POST", voidURL(laundry), map[string]any{"reason": "charged twice", "approval": map[string]string{"username": "admin", "pin": "4821"}})
	tunde.must("POST", voidURL(minibar), map[string]any{"reason": "not ours"}) // ₦2,000: under the limit
	audit := jsonText(admin.mustList(t, "GET", "/api/v1/audit", nil))
	if !strings.Contains(audit, "charged twice (approved by") || strings.Contains(audit, "4821") {
		t.Fatalf("audit log: %.400s", audit)
	}

	// Taking voids away from Tunde alone.
	id := jsonText(staff["id"])
	admin.must("POST", "/api/v1/staff/"+id+"/permissions", map[string]any{"perms": defaults})
	extra := lineID("Room service", 100000)
	if status, out := tunde.call("POST", voidURL(extra), map[string]any{"reason": "x"}); status != http.StatusForbidden || out["code"] != "no_permission" {
		t.Fatalf("void after it was taken away: %d %v", status, out)
	}
	// A role in use can't be deleted.
	if status, out := admin.call("DELETE", "/api/v1/roles/"+jsonText(role["id"]), nil); status != http.StatusConflict {
		t.Fatalf("deleting a role in use: %d %v", status, out)
	}
}
