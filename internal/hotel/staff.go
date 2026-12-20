package hotel

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"time"

	"hms/internal/auth"
)

// Login protection.
const (
	MaxFailedLogins = 5
	LockFor         = 15 * time.Minute
)

// Roles: the six built-in ones (BuiltinRoles) and any the hotel makes; see
// permissions.go for what each can do.
//   - admin: everything, including setup, staff and voiding bill lines
//   - frontdesk: bookings, bills, room board, bar/restaurant sales
//   - housekeeping: room board and cleaning status only
//   - pos: bar/restaurant cashier (sales, charge to room, kitchen screen)
//   - kitchen: kitchen screen only
//   - store: stock receiving, issuing and counts
const roleList = "admin, frontdesk, housekeeping, pos, kitchen, store or one of the hotel's own roles"

// Staff is a login on the hotel's system.
type Staff struct {
	ID                 int64  `json:"id"`
	Username           string `json:"username"`
	FullName           string `json:"full_name"`
	Role               string `json:"role"`
	Active             bool   `json:"active"`
	MustChangePassword bool   `json:"must_change_password"`
	LockedUntil        string `json:"locked_until,omitempty"` // UTC; only while locked
	// TokenVersion is carried in login tokens; a token with an older
	// version is refused. Never sent to the browser.
	TokenVersion int64 `json:"-"`

	// Permissions (permissions.go), worked out from the database each
	// time the person is loaded.
	Base     string `json:"base"`      // the built-in role their role is based on
	RoleName string `json:"role_name"` // the role's name as the hotel sees it
	Perms    []Perm `json:"perms"`     // everything they can do
	Added    []Perm `json:"added"`     // given to this person on top of their role
	Removed  []Perm `json:"removed"`   // taken from this person
	HasPIN   bool   `json:"has_pin"`   // has a supervisor PIN (never the PIN itself)

	perms                 map[Perm]bool
	roleAdd, roleRemove   string
	staffAdd, staffRemove string
}

// staffCols and staffFrom load a person with their role.
const staffCols = `s.id, s.username, s.full_name, s.role, s.active, s.must_change_password, s.locked_until, s.token_version,
	COALESCE(r.base, ''), COALESCE(r.name, s.role), COALESCE(r.perms_add, ''), COALESCE(r.perms_remove, ''),
	s.perms_add, s.perms_remove, s.pin_hash != ''`

const staffFrom = ` FROM staff s LEFT JOIN roles r ON r.code = s.role `

func (h *Hotel) scanStaff(row interface{ Scan(...any) error }, extra ...any) (Staff, error) {
	var s Staff
	dest := []any{&s.ID, &s.Username, &s.FullName, &s.Role, &s.Active, &s.MustChangePassword, &s.LockedUntil, &s.TokenVersion,
		&s.Base, &s.RoleName, &s.roleAdd, &s.roleRemove, &s.staffAdd, &s.staffRemove, &s.HasPIN}
	err := row.Scan(append(dest, extra...)...)
	if s.LockedUntil != "" && s.LockedUntil <= ts(h.now()) {
		s.LockedUntil = "" // the lock has run out
	}
	// A role with no row (it can't be deleted while in use) has no
	// permissions; a built-in one falls back to its defaults.
	if s.Base == "" && IsBuiltinRole(s.Role) {
		s.Base = s.Role
	}
	s.perms = map[Perm]bool{}
	if s.Base != "" {
		s.perms = effectivePerms(s.Base, s.roleAdd, s.roleRemove, s.staffAdd, s.staffRemove)
	}
	s.Perms = sortedPerms(s.perms)
	if s.Base != "admin" && s.Base != "" {
		role := effectivePerms(s.Base, s.roleAdd, s.roleRemove, "", "")
		a, r := diff(role, s.perms)
		s.Added, s.Removed = fields(a), fields(r)
	} else {
		s.Added, s.Removed = []Perm{}, []Perm{}
	}
	return s, err
}

// Display is the name shown on bills and in the audit log.
func (s Staff) Display() string {
	if s.FullName != "" {
		return s.FullName
	}
	return s.Username
}

