package cloud

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"hms/internal/hotel"
)

// BillingSettings are the platform's prices, set in the admin console.
type BillingSettings struct {
	PricePerRoomKobo int64  `json:"price_per_room_kobo"`
	MinimumKobo      int64  `json:"minimum_kobo"`
	TrialDays        int    `json:"trial_days"`
	GraceDays        int    `json:"grace_days"`
	UpdatedAt        string `json:"updated_at"`
}

func (c *Control) BillingSettings(ctx context.Context) (BillingSettings, error) {
	var b BillingSettings
	err := c.db.QueryRowContext(ctx, `SELECT price_per_room_kobo, minimum_kobo, trial_days, grace_days, updated_at
		FROM billing_settings WHERE id = 1`).Scan(&b.PricePerRoomKobo, &b.MinimumKobo, &b.TrialDays, &b.GraceDays, &b.UpdatedAt)
	return b, err
}

func (c *Control) SetBillingSettings(ctx context.Context, b BillingSettings) error {
	switch {
	case b.PricePerRoomKobo < 0 || b.MinimumKobo < 0:
		return bad("prices cannot be negative")
	case b.PricePerRoomKobo > 100_000_000 || b.MinimumKobo > 1_000_000_000:
		return bad("that price looks too high; prices are in naira per month")
	case b.TrialDays < 0 || b.TrialDays > 365:
		return bad("the trial must be between 0 and 365 days")
	case b.GraceDays < 0 || b.GraceDays > 60:
		return bad("the grace period must be between 0 and 60 days")
	}
	_, err := c.db.ExecContext(ctx, `UPDATE billing_settings SET price_per_room_kobo = ?, minimum_kobo = ?, trial_days = ?,
		grace_days = ?, updated_at = ? WHERE id = 1`, b.PricePerRoomKobo, b.MinimumKobo, b.TrialDays, b.GraceDays, c.ts())
	return err
}

// Subscription is one hotel's billing record.
type Subscription struct {
	TenantID   int64
	DueDate    string // first day not paid for (YYYY-MM-DD, Lagos)
	AnchorDay  int
	Trial      bool
	Free       bool // T70: free with no end date; billing skips the hotel
	AutoCharge bool
	CardAuth   string // secret: never returned or logged
	CardLabel  string
	CardEmail  string
}

const subCols = `tenant_id, due_date, anchor_day, trial, auto_charge, card_auth, card_label, card_email, free`

func scanSub(sc interface{ Scan(...any) error }) (Subscription, error) {
	var s Subscription
	err := sc.Scan(&s.TenantID, &s.DueDate, &s.AnchorDay, &s.Trial, &s.AutoCharge, &s.CardAuth, &s.CardLabel, &s.CardEmail, &s.Free)
	return s, err
}

// EnsureSubscriptions gives every hotel without a subscription a free trial
// counted from the day it signed up. Hotels get their record here rather
// than at signup, so the signup code is not involved.
func (c *Control) EnsureSubscriptions(ctx context.Context, trialDays int) error {
	rows, err := c.db.QueryContext(ctx, `SELECT id, created_at FROM tenants
		WHERE id NOT IN (SELECT tenant_id FROM subscriptions)`)
	if err != nil {
		return err
	}
	type pending struct {
		id      int64
		created string
	}
	var list []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.id, &p.created); err != nil {
			rows.Close()
			return err
		}
		list = append(list, p)
	}
	rows.Close()
	for _, p := range list {
		start := lagosDate(c.now())
		if t, err := time.Parse(time.RFC3339, p.created); err == nil {
			start = lagosDate(t)
		}
		due := addDays(start, trialDays)
		if _, err := c.db.ExecContext(ctx, `INSERT OR IGNORE INTO subscriptions (tenant_id, due_date, anchor_day, updated_at)
			VALUES (?, ?, ?, ?)`, p.id, due, dayOf(due), c.ts()); err != nil {
			return err
		}
	}
	return nil
}

