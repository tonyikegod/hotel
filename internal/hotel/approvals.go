package hotel

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"hms/internal/auth"
)

// Supervisor approval (T15). A hotel can set two limits: bill-line and order
// voids over one amount, and discounts or refunds over another, then need a
// supervisor (someone with the "approve" permission) to type their PIN on
// the same screen. With no limit set, the default, nothing needs approval.
// People who can approve never need someone else's PIN. Letting a guest into
// a room that isn't clean yet always needs one (roomready.go).

// What needs approving.
const (
	ApproveVoid     = "void"     // a bill line or a whole order
	ApproveDiscount = "discount" // a discount or refund on a bill
)

// Wrong PINs in a row before the PIN is locked, and for how long.
const (
	MaxPINFailures = 5
	PINLockFor     = 15 * time.Minute
)

// Approval is a supervisor's username and PIN, sent with the request.
type Approval struct {
	Username string `json:"username"`
	PIN      string `json:"pin"`
}

// ApprovalSettings are the hotel's limits in kobo. Nil means "never needs
// approval"; 0 means "always".
type ApprovalSettings struct {
	VoidLimitKobo     *int64 `json:"void_limit_kobo"`
	DiscountLimitKobo *int64 `json:"discount_limit_kobo"`
}

var approvalKeys = map[string]string{ApproveVoid: "approval_void_kobo", ApproveDiscount: "approval_discount_kobo"}

// ApprovalSettings reads the limits.
func (h *Hotel) ApprovalSettings(ctx context.Context) (ApprovalSettings, error) {
	var s ApprovalSettings
	for kind, key := range approvalKeys {
		v, err := h.Meta(ctx, key)
		if err != nil {
			return s, err
		}
		if v == "" {
			continue
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			continue
		}
		if kind == ApproveVoid {
			s.VoidLimitKobo = &n
		} else {
			s.DiscountLimitKobo = &n
		}
	}
	return s, nil
}

// SetApprovalSettings saves the limits.
func (h *Hotel) SetApprovalSettings(ctx context.Context, s ApprovalSettings) error {
	for kind, v := range map[string]*int64{ApproveVoid: s.VoidLimitKobo, ApproveDiscount: s.DiscountLimitKobo} {
		val := ""
		if v != nil {
			if *v < 0 || *v > 1_000_000_000_00 {
				return invalid("approval limits are ₦0 or more")
			}
			val = strconv.FormatInt(*v, 10)
		}
		if err := h.SetMeta(ctx, approvalKeys[kind], val); err != nil {
			return err
		}
	}
	return nil
}

// CheckApproval decides whether st may void or discount amountKobo. It
// returns the approving supervisor's name, or "" when no approval was
// needed. Without a needed approval the error has code
// "approval_required"; a wrong or locked PIN gives "approval_refused".
func (h *Hotel) CheckApproval(ctx context.Context, st Staff, kind string, amountKobo int64, ap *Approval) (string, error) {
	limits, err := h.ApprovalSettings(ctx)
	if err != nil {
		return "", err
	}
	limit := limits.VoidLimitKobo
	what := "Voids"
	if kind == ApproveDiscount {
		limit, what = limits.DiscountLimitKobo, "Discounts and refunds"
	}
	if limit == nil || amountKobo <= *limit || st.Can(PermApprove) {
		return "", nil
	}
	if ap == nil || strings.TrimSpace(ap.Username) == "" {
		msg := what + " need a supervisor's approval"
		if *limit > 0 {
			msg = what + " over " + nairaText(*limit) + " need a supervisor's approval"
		}
		return "", &Error{"approval_required", msg + "."}
	}
	return h.supervisorPIN(ctx, ap)
}

// supervisorPIN checks a supervisor's username and PIN, and returns their
// name. Too many wrong PINs lock it for a while.
func (h *Hotel) supervisorPIN(ctx context.Context, ap *Approval) (string, error) {
	username := strings.ToLower(strings.TrimSpace(ap.Username))
	var hash string
	var failures int
	var lockedUntil string
	row := h.db.QueryRowContext(ctx, `SELECT `+staffCols+`, s.pin_hash, s.pin_failures, s.pin_locked_until`+staffFrom+
		`WHERE s.username = ? AND s.active = 1`, username)
	sup, err := h.scanStaff(row, &hash, &failures, &lockedUntil)
	refused := &Error{"approval_refused", "That supervisor name and PIN don't match."}
	if errors.Is(err, sql.ErrNoRows) {
		auth.CheckPassword(fakeHash(), ap.PIN)
		return "", refused
	}
	if err != nil {
		return "", err
	}
	now := h.now()
	if lockedUntil > ts(now) {
		return "", &Error{"approval_refused", sup.Display() + "'s PIN is locked after too many wrong tries. Try again later."}
	}
	if hash == "" || !sup.Can(PermApprove) {
		auth.CheckPassword(fakeHash(), ap.PIN)
		return "", &Error{"approval_refused", sup.Display() + " can't approve this. Ask a supervisor with a PIN."}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !auth.CheckPassword(hash, ap.PIN) {
		failures++
		lock := ""
		if failures >= MaxPINFailures {
			lock, failures = ts(now.Add(PINLockFor)), 0
		}
		if _, err := h.db.ExecContext(ctx, `UPDATE staff SET pin_failures = ?, pin_locked_until = ? WHERE id = ?`,
			failures, lock, sup.ID); err != nil {
			return "", err
		}
		return "", refused
	}
	if _, err := h.db.ExecContext(ctx, `UPDATE staff SET pin_failures = 0, pin_locked_until = '' WHERE id = ?`, sup.ID); err != nil {
		return "", err
	}
	return sup.Display(), nil
}

// SetPIN sets a supervisor's own PIN, after checking their password.
func (h *Hotel) SetPIN(ctx context.Context, id int64, password, pin string) error {
	st, err := h.GetStaff(ctx, id)
	if err != nil {
		return err
	}
	if !st.Can(PermApprove) {
		return invalid("only people who can approve need a PIN")
	}
	if len(pin) < 4 || len(pin) > 8 || strings.Trim(pin, "0123456789") != "" {
		return invalid("the PIN must be 4 to 8 digits")
	}
	var passHash string
	if err := h.db.QueryRowContext(ctx, `SELECT pass_hash FROM staff WHERE id = ?`, id).Scan(&passHash); err != nil {
		return err
	}
	if !auth.CheckPassword(passHash, password) {
		return invalid("your password is wrong")
	}
	pinHash, err := auth.HashSecret(pin)
	if err != nil {
		return invalid("%s", err.Error())
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	_, err = h.db.ExecContext(ctx, `UPDATE staff SET pin_hash = ?, pin_failures = 0, pin_locked_until = '', updated_at = ? WHERE id = ?`,
		pinHash, ts(h.now()), id)
	return err
}

// ClearPIN removes someone's PIN (an admin does this if it was shared).
func (h *Hotel) ClearPIN(ctx context.Context, id int64) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	res, err := h.db.ExecContext(ctx, `UPDATE staff SET pin_hash = '', pin_failures = 0, pin_locked_until = '', updated_at = ? WHERE id = ?`,
		ts(h.now()), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
