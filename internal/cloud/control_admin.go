package cloud

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"time"

	"hms/internal/auth"
	"hms/internal/hotel"
)

// Admin is a platform operator account (not a hotel owner).
type Admin struct {
	ID    int64  `json:"id"`
	Email string `json:"email"`
	// Role is super (everything) or reviewer (hotel guide records only).
	Role string `json:"role"`
	MFA  bool   `json:"mfa"` // signs in with a phone app's code too
}

// CreateAdmin adds a platform admin, or changes the password of an existing
// one with the same email (so a forgotten admin password can be reset from
// the server's command line).
func (c *Control) CreateAdmin(ctx context.Context, email, password string) (Admin, bool, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if _, err := mail.ParseAddress(email); err != nil || !strings.Contains(email, "@") {
		return Admin{}, false, bad("enter a valid email address")
	}
	if len(password) < 10 {
		return Admin{}, false, bad("the admin password must be at least 10 characters")
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return Admin{}, false, err
	}
	res, err := c.db.ExecContext(ctx, `UPDATE admins SET pass_hash = ?, totp = NULL, totp_on = 0 WHERE email = ?`, hash, email)
	if err != nil {
		return Admin{}, false, err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		a, err := c.adminWhere(ctx, "email = ?", email)
		return a, false, err
	}
	res, err = c.db.ExecContext(ctx, `INSERT INTO admins (email, pass_hash, created_at) VALUES (?, ?, ?)`, email, hash, c.ts())
	if err != nil {
		return Admin{}, false, err
	}
	id, _ := res.LastInsertId()
	return Admin{ID: id, Email: email, Role: "super"}, true, nil
}

// CheckAdmin verifies an admin login.
func (c *Control) CheckAdmin(ctx context.Context, email, password string) (Admin, error) {
	var a Admin
	var hash string
	err := c.db.QueryRowContext(ctx, `SELECT id, email, pass_hash, role, totp_on FROM admins WHERE email = ?`,
		strings.ToLower(strings.TrimSpace(email))).Scan(&a.ID, &a.Email, &hash, &a.Role, &a.MFA)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !auth.CheckPassword(hash, password)) {
		return Admin{}, bad("wrong email or password")
	}
	return a, err
}

// AdminByID is checked on every admin request, so a deleted admin's token
// stops working at once.
func (c *Control) AdminByID(ctx context.Context, id int64) (Admin, error) {
	return c.adminWhere(ctx, "id = ?", id)
}

func (c *Control) adminWhere(ctx context.Context, where string, arg any) (Admin, error) {
	var a Admin
	err := c.db.QueryRowContext(ctx, `SELECT id, email, role, totp_on FROM admins WHERE `+where, arg).Scan(&a.ID, &a.Email, &a.Role, &a.MFA)
	if errors.Is(err, sql.ErrNoRows) {
		return a, hotel.ErrNotFound
	}
	return a, err
}

// AdminAuditEntry is one line of the admin audit log.
type AdminAuditEntry struct {
	ID         int64  `json:"id"`
	AdminEmail string `json:"admin_email"`
	Action     string `json:"action"`
	TenantID   int64  `json:"tenant_id"`
	TenantName string `json:"tenant_name"`
	Details    string `json:"details"`
	CreatedAt  string `json:"created_at"`
}

// RecordAdmin writes an admin action to admin_audit.
func (c *Control) RecordAdmin(ctx context.Context, a Admin, action string, tenantID int64, details string) error {
	_, err := c.db.ExecContext(ctx, `INSERT INTO admin_audit (admin_id, admin_email, action, tenant_id, details, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`, a.ID, a.Email, action, tenantID, details, c.ts())
	return err
}

