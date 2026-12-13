package hotel

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestLoginLockout(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)} // 10:00 in Lagos
	h := newTestHotel(t, c)
	h.CreateStaff(ctx, "admin", "admin-password", "admin")
	id, _ := h.CreateStaff(ctx, "amaka", "right-password", "frontdesk")

	// Four wrong passwords, then the right one: the count starts again.
	for i := 0; i < MaxFailedLogins-1; i++ {
		if _, err := h.CheckStaff(ctx, "amaka", "guess"); CodeOf(err) != "invalid" {
			t.Fatalf("wrong password %d: %v", i+1, err)
		}
	}
	if _, err := h.CheckStaff(ctx, "AMAKA ", "right-password"); err != nil {
		t.Fatalf("right password after 4 wrong ones: %v", err)
	}
	for i := 0; i < MaxFailedLogins-1; i++ {
		h.CheckStaff(ctx, "amaka", "guess")
	}
	if _, err := h.CheckStaff(ctx, "amaka", "right-password"); err != nil {
		t.Fatalf("the count did not start again after a good login: %v", err)
	}

	// Five wrong in a row lock the login, even for the right password.
	for i := 0; i < MaxFailedLogins-1; i++ {
		h.CheckStaff(ctx, "amaka", "guess")
	}
	_, err := h.CheckStaff(ctx, "amaka", "guess")
	if CodeOf(err) != "locked" || !strings.Contains(err.Error(), "after 10:15") {
		t.Fatalf("fifth wrong password: %v", err)
	}
	if _, err := h.CheckStaff(ctx, "amaka", "right-password"); CodeOf(err) != "locked" {
		t.Fatalf("right password while locked: %v", err)
	}
	if st, _ := h.GetStaff(ctx, id); st.LockedUntil != "2026-12-12T09:15:00Z" {
		t.Fatalf("staff list should show the lock: %+v", st)
	}
	if a, _ := h.ListAudit(ctx, 5); len(a) == 0 || a[0].Action != "login_locked" || a[0].Subject != "amaka" {
		t.Fatalf("lock not in the activity log: %+v", a)
	}

	// The lock runs out by itself...
	c.advance(LockFor)
	if _, err := h.CheckStaff(ctx, "amaka", "right-password"); err != nil {
		t.Fatalf("after the lock ran out: %v", err)
	}
	// ...or an admin unlocks it.
	for i := 0; i < MaxFailedLogins; i++ {
		h.CheckStaff(ctx, "amaka", "guess")
	}
	if err := h.UnlockStaff(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := h.CheckStaff(ctx, "amaka", "right-password"); err != nil {
		t.Fatalf("after unlock: %v", err)
	}
	if err := h.UnlockStaff(ctx, 999); err != ErrNotFound {
		t.Fatalf("unlock unknown staff: %v", err)
	}

	// Unknown and disabled logins give the same answer and are never locked.
	if _, err := h.CheckStaff(ctx, "nobody", "x"); err == nil || err.Error() != "wrong username or password" {
		t.Fatalf("unknown user: %v", err)
	}
	if err := h.UpdateStaff(ctx, Staff{ID: id, Role: "frontdesk", Active: false}, ""); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < MaxFailedLogins+1; i++ {
		if _, err := h.CheckStaff(ctx, "amaka", "right-password"); err == nil || CodeOf(err) == "locked" {
			t.Fatalf("disabled login %d: %v", i, err)
		}
	}
}

func TestPasswordChanges(t *testing.T) {
	ctx := context.Background()
	h := newTestHotel(t, &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)})
	admin, _ := h.CreateStaff(ctx, "admin", "admin-password", "admin")
	id, _ := h.CreateStaff(ctx, "joy", "first-password", "housekeeping")
	st, _ := h.GetStaff(ctx, id)
	if st.MustChangePassword || st.TokenVersion != 0 {
		t.Fatalf("new staff: %+v", st)
	}

	// Changing your own password checks the old one and the new one.
	for _, c := range []struct{ cur, next, want string }{
		{"wrong-password", "second-password", "current password is wrong"},
		{"first-password", "first-password", "different"},
		{"first-password", "short", "at least 8"},
	} {
		if _, err := h.ChangeOwnPassword(ctx, id, c.cur, c.next); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("change %q -> %q: %v", c.cur, c.next, err)
		}
	}
	st, err := h.ChangeOwnPassword(ctx, id, "first-password", "second-password")
	if err != nil || st.TokenVersion != 1 {
		t.Fatalf("change: %v %+v", err, st)
	}
	if _, err := h.CheckStaff(ctx, "joy", "first-password"); err == nil {
		t.Fatal("old password still works")
	}

	// An admin reset is temporary: it must be changed, and old sessions end.
	if err := h.UpdateStaff(ctx, Staff{ID: id, FullName: "Joy Okon", Role: "housekeeping", Active: true}, "temp-password"); err != nil {
		t.Fatal(err)
	}
	st, _ = h.GetStaff(ctx, id)
	if !st.MustChangePassword || st.TokenVersion != 2 {
		t.Fatalf("after admin reset: %+v", st)
	}
	// Editing the name or role alone ends no session.
	h.UpdateStaff(ctx, Staff{ID: id, FullName: "Joy O.", Role: "housekeeping", Active: true}, "")
	if st, _ = h.GetStaff(ctx, id); st.TokenVersion != 2 || !st.MustChangePassword {
		t.Fatalf("after a name change: %+v", st)
	}
	st, err = h.ChangeOwnPassword(ctx, id, "temp-password", "joys-own-password")
	if err != nil || st.MustChangePassword || st.TokenVersion != 3 {
		t.Fatalf("after choosing her own: %v %+v", err, st)
	}

	// Disabling a login and "sign out everywhere" both end sessions.
	h.UpdateStaff(ctx, Staff{ID: id, FullName: "Joy O.", Role: "housekeeping", Active: false}, "")
	if st, _ = h.GetStaff(ctx, id); st.TokenVersion != 4 {
		t.Fatalf("after disabling: %+v", st)
	}
	h.SignOutEverywhere(ctx, admin)
	if st, _ = h.GetStaff(ctx, admin); st.TokenVersion != 1 {
		t.Fatalf("after sign out everywhere: %+v", st)
	}
	if err := h.RequirePasswordChange(ctx, admin); err != nil {
		t.Fatal(err)
	}
	if st, _ = h.GetStaff(ctx, admin); !st.MustChangePassword {
		t.Fatalf("forced change not set: %+v", st)
	}
}
