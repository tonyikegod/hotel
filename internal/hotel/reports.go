package hotel

import (
	"context"
	"database/sql"
	"time"
)

// DayStat is one night in a report.
type DayStat struct {
	Date         string  `json:"date"`
	Sold         int     `json:"sold"`
	RevenueKobo  int64   `json:"revenue_kobo"`
	OccupancyPct float64 `json:"occupancy_pct"`
}

// Summary is the standard hotel performance report for [From, To).
type Summary struct {
	From                string  `json:"from"`
	To                  string  `json:"to"`
	Rooms               int     `json:"rooms"`
	AvailableRoomNights int     `json:"available_room_nights"`
	SoldRoomNights      int     `json:"sold_room_nights"`
	OccupancyPct        float64 `json:"occupancy_pct"`
	RevenueKobo         int64   `json:"revenue_kobo"`
	ADRKobo             int64   `json:"adr_kobo"`    // average daily rate
	RevPARKobo          int64   `json:"revpar_kobo"` // revenue per available room
	Arrivals            int     `json:"arrivals"`
	OnlineArrivals      int     `json:"online_arrivals"`
	Cancelled           int     `json:"cancelled"`
	NoShows             int     `json:"no_shows"`
	// Money actually received in the period, by method (refunds subtracted),
	// including bar and restaurant sales paid on the spot.
	Payments map[string]int64 `json:"payments"`
	// Bar/restaurant sales (paid on the spot or charged to a room) by outlet.
	PosSalesKobo int64            `json:"pos_sales_kobo"`
	PosByOutlet  map[string]int64 `json:"pos_by_outlet"`
	Daily        []DayStat        `json:"daily"`
}

// reader is what a report needs: the database, or a transaction so that the
// end-of-day close can freeze figures that include its own no-shows.
type reader interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Report computes occupancy and room revenue for nights in [from, to).
// Room revenue is spread evenly over each booking's nights.
func (h *Hotel) Report(ctx context.Context, from, to string) (Summary, error) {
	return h.report(ctx, h.db, from, to)
}

func (h *Hotel) report(ctx context.Context, q reader, from, to string) (Summary, error) {
	s := Summary{From: from, To: to}
	days, err := h.stay(from, to, false)
	if err != nil {
		return s, err
	}
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM rooms WHERE active = 1`).Scan(&s.Rooms); err != nil {
		return s, err
	}
	start, _ := time.Parse(dateLayout, from)
	s.Daily = make([]DayStat, days)
	for i := range s.Daily {
		s.Daily[i].Date = start.AddDate(0, 0, i).Format(dateLayout)
	}

	rows, err := q.QueryContext(ctx, `SELECT check_in, check_out, status, source, total_kobo
		FROM bookings WHERE check_in < ? AND check_out > ?`, to, from)
	if err != nil {
		return s, err
	}
	defer rows.Close()
	for rows.Next() {
		var in, out, status, source string
		var total int64
		if err := rows.Scan(&in, &out, &status, &source, &total); err != nil {
			return s, err
		}
		arrivesInRange := in >= from && in < to
		switch status {
		case "cancelled":
			if arrivesInRange {
				s.Cancelled++
			}
			continue
		case "no_show":
			if arrivesInRange {
				s.NoShows++
			}
			continue
		case "hold":
			continue
		}
		if arrivesInRange {
			s.Arrivals++
			if source == "online" {
				s.OnlineArrivals++
			}
		}
		ci, _ := time.Parse(dateLayout, in)
		co, _ := time.Parse(dateLayout, out)
		nights := int(co.Sub(ci).Hours() / 24)
		if nights <= 0 {
			continue
		}
		perNight := total / int64(nights)
		remainder := total - perNight*int64(nights)
		for n := 0; n < nights; n++ {
			idx := int(ci.AddDate(0, 0, n).Sub(start).Hours() / 24)
			if idx < 0 || idx >= days {
				continue
			}
			amount := perNight
			if n == nights-1 {
				amount += remainder // keep the total exact
			}
			s.Daily[idx].Sold++
			s.Daily[idx].RevenueKobo += amount
		}
	}
	if err := rows.Err(); err != nil {
		return s, err
	}

	for i := range s.Daily {
		d := &s.Daily[i]
		s.SoldRoomNights += d.Sold
		s.RevenueKobo += d.RevenueKobo
		if s.Rooms > 0 {
			d.OccupancyPct = round1(100 * float64(d.Sold) / float64(s.Rooms))
		}
	}
	s.AvailableRoomNights = s.Rooms * days
	if s.AvailableRoomNights > 0 {
		s.OccupancyPct = round1(100 * float64(s.SoldRoomNights) / float64(s.AvailableRoomNights))
		s.RevPARKobo = s.RevenueKobo / int64(s.AvailableRoomNights)
	}
	if s.SoldRoomNights > 0 {
		s.ADRKobo = s.RevenueKobo / int64(s.SoldRoomNights)
	}

	fromUTC, _ := h.dayBoundsUTC(from)
	toUTC, _ := h.dayBoundsUTC(to)
	s.Payments = map[string]int64{}
	prow, err := q.QueryContext(ctx, `SELECT method, SUM(CASE WHEN kind = 'payment' THEN amount_kobo ELSE -amount_kobo END)
		FROM folio_lines WHERE kind IN ('payment','refund') AND voided = 0 AND created_at >= ? AND created_at < ?
		GROUP BY method`, fromUTC, toUTC)
	if err != nil {
		return s, err
	}
	defer prow.Close()
	for prow.Next() {
		var m string
		var v int64
		if err := prow.Scan(&m, &v); err != nil {
			return s, err
		}
		s.Payments[m] = v
	}
	if err := prow.Err(); err != nil {
		return s, err
	}
	prow.Close()

	s.PosByOutlet = map[string]int64{}
	orow, err := q.QueryContext(ctx, salesByOutletSQL, fromUTC, toUTC)
	if err != nil {
		return s, err
	}
	defer orow.Close()
	for orow.Next() {
		var outlet string
		var v int64
		if err := orow.Scan(&outlet, &v); err != nil {
			return s, err
		}
		s.PosByOutlet[outlet] += v
		s.PosSalesKobo += v
	}
	if err := orow.Err(); err != nil {
		return s, err
	}
	orow.Close()
	// Money taken at the POS, by method: one row per payment, so a bill split
	// between cash and a card counts in both (T22).
	pay, err := q.QueryContext(ctx, `SELECT method, SUM(amount_kobo) FROM order_payments
		WHERE created_at >= ? AND created_at < ? GROUP BY method`, fromUTC, toUTC)
	if err != nil {
		return s, err
	}
	defer pay.Close()
	for pay.Next() {
		var m string
		var v int64
		if err := pay.Scan(&m, &v); err != nil {
			return s, err
		}
		s.Payments[m] += v
	}
	return s, pay.Err()
}

// The "+" in "+o.status" (and "+status", "+b.status") tells SQLite not to use
// the status index for that condition. A status such as "paid" or
// "checked_out" covers years of history, so the status index would read all
// of it; the date index reads only the days asked for (T61: the month report
// on the big test hotel, 35 → 1 ms for this query). The results are the
// same. Used here, in reportdetail.go, the calendar, the bookings list and
// the guest list.
const salesByOutletSQL = `SELECT t.name, SUM(o.total_kobo)
	FROM orders o JOIN outlets t ON t.id = o.outlet_id
	WHERE +o.status IN ('paid','charged') AND o.closed_at >= ? AND o.closed_at < ?
	GROUP BY t.name`

func round1(f float64) float64 { return float64(int64(f*10+0.5)) / 10 }