// ListAdminAudit returns the newest admin actions, for one hotel if
// tenantID is not 0.
func (c *Control) ListAdminAudit(ctx context.Context, tenantID int64, limit int) ([]AdminAuditEntry, error) {
	return c.adminAuditBefore(ctx, tenantID, limit, 0)
}
func (c *Control) adminAuditBefore(ctx context.Context, tenantID int64, limit int, before int64) ([]AdminAuditEntry, error) {
	q := `SELECT a.id, a.admin_email, a.action, a.tenant_id, COALESCE(t.name, ''), a.details, a.created_at
		FROM admin_audit a LEFT JOIN tenants t ON t.id = a.tenant_id`
	args := []any{}
	if tenantID != 0 {
		q += ` WHERE a.tenant_id = ?`
		args = append(args, tenantID)
	}
	if before > 0 {
		if tenantID != 0 {
			q += " AND "
		} else {
			q += " WHERE "
		}
		q += "a.id < ?"
		args = append(args, before)
	}
	q += ` ORDER BY a.id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := c.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminAuditEntry{}
	for rows.Next() {
		var e AdminAuditEntry
		if err := rows.Scan(&e.ID, &e.AdminEmail, &e.Action, &e.TenantID, &e.TenantName, &e.Details, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ListTenants returns every hotel, oldest first.
func (c *Control) ListTenants(ctx context.Context) ([]Tenant, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT `+tenantCols+` FROM tenants ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Tenant
	for rows.Next() {
		t, err := scanTenant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetSuspended suspends or unsuspends a hotel's online booking.
func (c *Control) SetSuspended(ctx context.Context, tenantID int64, on bool, reason string) error {
	at := ""
	if on {
		at = c.ts()
	} else {
		reason = ""
	}
	res, err := c.db.ExecContext(ctx, `UPDATE tenants SET suspended = ?, suspended_reason = ?, suspended_at = ? WHERE id = ?`,
		on, strings.TrimSpace(reason), at, tenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return hotel.ErrNotFound
	}
	return nil
}

// OwnerEmail returns the login email of a hotel's owner.
func (c *Control) OwnerEmail(ctx context.Context, tenantID int64) (string, error) {
	var email string
	err := c.db.QueryRowContext(ctx, `SELECT coalesce(email,'') FROM owners WHERE tenant_id = ? ORDER BY id LIMIT 1`, tenantID).Scan(&email)
	if errors.Is(err, sql.ErrNoRows) {
		return "", hotel.ErrNotFound
	}
	return email, err
}

// ResetOwnerPassword gives a hotel's owner a new random password, which the
// admin passes on by phone. Only its hash is stored.
func (c *Control) ResetOwnerPassword(ctx context.Context, tenantID int64) (email, password string, err error) {
	email, err = c.OwnerEmail(ctx, tenantID)
	if err != nil {
		return "", "", err
	}
	b := make([]byte, 12)
	rand.Read(b)
	for i := range b {
		b[i] = codeAlphabet[int(b[i])%len(codeAlphabet)]
	}
	password = string(b[:4]) + "-" + string(b[4:8]) + "-" + string(b[8:])
	hash, err := auth.HashPassword(password)
	if err != nil {
		return "", "", err
	}
	_, err = c.db.ExecContext(ctx, `UPDATE owners SET pass_hash = ? WHERE tenant_id = ? AND coalesce(email,'') = ?`, hash, tenantID, email)
	return email, password, err
}

// NoteSeen saves when a hotel PC last contacted the VPS.
func (c *Control) NoteSeen(ctx context.Context, tenantID int64, at time.Time) error {
	_, err := c.db.ExecContext(ctx, `UPDATE tenants SET last_seen_at = ? WHERE id = ?`, at.UTC().Format(time.RFC3339), tenantID)
	return err
}

// PaymentTotals counts online payments that reached the hotel or are on
// their way (paid, confirmed), created in [from, to) (RFC 3339 UTC).
func (c *Control) PaymentTotals(ctx context.Context, from, to string) (count int, kobo int64, refunds int, err error) {
	err = c.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(amount_kobo), 0) FROM payments
		WHERE method = 'paystack' AND status IN ('paid', 'confirmed') AND created_at >= ? AND created_at < ?`, from, to).Scan(&count, &kobo)
	if err != nil {
		return
	}
	err = c.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM payments WHERE method = 'paystack' AND status = 'refund_needed'`).Scan(&refunds)
	return
}

// OwnerEmails maps each hotel to its owner's login email.
func (c *Control) OwnerEmails(ctx context.Context) (map[int64]string, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT tenant_id, coalesce(email,'') FROM owners ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var email string
		if err := rows.Scan(&id, &email); err != nil {
			return nil, err
		}
		out[id] = email // oldest owner wins, matching OwnerEmail
	}
	return out, rows.Err()
}

// CreateAdminAccount opens control.db in dataDir and creates (or resets the
// password of) a platform admin. Used by `hms cloud -create-admin`, which
// runs it and exits without starting the server.
func CreateAdminAccount(ctx context.Context, dataDir, email, password string) (Admin, bool, error) {
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return Admin{}, false, err
	}
	c, err := openControl(filepath.Join(dataDir, "control.db"))
	if err != nil {
		return Admin{}, false, err
	}
	defer c.close()
	return c.CreateAdmin(ctx, email, password)
}
