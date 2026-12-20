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

// T94: a staff change is checked against the changer's permissions as they
// are at that moment, and no other staff change can run between the check
// and the change.
func TestManageChecksFreshAndOneAtATime(t *testing.T) {
	ctx := context.Background()
	h := newTestHotel(t, &clock{time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)})
	owner := staffWith(t, h, "owner", "admin")
	desk := roleByCode(t, h, "frontdesk")
	withStaff := append(slices.Clone(desk.Perms), PermStaffManage)
	mgrRole, err := h.SaveRole(ctx, Role{Name: "Manager", Base: "frontdesk", Perms: withStaff})
	if err != nil {
		t.Fatal(err)
	}
	mgr := staffWith(t, h, "mgr", mgrRole.Code) // loaded now: holds staff.manage
	ran := false
	do := func() error { ran = true; return nil }

	// The owner takes "Manage staff" away. The manager's request, sent with
	// what they could do a moment ago, is refused and changes nothing.
	if _, err := h.SaveRole(ctx, Role{ID: mgrRole.ID, Perms: desk.Perms}); err != nil {
		t.Fatal(err)
	}
	if err := h.Manage(ctx, mgr, nil, do); CodeOf(err) != "not_allowed" || ran {
		t.Fatalf("after losing staff.manage: %v (ran %v)", err, ran)
	}
	if _, err := h.SaveRole(ctx, Role{ID: mgrRole.ID, Perms: withStaff}); err != nil {
		t.Fatal(err)
	}
	// Signed out everywhere (token version moved on): refused too.
	if err := h.SignOutEverywhere(ctx, mgr.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.Manage(ctx, mgr, nil, do); CodeOf(err) != "not_allowed" || ran {
		t.Fatalf("after sign-out: %v", err)
	}
	mgr, _ = h.GetStaff(ctx, mgr.ID)
	if err := h.Manage(ctx, mgr, nil, do); err != nil || !ran {
		t.Fatalf("allowed change: %v", err)
	}

	// While the manager's change is between its check and its save, the
	// owner's change waits for it to finish.
	inside, release, ownerDone := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	mgrDone := make(chan error, 1)
	go func() {
		mgrDone <- h.Manage(ctx, mgr, func(by Staff) error { return nil }, func() error { close(inside); <-release; return nil })
	}()
	<-inside
	go func() {
		ownerDone <- h.Manage(ctx, owner, nil, func() error {
			_, err := h.SaveRole(ctx, Role{ID: mgrRole.ID, Perms: desk.Perms})
			return err
		})
	}()
	select {
	case err := <-ownerDone:
		t.Fatalf("the owner's change ran in the middle of the manager's: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	close(release)
	if err := <-mgrDone; err != nil {
		t.Fatal(err)
	}
	if err := <-ownerDone; err != nil {
		t.Fatal(err)
	}
	if err := h.Manage(ctx, mgr, nil, do); CodeOf(err) != "not_allowed" {
		t.Fatalf("after the owner's change: %v", err)
	}
}

// T94: signing out, unlocking, clearing the PIN of, or deleting the role of
// someone more senior is for admins only.
func TestManagerCannotInterfereWithSeniorLogins(t *testing.T) {
	ctx := context.Background()
	h := newTestHotel(t, &clock{time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)})
	owner := staffWith(t, h, "owner", "admin")
	desk := roleByCode(t, h, "frontdesk")
	mgrRole, err := h.SaveRole(ctx, Role{Name: "Manager", Base: "frontdesk", Perms: append(slices.Clone(desk.Perms), PermStaffManage)})
	if err != nil {
		t.Fatal(err)
	}
	mgr := staffWith(t, h, "mgr", mgrRole.Code)
	clerk := staffWith(t, h, "clerk", "frontdesk")
	keeper := staffWith(t, h, "keeper", "store")
	storeLike, err := h.SaveRole(ctx, Role{Name: "Night store", Base: "store", Perms: []Perm{PermStockManage}})
	if err != nil {
		t.Fatal(err)
	}
	small, err := h.SaveRole(ctx, Role{Name: "Porter", Base: "frontdesk", Perms: []Perm{PermRoomsView}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		err  error
		want string
	}{
		{"sign out owner", h.CheckSenior(ctx, mgr, owner.ID, true), "not_allowed"},
		{"unlock storekeeper", h.CheckSenior(ctx, mgr, keeper.ID, true), "not_allowed"},
		{"clear owner's PIN", h.CheckSenior(ctx, mgr, owner.ID, false), "not_allowed"},
		{"clear own PIN", h.CheckSenior(ctx, mgr, mgr.ID, false), ""},
		{"sign self out", h.CheckSenior(ctx, mgr, mgr.ID, true), ""},
		{"sign out clerk", h.CheckSenior(ctx, mgr, clerk.ID, true), ""},
		{"delete own role", h.CheckRoleDelete(ctx, mgr, mgrRole.ID), "not_allowed"},
		{"delete stock role", h.CheckRoleDelete(ctx, mgr, storeLike.ID), "not_allowed"},
		{"delete small role", h.CheckRoleDelete(ctx, mgr, small.ID), ""},
		{"admin signs out owner", h.CheckSenior(ctx, owner, owner.ID, true), ""},
		{"admin deletes stock role", h.CheckRoleDelete(ctx, owner, storeLike.ID), ""},
	} {
		if got := CodeOf(c.err); (c.err == nil) != (c.want == "") || c.err != nil && got != c.want {
			t.Errorf("%s: want %q, got %v", c.name, c.want, c.err)
		}
	}
}
