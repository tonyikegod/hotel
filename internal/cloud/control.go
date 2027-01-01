package cloud

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"hms/internal/auth"
	"hms/internal/hotel"
	"hms/internal/link"
	"hms/internal/store"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Tenant is one hotel on the platform.
type Tenant struct {
	ID             int64  `json:"id"`
	Slug           string `json:"slug"`
	Name           string `json:"name"`
	Phone          string `json:"phone"`
	City           string `json:"city"`
	Mode           string `json:"mode"`
	BookingEnabled bool   `json:"booking_enabled"`
	CreatedAt      string `json:"created_at"`
	// PayOnline offers "pay now" (Paystack) on the booking page.
	PayOnline          bool   `json:"pay_online"`
	PaystackSubaccount string `json:"paystack_subaccount"`
	TelegramChatID     string `json:"telegram_chat_id"`
	LastSummary        string `json:"-"`
	WhatsApp           bool   `json:"whatsapp"`
	WhatsAppTemplate   string `json:"whatsapp_template"`
	NotifyGuests       bool   `json:"notify_guests"`
	// Suspended by the platform admin: no new online bookings (see
	// bookingOpen). The reason is for the admin only.
	Suspended       bool   `json:"suspended"`
	SuspendedReason string `json:"-"`
	SuspendedAt     string `json:"-"`
	LastSeenAt      string `json:"-"`
	// BillingState is the subscription state: trial, active, past_due or
	// suspended (unpaid past the grace period; see billing.go).
	BillingState string `json:"billing_state"`
	// OwnershipHold is why online booking waits while we check who runs the
	// hotel (T77); "" when there is no question.
	OwnershipHold string `json:"ownership_hold,omitempty"`
}

// Control is the platform database (tenants, owners, hotel servers).
type Control struct {
	db  *sql.DB
	mu  sync.Mutex
	now func() time.Time
}

func openControl(path string) (*Control, error) {
	db, err := store.Open(path)
	if err != nil {
		return nil, err
	}
	sub, _ := fs.Sub(migrationsFS, "migrations")
	if err := store.Migrate(db, sub); err != nil {
		db.Close()
		return nil, err
	}
	return &Control{db: db, now: time.Now}, nil
}

func (c *Control) close() error { return c.db.Close() }

func (c *Control) ts() string { return c.now().UTC().Format(time.RFC3339) }

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$`)

// Subdomains we keep for ourselves.
var reservedSlugs = map[string]bool{
	"www": true, "api": true, "app": true, "admin": true, "edge": true, "mail": true,
	"static": true, "assets": true, "owner": true, "help": true, "support": true, "status": true,
}

// SignupInput is the signup form.
type SignupInput struct {
	Name     string
	Slug     string
	Phone    string
	City     string
	Email    string
	Password string
	Mode     string
}

func bad(format string, a ...any) error {
	return &hotel.Error{Code: "invalid", Msg: strings.TrimSpace(fmt.Sprintf(format, a...))}
}

// CreateTenant registers a hotel and its owner account.
func (c *Control) CreateTenant(ctx context.Context, in SignupInput) (Tenant, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Slug = strings.ToLower(strings.TrimSpace(in.Slug))
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	switch {
	case in.Name == "" || len(in.Name) > 100:
		return Tenant{}, bad("hotel name is required")
	case !slugRe.MatchString(in.Slug) || strings.Contains(in.Slug, "--"):
		return Tenant{}, bad("web address must be 3–40 characters: lowercase letters, numbers and dashes")
	case reservedSlugs[in.Slug]:
		return Tenant{}, bad("that web address is reserved")
	case !strings.Contains(in.Email, "@") || len(in.Email) > 160:
		return Tenant{}, bad("a valid email is required")
	case in.Mode != "edge" && in.Mode != "cloud":
		return Tenant{}, bad("choose a plan")
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		return Tenant{}, bad("%s", err.Error())
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return Tenant{}, err
	}
	defer tx.Rollback()
	var one int
	if err := tx.QueryRow(`SELECT 1 FROM tenants WHERE slug = ?`, in.Slug).Scan(&one); err == nil {
		return Tenant{}, bad("the web address %s is taken", in.Slug)
	}
	if err := tx.QueryRow(`SELECT 1 FROM owners WHERE email = ?`, in.Email).Scan(&one); err == nil {
		return Tenant{}, bad("an account with that email already exists")
	}
	now := c.ts()
	res, err := tx.Exec(`INSERT INTO tenants (slug, name, phone, city, mode, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		in.Slug, in.Name, strings.TrimSpace(in.Phone), strings.TrimSpace(in.City), in.Mode, now)
	if err != nil {
		return Tenant{}, err
	}
	id, _ := res.LastInsertId()
	if _, err := tx.Exec(`INSERT INTO owners (tenant_id, email, pass_hash, created_at) VALUES (?, ?, ?, ?)`,
		id, in.Email, hash, now); err != nil {
		return Tenant{}, err
	}
	if err := tx.Commit(); err != nil {
		return Tenant{}, err
	}
	return c.tenantWhere(ctx, "id = ?", id)
}