// StaffCount returns how many staff accounts exist.
func (h *Hotel) StaffCount(ctx context.Context) (int, error) {
	var n int
	err := h.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM staff`).Scan(&n)
	return n, err
}

// CreateStaff adds a staff login.
func (h *Hotel) CreateStaff(ctx context.Context, username, password, role string) (int64, error) {
	return h.CreateStaffNamed(ctx, username, "", password, role)
}

// CreateStaffNamed adds a staff login with a display name.
func (h *Hotel) CreateStaffNamed(ctx context.Context, username, fullName, password, role string) (int64, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	if username == "" || len(username) > 40 || strings.ContainsAny(username, " /\\") {
		return 0, invalid("username is required (no spaces)")
	}
	if role == "" {
		role = "frontdesk"
	}
	if ok, err := roleExists(h.db, role); err != nil {
		return 0, err
	} else if !ok {
		return 0, invalid("role must be " + roleList)
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return 0, invalid("%s", err.Error())
	}
	return h.insertStaff(ctx, username, fullName, hash, role)
}

// CreateInitialAdmin uses the password hash produced before the map step.
func (h *Hotel) CreateInitialAdmin(ctx context.Context, name, hash string) (int64, error) {
	return h.insertStaff(ctx, "admin", name, hash, "admin")
}
func (h *Hotel) insertStaff(ctx context.Context, username, fullName, hash, role string) (int64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	res, err := h.db.ExecContext(ctx, `INSERT INTO staff (username, full_name, pass_hash, role, updated_at) VALUES (?, ?, ?, ?, ?)`,
		username, strings.TrimSpace(fullName), hash, role, ts(h.now()))
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return 0, invalid("username %s is taken", username)
		}
		return 0, err
	}
	return res.LastInsertId()
}

// CheckStaff verifies a login. After MaxFailedLogins wrong passwords in a
// row the login is locked for LockFor, even with the right password.
func (h *Hotel) CheckStaff(ctx context.Context, username, password string) (Staff, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	var hash string
	var failed int
	row := h.db.QueryRowContext(ctx, `SELECT `+staffCols+`, s.pass_hash, s.failed_logins`+staffFrom+`WHERE s.username = ?`, username)
	s, err := h.scanStaff(row, &hash, &failed)
	if errors.Is(err, sql.ErrNoRows) {
		auth.CheckPassword(fakeHash(), password) // same work as a real login, so timing gives nothing away
		return Staff{}, invalid("wrong username or password")
	}
	if err != nil {
		return Staff{}, err
	}
	now := h.now()
	if s.LockedUntil > ts(now) {
		return Staff{}, lockedError(s.LockedUntil, h.Location)
	}
	if !auth.CheckPassword(hash, password) || !s.Active {
		if !s.Active {
			return Staff{}, invalid("wrong username or password")
		}
		failed++
		lockedUntil := ""
		if failed >= MaxFailedLogins {
			failed, lockedUntil = 0, ts(now.Add(LockFor))
		}
		h.mu.Lock()
		_, err := h.db.ExecContext(ctx, `UPDATE staff SET failed_logins = ?, locked_until = ? WHERE id = ?`, failed, lockedUntil, s.ID)
		h.mu.Unlock()
		if err != nil {
			return Staff{}, err
		}
		if lockedUntil != "" {
			h.Audit(ctx, Actor{Name: "system"}, "login_locked", s.Username, "5 wrong passwords; locked for 15 minutes")
			return Staff{}, lockedError(lockedUntil, h.Location)
		}
		return Staff{}, invalid("wrong username or password")
	}
	if failed > 0 || s.LockedUntil != "" {
		h.mu.Lock()
		_, err := h.db.ExecContext(ctx, `UPDATE staff SET failed_logins = 0, locked_until = '' WHERE id = ?`, s.ID)
		h.mu.Unlock()
		if err != nil {
			return Staff{}, err
		}
	}
	s.LockedUntil = ""
	h.RecordEvent(ctx, EventStaffLogin, s.Username, s.Role) // an alert for the owner (T29); never blocks a login
	return s, nil
}

// fakeHash is checked for unknown usernames so they take as long as real ones.
var fakeHash = sync.OnceValue(func() string { h, _ := auth.HashPassword("not-a-real-password"); return h })

func lockedError(until string, loc *time.Location) error {
	at := until
	if t, err := time.Parse(time.RFC3339, until); err == nil {
		at = t.In(loc).Format("15:04")
	}
	return &Error{"locked", "Too many wrong passwords. Try again after " + at + ", or ask an admin to unlock your login."}
}

// GetStaff loads one staff member (used to re-check role and active status).
func (h *Hotel) GetStaff(ctx context.Context, id int64) (Staff, error) {
	s, err := h.scanStaff(h.db.QueryRowContext(ctx, `SELECT `+staffCols+staffFrom+`WHERE s.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrNotFound
	}
	return s, err
}

