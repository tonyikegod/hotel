package hotel

import (
	"context"
	"database/sql"
	"math"
	"sort"
)

// Owing is a stay whose bill still has money to pay (T30's daily email).
type Owing struct {
	Booking     Booking `json:"booking"`
	BalanceKobo int64   `json:"balance_kobo"`
}

// owedLookback is how far back checked-out stays are checked. A guest can
// only leave owing money when a manager forces the check-out, so these are
// rare, but an old debt the hotel never chased should not drop off the
// report the day after the guest leaves.
const owedLookback = 30

// owedRow lets scanBooking keep sole ownership of bookingSelect column order.
// The totals use the same definitions as folioTotals: what a company took
// over (T222) is no longer the guest's to pay.
type owedRow struct {
	*sql.Rows
	charges, discounts, payments, refunds, bar, company int64
}

func (r *owedRow) Scan(dest ...any) error {
	return r.Rows.Scan(append(dest, &r.charges, &r.discounts, &r.payments, &r.refunds, &r.bar, &r.company)...)
}

// Separate the two disjoint sets so SQLite can use bookings_status and
// bookings_check_out instead of scanning every past stay for the OR.
const owedQuery = `SELECT stay.*,
	COALESCE(SUM(CASE WHEN l.kind = 'charge' THEN l.amount_kobo END), 0),
	COALESCE(SUM(CASE WHEN l.kind = 'discount' THEN l.amount_kobo END), 0),
	COALESCE(SUM(CASE WHEN l.kind = 'payment' THEN l.amount_kobo END), 0),
	COALESCE(SUM(CASE WHEN l.kind = 'refund' THEN l.amount_kobo END), 0),
	COALESCE(SUM(CASE WHEN l.kind = 'charge' AND l.reference LIKE 'ORD-%' THEN l.amount_kobo END), 0),
	(SELECT COALESCE(SUM(d.kobo), 0) FROM party_docs d WHERE d.booking_id = stay.id AND d.booking_id != 0 AND d.kind = 'charge' AND d.status = 'approved')
	FROM (` + bookingSelect + ` WHERE b.id IN (
		SELECT id FROM bookings WHERE status = 'checked_in'
		UNION ALL SELECT id FROM bookings WHERE status = 'checked_out' AND check_out >= ?
	)) stay
	LEFT JOIN folio_lines l ON l.booking_id = stay.id AND l.voided = 0
	GROUP BY stay.id`

// MoneyOwed lists guests in the house who owe money, and guests who left in
// the last 30 days still owing, largest first, with the total owed.
// Read tax rules and all balances in the same snapshot, regardless of how
// many stays qualify. A stay with no folio lines still owes the room rate.
func (h *Hotel) MoneyOwed(ctx context.Context) ([]Owing, int64, error) {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	rules, err := loadTaxRules(tx)
	if err != nil {
		return nil, 0, err
	}
	rows, err := tx.QueryContext(ctx, owedQuery, addDays(h.Today(), -owedLookback))
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	r := &owedRow{Rows: rows}
	out := []Owing{}
	var total int64
	for rows.Next() {
		b, err := scanBooking(r)
		if err != nil {
			return nil, 0, err
		}
		room := roomCharge(b.Status, b.TotalKobo, b.CancelFeeKobo)
		_, tax := taxLines(rules, b.CheckIn, taxedRoom(b.Status, room), r.charges, r.bar, r.discounts)
		balance := room + r.charges - r.discounts + tax - r.payments + r.refunds - r.company
		if balance > 0 {
			if total > math.MaxInt64-balance {
				return nil, 0, invalid("money owed exceeds the kobo limit")
			}
			out = append(out, Owing{Booking: b, BalanceKobo: balance})
			total += balance
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].BalanceKobo == out[j].BalanceKobo {
			return out[i].Booking.ID < out[j].Booking.ID
		}
		return out[i].BalanceKobo > out[j].BalanceKobo
	})
	return out, total, nil
}