const tenantCols = `id, slug, name, phone, city, mode, booking_enabled, created_at, pay_online, paystack_subaccount,
	telegram_chat_id, last_summary, notify_guests, suspended, suspended_reason, suspended_at, last_seen_at, billing_state,whatsapp,whatsapp_template,ownership_hold`

// scanTenant reads one row of tenantCols. Every query that lists tenants
// uses it, so a new column cannot be read in one place and missed in another.
func scanTenant(sc interface{ Scan(...any) error }) (Tenant, error) {
	var t Tenant
	err := sc.Scan(&t.ID, &t.Slug, &t.Name, &t.Phone, &t.City, &t.Mode, &t.BookingEnabled, &t.CreatedAt, &t.PayOnline, &t.PaystackSubaccount,
		&t.TelegramChatID, &t.LastSummary, &t.NotifyGuests, &t.Suspended, &t.SuspendedReason, &t.SuspendedAt, &t.LastSeenAt, &t.BillingState, &t.WhatsApp, &t.WhatsAppTemplate, &t.OwnershipHold)
	return t, err
}

func (c *Control) tenantWhere(ctx context.Context, where string, arg any) (Tenant, error) {
	t, err := scanTenant(c.db.QueryRowContext(ctx, `SELECT `+tenantCols+` FROM tenants WHERE `+where, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return t, hotel.ErrNotFound
	}
	return t, err
}

func (c *Control) TenantBySlug(ctx context.Context, slug string) (Tenant, error) {
	return c.tenantWhere(ctx, "slug = ?", strings.ToLower(slug))
}

func (c *Control) TenantByID(ctx context.Context, id int64) (Tenant, error) {
	return c.tenantWhere(ctx, "id = ?", id)
}

// CheckOwner verifies an owner login.
func (c *Control) CheckOwner(ctx context.Context, email, password string) (ownerID, tenantID, version int64, err error) {
	var hash string
	err = c.db.QueryRowContext(ctx, `SELECT id, tenant_id, pass_hash,version FROM owners WHERE email = ? OR phone = ?`,
		strings.ToLower(strings.TrimSpace(email)), mobile(email)).Scan(&ownerID, &tenantID, &hash, &version)
	if errors.Is(err, sql.ErrNoRows) {
		auth.CheckNobody(password)
	}
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !auth.CheckPassword(hash, password)) {
		return 0, 0, 0, bad("wrong phone, email or password")
	}
	return ownerID, tenantID, version, err
}

// SetOwnershipHold stops online booking while ownership is checked (T77), or
// with "" lets it start again.
func (c *Control) SetOwnershipHold(ctx context.Context, tenantID int64, why string) error {
	_, err := c.db.ExecContext(ctx, `UPDATE tenants SET ownership_hold=? WHERE id=?`, why, tenantID)
	return err
}

// SetBookingEnabled lets an owner switch online booking off and on.
func (c *Control) SetBookingEnabled(ctx context.Context, tenantID int64, on bool) error {
	_, err := c.db.ExecContext(ctx, `UPDATE tenants SET booking_enabled = ? WHERE id = ?`, on, tenantID)
	return err
}

const codeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

// NewPairingCode makes a short one-time code that a hotel server exchanges
// for its long-lived token. Only the hash is stored.
func (c *Control) NewPairingCode(ctx context.Context, tenantID int64, ttl time.Duration) (string, error) {
	b := make([]byte, 8)
	rand.Read(b)
	for i := range b {
		b[i] = codeAlphabet[int(b[i])%len(codeAlphabet)]
	}
	code := string(b[:4]) + "-" + string(b[4:])
	_, err := c.db.ExecContext(ctx, `INSERT INTO pairing_codes (code_hash, tenant_id, expires_at) VALUES (?, ?, ?)`,
		auth.HashToken(code), tenantID, c.now().Add(ttl).UTC().Format(time.RFC3339))
	return code, err
}

