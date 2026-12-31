package hotel

// Detailed reports (BACKLOG T24): money received per day, bar and restaurant
// sales, stock value, taxes and where bookings came from. Each covers a
// period of hotel days [from, to) and works in exact kobo.

import (
	"context"
	"math"
	"sort"
	"time"
)

// MaxReportDays is the longest period a report can cover.
const MaxReportDays = 366

// period checks a report period and returns its bounds as UTC timestamps.
func (h *Hotel) period(from, to string) (string, string, error) {
	a, err1 := time.Parse(dateLayout, from)
	b, err2 := time.Parse(dateLayout, to)
	if err1 != nil || err2 != nil {
		return "", "", invalid("report dates must look like 2026-12-31")
	}
	if !b.After(a) {
		return "", "", invalid("the end of the period must be after its start")
	}
	if b.Sub(a) > MaxReportDays*24*time.Hour {
		return "", "", invalid("a report can cover at most 366 days")
	}
	f, _ := h.dayBoundsUTC(from)
	t, _ := h.dayBoundsUTC(to)
	return f, t, nil
}

// localDate is the hotel day of a UTC timestamp.
func (h *Hotel) localDate(stamp string) string {
	t, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return ""
	}
	return t.In(h.Location).Format(dateLayout)
}

func sortedKeys(m map[string]int64) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ---- money received per day ----

// PaymentDay is the money received on one day, by method.
type PaymentDay struct {
	Date      string           `json:"date"`
	ByMethod  map[string]int64 `json:"by_method"`
	TotalKobo int64            `json:"total_kobo"`
}

// PaymentsReport is the money received in a period: payments on bills less
// refunds, plus bar and restaurant sales paid on the spot. Its totals match
// Summary.Payments for the same period.
type PaymentsReport struct {
	From      string           `json:"from"`
	To        string           `json:"to"`
	Methods   []string         `json:"methods"`
	Days      []PaymentDay     `json:"days"`
	ByMethod  map[string]int64 `json:"by_method"`
	TotalKobo int64            `json:"total_kobo"`
}

// PaymentsByDay reports the money received each day of the period.
func (h *Hotel) PaymentsByDay(ctx context.Context, from, to string) (PaymentsReport, error) {
	r := PaymentsReport{From: from, To: to, ByMethod: map[string]int64{}, Methods: []string{}}
	fromUTC, toUTC, err := h.period(from, to)
	if err != nil {
		return r, err
	}
	n := daysBetween(from, to)
	r.Days = make([]PaymentDay, n)
	for i := range r.Days {
		r.Days[i] = PaymentDay{Date: addDays(from, i), ByMethod: map[string]int64{}}
	}
	add := func(stamp, method string, v int64) {
		i := daysBetween(from, h.localDate(stamp))
		if i < 0 || i >= n {
			return
		}
		r.Days[i].ByMethod[method] += v
		r.Days[i].TotalKobo += v
		r.ByMethod[method] += v
		r.TotalKobo += v
	}
	rows, err := h.db.QueryContext(ctx, `SELECT created_at, method, CASE WHEN kind = 'payment' THEN amount_kobo ELSE -amount_kobo END
		FROM folio_lines WHERE kind IN ('payment','refund') AND voided = 0 AND created_at >= ? AND created_at < ?
		UNION ALL
		SELECT created_at, method, amount_kobo FROM order_payments WHERE created_at >= ? AND created_at < ?`,
		fromUTC, toUTC, fromUTC, toUTC)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		var stamp, method string
		var v int64
		if err := rows.Scan(&stamp, &method, &v); err != nil {
			return r, err
		}
		add(stamp, method, v)
	}
	if err := rows.Err(); err != nil {
		return r, err
	}
	rows.Close()
	if rows, err = h.db.QueryContext(ctx, `SELECT date, method, kobo FROM `+companyMoney+` WHERE date >= ? AND date < ?`, from, to); err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		var date, method string
		var v int64
		if err := rows.Scan(&date, &method, &v); err != nil {
			return r, err
		}
		add(ts(mustLocal(date, h.Location).Add(12*time.Hour)), method, v)
	}
	r.Methods = sortedKeys(r.ByMethod)
	return r, rows.Err()
}

// ---- bar and restaurant sales ----

