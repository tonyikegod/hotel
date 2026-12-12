package hotel

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"hms/internal/auth"
)

// Roles.
//   - admin: everything, including setup, staff and voiding bill lines
//   - frontdesk: bookings, bills, room board, bar/restaurant sales
//   - housekeeping: room board and cleaning status only
//   - pos: bar/restaurant cashier (sales, charge to room, kitchen screen)
//   - kitchen: kitchen screen only
//   - store: stock receiving, issuing and counts
var Roles = map[string]bool{"admin": true, "frontdesk": true, "housekeeping": true, "pos": true, "kitchen": true, "store": true}

const roleList = "admin, frontdesk, housekeeping, pos, kitchen or store"

// Staff is a login on the hotel's system.
type Staff struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	FullName string `json:"full_name"`
	Role     string `json:"role"`
	Active   bool   `json:"active"`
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
	if !Roles[role] {
		return 0, invalid("role must be " + roleList)
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return 0, invalid("%s", err.Error())
	}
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

// CheckStaff verifies a login.
func (h *Hotel) CheckStaff(ctx context.Context, username, password string) (Staff, error) {
	var s Staff
	var hash string
	err := h.db.QueryRowContext(ctx, `SELECT id, username, full_name, role, active, pass_hash FROM staff WHERE username = ?`,
		strings.ToLower(strings.TrimSpace(username))).Scan(&s.ID, &s.Username, &s.FullName, &s.Role, &s.Active, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return s, invalid("wrong username or password")
	}
	if err != nil {
		return s, err
	}
	if !s.Active || !auth.CheckPassword(hash, password) {
		return Staff{}, invalid("wrong username or password")
	}
	return s, nil
}

// GetStaff loads one staff member (used to re-check role and active status).
func (h *Hotel) GetStaff(ctx context.Context, id int64) (Staff, error) {
	var s Staff
	err := h.db.QueryRowContext(ctx, `SELECT id, username, full_name, role, active FROM staff WHERE id = ?`, id).
		Scan(&s.ID, &s.Username, &s.FullName, &s.Role, &s.Active)
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrNotFound
	}
	return s, err
}

// ListStaff lists all staff.
func (h *Hotel) ListStaff(ctx context.Context) ([]Staff, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT id, username, full_name, role, active FROM staff ORDER BY active DESC, username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Staff{}
	for rows.Next() {
		var s Staff
		if err := rows.Scan(&s.ID, &s.Username, &s.FullName, &s.Role, &s.Active); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// UpdateStaff changes name, role and active flag, and optionally the
// password. The last active admin cannot be demoted or disabled.
func (h *Hotel) UpdateStaff(ctx context.Context, s Staff, newPassword string) error {
	if !Roles[s.Role] {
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
	res, err := tx.Exec(`UPDATE staff SET full_name = ?, role = ?, active = ?, updated_at = ? WHERE id = ?`,
		strings.TrimSpace(s.FullName), s.Role, s.Active, ts(h.now()), s.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if hash != "" {
		if _, err := tx.Exec(`UPDATE staff SET pass_hash = ? WHERE id = ?`, hash, s.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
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
