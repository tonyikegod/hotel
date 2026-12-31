package hotel

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Cash shifts and the cashier close-out (T16).
//
// A cashier opens a shift with the float in the drawer. Everything they
// take while it is open counts towards it: payments and refunds on guests'
// bills (folio_lines) and payments at the bar and restaurant
// (order_payments, one row per method of a split bill), all by the person
// who recorded them. When they close it they count the cash; the
// expected cash is the float plus cash taken less cash paid back, and any
// difference shows on the handover. The totals are written into the shift
// at close, so a handover never changes afterwards.
//
// Each payment is given its shift when it is taken, in the same step (T198),
// so what a shift holds is a fact and not worked out from the time. A payment
// taken with no shift open belongs to none and is listed for the manager
// (OutsideShifts). Shifts opened before T198 still go by time.
//
// Expenses are not part of the drawer: they are paid from whatever purse
// the expense says.

// Shift is one cashier's shift.
type Shift struct {
	ID        int64  `json:"id"`
	StaffID   int64  `json:"staff_id"`
	StaffName string `json:"staff_name"`
	OpenedAt  string `json:"opened_at"`
	ClosedAt  string `json:"closed_at,omitempty"`
	ClosedBy  string `json:"closed_by,omitempty"`
	Open      bool   `json:"open"`
	FloatKobo int64  `json:"float_kobo"`

	// Money taken during the shift (worked out live while it is open).
	CashInKobo       int64 `json:"cash_in_kobo"`
	CashOutKobo      int64 `json:"cash_out_kobo"` // cash refunds
	POSKobo          int64 `json:"pos_kobo"`      // card terminal, refunds taken off
	TransferKobo     int64 `json:"transfer_kobo"`
	OtherKobo        int64 `json:"other_kobo"`
	ExpectedCashKobo int64 `json:"expected_cash_kobo"` // float + cash in − cash out

	// What was counted at close, and the differences (counted − expected:
	// below zero is short, above is over).
	CountedCashKobo     int64  `json:"counted_cash_kobo"`
	CountedPOSKobo      *int64 `json:"counted_pos_kobo"`
	CountedTransferKobo *int64 `json:"counted_transfer_kobo"`
	CashDiffKobo        int64  `json:"cash_difference_kobo"`
	POSDiffKobo         *int64 `json:"pos_difference_kobo"`
	TransferDiffKobo    *int64 `json:"transfer_difference_kobo"`
	Note                string `json:"note,omitempty"`

	// ReviewPayments: the list of payments doesn't add up to the saved close.
	// It can only happen on a shift from before T198.
	ReviewPayments bool `json:"review_payments,omitempty"`
	// LateVoidsKobo is money that was counted at the close and voided since
	// (refunds taken off).
	LateVoidsKobo int64 `json:"late_voids_kobo,omitempty"`
	LateVoids     int   `json:"late_voids,omitempty"`
	// What a manager decided about a cash difference (T223).
	Review     string `json:"review,omitempty"` // accepted | recover
	ReviewNote string `json:"review_note,omitempty"`
	ReviewName string `json:"review_name,omitempty"`
	ReviewAt   string `json:"review_at,omitempty"`
	exact      bool
	Payments   []ShiftPayment `json:"payments,omitempty"` // on the handover
}

// ShiftPayment is one payment or refund in a shift.
type ShiftPayment struct {
	At          string `json:"at"`
	Where       string `json:"where"` // bill | bar
	Kind        string `json:"kind"`  // payment | refund
	Method      string `json:"method"`
	AmountKobo  int64  `json:"amount_kobo"`
	Ref         string `json:"ref"` // booking or order
	Description string `json:"description"`
	VoidedLate  bool   `json:"voided_late,omitempty"` // voided after the shift was closed
	Staff       string `json:"staff,omitempty"`       // only on the list of payments outside a shift
}

// ShiftClose is what the cashier counted.
type ShiftClose struct {
	CountedCashKobo     int64  `json:"counted_cash_kobo"`
	CountedPOSKobo      *int64 `json:"counted_pos_kobo"`
	CountedTransferKobo *int64 `json:"counted_transfer_kobo"`
	Note                string `json:"note"`
}

const shiftCols = `id, staff_id, staff_name, opened_at, float_kobo, closed_at, closed_by, cash_in_kobo, cash_out_kobo,
	pos_kobo, transfer_kobo, other_kobo, expected_cash_kobo, counted_cash_kobo, counted_pos_kobo, counted_transfer_kobo, note, exact, review, review_note, review_name, review_at`

