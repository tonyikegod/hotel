package hotel

// Cancellation rule (T64): each hotel says how many hours before arrival a
// booking can be cancelled for free, and what it keeps after that (and for
// a no-show): everything the guest paid, or one night. The amount kept is
// worked out when the booking is cancelled or marked no-show and saved on
// the booking (cancel_fee_kobo), so changing the rule later never changes
// an old bill (rule 8). The hotel never keeps more than was paid.

import (
	"context"
	"database/sql"
	"time"
)

// CancelRules is the hotel's cancellation rule.
type CancelRules struct {
	FreeHours int    `json:"free_hours"` // cancel at least this long before arrival: nothing kept
	Keep      string `json:"keep"`       // later, or no-show: "paid" (everything paid) or "first_night"
}

// Kept amounts.
const (
	KeepPaid       = "paid"
	KeepFirstNight = "first_night"
)

// CancelRules reads the hotel's rule.
func (h *Hotel) CancelRules(ctx context.Context) (CancelRules, error) {
	var r CancelRules
	err := h.db.QueryRowContext(ctx, `SELECT cancel_free_hours, cancel_keep FROM hotel_profile WHERE id = 1`).Scan(&r.FreeHours, &r.Keep)
	return r, err
}

// SetCancelRules saves the hotel's rule. It applies to cancellations from
// now on.
func (h *Hotel) SetCancelRules(ctx context.Context, r CancelRules) (CancelRules, error) {
	if r.FreeHours < 0 || r.FreeHours > 720 {
		return r, invalid("free cancellation must be from 0 to 720 hours (30 days) before arrival")
	}
	if r.Keep != KeepPaid && r.Keep != KeepFirstNight {
		return r, invalid("after that the hotel keeps %q or %q", KeepPaid, KeepFirstNight)
	}
	return r, h.updateProfile(ctx, "cancel_free_hours = ?, cancel_keep = ?", r.FreeHours, r.Keep)
}

func freeCancelUntil(checkIn, checkInTime string, freeHours int) (time.Time, error) {
	if checkInTime == "" {
		checkInTime = "14:00"
	}
	arrival, err := time.ParseInLocation(dateLayout+" 15:04", checkIn+" "+checkInTime, lagosLoc)
	return arrival.Add(-time.Duration(freeHours) * time.Hour), err
}

// FreeCancelUntil is when free cancellation ends for a stay from checkIn, and
// whether that is still to come.
func (h *Hotel) FreeCancelUntil(ctx context.Context, checkIn string) (time.Time, bool, error) {
	var at string
	var hours int
	if err := h.db.QueryRowContext(ctx, `SELECT check_in_time, cancel_free_hours FROM hotel_profile WHERE id = 1`).Scan(&at, &hours); err != nil {
		return time.Time{}, false, err
	}
	until, err := freeCancelUntil(checkIn, at, hours)
	return until, h.now().Before(until), err
}

// CancelQuote says what cancelling a booking now would cost: what the
// guest paid, what the hotel keeps and what is refunded, and until when
// cancelling is free.
type CancelQuote struct {
	PaidKobo   int64  `json:"paid_kobo"`
	KeptKobo   int64  `json:"kept_kobo"`
	RefundKobo int64  `json:"refund_kobo"`
	FreeUntil  string `json:"free_until"` // RFC 3339, UTC
	Free       bool   `json:"free"`       // cancelling now costs nothing
}

// cancelQuote works out what the hotel keeps if the booking is cancelled
// (or marked no-show) at now.
func cancelQuote(q queryer, bookingID int64, now time.Time) (CancelQuote, error) {
	var c CancelQuote
	var checkIn, checkOut, checkInTime, keep string
	var total int64
	var freeHours int
	err := q.QueryRow(`SELECT b.check_in, b.check_out, b.total_kobo, p.check_in_time, p.cancel_free_hours, p.cancel_keep
		FROM bookings b, hotel_profile p WHERE b.id = ? AND p.id = 1`, bookingID).
		Scan(&checkIn, &checkOut, &total, &checkInTime, &freeHours, &keep)
	if err != nil {
		return c, err
	}
	if err := q.QueryRow(`SELECT
		COALESCE(SUM(CASE WHEN kind = 'payment' THEN amount_kobo END), 0) - COALESCE(SUM(CASE WHEN kind = 'refund' THEN amount_kobo END), 0)
		FROM folio_lines WHERE booking_id = ? AND voided = 0`, bookingID).Scan(&c.PaidKobo); err != nil {
		return c, err
	}
	freeUntil, err := freeCancelUntil(checkIn, checkInTime, freeHours)
	if err != nil {
		return c, err
	}
	c.FreeUntil = ts(freeUntil)
	c.Free = now.Before(freeUntil)
	if !c.Free && c.PaidKobo > 0 {
		c.KeptKobo = c.PaidKobo
		if keep == KeepFirstNight {
			nights := int64(max(1, nightsBetween(checkIn, checkOut)))
			c.KeptKobo = min(c.PaidKobo, (total*2+nights)/(2*nights)) // one night at the stay's average, rounded
		}
		c.KeptKobo = min(c.KeptKobo, total)
	}
	c.RefundKobo = max(0, c.PaidKobo-c.KeptKobo)
	return c, nil
}

// CancelQuote says what cancelling the booking now would cost, for the
// front desk and for a guest cancelling online.
func (h *Hotel) CancelQuote(ctx context.Context, ref string) (CancelQuote, error) {
	var id int64
	if err := h.db.QueryRowContext(ctx, `SELECT id FROM bookings WHERE ref = ?`, ref).Scan(&id); err != nil {
		if err == sql.ErrNoRows {
			return CancelQuote{}, ErrNotFound
		}
		return CancelQuote{}, err
	}
	return cancelQuote(h.db, id, h.now())
}

// keepOnCancel saves what the hotel keeps on a booking that is being
// cancelled or marked no-show, inside the same transaction.
func keepOnCancel(tx *sql.Tx, now time.Time, bookingID int64) error {
	c, err := cancelQuote(tx, bookingID, now)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE bookings SET cancel_fee_kobo = ? WHERE id = ?`, c.KeptKobo, bookingID)
	return err
}
