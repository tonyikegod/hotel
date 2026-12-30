package hotel

import (
	"context"
	"sort"
	"time"
)

// The owner's overview (T96): how the business is doing, readable in a few
// seconds. Every figure comes from the hotel's own records. Revenue (what
// was earned) is kept apart from money received (what was collected), and
// profit is only estimated from expenses someone actually recorded: when
// none were recorded the estimate is left out, with the reason.

// PeriodFigures are one stretch of days.
type PeriodFigures struct {
	From         string  `json:"from"`
	To           string  `json:"to"` // not included
	EarnedKobo   int64   `json:"earned_kobo"`
	RoomsKobo    int64   `json:"rooms_kobo"`
	BarKobo      int64   `json:"bar_kobo"`
	ReceivedKobo int64   `json:"received_kobo"`
	ExpensesKobo int64   `json:"expenses_kobo"`
	ExpenseCount int     `json:"expense_count"`
	OccupancyPct float64 `json:"occupancy_pct"`
	ADRKobo      int64   `json:"adr_kobo"`
	RevPARKobo   int64   `json:"revpar_kobo"`
	SoldNights   int     `json:"sold_nights"`
	Arrivals     int     `json:"arrivals"`
	Online       int     `json:"online_arrivals"`
	// ProfitKobo is earned minus recorded expenses, nil when no expense was
	// recorded (then it would only be revenue under another name).
	ProfitKobo *int64 `json:"profit_kobo"`
}

// StaffTakings is the money one person recorded in the period.
type StaffTakings struct {
	Name     string `json:"name"`
	Payments int    `json:"payments"`
	Kobo     int64  `json:"kobo"`
}

// RoomTypeFigures is how one kind of room did in the period.
type RoomTypeFigures struct {
	Name       string `json:"name"`
	Rooms      int    `json:"rooms"`
	SoldNights int    `json:"sold_nights"`
	EarnedKobo int64  `json:"earned_kobo"`
}

// OwnerOverview is the overview for one month, compared with the same days
// of the month before.
type OwnerOverview struct {
	Today         string            `json:"today"`
	Month         string            `json:"month"` // YYYY-MM
	Days          int               `json:"days"`  // days of the month counted (to today in the current month)
	TodayFigures  PeriodFigures     `json:"today_figures"`
	Period        PeriodFigures     `json:"period"`
	Before        PeriodFigures     `json:"before"` // the same days of the previous month
	Methods       map[string]int64  `json:"methods"`
	Owing         InHouseOwing      `json:"owing"`
	LeftOwing     int               `json:"left_owing"` // guests who left owing in the last 60 days
	LeftOwingKobo int64             `json:"left_owing_kobo"`
	ShortShifts   int               `json:"short_shifts"` // closed shifts with less cash than expected
	ShortKobo     int64             `json:"short_kobo"`   // how much less, together (positive)
	OverKobo      int64             `json:"over_kobo"`    // cash over, together
	ClosedShifts  int               `json:"closed_shifts"`
	OpenShifts    int               `json:"open_shifts"`
	Staff         []StaffTakings    `json:"staff"`
	RoomTypes     []RoomTypeFigures `json:"room_types"`
	RepairsKobo   int64             `json:"repairs_kobo"` // cost written on repairs finished this period
	OpenFaults    int               `json:"open_faults"`
	UrgentFaults  int               `json:"urgent_faults"`
	OutOfOrder    int               `json:"out_of_order"`
	// Missing says which costs the profit estimate can't include.
	Missing []string `json:"missing"`
}

