package cloud

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"hms/internal/hotel"
)

// BillingSettings are the platform's prices, set in the admin console.
type BillingSettings struct {
	PricePerRoomKobo int64 `json:"price_per_room_kobo"`
	MinimumKobo      int64 `json:"minimum_kobo"`
	TrialDays        int   `json:"trial_days"`
	GraceDays        int   `json:"grace_days"`
	// T185; each is off at 0.
	ExtraAfter     int    `json:"extra_after"`     // rooms after this many cost ExtraRoomKobo each
	ExtraRoomKobo  int64  `json:"extra_room_kobo"` //
	YearMonths     int    `json:"year_months"`     // a year at once costs this many months
	FoundingHotels int    `json:"founding_hotels"` // the first so many new hotels
	FoundingDays   int    `json:"founding_days"`   // get this many free days
	CountHighest   bool   `json:"count_highest"`   // bill the most rooms of the last 31 days
	FoundingLeft   int    `json:"founding_left"`   // places left, counted when read
	UpdatedAt      string `json:"updated_at"`
}

// FreeDays is the free time a hotel that joins now gets.
func (b BillingSettings) FreeDays() int {
	if b.FoundingLeft > 0 {
		return max(b.FoundingDays, b.TrialDays)
	}
	return b.TrialDays
}

func (c *Control) BillingSettings(ctx context.Context) (BillingSettings, error) {
	var b BillingSettings
	// A hotel that just joined and has no subscription record yet takes a
	// place too, so the pages never promise more places than there are.
	err := c.db.QueryRowContext(ctx, `SELECT price_per_room_kobo, minimum_kobo, trial_days, grace_days, extra_after, extra_room_kobo,
		year_months, founding_hotels, founding_days, count_highest, updated_at,
		CASE WHEN founding_hotels = 0 THEN 0 ELSE max(0, founding_hotels - (SELECT count(*) FROM subscriptions WHERE founding = 1)
			- (SELECT count(*) FROM tenants WHERE id NOT IN (SELECT tenant_id FROM subscriptions))) END
		FROM billing_settings WHERE id = 1`).Scan(&b.PricePerRoomKobo, &b.MinimumKobo, &b.TrialDays, &b.GraceDays, &b.ExtraAfter, &b.ExtraRoomKobo,
		&b.YearMonths, &b.FoundingHotels, &b.FoundingDays, &b.CountHighest, &b.UpdatedAt, &b.FoundingLeft)
	return b, err
}

// check says what is wrong with prices before they are saved or tried.
func (b BillingSettings) check() error {
	switch {
	case b.PricePerRoomKobo < 0 || b.MinimumKobo < 0:
		return bad("prices cannot be negative")
	case b.PricePerRoomKobo > 100_000_000 || b.MinimumKobo > 1_000_000_000:
		return bad("that price looks too high; prices are in naira per month")
	case b.TrialDays < 0 || b.TrialDays > 365:
		return bad("the trial must be between 0 and 365 days")
	case b.GraceDays < 0 || b.GraceDays > 60:
		return bad("the grace period must be between 0 and 60 days")
	case b.ExtraAfter < 0 || b.ExtraAfter > 10_000 || b.ExtraRoomKobo < 0:
		return bad("the number of rooms and the price for extra rooms cannot be negative")
	case b.ExtraAfter > 0 && b.ExtraRoomKobo > b.PricePerRoomKobo:
		return bad("extra rooms should not cost more than the first ones")
	case b.YearMonths < 0 || b.YearMonths > 12:
		return bad("a year can cost between 1 and 12 months; 0 switches yearly payment off")
	case b.FoundingHotels < 0 || b.FoundingHotels > 100_000 || b.FoundingDays < 0 || b.FoundingDays > 730:
		return bad("the first hotels can get at most 730 free days")
	case b.FoundingHotels > 0 && b.FoundingDays <= b.TrialDays:
		return bad("the first hotels should get more free days than everybody else")
	}
	return nil
}