// SalesLine is one row of the sales report: an outlet, item, staff member or
// payment method.
type SalesLine struct {
	Name     string `json:"name"`
	Outlet   string `json:"outlet,omitempty"`
	Category string `json:"category,omitempty"`
	Orders   int    `json:"orders"`
	Qty      int    `json:"qty,omitempty"`
	Kobo     int64  `json:"kobo"`
}

// SalesReport is bar and restaurant sales in a period, counted when an
// order is paid or charged to a room.
type SalesReport struct {
	From         string      `json:"from"`
	To           string      `json:"to"`
	Orders       int         `json:"orders"`
	TotalKobo    int64       `json:"total_kobo"`
	PaidKobo     int64       `json:"paid_kobo"`     // paid on the spot
	ChargedKobo  int64       `json:"charged_kobo"`  // charged to guests' bills
	DiscountKobo int64       `json:"discount_kobo"` // given off the bills (already out of the totals)
	VoidOrders   int         `json:"void_orders"`   // voided orders, for control
	ByOutlet     []SalesLine `json:"by_outlet"`
	ByItem       []SalesLine `json:"by_item"`
	ByStaff      []SalesLine `json:"by_staff"` // the staff member who took the order
	ByMethod     []SalesLine `json:"by_method"`
}

type salesAcc struct {
	order []string
	lines map[string]*SalesLine
}

func (a *salesAcc) add(key string, l SalesLine) {
	if a.lines == nil {
		a.lines = map[string]*SalesLine{}
	}
	cur, ok := a.lines[key]
	if !ok {
		c := l
		c.Orders, c.Qty, c.Kobo = 0, 0, 0
		cur = &c
		a.lines[key] = cur
		a.order = append(a.order, key)
	}
	cur.Orders += l.Orders
	cur.Qty += l.Qty
	cur.Kobo += l.Kobo
}

