package hotel

import (
	"context"
	"sort"
	"time"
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

// MoneyOwed lists guests in the house who owe money, and guests who left in
// the last 30 days still owing, largest first, with the total owed.
func (h *Hotel) MoneyOwed(ctx context.Context) ([]Owing, int64, error) {
	since := h.Today()
	if d, err := time.Parse("2006-01-02", since); err == nil {
		since = d.AddDate(0, 0, -owedLookback).Format("2006-01-02")
	}
	stays, err := h.listWhere(ctx, `b.status = 'checked_in' OR (b.status = 'checked_out' AND b.check_out >= ?)`, since)
	if err != nil {
		return nil, 0, err
	}
	out := []Owing{}
	var total int64
	for _, b := range stays {
		f, err := folioTotals(h.db, b.ID, b.Status)
		if err != nil {
			return nil, 0, err
		}
		if f.BalanceKobo > 0 {
			out = append(out, Owing{Booking: b, BalanceKobo: f.BalanceKobo})
			total += f.BalanceKobo
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].BalanceKobo > out[j].BalanceKobo })
	return out, total, nil
}