// figures works out one stretch of days [from, to).
func (h *Hotel) figures(ctx context.Context, from, to string) (PeriodFigures, map[string]int64, error) {
	f := PeriodFigures{From: from, To: to}
	s, err := h.Report(ctx, from, to)
	if err != nil {
		return f, nil, err
	}
	rev, received, err := h.revenue(ctx, from, to)
	if err != nil {
		return f, nil, err
	}
	f.EarnedKobo, f.RoomsKobo, f.BarKobo, f.ReceivedKobo = rev.TotalKobo, rev.RoomsKobo, rev.BarRestaurantKobo, received
	f.OccupancyPct, f.ADRKobo, f.RevPARKobo, f.SoldNights = s.OccupancyPct, s.ADRKobo, s.RevPARKobo, s.SoldRoomNights
	f.Arrivals, f.Online = s.Arrivals, s.OnlineArrivals
	if err := h.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount_kobo), 0), COUNT(*) FROM expenses
		WHERE voided = 0 AND date >= ? AND date < ?`, from, to).Scan(&f.ExpensesKobo, &f.ExpenseCount); err != nil {
		return f, nil, err
	}
	if f.ExpenseCount > 0 {
		p := f.EarnedKobo - f.ExpensesKobo
		f.ProfitKobo = &p
	}
	return f, s.Payments, nil
}

// Overview builds the owner's overview for month (YYYY-MM; "" is this
// month). In the current month it counts up to and including today.
func (h *Hotel) Overview(ctx context.Context, month string) (OwnerOverview, error) {
	today := h.Today()
	if month == "" {
		month = today[:7]
	}
	first, err := time.Parse("2006-01", month)
	if err != nil {
		return OwnerOverview{}, invalid("month must look like 2026-12")
	}
	o := OwnerOverview{Today: today, Month: month, Methods: map[string]int64{}, Staff: []StaffTakings{}, RoomTypes: []RoomTypeFigures{}, Missing: []string{}}
	from := first.Format(dateLayout)
	end := first.AddDate(0, 1, 0).Format(dateLayout)
	to := end
	if today >= from && today < end {
		to = addDays(today, 1)
	}
	if from > today {
		return o, invalid("that month hasn't started yet")
	}
	o.Days = int(mustDate(to).Sub(mustDate(from)).Hours() / 24)
	if o.Period, o.Methods, err = h.figures(ctx, from, to); err != nil {
		return o, err
	}
	if o.Methods == nil {
		o.Methods = map[string]int64{}
	}
	// The same days of the month before (all of it if this month is longer).
	pFirst := first.AddDate(0, -1, 0)
	pEnd := pFirst.AddDate(0, 1, 0)
	pTo := pFirst.AddDate(0, 0, o.Days)
	if pTo.After(pEnd) {
		pTo = pEnd
	}
	if o.Before, _, err = h.figures(ctx, pFirst.Format(dateLayout), pTo.Format(dateLayout)); err != nil {
		return o, err
	}
	if o.TodayFigures, _, err = h.figures(ctx, today, addDays(today, 1)); err != nil {
		return o, err
	}
	if o.Owing, err = h.InHouseOwing(ctx); err != nil {
		return o, err
	}
	bills, err := h.OpenBills(ctx, "", true, 1, BillsPage)
	if err != nil {
		return o, err
	}
	o.LeftOwing, o.LeftOwingKobo = bills.Owing-o.Owing.Count, bills.OwingKobo-o.Owing.Kobo

	shifts, err := h.ListShifts(ctx, from, to, 0)
	if err != nil {
		return o, err
	}
	for _, s := range shifts {
		if s.Open {
			o.OpenShifts++
			continue
		}
		o.ClosedShifts++
		if s.CashDiffKobo < 0 {
			o.ShortShifts++
			o.ShortKobo -= s.CashDiffKobo
		} else {
			o.OverKobo += s.CashDiffKobo
		}
	}

	fromUTC, _ := h.dayBoundsUTC(from)
	toUTC, _ := h.dayBoundsUTC(to)
	rows, err := h.db.QueryContext(ctx, `SELECT staff_name, COUNT(*), SUM(CASE WHEN kind = 'payment' THEN amount_kobo ELSE -amount_kobo END)
		FROM folio_lines WHERE voided = 0 AND kind IN ('payment', 'refund') AND created_at >= ? AND created_at < ?
		GROUP BY staff_name`, fromUTC, toUTC)
	if err != nil {
		return o, err
	}
	for rows.Next() {
		var s StaffTakings
		if err := rows.Scan(&s.Name, &s.Payments, &s.Kobo); err != nil {
			rows.Close()
			return o, err
		}
		if s.Name == "" {
			s.Name = "Online or by the system"
		}
		o.Staff = append(o.Staff, s)
	}
	rows.Close()
	sort.Slice(o.Staff, func(i, j int) bool { return o.Staff[i].Kobo > o.Staff[j].Kobo })

	// Room types: nights sold and room money earned in the period, each
	// stay's nights counted inside the period only (a stay's total spread
	// evenly over its nights).
	rows, err = h.db.QueryContext(ctx, `SELECT t.name,
		(SELECT COUNT(*) FROM rooms x WHERE x.room_type_id = t.id AND x.active = 1),
		b.check_in, b.check_out, b.total_kobo, b.stay_in, b.stay_out
		FROM room_types t LEFT JOIN rooms r ON r.room_type_id = t.id
		LEFT JOIN stay_rooms b ON b.room_id = r.id AND b.status IN ('confirmed', 'checked_in', 'checked_out') AND +b.check_in < ? AND b.check_out > ?
		ORDER BY t.id`, to, from)
	if err != nil {
		return o, err
	}
	byType := map[string]*RoomTypeFigures{}
	var order []string
	for rows.Next() {
		var name string
		var rooms int
		var in, out, stayIn, stayOut *string
		var total *int64
		if err := rows.Scan(&name, &rooms, &in, &out, &total, &stayIn, &stayOut); err != nil {
			rows.Close()
			return o, err
		}
		rt := byType[name]
		if rt == nil {
			rt = &RoomTypeFigures{Name: name, Rooms: rooms}
			byType[name] = rt
			order = append(order, name)
		}
		if in == nil || total == nil {
			continue
		}
		nights := int(mustDate(*stayOut).Sub(mustDate(*stayIn)).Hours() / 24) // of the whole stay, also when it changes room
		a, b := max(*in, from), min(*out, to)
		inside := int(mustDate(b).Sub(mustDate(a)).Hours() / 24)
		if nights > 0 && inside > 0 {
			rt.SoldNights += inside
			rt.EarnedKobo += *total * int64(inside) / int64(nights)
		}
	}
	rows.Close()
	for _, n := range order {
		o.RoomTypes = append(o.RoomTypes, *byType[n])
	}

	if err := h.db.QueryRowContext(ctx, `SELECT
		COALESCE((SELECT SUM(cost_kobo) FROM maintenance_requests WHERE status = 'done' AND done_at >= ? AND done_at < ?), 0),
		(SELECT COUNT(*) FROM maintenance_requests WHERE status IN ('open', 'assigned', 'in_progress')),
		(SELECT COUNT(*) FROM maintenance_requests WHERE status IN ('open', 'assigned', 'in_progress') AND priority = 'urgent'),
		(SELECT COUNT(*) FROM rooms WHERE active = 1 AND hk_status = 'out_of_order')`, fromUTC, toUTC).
		Scan(&o.RepairsKobo, &o.OpenFaults, &o.UrgentFaults, &o.OutOfOrder); err != nil {
		return o, err
	}

	// What the profit estimate can't see.
	if o.Period.ExpenseCount == 0 {
		o.Missing = append(o.Missing, "No expenses were recorded this month, so profit can't be estimated. Record expenses in the staff app (Money → Expenses).")
	} else {
		o.Missing = append(o.Missing, "Only expenses recorded in the staff app are counted. Salaries, stock bought, electricity and fuel count only if someone recorded them.")
		if o.RepairsKobo > 0 {
			o.Missing = append(o.Missing, "Repair costs written on finished repairs are shown on their own and are not taken off profit unless also recorded as an expense.")
		}
	}
	return o, nil
}
