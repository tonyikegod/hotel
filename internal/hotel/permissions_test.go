package hotel

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

func staffWith(t *testing.T, h *Hotel, username, role string) Staff {
	t.Helper()
	id, err := h.CreateStaffNamed(context.Background(), username, "", "pass-"+username+"-123", role)
	if err != nil {
		t.Fatal(err)
	}
	s, err := h.GetStaff(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func roleByCode(t *testing.T, h *Hotel, code string) Role {
	t.Helper()
	roles, err := h.ListRoles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range roles {
		if r.Code == code {
			return r
		}
	}
	t.Fatalf("no role %s", code)
	return Role{}
}

// The six built-in roles start with their defaults; admin has everything.
func TestBuiltinRolesStartWithDefaults(t *testing.T) {
	h := newTestHotel(t, &clock{time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)})
	admin := staffWith(t, h, "ade", "admin")
	if len(admin.Perms) != len(Permissions) {
		t.Fatalf("admin has %d of %d permissions", len(admin.Perms), len(Permissions))
	}
	desk := staffWith(t, h, "funmi", "frontdesk")
	if !desk.Can(PermBookingManage) || !desk.Can(PermFolioPost) || desk.Can(PermFolioVoid) || desk.Can(PermReportView) || !desk.Can(PermAny) {
		t.Fatalf("front desk: %v", desk.Perms)
	}
	kitchen := staffWith(t, h, "chef", "kitchen")
	if !slices.Equal(kitchen.Perms, []Perm{PermKitchen, PermMaintReport, PermStockRequest}) {
		t.Fatalf("kitchen: %v", kitchen.Perms)
	}
	if desk.RoleName != "Front desk" || desk.Base != "frontdesk" || len(desk.Added) != 0 || len(desk.Removed) != 0 {
		t.Fatalf("front desk details: %+v", desk)
	}
}

// A hotel's own role, changes to a built-in role, and one person's own
// permissions all show up the next time the person is loaded.
func TestRolesAndPersonalPermissions(t *testing.T) {
	ctx := context.Background()
	h := newTestHotel(t, &clock{time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)})

	ade := staffWith(t, h, "ade", "admin")
	// Night auditor: front desk, plus voids and reports, minus new bookings.
	want := []Perm{}
	for p := range DefaultPerms("frontdesk") {
		if p != PermBookingManage {
			want = append(want, p)
		}
	}
	want = append(want, PermFolioVoid, PermReportView)
	night, err := h.SaveRole(ctx, Role{Name: "Night auditor", Base: "frontdesk", Perms: want})
	if err != nil {
		t.Fatal(err)
	}
	if night.Code != "night-auditor" || night.Builtin || !slices.Equal(night.Added, []Perm{PermFolioVoid, PermReportView}) ||
		!slices.Equal(night.Removed, []Perm{PermBookingManage}) {
		t.Fatalf("role %+v", night)
	}
	tunde := staffWith(t, h, "tunde", "night-auditor")
	if !tunde.Can(PermFolioVoid) || !tunde.Can(PermReportView) || tunde.Can(PermBookingManage) || !tunde.Can(PermDayClose) ||
		tunde.BaseRole() != "frontdesk" || tunde.RoleName != "Night auditor" {
		t.Fatalf("night auditor %+v", tunde)
	}

	// The same name twice, an unknown permission, or a role based on admin.
	if _, err := h.SaveRole(ctx, Role{Name: "night AUDITOR", Base: "frontdesk"}); CodeOf(err) != "invalid" {
		t.Fatalf("duplicate name: %v", err)
	}
	if _, err := h.SaveRole(ctx, Role{Name: "Odd", Base: "frontdesk", Perms: []Perm{"rooms.fly"}}); CodeOf(err) != "invalid" {
		t.Fatalf("unknown permission: %v", err)
	}
	if _, err := h.SaveRole(ctx, Role{Name: "Boss", Base: "admin"}); CodeOf(err) != "invalid" {
		t.Fatalf("based on admin: %v", err)
	}
	admin := roleByCode(t, h, "admin")
	if _, err := h.SaveRole(ctx, Role{ID: admin.ID, Perms: []Perm{PermKitchen}}); CodeOf(err) != "invalid" {
		t.Fatalf("changing admin: %v", err)
	}
	// A name whose code is taken, by a hotel role or a built-in one, gets
	// a code of its own.
	if r, err := h.SaveRole(ctx, Role{Name: "Night-Auditor 2", Base: "frontdesk"}); err != nil || r.Code != "night-auditor-2" {
		t.Fatalf("second night auditor role: %+v %v", r, err)
	}
	pos2, err := h.SaveRole(ctx, Role{Name: "POS", Base: "pos", Perms: []Perm{PermPOSSell}})
	if err != nil || pos2.Code != "pos-2" {
		t.Fatalf("code clash with a built-in role: %+v %v", pos2, err)
	}

	// The hotel takes "close the day" away from every front desk login.
	desk := roleByCode(t, h, "frontdesk")
	without := slices.DeleteFunc(slices.Clone(desk.Perms), func(p Perm) bool { return p == PermDayClose })
	if _, err := h.SaveRole(ctx, Role{ID: desk.ID, Name: "Renamed", Perms: without}); err != nil {
		t.Fatal(err)
	}
	funmi := staffWith(t, h, "funmi", "frontdesk")
	if funmi.Can(PermDayClose) || !funmi.Can(PermBookingManage) || funmi.RoleName != "Front desk" {
		t.Fatalf("changed built-in role: %+v", funmi)
	}

	// Funmi personally gets voids and loses check-ins.
	mine := append(slices.DeleteFunc(slices.Clone(funmi.Perms), func(p Perm) bool { return p == PermBookingManage }), PermFolioVoid)
	funmi, err = h.SetStaffPerms(ctx, funmi.ID, mine)
	if err != nil {
		t.Fatal(err)
	}
	if !funmi.Can(PermFolioVoid) || funmi.Can(PermBookingManage) || !slices.Equal(funmi.Added, []Perm{PermFolioVoid}) ||
		!slices.Equal(funmi.Removed, []Perm{PermBookingManage}) {
		t.Fatalf("personal permissions: %+v", funmi)
	}
	// A new role starts the person on that role's permissions.
	funmi.Role = "housekeeping"
	if err := h.UpdateStaff(ctx, funmi, ""); err != nil {
		t.Fatal(err)
	}
	if hk, _ := h.GetStaff(ctx, funmi.ID); hk.Can(PermFolioVoid) || len(hk.Added)+len(hk.Removed) != 0 {
		t.Fatalf("role change kept personal permissions: %+v", hk)
	}
	// Admins always have everything.
	if _, err := h.SetStaffPerms(ctx, ade.ID, nil); CodeOf(err) != "invalid" {
		t.Fatalf("personal permissions on an admin: %v", err)
	}
	if err := h.UpdateStaff(ctx, Staff{ID: ade.ID, Role: "no-such-role", Active: true}, ""); CodeOf(err) != "invalid" {
		t.Fatalf("unknown role: %v", err)
	}

	// A role in use can't be deleted; an unused one can; built-in never.
	if _, err := h.DeleteRole(ctx, night.ID); CodeOf(err) != "bad_state" {
		t.Fatalf("deleting a role in use: %v", err)
	}
	if _, err := h.DeleteRole(ctx, pos2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.DeleteRole(ctx, desk.ID); CodeOf(err) != "invalid" {
		t.Fatalf("deleting a built-in role: %v", err)
	}
}

// A permission stored by another release that this one doesn't know is
// ignored rather than breaking logins.
func TestUnknownStoredPermissionsAreIgnored(t *testing.T) {
	ctx := context.Background()
	h := newTestHotel(t, &clock{time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)})
	s := staffWith(t, h, "bola", "kitchen")
	if _, err := h.db.ExecContext(ctx, `UPDATE staff SET perms_add = 'future.thing pos.sell' WHERE id = ?`, s.ID); err != nil {
		t.Fatal(err)
	}
	s, err := h.GetStaff(ctx, s.ID)
	if err != nil || !s.Can(PermPOSSell) || s.Can("future.thing") {
		t.Fatalf("%+v %v", s, err)
	}
}