func (c *Control) SetBillingSettings(ctx context.Context, b BillingSettings) error {
	if err := b.check(); err != nil {
		return err
	}
	_, err := c.db.ExecContext(ctx, `UPDATE billing_settings SET price_per_room_kobo = ?, minimum_kobo = ?, trial_days = ?,
		grace_days = ?, extra_after = ?, extra_room_kobo = ?, year_months = ?, founding_hotels = ?, founding_days = ?,
		count_highest = ?, updated_at = ? WHERE id = 1`, b.PricePerRoomKobo, b.MinimumKobo, b.TrialDays, b.GraceDays,
		b.ExtraAfter, b.ExtraRoomKobo, b.YearMonths, b.FoundingHotels, b.FoundingDays, b.CountHighest, c.ts())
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
	Founding   bool // one of the first hotels, with their longer free time
	Yearly     bool // the saved card pays a year at a time
	// A price agreed with this hotel alone, until OwnUntil ("" = no end).
	OwnPrice, OwnMinimum sql.NullInt64
	OwnUntil             string
}

const subCols = `tenant_id, due_date, anchor_day, trial, auto_charge, card_auth, card_label, card_email, free, founding, yearly,
	own_price_kobo, own_minimum_kobo, own_until`

func scanSub(sc interface{ Scan(...any) error }) (Subscription, error) {
	var s Subscription
	err := sc.Scan(&s.TenantID, &s.DueDate, &s.AnchorDay, &s.Trial, &s.AutoCharge, &s.CardAuth, &s.CardLabel, &s.CardEmail, &s.Free,
		&s.Founding, &s.Yearly, &s.OwnPrice, &s.OwnMinimum, &s.OwnUntil)
	return s, err
}

