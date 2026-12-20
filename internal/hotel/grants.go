package hotel

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// Giving out access (T93). A hotel can hand "Manage staff, roles and
// permissions" to someone who is not an admin, such as a manager. That
// person may then set up staff, but never give anyone, themselves included,
// more than they hold themselves. Without this, a manager could make their
// own login an admin, or reset the owner's password and sign in as them.
//
// The rules, checked on the hotel server for every request:
//
//   - A role, or one person's permissions, may only contain permissions the
//     person making the change holds. Only an admin can hand out the admin
//     role, because admin holds every permission.
//   - Nobody but an admin can change the login of someone who can do
//     something they can't: that would let them disable or take over a
//     more senior login.
//   - Nobody but an admin can change their own role or permissions.

// beyond is the error for a change that would give out access the person
// making it doesn't have. The staff API answers it with 403.
func beyond(msg string) error { return &Error{"not_allowed", msg} }

// covers says whether by holds every permission in want.
func covers(by Staff, want map[Perm]bool) bool {
	if by.BaseRole() == "admin" {
		return true
	}
	for p := range want {
		if !by.Can(p) {
			return false
		}
	}
	return true
}

// missing lists, in plain words, the permissions in want that by lacks.
func missing(by Staff, want map[Perm]bool) string {
	var out []string
	for _, p := range sortedPerms(want) {
		if !by.Can(p) {
			out = append(out, PermLabel(p))
		}
	}
	return strings.Join(out, "; ")
}

func beyondPerms(by Staff, want map[Perm]bool) error {
	if covers(by, want) {
		return nil
	}
	return beyond("you can only give staff the permissions you have yourself. Ask an admin to give: " + missing(by, want))
}

// rolePerms is what someone with role code can do.
func rolePerms(q queryer, code string) (map[Perm]bool, error) {
	var base, add, remove string
	err := q.QueryRow(`SELECT base, perms_add, perms_remove FROM roles WHERE code = ?`, code).Scan(&base, &add, &remove)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, invalid("role must be " + roleList)
	}
	if err != nil {
		return nil, err
	}
	if code == "admin" {
		base = "admin"
	}
	return effectivePerms(base, add, remove, "", ""), nil
}

// CheckNewStaff stops by from creating a login with a role that can do more
// than they can.
func (h *Hotel) CheckNewStaff(ctx context.Context, by Staff, role string) error {
	if role == "" {
		role = "frontdesk"
	}
	want, err := rolePerms(h.db, role)
	if err != nil {
		return err
	}
	return beyondPerms(by, want)
}

// CheckStaffChange stops by from changing target's login when target can do
// more than by, from giving target a role beyond by's own, and from changing
// their own role.
func (h *Hotel) CheckStaffChange(ctx context.Context, by Staff, targetID int64, role string) error {
	t, err := h.GetStaff(ctx, targetID)
	if err != nil {
		return err
	}
	if by.BaseRole() == "admin" {
		return nil
	}
	if t.ID == by.ID && role != t.Role {
		return beyond("you can't change your own role. Ask an admin")
	}
	if !covers(by, t.perms) {
		return beyond("only an admin can change " + t.Username + "'s login, because they can do things you can't")
	}
	want, err := rolePerms(h.db, role)
	if err != nil {
		return err
	}
	return beyondPerms(by, want)
}

// CheckStaffPerms stops by from giving one person (themselves included)
// permissions beyond by's own. perms nil means "back to their role's".
func (h *Hotel) CheckStaffPerms(ctx context.Context, by Staff, targetID int64, perms []Perm) error {
	t, err := h.GetStaff(ctx, targetID)
	if err != nil {
		return err
	}
	if by.BaseRole() == "admin" {
		return nil
	}
	if t.ID == by.ID {
		return beyond("you can't change your own permissions. Ask an admin")
	}
	if !covers(by, t.perms) {
		return beyond("only an admin can change " + t.Username + "'s permissions, because they can do things you can't")
	}
	want := effectivePerms(t.Base, t.roleAdd, t.roleRemove, "", "")
	if perms != nil {
		if want, err = permSet(perms); err != nil {
			return err
		}
	}
	return beyondPerms(by, want)
}

// CheckRoleChange stops by from making or changing a role so that it can do
// more than they can. Changing a role changes everyone who has it, so by
// must also hold everything the role could do before.
func (h *Hotel) CheckRoleChange(ctx context.Context, by Staff, r Role) error {
	if by.BaseRole() == "admin" {
		return nil
	}
	want, err := permSet(r.Perms)
	if err != nil {
		return err
	}
	if r.ID != 0 {
		var code string
		err := h.db.QueryRowContext(ctx, `SELECT code FROM roles WHERE id = ?`, r.ID).Scan(&code)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if by.Role == code {
			return beyond("you can't change your own role. Ask an admin")
		}
		old, err := rolePerms(h.db, code)
		if err != nil {
			return err
		}
		if !covers(by, old) {
			return beyond("only an admin can change this role, because it can do things you can't")
		}
	}
	return beyondPerms(by, want)
}

// Manage runs one staff, role or permission change for by (T94). Changes run
// one at a time, and by is read again from the database first, so a check
// can't pass on permissions that were taken away a moment earlier, or that
// another change is about to take away: check and change happen with no
// other staff change in between.
func (h *Hotel) Manage(ctx context.Context, by Staff, check func(by Staff) error, do func() error) error {
	h.grantMu.Lock()
	defer h.grantMu.Unlock()
	fresh, err := h.GetStaff(ctx, by.ID)
	if errors.Is(err, ErrNotFound) {
		return beyond("your login no longer exists")
	}
	if err != nil {
		return err
	}
	if !fresh.Active || !fresh.Can(PermStaffManage) {
		return beyond("you are no longer allowed to manage staff")
	}
	if fresh.TokenVersion != by.TokenVersion {
		return beyond("your login was signed out. Sign in again")
	}
	if check != nil {
		if err := check(fresh); err != nil {
			return err
		}
	}
	return do()
}

// CheckSenior stops by from signing out, unlocking or clearing the PIN of a
// login that can do something by can't. Signing out or unlocking your own
// login is allowed when allowSelf is set.
func (h *Hotel) CheckSenior(ctx context.Context, by Staff, targetID int64, allowSelf bool) error {
	t, err := h.GetStaff(ctx, targetID)
	if err != nil {
		return err
	}
	if by.BaseRole() == "admin" || (allowSelf && t.ID == by.ID) {
		return nil
	}
	if !covers(by, t.perms) {
		return beyond("only an admin can do this to " + t.Username + "'s login, because they can do things you can't")
	}
	return nil
}

// CheckRoleDelete stops by from deleting their own role, or a role that can
// do something by can't.
func (h *Hotel) CheckRoleDelete(ctx context.Context, by Staff, roleID int64) error {
	if by.BaseRole() == "admin" {
		return nil
	}
	var code string
	err := h.db.QueryRowContext(ctx, `SELECT code FROM roles WHERE id = ?`, roleID).Scan(&code)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if code == by.Role {
		return beyond("you can't delete your own role. Ask an admin")
	}
	perms, err := rolePerms(h.db, code)
	if err != nil {
		return err
	}
	if !covers(by, perms) {
		return beyond("only an admin can delete this role, because it can do things you can't")
	}
	return nil
}