func (c *Control) Subscription(ctx context.Context, tenantID int64) (Subscription, error) {
	s, err := scanSub(c.db.QueryRowContext(ctx, `SELECT `+subCols+` FROM subscriptions WHERE tenant_id = ?`, tenantID))
	if errors.Is(err, sql.ErrNoRows) {
		return s, hotel.ErrNotFound
	}
	return s, err
}

func (c *Control) Subscriptions(ctx context.Context) (map[int64]Subscription, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT `+subCols+` FROM subscriptions`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]Subscription{}
	for rows.Next() {
		s, err := scanSub(rows)
		if err != nil {
			return nil, err
		}
		out[s.TenantID] = s
	}
	return out, rows.Err()
}

func (c *Control) SetBillingState(ctx context.Context, tenantID int64, state string) error {
	_, err := c.db.ExecContext(ctx, `UPDATE tenants SET billing_state = ? WHERE id = ?`, state, tenantID)
	return err
}

// SaveCard keeps a reusable card from a successful payment. Automatic
// charging stays as the owner set it.
func (c *Control) SaveCard(ctx context.Context, tenantID int64, auth, label, email string) error {
	_, err := c.db.ExecContext(ctx, `UPDATE subscriptions SET card_auth = ?, card_label = ?, card_email = ?, updated_at = ?
		WHERE tenant_id = ?`, auth, label, email, c.ts(), tenantID)
	return err
}

func (c *Control) SetAutoCharge(ctx context.Context, tenantID int64, on bool) error {
	_, err := c.db.ExecContext(ctx, `UPDATE subscriptions SET auto_charge = ?, updated_at = ? WHERE tenant_id = ?`, on, c.ts(), tenantID)
	return err
}

func (c *Control) ForgetCard(ctx context.Context, tenantID int64) error {
	_, err := c.db.ExecContext(ctx, `UPDATE subscriptions SET card_auth = '', card_label = '', card_email = '', auto_charge = 0,
		updated_at = ? WHERE tenant_id = ?`, c.ts(), tenantID)
	return err
}

// Invoice is one monthly bill.
type Invoice struct {
	ID               int64  `json:"id"`
	TenantID         int64  `json:"-"`
	PeriodStart      string `json:"period_start"`
	PeriodEnd        string `json:"period_end"`
	Rooms            int    `json:"rooms"`
	PricePerRoomKobo int64  `json:"price_per_room_kobo"`
	AmountKobo       int64  `json:"amount_kobo"`
	Status           string `json:"status"`
	PaidAt           string `json:"paid_at,omitempty"`
	PaidBy           string `json:"paid_by,omitempty"`
	PaidReference    string `json:"-"`
	CreatedAt        string `json:"created_at"`
}

const invCols = `id, tenant_id, period_start, period_end, rooms, price_per_room_kobo, amount_kobo, status, paid_at, paid_by, paid_reference, created_at`

func scanInv(sc interface{ Scan(...any) error }) (Invoice, error) {
	var i Invoice
	err := sc.Scan(&i.ID, &i.TenantID, &i.PeriodStart, &i.PeriodEnd, &i.Rooms, &i.PricePerRoomKobo, &i.AmountKobo,
		&i.Status, &i.PaidAt, &i.PaidBy, &i.PaidReference, &i.CreatedAt)
	return i, err
}

// IssueInvoice creates the bill for the period starting at start, unless it
// exists already (then the existing one is returned unchanged, so a price
// change never alters a bill that was issued).
func (c *Control) IssueInvoice(ctx context.Context, inv Invoice) (Invoice, bool, error) {
	res, err := c.db.ExecContext(ctx, `INSERT OR IGNORE INTO billing_invoices
		(tenant_id, period_start, period_end, rooms, price_per_room_kobo, amount_kobo, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?, 'open', ?)`,
		inv.TenantID, inv.PeriodStart, inv.PeriodEnd, inv.Rooms, inv.PricePerRoomKobo, inv.AmountKobo, c.ts())
	if err != nil {
		return Invoice{}, false, err
	}
	n, _ := res.RowsAffected()
	got, err := scanInv(c.db.QueryRowContext(ctx, `SELECT `+invCols+` FROM billing_invoices
		WHERE tenant_id = ? AND period_start = ?`, inv.TenantID, inv.PeriodStart))
	return got, n == 1, err
}

func (c *Control) Invoice(ctx context.Context, id int64) (Invoice, error) {
	i, err := scanInv(c.db.QueryRowContext(ctx, `SELECT `+invCols+` FROM billing_invoices WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return i, hotel.ErrNotFound
	}
	return i, err
}