// EnsureSubscriptions gives every hotel without a subscription a free trial
// counted from the day it signed up. Hotels get their record here rather
// than at signup, so the signup code is not involved. While there are places
// left among the first hotels (T185), they go in order of joining.
func (c *Control) EnsureSubscriptions(ctx context.Context, trialDays int) error {
	c.mu.Lock() // two requests at once must not both take the last place
	defer c.mu.Unlock()
	rows, err := c.db.QueryContext(ctx, `SELECT id, created_at FROM tenants
		WHERE id NOT IN (SELECT tenant_id FROM subscriptions) ORDER BY id`)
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
	if err := rows.Err(); err != nil || len(list) == 0 {
		return err
	}
	var places, founding, longer int
	if err := c.db.QueryRowContext(ctx, `SELECT founding_hotels, founding_days, (SELECT count(*) FROM subscriptions WHERE founding = 1)
		FROM billing_settings WHERE id = 1`).Scan(&places, &longer, &founding); err != nil {
		return err
	}
	for _, p := range list {
		days, first := trialDays, founding < places
		if first {
			days = max(longer, trialDays)
			founding++
		}
		start := lagosDate(c.now())
		if t, err := time.Parse(time.RFC3339, p.created); err == nil {
			start = lagosDate(t)
		}
		due := addDays(start, days)
		if _, err := c.db.ExecContext(ctx, `INSERT OR IGNORE INTO subscriptions (tenant_id, due_date, anchor_day, founding, updated_at)
			VALUES (?, ?, ?, ?, ?)`, p.id, due, dayOf(due), first, c.ts()); err != nil {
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

// SetBillingStateFor is SetBillingState for the billing run: it changes
// nothing if the hotel paid or got free days since sub was read, so a payment
// that arrives at the same moment is never undone.
func (c *Control) SetBillingStateFor(ctx context.Context, sub Subscription, state string) (bool, error) {
	res, err := c.db.ExecContext(ctx, `UPDATE tenants SET billing_state = ? WHERE id = ? AND EXISTS
		(SELECT 1 FROM subscriptions WHERE tenant_id = ? AND due_date = ? AND free = ? AND trial = ?)`,
		state, sub.TenantID, sub.TenantID, sub.DueDate, sub.Free, sub.Trial)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// SetYearly is whether the saved card pays a year at a time.
func (c *Control) SetYearly(ctx context.Context, tenantID int64, on bool) error {
	_, err := c.db.ExecContext(ctx, `UPDATE subscriptions SET yearly = ?, updated_at = ? WHERE tenant_id = ?`, on, c.ts(), tenantID)
	return err
}

// SetOwnPrice agrees a price with one hotel, or with price nil goes back to
// everybody's. It applies from the next bill.
func (c *Control) SetOwnPrice(ctx context.Context, tenantID int64, price, minimum *int64, until string) error {
	for _, v := range []*int64{price, minimum} {
		if v != nil && (*v < 0 || *v > 1_000_000_000) {
			return bad("that price is not right; prices are in naira per month")
		}
	}
	if price == nil {
		minimum, until = nil, ""
	}
	if until != "" && parseDay(until).IsZero() {
		return bad("choose the last day of the price")
	}
	res, err := c.db.ExecContext(ctx, `UPDATE subscriptions SET own_price_kobo = ?, own_minimum_kobo = ?, own_until = ?, updated_at = ?
		WHERE tenant_id = ?`, price, minimum, until, c.ts(), tenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return hotel.ErrNotFound
	}
	return nil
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
	ExtraRooms       int    `json:"extra_rooms,omitempty"`     // of Rooms, how many at ExtraRoomKobo
	ExtraRoomKobo    int64  `json:"extra_room_kobo,omitempty"` //
	RoomsDay         string `json:"rooms_day,omitempty"`       // the earlier day this many rooms were on
	YearKobo         int64  `json:"year_kobo,omitempty"`       // the price of a year at once, if offered
	Months           int    `json:"months"`                    // 1, or 12 once paid for a year
	Status           string `json:"status"`
	PaidAt           string `json:"paid_at,omitempty"`
	PaidBy           string `json:"paid_by,omitempty"`
	PaidReference    string `json:"-"`
	CreatedAt        string `json:"created_at"`
}

const invCols = `id, tenant_id, period_start, period_end, rooms, price_per_room_kobo, amount_kobo, status, paid_at, paid_by, paid_reference, created_at,
	extra_rooms, extra_room_kobo, rooms_day, year_kobo, months`

func scanInv(sc interface{ Scan(...any) error }) (Invoice, error) {
	var i Invoice
	err := sc.Scan(&i.ID, &i.TenantID, &i.PeriodStart, &i.PeriodEnd, &i.Rooms, &i.PricePerRoomKobo, &i.AmountKobo,
		&i.Status, &i.PaidAt, &i.PaidBy, &i.PaidReference, &i.CreatedAt,
		&i.ExtraRooms, &i.ExtraRoomKobo, &i.RoomsDay, &i.YearKobo, &i.Months)
	return i, err
}

// IssueInvoice creates the bill for the period starting at start, unless it
// exists already (then the existing one is returned unchanged, so a price
// change never alters a bill that was issued).
func (c *Control) IssueInvoice(ctx context.Context, inv Invoice) (Invoice, bool, error) {
	res, err := c.db.ExecContext(ctx, `INSERT OR IGNORE INTO billing_invoices
		(tenant_id, period_start, period_end, rooms, price_per_room_kobo, amount_kobo, status, created_at,
		 extra_rooms, extra_room_kobo, rooms_day, year_kobo)
		VALUES (?, ?, ?, ?, ?, ?, 'open', ?, ?, ?, ?, ?)`,
		inv.TenantID, inv.PeriodStart, inv.PeriodEnd, inv.Rooms, inv.PricePerRoomKobo, inv.AmountKobo, c.ts(),
		inv.ExtraRooms, inv.ExtraRoomKobo, inv.RoomsDay, inv.YearKobo)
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

// OpenInvoices are all unpaid bills by hotel, the newest of each.
func (c *Control) OpenInvoices(ctx context.Context) (map[int64]Invoice, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT `+invCols+` FROM billing_invoices WHERE status = 'open' ORDER BY period_start`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]Invoice{}
	for rows.Next() {
		i, err := scanInv(rows)
		if err != nil {
			return nil, err
		}
		out[i.TenantID] = i
	}
	return out, rows.Err()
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
	if inv.Months == 12 { // the owner took the year offered on this bill
		if _, err := tx.ExecContext(ctx, `UPDATE billing_invoices SET amount_kobo = ?, months = 12, period_end = ? WHERE id = ?`,
			inv.AmountKobo, inv.PeriodEnd, inv.ID); err != nil {
			return false, err
		}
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
	Amount    int64  `json:"amount_kobo"` // asked for; 0 on payments from before T185
	Months    int    `json:"months"`
	Status    string `json:"status"`
	Message   string `json:"message,omitempty"`
	CreatedAt string `json:"created_at"`
}

// AddAttempt records a charge before it is made. It returns false if the
// reference exists already, which is how an automatic charge is made at
// most once a day.
func (c *Control) AddAttempt(ctx context.Context, a Attempt) (bool, error) {
	res, err := c.db.ExecContext(ctx, `INSERT OR IGNORE INTO billing_attempts
		(reference, invoice_id, kind, status, amount_kobo, months, created_at, updated_at) VALUES (?, ?, ?, 'pending', ?, ?, ?, ?)`,
		a.Reference, a.InvoiceID, a.Kind, a.Amount, max(1, a.Months), c.ts(), c.ts())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (c *Control) AttemptByReference(ctx context.Context, ref string) (Attempt, error) {
	var a Attempt
	err := c.db.QueryRowContext(ctx, `SELECT `+attCols+`
		FROM billing_attempts a WHERE reference = ?`, ref).Scan(a.into()...)
	if errors.Is(err, sql.ErrNoRows) {
		return a, hotel.ErrNotFound
	}
	return a, err
}

const attCols = `a.reference, a.invoice_id, a.kind, a.status, a.message, a.created_at, a.amount_kobo, a.months`

func (a *Attempt) into() []any {
	return []any{&a.Reference, &a.InvoiceID, &a.Kind, &a.Status, &a.Message, &a.CreatedAt, &a.Amount, &a.Months}
}

// PendingAttempts are payments whose outcome we never heard, started between
// 10 minutes and 3 days ago: the owner may have paid while a webhook was lost.
func (c *Control) PendingAttempts(ctx context.Context, limit int) ([]Attempt, error) {
	now := c.now()
	return c.attempts(ctx, `a.status = 'pending' AND a.created_at > ? AND a.created_at < ? ORDER BY a.updated_at LIMIT ?`,
		stamp(now.Add(-72*time.Hour)), stamp(now.Add(-10*time.Minute)), limit)
}

// PendingCard is the automatic charge of a bill whose outcome isn't known.
func (c *Control) PendingCard(ctx context.Context, invoiceID int64) (Attempt, bool, error) {
	l, err := c.attempts(ctx, `a.invoice_id = ? AND a.kind = 'card' AND a.status = 'pending' ORDER BY a.created_at LIMIT 1`, invoiceID)
	if err != nil || len(l) == 0 {
		return Attempt{}, false, err
	}
	return l[0], true, nil
}

// Looked moves a payment that is still unknown to the back of the line.
func (c *Control) Looked(ctx context.Context, ref string) {
	c.db.ExecContext(ctx, `UPDATE billing_attempts SET updated_at = ? WHERE reference = ? AND status = 'pending'`, c.ts(), ref)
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
	return c.attempts(ctx, `a.invoice_id IN (SELECT id FROM billing_invoices WHERE tenant_id = ?) ORDER BY a.created_at DESC LIMIT ?`, tenantID, limit)
}

func (c *Control) attempts(ctx context.Context, where string, args ...any) ([]Attempt, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT `+attCols+` FROM billing_attempts a WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Attempt{}
	for rows.Next() {
		var a Attempt
		if err := rows.Scan(a.into()...); err != nil {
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

// noticeStuck is after how long a reminder that was begun but never finished
// is taken up again. Sending gives up after 30 seconds, so by then nobody is
// still at it.
const noticeStuck = 10 * time.Minute

// ClaimNotice reserves a reminder for one channel. It returns false if it
// was sent already, or is being sent now. NoticeSent says it went out; if
// sending fails, ReleaseNotice lets the next run try again. If the server
// stops in between, a later run takes it up again: a company that did take
// the message a moment before may then send it twice, which is better than
// an owner never hearing of a bill.
func (c *Control) ClaimNotice(ctx context.Context, key, channel string) (bool, error) {
	res, err := c.db.ExecContext(ctx, `INSERT INTO billing_notices (key, channel, sent_at, done) VALUES (?, ?, ?, 0)
		ON CONFLICT(key, channel) DO UPDATE SET sent_at = excluded.sent_at WHERE done = 0 AND sent_at < ?`,
		key, channel, c.ts(), stamp(c.now().Add(-noticeStuck)))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// NoticeBusy says that a reminder was begun but isn't known to be sent.
func (c *Control) NoticeBusy(ctx context.Context, key, channel string) (busy bool, err error) {
	err = c.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM billing_notices WHERE key = ? AND channel = ? AND done = 0)`, key, channel).Scan(&busy)
	return busy, err
}

func (c *Control) NoticeSent(ctx context.Context, key, channel string) error {
	_, err := c.db.ExecContext(ctx, `UPDATE billing_notices SET done = 1 WHERE key = ? AND channel = ?`, key, channel)
	return err
}

// KeepMessage writes down a message that is sent only once, before it is
// tried, and DropMessage forgets it when it has gone out.
func (c *Control) KeepMessage(ctx context.Context, tenantID int64, key string, m billMsg) error {
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = c.db.ExecContext(ctx, `INSERT OR IGNORE INTO billing_messages (key, tenant_id, body, created_at) VALUES (?, ?, ?, ?)`, key, tenantID, string(body), c.ts())
	return err
}

func (c *Control) DropMessage(ctx context.Context, key string) {
	c.db.ExecContext(ctx, `DELETE FROM billing_messages WHERE key = ?`, key)
}

// KeptMessages are those that never went out, up to a week old: older news
// about a payment only confuses.
func (c *Control) KeptMessages(ctx context.Context) ([]reminder, error) {
	week := stamp(c.now().AddDate(0, 0, -7))
	if _, err := c.db.ExecContext(ctx, `DELETE FROM billing_messages WHERE created_at < ?`, week); err != nil {
		return nil, err
	}
	rows, err := c.db.QueryContext(ctx, `SELECT key, tenant_id, body FROM billing_messages ORDER BY created_at LIMIT 1000`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []reminder
	for rows.Next() {
		var r reminder
		var body string
		if err := rows.Scan(&r.key, &r.t.ID, &body); err != nil {
			return nil, err
		}
		if json.Unmarshal([]byte(body), &r.m) == nil {
			r.kept = true
			out = append(out, r)
		}
	}
	return out, rows.Err()
}

// BillingDoubts counts records that don't agree with each other. All should
// be zero: each is something a person must look at.
type BillingDoubts struct {
	PaidTwice    int `json:"paid_twice"`     // payments waiting for a refund
	PaidNotShown int `json:"paid_not_shown"` // a payment that succeeded on a bill that isn't paid
	NoPayment    int `json:"no_payment"`     // a bill paid by link or card without its payment
	Unknown      int `json:"unknown"`        // payments we still don't know the outcome of after 3 days
	Behind       int `json:"behind"`         // a hotel whose paid month isn't on its subscription
}

func (d BillingDoubts) total() int {
	return d.PaidTwice + d.PaidNotShown + d.NoPayment + d.Unknown + d.Behind
}

// CheckBilling compares bills, payments and subscriptions with each other.
func (c *Control) CheckBilling(ctx context.Context) (d BillingDoubts, err error) {
	err = c.db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM billing_attempts WHERE status = 'refund_needed'),
		(SELECT count(*) FROM billing_attempts a JOIN billing_invoices i ON i.id = a.invoice_id WHERE a.status = 'success' AND i.status <> 'paid'),
		(SELECT count(*) FROM billing_invoices i WHERE i.status = 'paid' AND i.paid_by IN ('link', 'card')
			AND NOT EXISTS (SELECT 1 FROM billing_attempts a WHERE a.reference = i.paid_reference AND a.status IN ('success', 'pending', 'failed'))),
		(SELECT count(*) FROM billing_attempts WHERE status = 'pending' AND kind = 'card' AND created_at < ?),
		(SELECT count(*) FROM billing_invoices i JOIN subscriptions s ON s.tenant_id = i.tenant_id WHERE i.status = 'paid' AND s.free = 0 AND s.due_date <= i.period_start)`,
		stamp(c.now().Add(-72*time.Hour))).Scan(&d.PaidTwice, &d.PaidNotShown, &d.NoPayment, &d.Unknown, &d.Behind)
	return d, err
}

func (c *Control) ReleaseNotice(ctx context.Context, key, channel string) {
	c.db.ExecContext(ctx, `DELETE FROM billing_notices WHERE key = ? AND channel = ?`, key, channel)
}

// SubscriptionTotals is the money received for subscriptions in [from, to)
// (RFC 3339 UTC), and how many subscription payments need a refund.
func (c *Control) SubscriptionTotals(ctx context.Context, from, to string) (kobo int64, refunds int, err error) {
	err = c.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount_kobo), 0) FROM billing_invoices
		WHERE status = 'paid' AND paid_by IN ('link', 'card', 'hand') AND paid_at >= ? AND paid_at < ?`, from, to).Scan(&kobo)
	if err != nil {
		return
	}
	refunds, err = c.CountBillingRefunds(ctx)
	return
}