// ListStaff lists all staff.
func (h *Hotel) ListStaff(ctx context.Context) ([]Staff, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT `+staffCols+staffFrom+`ORDER BY s.active DESC, s.username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Staff{}
	for rows.Next() {
		s, err := h.scanStaff(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// UpdateStaff changes name, role and active flag, and optionally the
// password. The last active admin cannot be demoted or disabled.
func (h *Hotel) UpdateStaff(ctx context.Context, s Staff, newPassword string) error {
	if ok, err := roleExists(h.db, s.Role); err != nil {
		return err
	} else if !ok {
		return invalid("role must be " + roleList)
	}
	var hash string
	if newPassword != "" {
		var err error
		if hash, err = auth.HashPassword(newPassword); err != nil {
			return invalid("%s", err.Error())
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if s.Role != "admin" || !s.Active {
		var others int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM staff WHERE role = 'admin' AND active = 1 AND id != ?`, s.ID).Scan(&others); err != nil {
			return err
		}
		if others == 0 {
			return invalid("keep at least one active admin")
		}
	}
	// A new role starts the person on that role's permissions: their own
	// additions and removals belonged to the old role.
	if _, err := tx.Exec(`UPDATE staff SET perms_add = '', perms_remove = '' WHERE id = ? AND role != ?`, s.ID, s.Role); err != nil {
		return err
	}
	// Disabling a login ends its sessions straight away.
	res, err := tx.Exec(`UPDATE staff SET full_name = ?, role = ?, active = ?, updated_at = ?,
		token_version = token_version + (CASE WHEN active = 1 AND ? = 0 THEN 1 ELSE 0 END) WHERE id = ?`,
		strings.TrimSpace(s.FullName), s.Role, s.Active, ts(h.now()), s.Active, s.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if hash != "" {
		// A password set by an admin is temporary: the person must choose
		// their own at next login, and every old session ends.
		if _, err := tx.Exec(`UPDATE staff SET pass_hash = ?, must_change_password = 1, failed_logins = 0,
			locked_until = '', token_version = token_version + 1, password_changed_at = ? WHERE id = ?`,
			hash, ts(h.now()), s.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ChangeOwnPassword lets staff replace their password. It clears a forced
// change and signs the person out everywhere else; the caller issues a new
// token with the returned version.
func (h *Hotel) ChangeOwnPassword(ctx context.Context, id int64, current, next string) (Staff, error) {
	var hash string
	if err := h.db.QueryRowContext(ctx, `SELECT pass_hash FROM staff WHERE id = ? AND active = 1`, id).Scan(&hash); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Staff{}, ErrNotFound
		}
		return Staff{}, err
	}
	if !auth.CheckPassword(hash, current) {
		return Staff{}, invalid("your current password is wrong")
	}
	if current == next {
		return Staff{}, invalid("choose a password different from the current one")
	}
	newHash, err := auth.HashPassword(next)
	if err != nil {
		return Staff{}, invalid("%s", err.Error())
	}
	h.mu.Lock()
	_, err = h.db.ExecContext(ctx, `UPDATE staff SET pass_hash = ?, must_change_password = 0, failed_logins = 0,
		locked_until = '', token_version = token_version + 1, password_changed_at = ?, updated_at = ? WHERE id = ?`,
		newHash, ts(h.now()), ts(h.now()), id)
	h.mu.Unlock()
	if err != nil {
		return Staff{}, err
	}
	return h.GetStaff(ctx, id)
}

// RequirePasswordChange makes the person choose a new password at next login
// (used for passwords that were generated or handed over on paper).
func (h *Hotel) RequirePasswordChange(ctx context.Context, id int64) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := h.db.ExecContext(ctx, `UPDATE staff SET must_change_password = 1 WHERE id = ?`, id)
	return err
}

// UnlockStaff clears a lock from too many wrong passwords.
func (h *Hotel) UnlockStaff(ctx context.Context, id int64) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	res, err := h.db.ExecContext(ctx, `UPDATE staff SET failed_logins = 0, locked_until = '' WHERE id = ?`, id)
	if err == nil {
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
	}
	return err
}

// SignOutEverywhere ends every session of a staff member on every device.
func (h *Hotel) SignOutEverywhere(ctx context.Context, id int64) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	res, err := h.db.ExecContext(ctx, `UPDATE staff SET token_version = token_version + 1 WHERE id = ?`, id)
	if err == nil {
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
	}
	return err
}

// AuditEntry is one line of the audit log.
type AuditEntry struct {
	ID        int64  `json:"id"`
	StaffName string `json:"staff_name"`
	Action    string `json:"action"`
	Subject   string `json:"subject"`
	Details   string `json:"details"`
	CreatedAt string `json:"created_at"`
}

// Audit records who did what.
func (h *Hotel) Audit(ctx context.Context, by Actor, action, subject, details string) error {
	if len(details) > 500 {
		details = details[:500]
	}
	return h.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO audit_log (staff_id, staff_name, action, subject, details, created_at)
			VALUES (?, ?, ?, ?, ?, ?)`, by.ID, by.Name, action, subject, details, ts(h.now()))
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		return logChange(tx, h.now(), "audit_log", id)
	})
}

// AuditPage is one page of the activity log, newest first, with every
// entry reachable however old (T95). q matches the person, the action, the
// subject or the details; from and to (local dates, to not included) limit
// the days. Empty means no limit.
func (h *Hotel) AuditPage(ctx context.Context, q, from, to string, page, size int) (Paged[AuditEntry], error) {
	out := Paged[AuditEntry]{Items: []AuditEntry{}}
	where, args := `1 = 1`, []any{}
	if q = strings.TrimSpace(q); q != "" {
		// Staff search in the words they see ("checked in", "refund"), so
		// the plain names of actions count as well as the stored codes.
		f := like(q)
		cond, low := `staff_name LIKE ? OR subject LIKE ? OR details LIKE ? OR action = ?`, strings.ToLower(q)
		args = append(args, f, f, f, strings.ReplaceAll(low, " ", "_"))
		for code, name := range actionNames {
			if strings.Contains(strings.ToLower(name), low) || strings.Contains(code, strings.ReplaceAll(low, " ", "_")) {
				cond += ` OR action = ?`
				args = append(args, code)
			}
		}
		where += ` AND (` + cond + `)`
	}
	if from != "" {
		fromUTC, _ := h.dayBoundsUTC(from)
		where += ` AND created_at >= ?`
		args = append(args, fromUTC)
	}
	if to != "" {
		toUTC, _ := h.dayBoundsUTC(to)
		where += ` AND created_at < ?`
		args = append(args, toUTC)
	}
	if err := h.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log WHERE `+where, args...).Scan(&out.Total); err != nil {
		return out, err
	}
	var offset int
	out.Page, out.Size, offset = pageBounds(page, size, out.Total)
	rows, err := h.db.QueryContext(ctx, `SELECT id, staff_name, action, subject, details, created_at
		FROM audit_log WHERE `+where+` ORDER BY id DESC LIMIT ? OFFSET ?`, append(args, out.Size, offset)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.StaffName, &e.Action, &e.Subject, &e.Details, &e.CreatedAt); err != nil {
			return out, err
		}
		out.Items = append(out.Items, e)
	}
	return out, rows.Err()
}

// ListAudit returns the newest entries first.
func (h *Hotel) ListAudit(ctx context.Context, limit int) ([]AuditEntry, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := h.db.QueryContext(ctx, `SELECT id, staff_name, action, subject, details, created_at
		FROM audit_log ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.StaffName, &e.Action, &e.Subject, &e.Details, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
