package hotel

import (
	"context"
	"sort"
	"strings"
	"time"
)

// The cashier's two lists (T87): bills that may need money, and payments
// already taken, so a receipt can be printed again without a new payment.

// BillsPage is how many rows one page of either list holds.
const BillsPage = 25

// leftOwingDays is how long a guest who left owing stays on the list.
const leftOwingDays = 60

// OpenBill is one guest's bill, with what is still owed.
type OpenBill struct {
	Ref         string `json:"ref"`
	Guest       string `json:"guest"`
	Room        string `json:"room"`
	RoomType    string `json:"room_type"`
	CheckIn     string `json:"check_in"`
	CheckOut    string `json:"check_out"`
	Status      string `json:"status"` // checked_in | checked_out
	TotalKobo   int64  `json:"total_kobo"`
	PaidKobo    int64  `json:"paid_kobo"`
	BalanceKobo int64  `json:"balance_kobo"`
}

// OpenBills is one page of bills, with totals over all that match.
type OpenBills struct {
	Bills     []OpenBill `json:"bills"`
	Total     int        `json:"total"`
	Owing     int        `json:"owing"`
	OwingKobo int64      `json:"owing_kobo"`
	Page      int        `json:"page"`
	Size      int        `json:"size"`
}

func like(q string) string {
	return "%" + strings.NewReplacer("%", "", "_", "").Replace(strings.TrimSpace(q)) + "%"
}

// OpenBills lists the bills of guests in the hotel, and of guests who left
// owing money in the last 60 days. Those who owe most come first.
func (h *Hotel) OpenBills(ctx context.Context, q string, owingOnly bool, page, size int) (OpenBills, error) {
	if size < 1 || size > BillsPage {
		size = BillsPage
	}
	out := OpenBills{Bills: []OpenBill{}, Page: max(page, 1), Size: size}
	rules, err := loadTaxRules(h.db)
	if err != nil {
		return out, err
	}
	since := ts(h.now().Add(-leftOwingDays * 24 * time.Hour))
	find := like(q)
	rows, err := h.billRows(ctx, rules, `(b.status = 'checked_in' OR (b.status = 'checked_out' AND b.checked_out_at >= ?))
		AND (g.name LIKE ? OR g.phone LIKE ? OR r.number LIKE ? OR b.ref LIKE ?)`, since, find, find, find, find)
	if err != nil {
		return out, err
	}
	var all []OpenBill
	for _, b := range rows {
		if b.BalanceKobo > 0 {
			out.Owing++
			out.OwingKobo += b.BalanceKobo
		} else if owingOnly || b.Status == "checked_out" {
			continue
		}
		all = append(all, b)
	}
	sort.Slice(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if a.BalanceKobo != b.BalanceKobo {
			return a.BalanceKobo > b.BalanceKobo
		}
		return a.Room < b.Room || a.Room == b.Room && a.Ref < b.Ref
	})
	out.Total = len(all)
	out.Page = min(out.Page, max(1, (len(all)+size-1)/size))
	from := (out.Page - 1) * size
	out.Bills = append(out.Bills, all[from:min(from+size, len(all))]...)
	return out, nil
}

// billRows works out every matching bill's total, payments and balance in
// one query, the same way as a guest's bill (folioTotals): room, charges,
// discounts and the taxes in force when the stay began. Only bookings that
// are or were in the hotel belong here, so the room charge is the booking's
// total.
func (h *Hotel) billRows(ctx context.Context, rules []taxRule, where string, args ...any) ([]OpenBill, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT b.ref, g.name, r.number, t.name, b.check_in, b.check_out, b.status, b.total_kobo,
		COALESCE(SUM(CASE WHEN l.kind = 'charge'   THEN l.amount_kobo END), 0),
		COALESCE(SUM(CASE WHEN l.kind = 'discount' THEN l.amount_kobo END), 0),
		COALESCE(SUM(CASE WHEN l.kind = 'payment'  THEN l.amount_kobo END), 0),
		COALESCE(SUM(CASE WHEN l.kind = 'refund'   THEN l.amount_kobo END), 0),
		COALESCE(SUM(CASE WHEN l.kind = 'charge' AND l.reference LIKE 'ORD-%' THEN l.amount_kobo END), 0),
		(SELECT COALESCE(SUM(d.kobo), 0) FROM party_docs d WHERE d.booking_id = b.id AND d.kind = 'charge' AND d.status = 'approved')
		FROM bookings b JOIN rooms r ON r.id = b.room_id JOIN room_types t ON t.id = r.room_type_id
		JOIN guests g ON g.id = b.guest_id
		LEFT JOIN folio_lines l ON l.booking_id = b.id AND l.voided = 0
		WHERE `+where+`
		GROUP BY b.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OpenBill
	for rows.Next() {
		var b OpenBill
		var room, charges, discounts, payments, refunds, bar, company int64
		if err := rows.Scan(&b.Ref, &b.Guest, &b.Room, &b.RoomType, &b.CheckIn, &b.CheckOut, &b.Status, &room,
			&charges, &discounts, &payments, &refunds, &bar, &company); err != nil {
			return nil, err
		}
		_, tax := taxLines(rules, b.CheckIn, room, charges, bar, discounts)
		b.TotalKobo = room + charges - discounts + tax
		b.PaidKobo = payments - refunds
		b.BalanceKobo = b.TotalKobo - b.PaidKobo - company
		out = append(out, b)
	}
	return out, rows.Err()
}