// Pair redeems a pairing code. Any previously paired hotel server for the
// same hotel is revoked.
func (c *Control) Pair(ctx context.Context, code, label string) (Tenant, string, error) {
	code = link.NormalCode(code)
	c.mu.Lock()
	defer c.mu.Unlock()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return Tenant{}, "", err
	}
	defer tx.Rollback()
	var tenantID int64
	var expires string
	var used bool
	err = tx.QueryRow(`SELECT tenant_id, expires_at, used FROM pairing_codes WHERE code_hash = ?`,
		auth.HashToken(code)).Scan(&tenantID, &expires, &used)
	// Which of the three it is tells the person setting up what to do, and
	// tells a guesser nothing: they would need the code to hear it was used.
	switch refuse := func(code, msg string) (Tenant, string, error) {
		return Tenant{}, "", &hotel.Error{Code: code, Msg: msg}
	}; {
	case errors.Is(err, sql.ErrNoRows):
		return refuse(link.PairWrong, "that code is wrong")
	case err == nil && used:
		return refuse(link.PairUsed, "that code has been used already")
	case err == nil && expires <= c.ts():
		return refuse(link.PairExpired, "that code has expired")
	}
	if err != nil {
		return Tenant{}, "", err
	}
	token := auth.RandomToken(32)
	if _, err := tx.Exec(`UPDATE pairing_codes SET used = 1 WHERE code_hash = ?`, auth.HashToken(code)); err != nil {
		return Tenant{}, "", err
	}
	if _, err := tx.Exec(`UPDATE edge_devices SET revoked = 1 WHERE tenant_id = ?`, tenantID); err != nil {
		return Tenant{}, "", err
	}
	if _, err := tx.Exec(`INSERT INTO edge_devices (tenant_id, token_hash, label, created_at) VALUES (?, ?, ?, ?)`,
		tenantID, auth.HashToken(token), label, c.ts()); err != nil {
		return Tenant{}, "", err
	}
	if err := tx.Commit(); err != nil {
		return Tenant{}, "", err
	}
	t, err := c.TenantByID(ctx, tenantID)
	return t, token, err
}

// TenantForToken finds the hotel a hotel-server token belongs to.
func (c *Control) TenantForToken(ctx context.Context, token string) (Tenant, error) {
	var tenantID int64
	err := c.db.QueryRowContext(ctx, `SELECT tenant_id FROM edge_devices WHERE token_hash = ? AND revoked = 0`,
		auth.HashToken(token)).Scan(&tenantID)
	if err != nil {
		return Tenant{}, errors.New("unknown or revoked token")
	}
	return c.TenantByID(ctx, tenantID)
}

// SetPayments sets the hotel's online-payment settings.
func (c *Control) SetPayments(ctx context.Context, tenantID int64, payOnline bool, subaccount string) error {
	subaccount = strings.TrimSpace(subaccount)
	if payOnline && !strings.HasPrefix(subaccount, "ACCT_") {
		return bad("enter the hotel's Paystack subaccount code (starts with ACCT_) before turning on online payment")
	}
	_, err := c.db.ExecContext(ctx, `UPDATE tenants SET pay_online = ?, paystack_subaccount = ? WHERE id = ?`,
		payOnline, subaccount, tenantID)
	return err
}