func (a *salesAcc) list() []SalesLine {
	out := make([]SalesLine, 0, len(a.order))
	for _, k := range a.order {
		out = append(out, *a.lines[k])
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kobo != out[j].Kobo {
			return out[i].Kobo > out[j].Kobo
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Sales reports bar and restaurant sales by outlet, item, staff and method.
func (h *Hotel) Sales(ctx context.Context, from, to string) (SalesReport, error) {
	r := SalesReport{From: from, To: to}
	fromUTC, toUTC, err := h.period(from, to)
	if err != nil {
		return r, err
	}
	var outlets, staff, methods, items salesAcc
	rows, err := h.db.QueryContext(ctx, `SELECT t.name, o.status, o.staff_name, COUNT(*), SUM(o.total_kobo), SUM(o.charged_kobo),
			SUM(o.subtotal_kobo - o.total_kobo)
		FROM orders o JOIN outlets t ON t.id = o.outlet_id
		WHERE o.status IN ('paid','charged','void') AND o.closed_at >= ? AND o.closed_at < ?
		GROUP BY t.name, o.status, o.staff_name`, fromUTC, toUTC)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		var outlet, status, who string
		var n int
		var v, charged, discount int64
		if err := rows.Scan(&outlet, &status, &who, &n, &v, &charged, &discount); err != nil {
			return r, err
		}
		if status == "void" {
			r.VoidOrders += n
			continue
		}
		r.Orders += n
		r.TotalKobo += v
		r.ChargedKobo += charged
		r.PaidKobo += v - charged
		r.DiscountKobo += discount
		if who == "" {
			who = "Unknown"
		}
		outlets.add(outlet, SalesLine{Name: outlet, Orders: n, Kobo: v})
		staff.add(who, SalesLine{Name: who, Orders: n, Kobo: v})
	}
	if err := rows.Err(); err != nil {
		return r, err
	}
	rows.Close()
	// By method: the payments of the bills closed in the period (a split bill
	// counts under each method it used), and what went on room bills.
	mrows, err := h.db.QueryContext(ctx, `SELECT p.method, COUNT(DISTINCT p.order_id), SUM(p.amount_kobo)
		FROM order_payments p JOIN orders o ON o.id = p.order_id
		WHERE o.status IN ('paid','charged') AND o.closed_at >= ? AND o.closed_at < ?
		GROUP BY p.method
		UNION ALL
		SELECT 'room', COUNT(*), COALESCE(SUM(charged_kobo), 0) FROM orders
		WHERE status IN ('paid','charged') AND charged_kobo > 0 AND closed_at >= ? AND closed_at < ?`, fromUTC, toUTC, fromUTC, toUTC)
	if err != nil {
		return r, err
	}
	defer mrows.Close()
	for mrows.Next() {
		var method string
		var n int
		var v int64
		if err := mrows.Scan(&method, &n, &v); err != nil {
			return r, err
		}
		if n > 0 {
			methods.add(method, SalesLine{Name: method, Orders: n, Kobo: v})
		}
	}
	if err := mrows.Err(); err != nil {
		return r, err
	}
	mrows.Close()

	irows, err := h.db.QueryContext(ctx, `SELECT t.name, l.name, COALESCE(m.category, ''), COUNT(DISTINCT o.id),
			SUM(l.qty), SUM(l.qty * l.price_kobo)
		FROM order_lines l JOIN orders o ON o.id = l.order_id JOIN outlets t ON t.id = o.outlet_id
		LEFT JOIN menu_items m ON m.id = l.menu_item_id
		WHERE l.voided = 0 AND o.status IN ('paid','charged') AND o.closed_at >= ? AND o.closed_at < ?
		GROUP BY t.name, l.name, COALESCE(m.category, '')`, fromUTC, toUTC)
	if err != nil {
		return r, err
	}
	defer irows.Close()
	for irows.Next() {
		var l SalesLine
		if err := irows.Scan(&l.Outlet, &l.Name, &l.Category, &l.Orders, &l.Qty, &l.Kobo); err != nil {
			return r, err
		}
		items.add(l.Outlet+"\x00"+l.Name+"\x00"+l.Category, l)
	}
	r.ByOutlet, r.ByItem, r.ByStaff, r.ByMethod = outlets.list(), items.list(), staff.list(), methods.list()
	return r, irows.Err()
}

// ---- stock value ----

// StockLine is one stock item valued at its cost price.
type StockLine struct {
	Name      string  `json:"name"`
	Unit      string  `json:"unit"`
	OnHand    float64 `json:"on_hand"`
	CostKobo  int64   `json:"cost_kobo"`
	ValueKobo int64   `json:"value_kobo"`
	Low       bool    `json:"low"`
}

// StockReport values the stock held now. Items without a cost price, and
// items counted below zero, add nothing to the value.
type StockReport struct {
	AsAt      string      `json:"as_at"` // UTC
	Items     []StockLine `json:"items"`
	TotalKobo int64       `json:"total_kobo"`
	Low       int         `json:"low"`
	NoCost    int         `json:"no_cost"`
}

// StockValue values every active stock item at its cost price.
func (h *Hotel) StockValue(ctx context.Context) (StockReport, error) {
	r := StockReport{AsAt: ts(h.now()), Items: []StockLine{}}
	rows, err := h.db.QueryContext(ctx, `SELECT name, unit, on_hand, reorder_level, cost_kobo FROM stock_items
		WHERE active = 1 ORDER BY name LIMIT 5000`)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		var l StockLine
		var reorder float64
		if err := rows.Scan(&l.Name, &l.Unit, &l.OnHand, &reorder, &l.CostKobo); err != nil {
			return r, err
		}
		if l.OnHand > 0 {
			// Quantities can be fractions (0.5 kg); the value is rounded to the kobo.
			l.ValueKobo = int64(math.Round(l.OnHand * float64(l.CostKobo)))
		}
		l.Low = l.OnHand <= reorder && reorder > 0
		if l.Low {
			r.Low++
		}
		if l.CostKobo == 0 {
			r.NoCost++
		}
		r.TotalKobo += l.ValueKobo
		r.Items = append(r.Items, l)
	}
	return r, rows.Err()
}

// ---- taxes ----

// TaxTotal is one tax (at one rate) collected in a period.
type TaxTotal struct {
	Name       string `json:"name"`
	RateBP     int    `json:"rate_bp"`
	BaseKobo   int64  `json:"base_kobo"` // what the tax was charged on
	AmountKobo int64  `json:"amount_kobo"`
	Bills      int    `json:"bills"`
}

// TaxBill is one closed bill in the tax report, with its taxes as charged.
type TaxBill struct {
	Ref           string    `json:"ref"`
	Guest         string    `json:"guest"`
	Room          string    `json:"room"`
	Status        string    `json:"status"`
	CheckIn       string    `json:"check_in"`
	CheckOut      string    `json:"check_out"`
	Closed        string    `json:"closed"` // the hotel day the bill was closed
	RoomKobo      int64     `json:"room_kobo"`
	ChargesKobo   int64     `json:"charges_kobo"`
	DiscountsKobo int64     `json:"discounts_kobo"`
	TaxKobo       int64     `json:"tax_kobo"`
	TotalKobo     int64     `json:"total_kobo"`
	Taxes         []TaxLine `json:"taxes"`
}

// TaxReport is the tax charged on bills closed in a period: stays checked
// out in it, and cancelled or no-show bookings due to arrive in it that kept
// a charge. Each bill's taxes are the ones its bill shows. Guests still in
// the hotel are counted when they check out.
type TaxReport struct {
	From          string     `json:"from"`
	To            string     `json:"to"`
	Taxes         []TaxTotal `json:"taxes"`
	Bills         []TaxBill  `json:"bills"`
	RoomKobo      int64      `json:"room_kobo"`
	ChargesKobo   int64      `json:"charges_kobo"`
	DiscountsKobo int64      `json:"discounts_kobo"`
	TaxKobo       int64      `json:"tax_kobo"`
	TotalKobo     int64      `json:"total_kobo"`
	TaxedBills    int        `json:"taxed_bills"` // bills that carry any tax
	StillIn       int        `json:"still_in"`    // stays due to end in the period, not checked out yet
	// Bar is the tax inside bar and restaurant prices for sales in the
	// period, for taxes marked as included in those prices.
	Bar        []BarTax `json:"bar"`
	BarTaxKobo int64    `json:"bar_tax_kobo"`
	// The bills shown, when only one page of them was asked for (T237). Every
	// total above is still for the whole period.
	Page      int `json:"page"`
	Size      int `json:"size"`
	BillCount int `json:"bill_count"`
}

// OnePage keeps one page of the bills. A year's bills are over a megabyte,
// and a phone shows twenty at a time.
func (r *TaxReport) OnePage(page, size int) {
	var from int
	r.BillCount = len(r.Bills)
	r.Page, r.Size, from = pageBounds(page, size, r.BillCount)
	r.Bills = r.Bills[min(from, r.BillCount):min(from+r.Size, r.BillCount)]
}

// BarTax is the amount of one tax inside bar and restaurant prices.
type BarTax struct {
	Name       string `json:"name"`
	RateBP     int    `json:"rate_bp"`
	SalesKobo  int64  `json:"sales_kobo"`  // sales whose prices include it
	AmountKobo int64  `json:"amount_kobo"` // the tax inside those prices
}

// barTaxes works out the tax inside bar and restaurant sales closed in
// [fromUTC, toUTC), for taxes marked as included in those prices. A sale
// paid on the spot uses the taxes in force on its day; one charged to a
// room uses those of the stay's check-in, like the rest of that bill.
// With several such taxes, each is its share of the price:
// price × rate / (100% + all their rates), rounded half up per tax.
func (h *Hotel) barTaxes(ctx context.Context, fromUTC, toUTC string) ([]BarTax, int64, error) {
	type version struct {
		name     string
		bp       int
		from, to string
	}
	var vs []version
	rows, err := h.db.QueryContext(ctx, `SELECT name, rate_bp, effective_from, effective_to FROM taxes
		WHERE in_bar_prices = 1 AND applies_to = 'all' ORDER BY id`)
	if err != nil {
		return nil, 0, err
	}
	for rows.Next() {
		var v version
		if err := rows.Scan(&v.name, &v.bp, &v.from, &v.to); err != nil {
			rows.Close()
			return nil, 0, err
		}
		vs = append(vs, v)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(vs) == 0 {
		return []BarTax{}, 0, err
	}

	type key struct {
		name string
		bp   int
	}
	type acc struct {
		sales int64
		byDen map[int64]int64 // sales by denominator (10000 + all rates)
	}
	accs := map[key]*acc{}
	var order []key
	// What was paid on the spot follows the tax in force that day; what went
	// on a room bill follows the guest's stay. A split bill can have both.
	// Orders are by far the most rows a hotel has: read each once, a day at a
	// time. Where the clocks change inside the period it goes by the minute,
	// and localDate says which day that was.
	fromDay, toDay := h.localDate(fromUTC), h.localDate(toUTC)
	group, args := `substr(o.closed_at, 1, 16) || ':00Z'`, []any{fromUTC, toUTC}
	var shift string
	var steady bool
	if fromDay != "" && toDay != "" {
		shift, steady = h.clockShift(fromDay, toDay)
	}
	if steady {
		group, args = `date(o.closed_at, ?)`, []any{shift, fromUTC, toUTC}
	}
	rows, err = h.db.QueryContext(ctx, `SELECT `+group+`, CASE WHEN o.charged_kobo > 0 THEN COALESCE(b.check_in, '') ELSE '' END,
			SUM(MAX(o.total_kobo - o.charged_kobo, 0)), SUM(MAX(o.charged_kobo, 0))
		FROM orders o LEFT JOIN bookings b ON b.id = o.booking_id AND o.charged_kobo > 0
		WHERE o.status IN ('paid','charged') AND o.closed_at >= ? AND o.closed_at < ?
		GROUP BY 1, 2`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	add := func(day string, sales int64) {
		if sales == 0 {
			return
		}
		var in []version
		den := int64(10000)
		for _, v := range vs {
			if v.from <= day && (v.to == "" || day < v.to) {
				in = append(in, v)
				den += int64(v.bp)
			}
		}
		for _, v := range in {
			k := key{v.name, v.bp}
			a, ok := accs[k]
			if !ok {
				a = &acc{byDen: map[int64]int64{}}
				accs[k] = a
				order = append(order, k)
			}
			a.sales += sales
			a.byDen[den] += sales
		}
	}
	for rows.Next() {
		var day, checkIn string
		var paid, charged int64
		if err := rows.Scan(&day, &checkIn, &paid, &charged); err != nil {
			return nil, 0, err
		}
		if !steady {
			day = h.localDate(day)
		}
		if checkIn == "" {
			checkIn = day
		}
		add(day, paid)
		add(checkIn, charged)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	out := []BarTax{}
	var total int64
	for _, k := range order {
		a := accs[k]
		t := BarTax{Name: k.name, RateBP: k.bp, SalesKobo: a.sales}
		for den, sales := range a.byDen {
			t.AmountKobo += (2*sales*int64(k.bp) + den) / (2 * den)
		}
		total += t.AmountKobo
		out = append(out, t)
	}
	return out, total, nil
}

// MaxTaxBills limits how many bills one tax report reads.
const MaxTaxBills = 20000

// Taxes reports the tax charged on bills closed in the period.
func (h *Hotel) Taxes(ctx context.Context, from, to string) (TaxReport, error) {
	r := TaxReport{From: from, To: to, Taxes: []TaxTotal{}, Bills: []TaxBill{}}
	fromUTC, toUTC, err := h.period(from, to)
	if err != nil {
		return r, err
	}
	rows, err := h.db.QueryContext(ctx, `SELECT b.id, b.ref, g.name, r.number, b.status, b.check_in, b.check_out, b.checked_out_at
		FROM bookings b JOIN guests g ON g.id = b.guest_id JOIN rooms r ON r.id = b.room_id
		WHERE (b.status = 'checked_out' AND ((b.checked_out_at != '' AND b.checked_out_at >= ? AND b.checked_out_at < ?)
		                                  OR (b.checked_out_at = '' AND b.check_out >= ? AND b.check_out < ?)))
		   OR (b.status IN ('cancelled','no_show') AND b.check_in >= ? AND b.check_in < ?)
		ORDER BY b.id LIMIT ?`, fromUTC, toUTC, from, to, from, to, MaxTaxBills+1)
	if err != nil {
		return r, err
	}
	type pick struct {
		id   int64
		bill TaxBill
		out  string
	}
	var picks []pick
	for rows.Next() {
		var p pick
		if err := rows.Scan(&p.id, &p.bill.Ref, &p.bill.Guest, &p.bill.Room, &p.bill.Status, &p.bill.CheckIn,
			&p.bill.CheckOut, &p.out); err != nil {
			rows.Close()
			return r, err
		}
		picks = append(picks, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return r, err
	}
	if len(picks) > MaxTaxBills {
		return r, invalid("too many bills in this period: choose a shorter one")
	}

	type key struct {
		name string
		bp   int
	}
	totals := map[key]*TaxTotal{}
	var order []key
	for _, p := range picks {
		f, err := folioTotals(h.db, p.id, p.bill.Status)
		if err != nil {
			return r, err
		}
		b := p.bill
		b.RoomKobo, b.ChargesKobo, b.DiscountsKobo = f.RoomKobo, f.ChargesKobo, f.DiscountsKobo
		b.TaxKobo, b.Taxes = f.TaxKobo, f.Taxes
		b.TotalKobo = b.RoomKobo + b.ChargesKobo - b.DiscountsKobo + b.TaxKobo
		if b.Status != "checked_out" && b.TotalKobo == 0 {
			continue // a cancellation that left nothing on the bill
		}
		switch {
		case b.Status != "checked_out":
			b.Closed = b.CheckIn
		case p.out != "":
			b.Closed = h.localDate(p.out)
		default:
			b.Closed = b.CheckOut
		}
		for _, t := range f.Taxes {
			k := key{t.Name, t.RateBP}
			cur, ok := totals[k]
			if !ok {
				cur = &TaxTotal{Name: t.Name, RateBP: t.RateBP}
				totals[k] = cur
				order = append(order, k)
			}
			cur.BaseKobo += t.BaseKobo
			cur.AmountKobo += t.AmountKobo
			cur.Bills++
		}
		r.RoomKobo += b.RoomKobo
		r.ChargesKobo += b.ChargesKobo
		r.DiscountsKobo += b.DiscountsKobo
		r.TaxKobo += b.TaxKobo
		r.TotalKobo += b.TotalKobo
		if b.TaxKobo > 0 {
			r.TaxedBills++
		}
		r.Bills = append(r.Bills, b)
	}
	sort.SliceStable(r.Bills, func(i, j int) bool {
		if r.Bills[i].Closed != r.Bills[j].Closed {
			return r.Bills[i].Closed < r.Bills[j].Closed
		}
		return r.Bills[i].Ref < r.Bills[j].Ref
	})
	for _, k := range order {
		r.Taxes = append(r.Taxes, *totals[k])
	}
	if r.Bar, r.BarTaxKobo, err = h.barTaxes(ctx, fromUTC, toUTC); err != nil {
		return r, err
	}
	err = h.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM bookings WHERE status = 'checked_in' AND check_out >= ? AND check_out < ?`,
		from, to).Scan(&r.StillIn)
	return r, err
}

// ---- where bookings came from ----

// SourceLine is the bookings from one source arriving in a period.
type SourceLine struct {
	Source    string `json:"source"` // online | walk_in | reservation
	Bookings  int    `json:"bookings"`
	Nights    int    `json:"nights"`
	RoomKobo  int64  `json:"room_kobo"`
	Cancelled int    `json:"cancelled"` // cancelled or no-show
}

// SourcesReport shows where the bookings arriving in a period came from:
// booked online, walk-ins (booked at the desk on the day they arrived), and
// reservations made at the desk before the day.
type SourcesReport struct {
	From     string       `json:"from"`
	To       string       `json:"to"`
	Lines    []SourceLine `json:"lines"`
	Bookings int          `json:"bookings"`
}

// Sources reports where the bookings arriving in the period came from.
func (h *Hotel) Sources(ctx context.Context, from, to string) (SourcesReport, error) {
	r := SourcesReport{From: from, To: to}
	if _, _, err := h.period(from, to); err != nil {
		return r, err
	}
	lines := map[string]*SourceLine{}
	order := []string{"online", "walk_in", "reservation"}
	for _, s := range order {
		lines[s] = &SourceLine{Source: s}
	}
	rows, err := h.db.QueryContext(ctx, `SELECT source, status, check_in, check_out, total_kobo, created_at FROM bookings
		WHERE check_in >= ? AND check_in < ? AND status != 'hold'`, from, to)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		var source, status, in, out, created string
		var total int64
		if err := rows.Scan(&source, &status, &in, &out, &total, &created); err != nil {
			return r, err
		}
		kind := "online"
		if source == "desk" {
			kind = "reservation"
			if h.localDate(created) >= in {
				kind = "walk_in"
			}
		}
		l := lines[kind]
		if status == "cancelled" || status == "no_show" {
			l.Cancelled++
			continue
		}
		l.Bookings++
		l.Nights += daysBetween(in, out)
		l.RoomKobo += total
		r.Bookings++
	}
	for _, s := range order {
		r.Lines = append(r.Lines, *lines[s])
	}
	return r, rows.Err()
}