// OwingMost is how many guests who owe the front desk sees by name.
const OwingMost = 20

// InHouseOwing is what guests in the hotel still owe (T57).
type InHouseOwing struct {
	Count  int        `json:"count"`  // guests in the hotel who owe anything
	Kobo   int64      `json:"kobo"`   // what they owe together
	Guests []OpenBill `json:"guests"` // those who owe most, up to OwingMost
}

// InHouseOwing works out every in-house guest's balance in one query (not
// one bill per guest) and returns those who owe, most first.
func (h *Hotel) InHouseOwing(ctx context.Context) (InHouseOwing, error) {
	out := InHouseOwing{Guests: []OpenBill{}}
	rules, err := loadTaxRules(h.db)
	if err != nil {
		return out, err
	}
	rows, err := h.billRows(ctx, rules, `b.status = 'checked_in'`)
	if err != nil {
		return out, err
	}
	for _, b := range rows {
		if b.BalanceKobo > 0 {
			out.Count++
			out.Kobo += b.BalanceKobo
			out.Guests = append(out.Guests, b)
		}
	}
	sort.Slice(out.Guests, func(i, j int) bool {
		a, b := out.Guests[i], out.Guests[j]
		if a.BalanceKobo != b.BalanceKobo {
			return a.BalanceKobo > b.BalanceKobo
		}
		return a.Room < b.Room || a.Room == b.Room && a.Ref < b.Ref
	})
	out.Guests = out.Guests[:min(len(out.Guests), OwingMost)]
	return out, nil
}

// BillPayment is one payment or refund on a guest's bill.
type BillPayment struct {
	ID         int64  `json:"id"`
	At         string `json:"at"`
	Kind       string `json:"kind"` // payment | refund
	Method     string `json:"method"`
	AmountKobo int64  `json:"amount_kobo"`
	Reference  string `json:"reference"`
	StaffName  string `json:"staff_name"`
	Voided     bool   `json:"voided"`
	Ref        string `json:"ref"`
	Guest      string `json:"guest"`
	Room       string `json:"room"`
}

// BillPayments is one page of payments, newest first.
type BillPayments struct {
	Payments []BillPayment `json:"payments"`
	Total    int           `json:"total"`
	Page     int           `json:"page"`
	Size     int           `json:"size"`
}

// ListBillPayments finds payments and refunds on guests' bills.
func (h *Hotel) ListBillPayments(ctx context.Context, q string, page int) (BillPayments, error) {
	out := BillPayments{Payments: []BillPayment{}, Page: max(page, 1), Size: BillsPage}
	find := like(q)
	const from = ` FROM folio_lines l JOIN bookings b ON b.id = l.booking_id JOIN rooms r ON r.id = b.room_id JOIN guests g ON g.id = b.guest_id
		WHERE l.kind IN ('payment', 'refund') AND (? = '%%' OR g.name LIKE ? OR r.number LIKE ? OR b.ref LIKE ? OR l.reference LIKE ?)`
	if err := h.db.QueryRowContext(ctx, `SELECT COUNT(*)`+from, find, find, find, find, find).Scan(&out.Total); err != nil {
		return out, err
	}
	out.Page = min(out.Page, max(1, (out.Total+BillsPage-1)/BillsPage))
	rows, err := h.db.QueryContext(ctx, `SELECT l.id, l.created_at, l.kind, l.method, l.amount_kobo, l.reference, l.staff_name, l.voided,
		b.ref, g.name, r.number`+from+` ORDER BY l.id DESC LIMIT ? OFFSET ?`, find, find, find, find, find, BillsPage, (out.Page-1)*BillsPage)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var p BillPayment
		if err := rows.Scan(&p.ID, &p.At, &p.Kind, &p.Method, &p.AmountKobo, &p.Reference, &p.StaffName, &p.Voided,
			&p.Ref, &p.Guest, &p.Room); err != nil {
			return out, err
		}
		out.Payments = append(out.Payments, p)
	}
	return out, rows.Err()
}