// Payment is one online payment attempt.
type Payment struct {
	ID         int64  `json:"id"`
	TenantID   int64  `json:"-"`
	BookingRef string `json:"booking_ref"`
	Reference  string `json:"reference"`
	AmountKobo int64  `json:"amount_kobo"`
	Email      string `json:"email"`
	GuestName  string `json:"guest_name"`
	Status     string `json:"status"`
	Attempts   int    `json:"attempts"`
	LastError  string `json:"last_error,omitempty"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
	// T192, see guest_money.go.
	Subaccount   string `json:"-"`
	Asked        int    `json:"-"`
	Problem      string `json:"problem,omitempty"`
	RefundedKobo int64  `json:"refunded_kobo"`
}

const paymentCols = `id, tenant_id, booking_ref, reference, amount_kobo, email, guest_name, status, attempts, last_error, created_at, updated_at, subaccount, asked, problem, refunded_kobo`

func scanPayment(s interface{ Scan(...any) error }) (Payment, error) {
	var p Payment
	err := s.Scan(&p.ID, &p.TenantID, &p.BookingRef, &p.Reference, &p.AmountKobo, &p.Email, &p.GuestName,
		&p.Status, &p.Attempts, &p.LastError, &p.CreatedAt, &p.UpdatedAt, &p.Subaccount, &p.Asked, &p.Problem, &p.RefundedKobo)
	return p, err
}

// CreatePayment claims a booking once, including concurrent resubmissions.
// One SQLite write avoids a race between looking up the hold and inserting.
// Never delete or rewrite older attempts.
func (c *Control) CreatePayment(ctx context.Context, p Payment) error {
	res, err := c.db.ExecContext(ctx, `INSERT INTO payments (tenant_id, booking_ref, reference, amount_kobo, email, guest_name,
 subaccount, ask_at, status, created_at, updated_at) SELECT ?, ?, ?, ?, ?, ?, ?, ?, 'pending', ?, ?
 WHERE NOT EXISTS (SELECT 1 FROM payments WHERE tenant_id=? AND booking_ref=?)`,
		p.TenantID, p.BookingRef, p.Reference, p.AmountKobo, p.Email, p.GuestName, p.Subaccount, stamp(c.now().Add(askAfter[0])), c.ts(), c.ts(), p.TenantID, p.BookingRef)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return checkoutStarted()
	}
	return err
}

func (c *Control) PaymentByReference(ctx context.Context, ref string) (Payment, error) {
	p, err := scanPayment(c.db.QueryRowContext(ctx, `SELECT `+paymentCols+` FROM payments WHERE reference = ? AND method='paystack'`, ref))
	if errors.Is(err, sql.ErrNoRows) {
		return p, hotel.ErrNotFound
	}
	return p, err
}

// MarkPaid moves a payment to 'paid' once Paystack has confirmed it. It
// returns false if it was already past that point (webhook + return page
// both arrive; only one should act).
func (c *Control) MarkPaid(ctx context.Context, ref, problem string) (bool, error) {
	res, err := c.db.ExecContext(ctx, `UPDATE payments SET status = 'paid', ask_at = '', problem = ?, updated_at = ?
		WHERE reference = ? AND method = 'paystack' AND status IN ('pending', 'abandoned')`, problem, c.ts(), ref)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// Finish only a still-paid delivery. A slower retry cannot undo a final state.
func (c *Control) SetPaymentStatus(ctx context.Context, ref, status, lastErr string) (bool, error) {
	res, err := c.db.ExecContext(ctx, `UPDATE payments SET status = ?, last_error = ?, attempts = attempts + 1, updated_at = ?
		WHERE reference = ? AND status='paid'`, status, lastErr, c.ts(), ref)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// PaymentsToDeliver lists payments that are paid but not yet on the hotel's bill.
func (c *Control) PaymentsToDeliver(ctx context.Context) ([]Payment, error) {
	return c.payments(ctx, `status = 'paid' ORDER BY id LIMIT 200`)
}

// ListPayments lists a hotel's recent payments.
func (c *Control) ListPayments(ctx context.Context, tenantID int64) ([]Payment, error) {
	return c.payments(ctx, `tenant_id = ? AND method = 'paystack' AND (status != 'abandoned' OR problem != '') ORDER BY id DESC LIMIT 200`, tenantID)
}

func (c *Control) payments(ctx context.Context, where string, args ...any) ([]Payment, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT `+paymentCols+` FROM payments WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Payment{}
	for rows.Next() {
		p, err := scanPayment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetTelegram stores the owner's Telegram chat ID ("" turns alerts off).
func (c *Control) SetTelegram(ctx context.Context, tenantID int64, chatID string) error {
	chatID = strings.TrimSpace(chatID)
	if chatID != "" {
		if _, err := strconv.ParseInt(chatID, 10, 64); err != nil {
			return bad("a Telegram chat ID is a number, like 123456789 (groups start with -)")
		}
	}
	_, err := c.db.ExecContext(ctx, `UPDATE tenants SET telegram_chat_id = ? WHERE id = ?`, chatID, tenantID)
	return err
}

// TenantsWithAlerts lists hotels whose owner wants Telegram alerts.
func (c *Control) TenantsWithAlerts(ctx context.Context) ([]Tenant, error) {
	return c.tenantList(ctx, `telegram_chat_id != ''`)
}

// TenantsInMode lists the hotels that run in one mode ("cloud" or "edge").
func (c *Control) TenantsInMode(ctx context.Context, mode string) ([]Tenant, error) {
	return c.tenantList(ctx, `mode = ?`, mode)
}

func (c *Control) tenantList(ctx context.Context, where string, args ...any) ([]Tenant, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT `+tenantCols+` FROM tenants WHERE `+where+` ORDER BY id`, args...)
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

// ClaimSummary marks today's summary as sent; false if already sent.
func (c *Control) ClaimSummary(ctx context.Context, tenantID int64, date string) (bool, error) {
	res, err := c.db.ExecContext(ctx, `UPDATE tenants SET last_summary = ? WHERE id = ? AND last_summary != ?`, date, tenantID, date)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// CountRefundsNeeded counts paid bookings that could not be kept.
func (c *Control) CountRefundsNeeded(ctx context.Context, tenantID int64) (int, error) {
	var n int
	err := c.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM payments WHERE tenant_id = ? AND status = 'refund_needed' AND refunded_kobo < amount_kobo`, tenantID).Scan(&n)
	return n, err
}

// SetNotifyGuests turns guest confirmations on or off.
func (c *Control) SetNotifyGuests(ctx context.Context, tenantID int64, on bool) error {
	_, err := c.db.ExecContext(ctx, `UPDATE tenants SET notify_guests = ? WHERE id = ?`, on, tenantID)
	return err
}