// Voids and discounts over the hotel's limits need a supervisor's PIN.
func TestSupervisorApproval(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	cashier := staffWith(t, h, "emeka", "frontdesk")
	boss := staffWith(t, h, "ngozi", "admin")
	clerk := staffWith(t, h, "sade", "frontdesk")

	// No limits: nothing needs approval.
	if by, err := h.CheckApproval(ctx, cashier, ApproveVoid, 1_000_000_00, nil); by != "" || err != nil {
		t.Fatalf("without limits: %q %v", by, err)
	}
	five, zero := int64(5_000_00), int64(0)
	if err := h.SetApprovalSettings(ctx, ApprovalSettings{VoidLimitKobo: &five, DiscountLimitKobo: &zero}); err != nil {
		t.Fatal(err)
	}
	if by, err := h.CheckApproval(ctx, cashier, ApproveVoid, 5_000_00, nil); by != "" || err != nil {
		t.Fatalf("at the limit: %q %v", by, err)
	}
	_, err := h.CheckApproval(ctx, cashier, ApproveVoid, 5_000_01, nil)
	if CodeOf(err) != "approval_required" || !strings.Contains(err.Error(), "₦5,000") {
		t.Fatalf("over the limit: %v", err)
	}
	if _, err := h.CheckApproval(ctx, cashier, ApproveDiscount, 1_00, nil); CodeOf(err) != "approval_required" {
		t.Fatalf("a ₦0 limit asks every time: %v", err)
	}
	// People who can approve don't need anyone else.
	if by, err := h.CheckApproval(ctx, boss, ApproveVoid, 50_000_00, nil); by != "" || err != nil {
		t.Fatalf("supervisor's own void: %q %v", by, err)
	}

	// PINs: only for people who can approve, behind their password.
	if err := h.SetPIN(ctx, clerk.ID, "pass-sade-123", "1234"); CodeOf(err) != "invalid" {
		t.Fatalf("PIN for someone who can't approve: %v", err)
	}
	if err := h.SetPIN(ctx, boss.ID, "wrong", "1234"); CodeOf(err) != "invalid" {
		t.Fatalf("PIN with a wrong password: %v", err)
	}
	if err := h.SetPIN(ctx, boss.ID, "pass-ngozi-123", "12ab"); CodeOf(err) != "invalid" {
		t.Fatalf("PIN with letters: %v", err)
	}
	if err := h.SetPIN(ctx, boss.ID, "pass-ngozi-123", "4821"); err != nil {
		t.Fatal(err)
	}
	if b, _ := h.GetStaff(ctx, boss.ID); !b.HasPIN {
		t.Fatal("PIN not recorded")
	}
	by, err := h.CheckApproval(ctx, cashier, ApproveVoid, 20_000_00, &Approval{Username: " Ngozi ", PIN: "4821"})
	if err != nil || by != "ngozi" {
		t.Fatalf("approved: %q %v", by, err)
	}
	for _, ap := range []Approval{{"ngozi", "0000"}, {"nobody", "4821"}, {"sade", "4821"}} {
		if _, err := h.CheckApproval(ctx, cashier, ApproveVoid, 20_000_00, &ap); CodeOf(err) != "approval_refused" {
			t.Fatalf("%+v: %v", ap, err)
		}
	}
	// Five wrong PINs in a row lock it, even against the right one.
	for i := 0; i < MaxPINFailures-1; i++ {
		h.CheckApproval(ctx, cashier, ApproveVoid, 20_000_00, &Approval{"ngozi", "9999"})
	}
	if _, err := h.CheckApproval(ctx, cashier, ApproveVoid, 20_000_00, &Approval{"ngozi", "4821"}); CodeOf(err) != "approval_refused" ||
		!strings.Contains(err.Error(), "locked") {
		t.Fatalf("after 5 wrong PINs: %v", err)
	}
	c.advance(PINLockFor + time.Minute)
	if by, err := h.CheckApproval(ctx, cashier, ApproveVoid, 20_000_00, &Approval{"ngozi", "4821"}); err != nil || by != "ngozi" {
		t.Fatalf("after the lock: %q %v", by, err)
	}
	// A cleared PIN approves nothing.
	if err := h.ClearPIN(ctx, boss.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.CheckApproval(ctx, cashier, ApproveVoid, 20_000_00, &Approval{"ngozi", "4821"}); CodeOf(err) != "approval_refused" {
		t.Fatalf("cleared PIN: %v", err)
	}
	// Limits can be switched off again.
	if err := h.SetApprovalSettings(ctx, ApprovalSettings{}); err != nil {
		t.Fatal(err)
	}
	if by, err := h.CheckApproval(ctx, cashier, ApproveVoid, 20_000_00, nil); by != "" || err != nil {
		t.Fatalf("limits off: %q %v", by, err)
	}
}

// Supervisor PINs are secrets (rule 5): never in the API, never copied to the VPS.
func TestPINsStaySecret(t *testing.T) {
	ctx := context.Background()
	h := newTestHotel(t, &clock{time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)})
	boss := staffWith(t, h, "ngozi", "admin")
	if err := h.SetPIN(ctx, boss.ID, "pass-ngozi-123", "4821"); err != nil {
		t.Fatal(err)
	}
	var hash string
	h.db.QueryRowContext(ctx, `SELECT pin_hash FROM staff WHERE id = ?`, boss.ID).Scan(&hash)
	list, _ := h.ListStaff(ctx)
	out, _ := json.Marshal(list)
	if hash == "" || strings.Contains(string(out), hash) || strings.Contains(string(out), "pin_hash") || strings.Contains(string(out), "4821") {
		t.Fatalf("staff JSON shows the PIN: %s", out)
	}
	for table, cols := range replicated {
		for _, c := range cols {
			if strings.Contains(c, "pin") || table == "staff" || table == "roles" {
				t.Fatalf("%s.%s is copied to the VPS", table, c)
			}
		}
	}
}
