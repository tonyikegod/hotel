package hotel

import (
	"context"
	"slices"
	"testing"
	"time"
)

// T93: a manager who was given "Manage staff" can set staff up, but can't
// give anyone, themselves included, more than they hold.
func TestManagerCannotGiveMoreThanTheyHave(t *testing.T) {
	ctx := context.Background()
	h := newTestHotel(t, &clock{time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)})
	owner := staffWith(t, h, "owner", "admin")

	// Manager: front desk plus "Manage staff", nothing else.
	desk := roleByCode(t, h, "frontdesk")
	mgrRole, err := h.SaveRole(ctx, Role{Name: "Manager", Base: "frontdesk", Perms: append(slices.Clone(desk.Perms), PermStaffManage)})
	if err != nil {
		t.Fatal(err)
	}
	mgr := staffWith(t, h, "mgr", mgrRole.Code)
	clerk := staffWith(t, h, "clerk", "frontdesk")
	keeper := staffWith(t, h, "keeper", "store")

	notAllowed := func(name string, err error) {
		t.Helper()
		if CodeOf(err) != "not_allowed" {
			t.Fatalf("%s: want not_allowed, got %v", name, err)
		}
	}
	ok := func(name string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}

	// New logins: front desk yes; admin, store (stock.manage) no.
	ok("new front desk", h.CheckNewStaff(ctx, mgr, "frontdesk"))
	notAllowed("new admin", h.CheckNewStaff(ctx, mgr, "admin"))
	notAllowed("new storekeeper", h.CheckNewStaff(ctx, mgr, "store"))

	// Their own login: no promotion to admin, no extra permissions.
	notAllowed("self to admin", h.CheckStaffChange(ctx, mgr, mgr.ID, "admin"))
	ok("own name only", h.CheckStaffChange(ctx, mgr, mgr.ID, mgr.Role))
	notAllowed("own permissions", h.CheckStaffPerms(ctx, mgr, mgr.ID, append(slices.Clone(mgr.Perms), PermFolioVoid)))

	// A more senior login (the owner's) can't be disabled or reset.
	notAllowed("change the owner", h.CheckStaffChange(ctx, mgr, owner.ID, "admin"))
	notAllowed("demote the owner", h.CheckStaffChange(ctx, mgr, owner.ID, "frontdesk"))
	// Nor a login that does things the manager can't (the storekeeper).
	notAllowed("change the storekeeper", h.CheckStaffChange(ctx, mgr, keeper.ID, "frontdesk"))

	// A clerk: fine within the manager's own permissions, not beyond.
	ok("clerk stays front desk", h.CheckStaffChange(ctx, mgr, clerk.ID, "frontdesk"))
	notAllowed("clerk to admin", h.CheckStaffChange(ctx, mgr, clerk.ID, "admin"))
	notAllowed("clerk gets voids", h.CheckStaffPerms(ctx, mgr, clerk.ID, append(slices.Clone(clerk.Perms), PermFolioVoid)))
	ok("clerk loses day close", h.CheckStaffPerms(ctx, mgr, clerk.ID,
		slices.DeleteFunc(slices.Clone(clerk.Perms), func(p Perm) bool { return p == PermDayClose })))
	ok("clerk back to role", h.CheckStaffPerms(ctx, mgr, clerk.ID, nil))

	// Roles: not their own, not with more than they hold, not one that
	// already holds more (store).
	notAllowed("own role", h.CheckRoleChange(ctx, mgr, Role{ID: mgrRole.ID, Perms: append(slices.Clone(mgrRole.Perms), PermBackup)}))
	notAllowed("role with backups", h.CheckRoleChange(ctx, mgr, Role{Name: "Night", Base: "frontdesk", Perms: []Perm{PermBackup}}))
	store := roleByCode(t, h, "store")
	notAllowed("store role", h.CheckRoleChange(ctx, mgr, Role{ID: store.ID, Perms: nil}))
	ok("smaller role", h.CheckRoleChange(ctx, mgr, Role{Name: "Porter", Base: "frontdesk", Perms: []Perm{PermRoomsView}}))
	ok("front desk role trimmed", h.CheckRoleChange(ctx, mgr, Role{ID: desk.ID, Perms: []Perm{PermRoomsView, PermDeskToday}}))

	// An admin may do all of it.
	ok("admin makes admin", h.CheckNewStaff(ctx, owner, "admin"))
	ok("admin promotes", h.CheckStaffChange(ctx, owner, mgr.ID, "admin"))
	ok("admin grants", h.CheckStaffPerms(ctx, owner, clerk.ID, []Perm{PermBackup}))
	ok("admin edits role", h.CheckRoleChange(ctx, owner, Role{ID: store.ID, Perms: []Perm{PermBackup}}))
}
