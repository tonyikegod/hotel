package hotel

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Actor is the person (or "online") behind a change.
type Actor struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// FolioLine is one line on a guest's bill.
type FolioLine struct {
	ID          int64  `json:"id"`
	Kind        string `json:"kind"` // charge | discount | payment | refund
	Description string `json:"description"`
	AmountKobo  int64  `json:"amount_kobo"`
	Method      string `json:"method,omitempty"`
	Reference   string `json:"reference,omitempty"`
	StaffName   string `json:"staff_name,omitempty"`
	Voided      bool   `json:"voided"`
	VoidReason  string `json:"void_reason,omitempty"`
	CreatedAt   string `json:"created_at"`
	// Locked: the line is on a day that has been closed, so it can't be
	// voided (correct it with a discount or refund today instead).
	Locked bool `json:"locked,omitempty"`
	// RequestID is the same each time one tap is sent again, so it is
	// recorded once (T87). Only read from requests.
	RequestID string `json:"request_id,omitempty"`
}

// Folio is a booking's bill.
type Folio struct {
	// Repeated: nothing was added, because this request, or a payment with
	// this slip number, is already on the bill.
	Repeated      bool        `json:"repeated,omitempty"`
	Booking       Booking     `json:"booking"`
	Lines         []FolioLine `json:"lines"`
	RoomKobo      int64       `json:"room_kobo"`
	ChargesKobo   int64       `json:"charges_kobo"`
	DiscountsKobo int64       `json:"discounts_kobo"`
	PaymentsKobo  int64       `json:"payments_kobo"`
	RefundsKobo   int64       `json:"refunds_kobo"`
	Taxes         []TaxLine   `json:"taxes"`
	TaxKobo       int64       `json:"tax_kobo"`
	// BalanceKobo > 0: guest owes the hotel. < 0: hotel owes the guest.
	BalanceKobo int64 `json:"balance_kobo"`
	// CompanyKobo is the part a company took over (T222): the guest no longer
	// owes it, and it isn't money received.
	CompanyKobo int64           `json:"company_kobo"`
	Companies   []CompanyCharge `json:"companies,omitempty"`
	// Changes to the stay's dates, room or room charge, oldest first.
	Changes []StayChange `json:"changes"`
	// Rooms of a stay that moves, night by night; left out when it doesn't.
	Rooms []StayRoom `json:"rooms,omitempty"`
}

var methods = map[string]bool{"cash": true, "pos": true, "transfer": true, "paystack": true, "other": true}

func validMethod(m string) bool { return methods[m] }

// ErrBalanceDue is returned when checking out a guest who still owes money.
var ErrBalanceDue = &Error{"balance_due", "the guest still has a balance to pay"}

func nairaText(kobo int64) string {
	s := strconv.FormatInt(kobo/100, 10)
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return "₦" + b.String()
}

// roomCharge counts only for bookings that are (or were) going ahead. A
// cancelled or no-show booking charges what the hotel kept under its
// cancellation rule (T64): fee.
func roomCharge(status string, total, fee int64) int64 {
	switch status {
	case "hold", "confirmed", "checked_in", "checked_out":
		return total
	case "cancelled", "no_show":
		return fee
	}
	return 0
}

// taxedRoom is the room charge taxes apply to: none on an amount kept from
// a cancelled or no-show booking, which is what the guest already paid.
func taxedRoom(status string, room int64) int64 {
	if status == "cancelled" || status == "no_show" {
		return 0
	}
	return room
}

