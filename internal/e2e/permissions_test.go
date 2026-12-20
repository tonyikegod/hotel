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

// T93: a manager who may manage staff can't make their own login an admin,
// add permissions to themselves, create an admin, or take over the owner's
// login, through the API. Before the fix each of these calls succeeded.
func TestManagerCannotEscalateThroughAPI(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "grants", "cloud")
	base := ts.URL + "/h/grants/staff"
	admin := staffLogin(t, base, "admin", "owner-password")

	defaults := admin.must("GET", "/api/v1/permissions", nil)["defaults"].(map[string]any)["frontdesk"].([]any)
	role := admin.must("POST", "/api/v1/roles", map[string]any{"name": "Manager", "base": "frontdesk", "perms": append(defaults, "staff.manage")})
	m := admin.must("POST", "/api/v1/staff", map[string]any{"username": "manager", "password": "first-manager", "role": role["code"]})
	mgr := staffLogin(t, base, "manager", "first-manager")
	mgr.must("POST", "/api/v1/auth/password", map[string]string{"current": "first-manager", "new": "manager-secret-1"})
	mgr = staffLogin(t, base, "manager", "manager-secret-1")
	self := "/api/v1/staff/" + jsonText(m["id"])

	var ownerID string
	for _, s := range admin.mustList(t, "GET", "/api/v1/staff", nil) {
		if s.(map[string]any)["username"] == "admin" {
			ownerID = jsonText(s.(map[string]any)["id"])
		}
	}
	refused := func(name, method, path string, body any) {
		t.Helper()
		if status, out := mgr.call(method, path, body); status != http.StatusForbidden || out["code"] != "not_allowed" {
			t.Fatalf("%s: %d %v", name, status, out)
		}
	}
	refused("make self admin", "POST", self, map[string]any{"full_name": "Manager", "role": "admin", "active": true})
	refused("add own permissions", "POST", self+"/permissions", map[string]any{"perms": append(defaults, "staff.manage", "backup.manage")})
	refused("create an admin", "POST", "/api/v1/staff", map[string]any{"username": "boss2", "password": "boss2-password", "role": "admin"})
	refused("reset the owner's password", "POST", "/api/v1/staff/"+ownerID, map[string]any{"full_name": "Owner", "role": "admin", "active": true, "password": "taken-over-1"})
	refused("give own role backups", "POST", "/api/v1/roles", map[string]any{"id": role["id"], "perms": append(defaults, "staff.manage", "backup.manage")})

	// Within their own permissions it still works.
	clerk := mgr.must("POST", "/api/v1/staff", map[string]any{"username": "clerk", "password": "clerk-password", "role": "frontdesk"})
	mgr.must("POST", "/api/v1/staff/"+jsonText(clerk["id"]), map[string]any{"full_name": "Clerk One", "role": "frontdesk", "active": true})

	// The owner still signs in with their own password, and no admin was added.
	staffLogin(t, base, "admin", "owner-password")
	if me := mgr.must("GET", "/api/v1/me", nil)["staff"].(map[string]any); me["role"] == "admin" || strings.Contains(jsonText(me["perms"]), "backup.manage") {
		t.Fatalf("manager after attempts: %v", me)
	}
}

// T94: through the API, a manager can't sign out, unlock or clear the PIN of
// the owner, or delete a role that can do more than they can; each refusal
// is in the activity log. The front desk gets no hotel takings on /today.
func TestManagerCannotInterfereThroughAPI(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "senior", "cloud")
	base := ts.URL + "/h/senior/staff"
	admin := staffLogin(t, base, "admin", "owner-password")
	defaults := admin.must("GET", "/api/v1/permissions", nil)["defaults"].(map[string]any)["frontdesk"].([]any)
	role := admin.must("POST", "/api/v1/roles", map[string]any{"name": "Manager", "base": "frontdesk", "perms": append(defaults, "staff.manage")})
	stock := admin.must("POST", "/api/v1/roles", map[string]any{"name": "Night store", "base": "store", "perms": []any{"stock.manage"}})
	admin.must("POST", "/api/v1/staff", map[string]any{"username": "manager", "password": "first-manager", "role": role["code"]})
	mgr := staffLogin(t, base, "manager", "first-manager")
	mgr.must("POST", "/api/v1/auth/password", map[string]string{"current": "first-manager", "new": "manager-secret-1"})
	mgr = staffLogin(t, base, "manager", "manager-secret-1")
	var ownerID string
	for _, s := range admin.mustList(t, "GET", "/api/v1/staff", nil) {
		if s.(map[string]any)["username"] == "admin" {
			ownerID = jsonText(s.(map[string]any)["id"])
		}
	}
	for _, c := range [][2]string{{"POST", "/api/v1/staff/" + ownerID + "/sign-out"}, {"POST", "/api/v1/staff/" + ownerID + "/unlock"},
		{"POST", "/api/v1/staff/" + ownerID + "/clear-pin"}, {"DELETE", "/api/v1/roles/" + jsonText(stock["id"])}} {
		if status, out := mgr.call(c[0], c[1], nil); status != http.StatusForbidden || out["code"] != "not_allowed" {
			t.Errorf("%s %s: %d %v", c[0], c[1], status, out)
		}
	}
	admin.must("GET", "/api/v1/me", nil) // the owner was not signed out
	audit := jsonText(admin.mustList(t, "GET", "/api/v1/audit", nil))
	if n := strings.Count(audit, "staff_change_refused"); n != 4 {
		t.Errorf("refusals in the activity log: %d, want 4", n)
	}

	// Hotel takings are for report.view: the owner has them, the manager
	// (front desk permissions) gets no such field at all.
	if day := admin.must("GET", "/api/v1/today", nil); day["payments_today_kobo"] == nil {
		t.Errorf("admin lost today's takings")
	}
	if day := mgr.must("GET", "/api/v1/today", nil); day["payments_today_kobo"] != nil || day["pos_sales_today_kobo"] != nil {
		t.Errorf("front desk sees takings: %v %v", day["payments_today_kobo"], day["pos_sales_today_kobo"])
	}
}