func scanShift(row interface{ Scan(...any) error }) (Shift, error) {
	var s Shift
	var pos, transfer sql.NullInt64
	err := row.Scan(&s.ID, &s.StaffID, &s.StaffName, &s.OpenedAt, &s.FloatKobo, &s.ClosedAt, &s.ClosedBy, &s.CashInKobo,
		&s.CashOutKobo, &s.POSKobo, &s.TransferKobo, &s.OtherKobo, &s.ExpectedCashKobo, &s.CountedCashKobo, &pos, &transfer, &s.Note, &s.exact, &s.Review, &s.ReviewNote, &s.ReviewName, &s.ReviewAt)
	s.Open = s.ClosedAt == ""
	if pos.Valid {
		s.CountedPOSKobo = &pos.Int64
	}
	if transfer.Valid {
		s.CountedTransferKobo = &transfer.Int64
	}
	if !s.Open {
		s.differences()
	}
	return s, err
}

func (s *Shift) differences() {
	s.CashDiffKobo = s.CountedCashKobo - s.ExpectedCashKobo
	s.POSDiffKobo, s.TransferDiffKobo = nil, nil
	if s.CountedPOSKobo != nil {
		d := *s.CountedPOSKobo - s.POSKobo
		s.POSDiffKobo = &d
	}
	if s.CountedTransferKobo != nil {
		d := *s.CountedTransferKobo - s.TransferKobo
		s.TransferDiffKobo = &d
	}
}