func folioTotals(q queryer, bookingID int64, status string) (Folio, error) {
	var f Folio
	var total, fee, bar int64
	var checkIn string
	if err := q.QueryRow(`SELECT total_kobo, cancel_fee_kobo, check_in FROM bookings WHERE id = ?`, bookingID).Scan(&total, &fee, &checkIn); err != nil {
		return f, err
	}
	f.RoomKobo = roomCharge(status, total, fee)
	err := q.QueryRow(`SELECT
		COALESCE(SUM(CASE WHEN kind = 'charge'   THEN amount_kobo END), 0),
		COALESCE(SUM(CASE WHEN kind = 'discount' THEN amount_kobo END), 0),
		COALESCE(SUM(CASE WHEN kind = 'payment'  THEN amount_kobo END), 0),
		COALESCE(SUM(CASE WHEN kind = 'refund'   THEN amount_kobo END), 0),
		COALESCE(SUM(CASE WHEN kind = 'charge' AND reference LIKE 'ORD-%' THEN amount_kobo END), 0)
		FROM folio_lines WHERE booking_id = ? AND voided = 0`, bookingID).
		Scan(&f.ChargesKobo, &f.DiscountsKobo, &f.PaymentsKobo, &f.RefundsKobo, &bar)
	if err != nil {
		return f, err
	}
	if f.Taxes, f.TaxKobo, err = computeTaxes(q, checkIn, taxedRoom(status, f.RoomKobo), f.ChargesKobo, bar, f.DiscountsKobo); err != nil {
		return f, err
	}
	if err := q.QueryRow(`SELECT `+companyCharged, bookingID).Scan(&f.CompanyKobo); err != nil {
		return f, err
	}
	f.BalanceKobo = f.RoomKobo + f.ChargesKobo - f.DiscountsKobo + f.TaxKobo - f.PaymentsKobo + f.RefundsKobo - f.CompanyKobo
	return f, nil
}

// recordPayment adds a payment line. A non-empty reference is only ever
// recorded once (Paystack can notify us more than once).
func (h *Hotel) recordPayment(tx *sql.Tx, now time.Time, bookingID, amount int64, method, reference, desc string, by Actor) error {
	if done, err := paymentRecorded(tx, bookingID, reference); done || err != nil {
		return err
	}
	return h.insertLine(tx, now, bookingID, FolioLine{Kind: "payment", Description: desc, AmountKobo: amount,
		Method: method, Reference: reference}, by)
}

// recordOnlinePayment records money a guest has already paid online. It is
// recorded even if the computer's clock puts it on a closed day: refusing it
// would lose a booking the guest has paid for.
func recordOnlinePayment(tx *sql.Tx, now time.Time, bookingID, amount int64, reference string, by Actor) error {
	if done, err := paymentRecorded(tx, bookingID, reference); done || err != nil {
		return err
	}
	l := FolioLine{Kind: "payment", Description: "Online payment", AmountKobo: amount, Method: "paystack", Reference: reference}
	if isTransferRef(reference) { // T73: paid into the hotel's own account
		l.Description, l.Method = "Bank transfer", "transfer"
	}
	return addLine(tx, now, bookingID, l, by)
}