// OpenInvoice is the bill for the period starting at the due date, if any.
func (c *Control) OpenInvoice(ctx context.Context, tenantID int64, periodStart string) (Invoice, bool, error) {
	i, err := scanInv(c.db.QueryRowContext(ctx, `SELECT `+invCols+` FROM billing_invoices
		WHERE tenant_id = ? AND period_start = ? AND status = 'open'`, tenantID, periodStart))
	if errors.Is(err, sql.ErrNoRows) {
		return i, false, nil
	}
	return i, err == nil, err
}

func (c *Control) Invoices(ctx context.Context, tenantID int64, limit int) ([]Invoice, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT `+invCols+` FROM billing_invoices WHERE tenant_id = ?
		ORDER BY period_start DESC LIMIT ?`, tenantID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Invoice{}
	for rows.Next() {
		i, err := scanInv(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// SettleInvoice marks a bill paid and moves the hotel's due date to newDue,
// in one transaction. It returns false if the bill was not open (already
// paid, or voided): a repeated webhook or a second payment changes nothing.
func (c *Control) SettleInvoice(ctx context.Context, inv Invoice, by, reference, newDue string, anchor int) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE billing_invoices SET status = 'paid', paid_at = ?, paid_by = ?, paid_reference = ?
		WHERE id = ? AND status = 'open'`, c.ts(), by, reference, inv.ID)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE subscriptions SET due_date = ?, anchor_day = ?, trial = 0, updated_at = ?
		WHERE tenant_id = ?`, newDue, anchor, c.ts(), inv.TenantID); err != nil {
		return false, err
	}
	if inv.AmountKobo > 0 && by != "free" {
		if err = c.rewardReferral(tx, inv.TenantID); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

// ExtendSubscription moves a hotel's due date (free days given by the
// admin) and voids the open bill for the old date, which no longer applies.
// SetFree makes a hotel free with no end date, or ends that. Ending it starts
// a fresh trial of trialDays from today (Lagos date, from the server's clock),
// so the hotel gets the usual notice before its first bill instead of owing at
// once. A hotel without a subscription record yet gets one.
func (c *Control) SetFree(ctx context.Context, tenantID int64, free bool, today string, trialDays int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	due := addDays(today, trialDays)
	if free {
		_, err := c.db.ExecContext(ctx, `INSERT INTO subscriptions (tenant_id, due_date, anchor_day, trial, free, updated_at)
			VALUES (?, ?, ?, 1, 1, ?) ON CONFLICT(tenant_id) DO UPDATE SET free = 1, updated_at = excluded.updated_at`,
			tenantID, today, dayOf(today), c.ts())
		return err
	}
	_, err := c.db.ExecContext(ctx, `UPDATE subscriptions SET free = 0, trial = 1, due_date = ?, anchor_day = ?, updated_at = ?
		WHERE tenant_id = ? AND free = 1`, due, dayOf(due), c.ts(), tenantID)
	return err
}

func (c *Control) ExtendSubscription(ctx context.Context, tenantID int64, oldDue, newDue string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE subscriptions SET due_date = ?, anchor_day = ?, updated_at = ?
		WHERE tenant_id = ? AND due_date = ?`, newDue, dayOf(newDue), c.ts(), tenantID, oldDue)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return &hotel.Error{Code: "conflict", Msg: "the subscription changed meanwhile; reload and try again"}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE billing_invoices SET status = 'void'
		WHERE tenant_id = ? AND period_start = ? AND status = 'open'`, tenantID, oldDue); err != nil {
		return err
	}
	return tx.Commit()
}

// Attempt is one Paystack charge for a bill.
type Attempt struct {
	Reference string `json:"reference"`
	InvoiceID int64  `json:"invoice_id"`
	Kind      string `json:"kind"`
	Status    string `json:"status"`
	Message   string `json:"message,omitempty"`
	CreatedAt string `json:"created_at"`
}

// AddAttempt records a charge before it is made. It returns false if the
// reference exists already, which is how an automatic charge is made at
// most once a day.
func (c *Control) AddAttempt(ctx context.Context, a Attempt) (bool, error) {
	res, err := c.db.ExecContext(ctx, `INSERT OR IGNORE INTO billing_attempts
		(reference, invoice_id, kind, status, created_at, updated_at) VALUES (?, ?, ?, 'pending', ?, ?)`,
		a.Reference, a.InvoiceID, a.Kind, c.ts(), c.ts())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (c *Control) AttemptByReference(ctx context.Context, ref string) (Attempt, error) {
	var a Attempt
	err := c.db.QueryRowContext(ctx, `SELECT reference, invoice_id, kind, status, message, created_at
		FROM billing_attempts WHERE reference = ?`, ref).Scan(&a.Reference, &a.InvoiceID, &a.Kind, &a.Status, &a.Message, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return a, hotel.ErrNotFound
	}
	return a, err
}

// SetAttempt records the outcome of a charge. A final status (success,
// failed, refund_needed) is never overwritten by a later, repeated event.
func (c *Control) SetAttempt(ctx context.Context, ref, status, msg string) (bool, error) {
	res, err := c.db.ExecContext(ctx, `UPDATE billing_attempts SET status = ?, message = ?, updated_at = ?
		WHERE reference = ? AND status = 'pending'`, status, msg, c.ts(), ref)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (c *Control) Attempts(ctx context.Context, tenantID int64, limit int) ([]Attempt, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT a.reference, a.invoice_id, a.kind, a.status, a.message, a.created_at
		FROM billing_attempts a JOIN billing_invoices i ON i.id = a.invoice_id
		WHERE i.tenant_id = ? ORDER BY a.created_at DESC LIMIT ?`, tenantID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Attempt{}
	for rows.Next() {
		var a Attempt
		if err := rows.Scan(&a.Reference, &a.InvoiceID, &a.Kind, &a.Status, &a.Message, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// CountBillingRefunds counts subscription payments made twice for one bill.
func (c *Control) CountBillingRefunds(ctx context.Context) (int, error) {
	var n int
	err := c.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM billing_attempts WHERE status = 'refund_needed'`).Scan(&n)
	return n, err
}

// ClaimNotice reserves a reminder for one channel. It returns false if it
// was sent already. If sending then fails, ReleaseNotice lets the next run
// try again.
func (c *Control) ClaimNotice(ctx context.Context, key, channel string) (bool, error) {
	res, err := c.db.ExecContext(ctx, `INSERT OR IGNORE INTO billing_notices (key, channel, sent_at) VALUES (?, ?, ?)`, key, channel, c.ts())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (c *Control) ReleaseNotice(ctx context.Context, key, channel string) {
	c.db.ExecContext(ctx, `DELETE FROM billing_notices WHERE key = ? AND channel = ?`, key, channel)
}

// SubscriptionTotals is the money received for subscriptions in [from, to)
// (RFC 3339 UTC), and how many subscription payments need a refund.
func (c *Control) SubscriptionTotals(ctx context.Context, from, to string) (kobo int64, refunds int, err error) {
	err = c.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount_kobo), 0) FROM billing_invoices
		WHERE status = 'paid' AND paid_by IN ('link', 'card') AND paid_at >= ? AND paid_at < ?`, from, to).Scan(&kobo)
	if err != nil {
		return
	}
	refunds, err = c.CountBillingRefunds(ctx)
	return
}