// openShiftOf is the shift a person has open now, or 0. It is asked in the
// transaction that records the money, so a close can't come in between.
func openShiftOf(tx *sql.Tx, staffID int64) (int64, error) {
	if staffID == 0 {
		return 0, nil
	}
	var id int64
	err := tx.QueryRow(`SELECT id FROM shifts WHERE staff_id = ? AND closed_at = ''`, staffID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// payments lists what was taken in a shift, up to and including `to`. A line
// voided after the close stays, marked, as it was part of what was counted.
func (s Shift) payments(q queryer, to string) ([]ShiftPayment, error) {
	if s.exact {
		return readPayments(q.Query(`SELECT l.created_at, 'bill', l.kind, l.method, l.amount_kobo, b.ref, l.description, l.void_late, ''
			FROM folio_lines l JOIN bookings b ON b.id = l.booking_id
			WHERE l.shift_id = ? AND l.kind IN ('payment', 'refund') AND (l.voided = 0 OR l.void_late = 1)
			UNION ALL
			SELECT p.created_at, 'bar', 'payment', p.method, p.amount_kobo, o.ref, o.label, 0, ''
			FROM order_payments p JOIN orders o ON o.id = p.order_id WHERE p.shift_id = ?
			ORDER BY 1`, s.ID, s.ID))
	}
	return paymentsByTime(q, s.StaffID, s.OpenedAt, to)
}

// paymentsByTime is what staffID took from `from` up to and including `to`:
// all that can be said about a shift from before T198.
func paymentsByTime(q queryer, staffID int64, from, to string) ([]ShiftPayment, error) {
	return readPayments(q.Query(`SELECT l.created_at, 'bill', l.kind, l.method, l.amount_kobo, b.ref, l.description, 0, ''
		FROM folio_lines l JOIN bookings b ON b.id = l.booking_id
		WHERE l.staff_id = ? AND l.voided = 0 AND l.kind IN ('payment', 'refund') AND l.created_at >= ? AND l.created_at <= ?
		UNION ALL
		SELECT p.created_at, 'bar', 'payment', p.method, p.amount_kobo, o.ref, o.label, 0, ''
		FROM order_payments p JOIN orders o ON o.id = p.order_id
		WHERE p.staff_id = ? AND p.created_at >= ? AND p.created_at <= ?
		ORDER BY 1`, staffID, from, to, staffID, from, to))
}

func readPayments(rows *sql.Rows, err error) ([]ShiftPayment, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ShiftPayment{}
	for rows.Next() {
		var p ShiftPayment
		if err := rows.Scan(&p.At, &p.Where, &p.Kind, &p.Method, &p.AmountKobo, &p.Ref, &p.Description, &p.VoidedLate, &p.Staff); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// tally adds up payments into the shift's totals.
func (s *Shift) tally(list []ShiftPayment) {
	s.CashInKobo, s.CashOutKobo, s.POSKobo, s.TransferKobo, s.OtherKobo = 0, 0, 0, 0, 0
	for _, p := range list {
		amount := p.AmountKobo
		if p.Kind == "refund" {
			amount = -amount
		}
		switch p.Method {
		case "cash":
			if amount >= 0 {
				s.CashInKobo += amount
			} else {
				s.CashOutKobo -= amount
			}
		case "pos":
			s.POSKobo += amount
		case "transfer":
			s.TransferKobo += amount
		default:
			s.OtherKobo += amount
		}
	}
	s.ExpectedCashKobo = s.FloatKobo + s.CashInKobo - s.CashOutKobo
}

// OpenShift starts a shift for by with floatKobo in the drawer.
func (h *Hotel) OpenShift(ctx context.Context, floatKobo int64, by Actor) (Shift, error) {
	if floatKobo < 0 || floatKobo > 10_000_000_00 {
		return Shift{}, invalid("the float must be between ₦0 and ₦10,000,000")
	}
	if by.ID == 0 {
		return Shift{}, invalid("only a staff login can open a shift")
	}
	var id int64
	err := h.write(ctx, func(tx *sql.Tx) error {
		var open string
		err := tx.QueryRow(`SELECT opened_at FROM shifts WHERE staff_id = ? AND closed_at = ''`, by.ID).Scan(&open)
		if err == nil {
			return &Error{"bad_state", "you already have a shift open since " + h.clockTime(open) + ". Close it first."}
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		now := h.now()
		res, err := tx.Exec(`INSERT INTO shifts (staff_id, staff_name, opened_at, float_kobo, updated_at, exact) VALUES (?, ?, ?, ?, ?, 1)`,
			by.ID, by.Name, ts(now), floatKobo, ts(now))
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		if err := logChange(tx, now, "shifts", id); err != nil {
			return err
		}
		return h.auditTx(tx, now, by, "shift_opened", "shift "+strconv.FormatInt(id, 10), "float "+nairaText(floatKobo))
	})
	if err != nil {
		return Shift{}, err
	}
	return h.GetShift(ctx, id, false)
}

// CurrentShift is staffID's open shift with its running totals, or nil.
func (h *Hotel) CurrentShift(ctx context.Context, staffID int64) (*Shift, error) {
	var id int64
	err := h.db.QueryRowContext(ctx, `SELECT id FROM shifts WHERE staff_id = ? AND closed_at = ''`, staffID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s, err := h.GetShift(ctx, id, true)
	return &s, err
}

// GetShift loads a shift. An open one gets its running totals; withPayments
// adds the list of payments for the handover.
func (h *Hotel) GetShift(ctx context.Context, id int64, withPayments bool) (Shift, error) {
	s, err := scanShift(h.db.QueryRowContext(ctx, `SELECT `+shiftCols+` FROM shifts WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrNotFound
	}
	if err != nil {
		return s, err
	}
	if !s.Open && !withPayments {
		return s, nil
	}
	to := s.ClosedAt
	if s.Open {
		to = ts(h.now())
	}
	list, err := s.payments(h.db, to)
	if err != nil {
		return s, err
	}
	if s.Open {
		s.tally(list)
	} else {
		// The persisted close is authoritative. On a shift that goes by time, a
		// payment after the close but in the same second shows up here too.
		detail := Shift{}
		detail.tally(list)
		s.ReviewPayments = detail.CashInKobo != s.CashInKobo || detail.CashOutKobo != s.CashOutKobo ||
			detail.POSKobo != s.POSKobo || detail.TransferKobo != s.TransferKobo || detail.OtherKobo != s.OtherKobo
	}
	for _, p := range list {
		if p.VoidedLate {
			s.LateVoids++
			if p.Kind == "refund" {
				s.LateVoidsKobo -= p.AmountKobo
			} else {
				s.LateVoidsKobo += p.AmountKobo
			}
		}
	}
	if withPayments {
		s.Payments = list
	}
	return s, nil
}

// CloseShift ends a shift with what was counted. A difference in the cash
// needs a note saying why. by may be the cashier or someone allowed to
// close anyone's shift (the API checks which).
func (h *Hotel) CloseShift(ctx context.Context, id int64, c ShiftClose, by Actor) (Shift, error) {
	for _, v := range []*int64{&c.CountedCashKobo, c.CountedPOSKobo, c.CountedTransferKobo} {
		if v != nil && (*v < 0 || *v > 100_000_000_00) {
			return Shift{}, invalid("counted amounts are ₦0 or more")
		}
	}
	if len(c.Note) > 300 {
		return Shift{}, invalid("the note is too long")
	}
	var s Shift
	err := h.write(ctx, func(tx *sql.Tx) error {
		var err error
		s, err = scanShift(tx.QueryRow(`SELECT `+shiftCols+` FROM shifts WHERE id = ?`, id))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !s.Open {
			return &Error{"bad_state", "this shift was already closed at " + h.clockTime(s.ClosedAt)}
		}
		now := h.now()
		list, err := s.payments(tx, ts(now))
		if err != nil {
			return err
		}
		s.tally(list)
		s.CountedCashKobo, s.CountedPOSKobo, s.CountedTransferKobo, s.Note = c.CountedCashKobo, c.CountedPOSKobo, c.CountedTransferKobo, c.Note
		s.differences()
		if s.CashDiffKobo != 0 && len(strings.TrimSpace(c.Note)) == 0 {
			word := "over"
			if s.CashDiffKobo < 0 {
				word = "short"
			}
			return &Error{"note_needed", "The cash is " + nairaText(abs64(s.CashDiffKobo)) + " " + word +
				". Count again, or add a note saying why."}
		}
		s.ClosedAt, s.ClosedBy, s.Open = ts(now), by.Name, false
		if _, err := tx.Exec(`UPDATE shifts SET closed_at = ?, closed_by = ?, cash_in_kobo = ?, cash_out_kobo = ?, pos_kobo = ?,
			transfer_kobo = ?, other_kobo = ?, expected_cash_kobo = ?, counted_cash_kobo = ?, counted_pos_kobo = ?,
			counted_transfer_kobo = ?, note = ?, updated_at = ? WHERE id = ?`,
			s.ClosedAt, s.ClosedBy, s.CashInKobo, s.CashOutKobo, s.POSKobo, s.TransferKobo, s.OtherKobo, s.ExpectedCashKobo,
			s.CountedCashKobo, nullInt(s.CountedPOSKobo), nullInt(s.CountedTransferKobo), strings.TrimSpace(s.Note), ts(now), id); err != nil {
			return err
		}
		if err := logChange(tx, now, "shifts", id); err != nil {
			return err
		}
		details := "expected cash " + nairaText(s.ExpectedCashKobo) + ", counted " + nairaText(s.CountedCashKobo)
		switch {
		case s.CashDiffKobo < 0:
			details += ", short " + nairaText(-s.CashDiffKobo)
		case s.CashDiffKobo > 0:
			details += ", over " + nairaText(s.CashDiffKobo)
		}
		if s.Note != "" {
			details += " (" + strings.TrimSpace(s.Note) + ")"
		}
		if err := h.auditTx(tx, now, by, "shift_closed", s.StaffName+"'s shift", details); err != nil {
			return err
		}
		if s.CashDiffKobo < 0 {
			return h.notify(tx, now, NoteCashShort, "Cash short on "+s.StaffName+"'s shift",
				nairaText(-s.CashDiffKobo)+" short. "+strings.TrimSpace(s.Note), "#/shifts", "")
		}
		return nil
	})
	if err != nil {
		return Shift{}, err
	}
	return h.GetShift(ctx, id, true)
}

// ReviewShift records what a manager decided about cash that was over or
// short: accepted, or to be paid back by the cashier. The count, the handover
// and the books stay as they are.
func (h *Hotel) ReviewShift(ctx context.Context, id int64, decision, note string, by Actor) (Shift, error) {
	note = strings.TrimSpace(note)
	if decision != "accepted" && decision != "recover" {
		return Shift{}, invalid("choose whether it is accepted or to be paid back")
	}
	if note == "" || len(note) > 300 {
		return Shift{}, invalid("say what you found, in up to 300 letters")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		s, err := scanShift(tx.QueryRow(`SELECT `+shiftCols+` FROM shifts WHERE id = ?`, id))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		switch {
		case s.Open:
			return &Error{"bad_state", "the shift is still open"}
		case s.CashDiffKobo == 0:
			return &Error{"bad_state", "the cash agreed: there is nothing to decide"}
		case s.StaffID == by.ID:
			return &Error{"not_allowed", "somebody else has to look at your own shift"}
		case decision == "recover" && s.CashDiffKobo > 0:
			return invalid("the cash was over, so there is nothing to pay back")
		}
		now := h.now()
		if _, err := tx.Exec(`UPDATE shifts SET review = ?, review_note = ?, review_name = ?, review_at = ?, updated_at = ? WHERE id = ?`,
			decision, note, by.Name, ts(now), ts(now), id); err != nil {
			return err
		}
		if err := logChange(tx, now, "shifts", id); err != nil {
			return err
		}
		what := nairaText(abs64(s.CashDiffKobo)) + " over, accepted"
		if s.CashDiffKobo < 0 {
			what = nairaText(-s.CashDiffKobo) + map[string]string{"accepted": " short, accepted", "recover": " short, to be paid back"}[decision]
		}
		return h.auditTx(tx, now, by, "shift_reviewed", s.StaffName+"'s shift", what+": "+note)
	})
	if err != nil {
		return Shift{}, err
	}
	return h.GetShift(ctx, id, true)
}

// ShiftsPage is one page of every shift the hotel has had, newest first;
// staffID 0 means everyone's. Open ones have their running totals (T105).
func (h *Hotel) ShiftsPage(ctx context.Context, staffID int64, page, size int) (Paged[Shift], error) {
	out, err := onePage(ctx, h.db, `SELECT `+shiftCols, `FROM shifts`, `(? = 0 OR staff_id = ?)`, `opened_at DESC, id DESC`,
		[]any{staffID, staffID}, page, size, func(rows *sql.Rows) (Shift, error) { return scanShift(rows) })
	for i := range out.Items {
		if err == nil && out.Items[i].Open {
			out.Items[i], err = h.GetShift(ctx, out.Items[i].ID, false)
		}
	}
	return out, err
}

// ListShifts lists shifts opened from `from` (a date) up to `to` (a date,
// not included), newest first; staffID 0 means everyone's.
func (h *Hotel) ListShifts(ctx context.Context, from, to string, staffID int64) ([]Shift, error) {
	if _, err := time.Parse(dateLayout, from); err != nil {
		return nil, invalid("from must be a date")
	}
	if _, err := time.Parse(dateLayout, to); err != nil || to <= from {
		return nil, invalid("to must be a date after from")
	}
	fromUTC, _ := h.dayBoundsUTC(from)
	toUTC, _ := h.dayBoundsUTC(to)
	rows, err := h.db.QueryContext(ctx, `SELECT `+shiftCols+` FROM shifts
		WHERE ((opened_at >= ? AND opened_at < ?) OR closed_at = '') AND (? = 0 OR staff_id = ?)
		ORDER BY opened_at DESC LIMIT 500`, fromUTC, toUTC, staffID, staffID)
	if err != nil {
		return nil, err
	}
	var out []Shift
	for rows.Next() {
		s, err := scanShift(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Open shifts get their running totals.
	for i := range out {
		if out[i].Open {
			if out[i], err = h.GetShift(ctx, out[i].ID, false); err != nil {
				return nil, err
			}
		}
	}
	if out == nil {
		out = []Shift{}
	}
	return out, nil
}

func nullInt(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}

func abs64(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

// clockTime shows a UTC timestamp as the hotel's local time of day.
func (h *Hotel) clockTime(stamp string) string {
	t, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return stamp
	}
	return t.In(h.Location).Format("15:04")
}

// OutsideShifts is one page of the money staff took with no shift open,
// newest first: in no handover, so nobody has counted it. It starts with the
// first shift kept exactly (T198); before that nothing can be said. Money
// that came online has no cashier and isn't here.
func (h *Hotel) OutsideShifts(ctx context.Context, page, size int) (Paged[ShiftPayment], error) {
	return onePage(ctx, h.db, `SELECT at, place, kind, method, amount_kobo, ref, description, 0, staff_name`, `FROM (
		SELECT l.created_at at, 'bill' place, l.kind, l.method, l.amount_kobo, b.ref, l.description, l.staff_name, l.id
		FROM folio_lines l JOIN bookings b ON b.id = l.booking_id
		WHERE l.shift_id = 0 AND l.staff_id != 0 AND l.voided = 0 AND l.kind IN ('payment', 'refund') AND l.method IN ('cash', 'pos', 'transfer')
		UNION ALL
		SELECT p.created_at, 'bar', 'payment', p.method, p.amount_kobo, o.ref, o.label, p.staff_name, p.id
		FROM order_payments p JOIN orders o ON o.id = p.order_id
		WHERE p.shift_id = 0 AND p.staff_id != 0 AND p.method IN ('cash', 'pos', 'transfer'))`,
		`at >= coalesce((SELECT min(opened_at) FROM shifts WHERE exact = 1), '9999')`, `at DESC, id DESC`, nil, page, size,
		func(rows *sql.Rows) (ShiftPayment, error) {
			var p ShiftPayment
			err := rows.Scan(&p.At, &p.Where, &p.Kind, &p.Method, &p.AmountKobo, &p.Ref, &p.Description, &p.VoidedLate, &p.Staff)
			return p, err
		})
}