func paymentRecorded(tx *sql.Tx, bookingID int64, reference string) (bool, error) {
	if reference == "" {
		return false, nil
	}
	var one int
	err := tx.QueryRow(`SELECT 1 FROM folio_lines WHERE booking_id = ? AND kind = 'payment' AND reference = ? AND voided = 0`,
		bookingID, reference).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// insertLine adds a bill line dated now. Nothing can be added to a day that
// has been closed (see dayclose.go).
func (h *Hotel) insertLine(tx *sql.Tx, now time.Time, bookingID int64, l FolioLine, by Actor) error {
	if err := h.dayOpen(tx, now); err != nil {
		return err
	}
	return addLine(tx, now, bookingID, l, by)
}

func addLine(tx *sql.Tx, now time.Time, bookingID int64, l FolioLine, by Actor) error {
	var shift int64
	if l.Kind == "payment" || l.Kind == "refund" {
		var err error
		if shift, err = openShiftOf(tx, by.ID); err != nil {
			return err
		}
	}
	res, err := tx.Exec(`INSERT INTO folio_lines (booking_id, kind, description, amount_kobo, method, reference,
		staff_id, staff_name, created_at, updated_at, request_id, shift_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		bookingID, l.Kind, l.Description, l.AmountKobo, l.Method, l.Reference, by.ID, by.Name, ts(now), ts(now), l.RequestID, shift)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	return logChange(tx, now, "folio_lines", id)
}

// paidAndBack is what a booking's guest has paid and been given back.
func paidAndBack(tx *sql.Tx, bookingID int64) (paid, back int64, err error) {
	err = tx.QueryRow(`SELECT COALESCE(SUM(CASE WHEN kind = 'payment' THEN amount_kobo END), 0), COALESCE(SUM(CASE WHEN kind = 'refund' THEN amount_kobo END), 0)
		FROM folio_lines WHERE booking_id = ? AND voided = 0`, bookingID).Scan(&paid, &back)
	return paid, back, err
}

// AddFolioLine posts a charge, discount, payment or refund to a booking.
func (h *Hotel) AddFolioLine(ctx context.Context, ref string, l FolioLine, by Actor) (Folio, error) {
	l.Description = strings.TrimSpace(l.Description)
	switch l.Kind {
	case "charge", "discount":
		if l.Description == "" {
			return Folio{}, invalid("a description is required")
		}
	case "payment", "refund":
		if !validMethod(l.Method) {
			return Folio{}, invalid("payment method must be cash, pos, transfer, paystack or other")
		}
		if l.Description == "" {
			l.Description = strings.ToUpper(l.Kind[:1]) + l.Kind[1:] + " (" + l.Method + ")"
		}
	default:
		return Folio{}, invalid("kind must be charge, discount, payment or refund")
	}
	if l.AmountKobo <= 0 {
		return Folio{}, invalid("amount must be more than zero")
	}
	if len(l.Description) > 200 || len(l.Reference) > 100 || len(l.RequestID) > 64 {
		return Folio{}, invalid("description or reference is too long")
	}
	repeated := false
	err := h.write(ctx, func(tx *sql.Tx) error {
		if l.RequestID != "" {
			var same bool
			err := tx.QueryRow(`SELECT l.kind = ? AND l.amount_kobo = ? AND b.ref = ? FROM folio_lines l JOIN bookings b ON b.id = l.booking_id
				WHERE l.request_id = ?`, l.Kind, l.AmountKobo, ref, l.RequestID).Scan(&same)
			if err == nil && !same {
				return &Error{"conflict", "that request was used for something else. Look at the bill, then try again"}
			}
			if repeated = err == nil; repeated || !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		var id int64
		var status string
		err := tx.QueryRow(`SELECT id, status FROM bookings WHERE ref = ?`, ref).Scan(&id, &status)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if status == "hold" {
			return invalid("confirm the booking before posting to its bill")
		}
		if l.Kind == "refund" {
			paid, back, err := paidAndBack(tx, id)
			if err != nil {
				return err
			}
			if l.AmountKobo > paid-back {
				msg := "nothing is left to give back: this guest has paid " + nairaText(paid)
				if paid > back {
					msg = "at most " + nairaText(paid-back) + " can be given back: this guest has paid " + nairaText(paid)
				}
				if back > 0 {
					msg += " and was given back " + nairaText(back)
				}
				return &Error{"too_much", msg + ". Money given for another reason is an expense"}
			}
		}
		if l.Kind == "payment" {
			if repeated, err = paymentRecorded(tx, id, l.Reference); err != nil || repeated {
				return err
			}
		}
		err = h.insertLine(tx, h.now(), id, l, by)
		if err != nil || l.Kind != "payment" {
			return err
		}
		return h.bookingEvent(tx, h.now(), EventPayment, id, ref, nairaText(l.AmountKobo)+" by "+l.Method+", taken by "+by.Name)
	})
	if err != nil {
		return Folio{}, err
	}
	f, err := h.Folio(ctx, ref)
	f.Repeated = repeated
	return f, err
}

// VoidFolioLine cancels a line (mistakes are voided, never deleted).
func (h *Hotel) VoidFolioLine(ctx context.Context, ref string, lineID int64, reason string, by Actor) (Folio, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return Folio{}, invalid("a reason is required to void a line")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		// A closed day's figures are final (the owner's decision,
		// docs/decisions.md): a mistake on one is corrected by a new line
		// today, never by changing that day.
		var kind, created string
		err := tx.QueryRow(`SELECT kind, created_at FROM folio_lines WHERE id = ? AND voided = 0
			AND booking_id = (SELECT id FROM bookings WHERE ref = ?)`, lineID, ref).Scan(&kind, &created)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		last, err := lastClosedDay(tx)
		if err != nil {
			return err
		}
		if day := h.localDate(created); last != "" && day <= last {
			fix := map[string]string{"charge": "a discount", "payment": "a refund", "discount": "a charge", "refund": "a payment"}[kind]
			return &Error{"day_closed", fmt.Sprintf("This line is from %s, which has been closed, so it can't be voided. "+
				"To correct it, post %s today.", day, fix)}
		}
		if kind == "payment" {
			var id, kobo int64
			if err := tx.QueryRow(`SELECT booking_id, amount_kobo FROM folio_lines WHERE id = ?`, lineID).Scan(&id, &kobo); err != nil {
				return err
			}
			if paid, back, err := paidAndBack(tx, id); err != nil {
				return err
			} else if back > 0 && paid-kobo < back {
				return &Error{"too_much", nairaText(back) + " was given back from this guest's payments. Void that refund first"}
			}
		}
		res, err := tx.Exec(`UPDATE folio_lines SET voided = 1, void_reason = ?, updated_at = ?,
			void_late = EXISTS (SELECT 1 FROM shifts s WHERE s.id = folio_lines.shift_id AND s.closed_at != '')
			WHERE id = ? AND voided = 0 AND booking_id = (SELECT id FROM bookings WHERE ref = ?)`,
			reason+" — "+by.Name, ts(h.now()), lineID, ref)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return logChange(tx, h.now(), "folio_lines", lineID)
	})
	if err != nil {
		return Folio{}, err
	}
	return h.Folio(ctx, ref)
}

// Folio returns a booking's bill with totals.
func (h *Hotel) Folio(ctx context.Context, ref string) (Folio, error) {
	b, err := h.GetBooking(ctx, ref)
	if err != nil {
		return Folio{}, err
	}
	f, err := folioTotals(h.db, b.ID, b.Status)
	if err != nil {
		return f, err
	}
	f.Booking = b
	if list, stored, err := roomsOf(h.db, b.ID); err != nil {
		return Folio{}, err
	} else if stored {
		f.Rooms = list
	}
	if f.CompanyKobo > 0 {
		if f.Companies, err = companyCharges(h.db, b.ID); err != nil {
			return f, err
		}
	}
	if f.Changes, err = stayChanges(h.db, b.ID); err != nil {
		return f, err
	}
	// Read the lock date in the same SQLite snapshot as the lines. Asking
	// the pool again with open rows can deadlock concurrent cashiers.
	rows, err := h.db.QueryContext(ctx, `SELECT id, kind, description, amount_kobo, method, reference, staff_name,
		voided, void_reason, created_at, (`+lastClosedDaySQL+`)
		FROM folio_lines WHERE booking_id = ? ORDER BY id`, b.ID)
	if err != nil {
		return f, err
	}
	defer rows.Close()
	f.Lines = []FolioLine{}
	for rows.Next() {
		var l FolioLine
		var last string
		if err := rows.Scan(&l.ID, &l.Kind, &l.Description, &l.AmountKobo, &l.Method, &l.Reference, &l.StaffName,
			&l.Voided, &l.VoidReason, &l.CreatedAt, &last); err != nil {
			return f, err
		}
		l.Locked = last != "" && h.localDate(l.CreatedAt) <= last
		f.Lines = append(f.Lines, l)
	}
	return f, rows.Err()
}

const lastClosedDaySQL = `SELECT COALESCE(MAX(date), '') FROM day_closes`

// lastClosedDay is the latest closed day ("" if none has been closed).
func lastClosedDay(q queryer) (string, error) {
	var last string
	err := q.QueryRow(lastClosedDaySQL).Scan(&last)
	return last, err
}
