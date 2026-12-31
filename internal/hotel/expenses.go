package hotel

// Expenses and the monthly profit view (BACKLOG T20).
//
// Profit here is what the hotel earned in the period minus what it spent:
//   - earned: room nights stayed in the period (as in the rooms report),
//     bar and restaurant sales, and other charges on guests' bills (late
//     check-out fees, laundry...) less discounts, all before taxes, which
//     belong to the government;
//   - spent: the expenses dated in the period.
// Money actually received in the period is shown next to it: a guest who
// stays in March and pays in April is March's income but April's cash.

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode"
)

// Expense is money the hotel spent.
type Expense struct {
	ID          int64  `json:"id"`
	Date        string `json:"date"`
	Category    string `json:"category"`
	Description string `json:"description"`
	AmountKobo  int64  `json:"amount_kobo"`
	Method      string `json:"method"`
	PaidBy      string `json:"paid_by"`
	ReceiptRef  string `json:"receipt_ref"`
	Voided      bool   `json:"voided"`
	VoidReason  string `json:"void_reason,omitempty"`
	StaffID     int64  `json:"staff_id"`
	StaffName   string `json:"staff_name"`
	CreatedAt   string `json:"created_at"`
}

// DefaultExpenseCategories are offered until the hotel has its own.
var DefaultExpenseCategories = []string{"Diesel", "Electricity", "Salaries", "Repairs", "Supplies",
	"Food and drinks", "Cleaning", "Water", "Internet", "Rent", "Taxes and levies", "Marketing", "Other"}

var expenseMethods = map[string]bool{"cash": true, "pos": true, "transfer": true, "other": true}

// expenseCategory tidies a category so "diesel " and "Diesel" are the same.
func expenseCategory(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// AddExpense records money spent. The date may be in the past (receipts
// often come in late) but not in the future.
func (h *Hotel) AddExpense(ctx context.Context, e Expense, by Actor) (Expense, error) {
	e.Category = expenseCategory(e.Category)
	e.Description = strings.TrimSpace(e.Description)
	e.PaidBy = strings.TrimSpace(e.PaidBy)
	e.ReceiptRef = strings.TrimSpace(e.ReceiptRef)
	if e.Method == "" {
		e.Method = "cash"
	}
	today := h.Today()
	d, err := time.Parse(dateLayout, e.Date)
	switch {
	case err != nil:
		return e, invalid("give the date the money was spent")
	case e.Date > today:
		return e, invalid("an expense can't be in the future")
	case d.Before(mustDate(today).AddDate(-1, 0, 0)):
		return e, invalid("that date is more than a year ago")
	case e.Category == "":
		return e, invalid("choose a category, for example Diesel or Salaries")
	case len(e.Category) > 60 || len(e.Description) > 200 || len(e.PaidBy) > 80 || len(e.ReceiptRef) > 80:
		return e, invalid("the category, description, payer or receipt reference is too long")
	case e.AmountKobo <= 0:
		return e, invalid("amount must be more than zero")
	case e.AmountKobo > 100_000_000_00: // ₦100 million: almost certainly a typing mistake
		return e, invalid("that amount is too large; check the number")
	case !expenseMethods[e.Method]:
		return e, invalid("paid by cash, pos, transfer or other")
	}
	err = h.write(ctx, func(tx *sql.Tx) error {
		if err := monthOpen(tx, e.Date); err != nil {
			return err
		}
		now := h.now()
		res, err := tx.Exec(`INSERT INTO expenses (date, category, description, amount_kobo, method, paid_by, receipt_ref,
			staff_id, staff_name, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			e.Date, e.Category, e.Description, e.AmountKobo, e.Method, e.PaidBy, e.ReceiptRef, by.ID, by.Name, ts(now), ts(now))
		if err != nil {
			return err
		}
		e.ID, _ = res.LastInsertId()
		return logChange(tx, now, "expenses", e.ID)
	})
	if err != nil {
		return e, err
	}
	return h.expense(ctx, e.ID)
}

func mustDate(s string) time.Time { d, _ := time.Parse(dateLayout, s); return d }

// VoidExpense cancels a mistaken expense, with a reason; it is kept.
func (h *Hotel) VoidExpense(ctx context.Context, id int64, reason string) (Expense, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 200 {
		return Expense{}, invalid("give a short reason for voiding the expense")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		var voided bool
		var date, method string
		err := tx.QueryRow(`SELECT voided, date, method FROM expenses WHERE id = ?`, id).Scan(&voided, &date, &method)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if voided {
			return &Error{"bad_state", "that expense is already voided"}
		}
		if method == paidLater {
			return &Error{"bad_state", "this is a supplier's bill: undo it on the supplier's account"}
		}
		if err := monthOpen(tx, date); err != nil {
			return err
		}
		now := h.now()
		if _, err := tx.Exec(`UPDATE expenses SET voided = 1, void_reason = ?, updated_at = ? WHERE id = ?`, reason, ts(now), id); err != nil {
			return err
		}
		return logChange(tx, now, "expenses", id)
	})
	if err != nil {
		return Expense{}, err
	}
	return h.expense(ctx, id)
}

const expenseColumns = `id, date, category, description, amount_kobo, method, paid_by, receipt_ref, voided, void_reason,
	staff_id, staff_name, created_at`

func scanExpense(s interface{ Scan(...any) error }) (Expense, error) {
	var e Expense
	err := s.Scan(&e.ID, &e.Date, &e.Category, &e.Description, &e.AmountKobo, &e.Method, &e.PaidBy, &e.ReceiptRef,
		&e.Voided, &e.VoidReason, &e.StaffID, &e.StaffName, &e.CreatedAt)
	return e, err
}

func (h *Hotel) expense(ctx context.Context, id int64) (Expense, error) {
	e, err := scanExpense(h.db.QueryRowContext(ctx, `SELECT `+expenseColumns+` FROM expenses WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return e, ErrNotFound
	}
	return e, err
}

// ListExpenses lists the expenses dated in [from, to), newest first, voided
// ones included. With staffID set, only those that person recorded. Every one
// of them: the download for the accountant and the totals need the whole
// period (it stopped at 2,000 without saying so before T105).
func (h *Hotel) ListExpenses(ctx context.Context, from, to string, staffID int64) ([]Expense, error) {
	if _, err := h.stay(from, to, false); err != nil {
		return nil, err
	}
	rows, err := h.db.QueryContext(ctx, `SELECT `+expenseColumns+` FROM expenses
		WHERE date >= ? AND date < ? AND (? = 0 OR staff_id = ?) ORDER BY date DESC, id DESC`,
		from, to, staffID, staffID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Expense{}
	for rows.Next() {
		e, err := scanExpense(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ExpensesPage is one page of ListExpenses (T105).
func (h *Hotel) ExpensesPage(ctx context.Context, from, to string, staffID int64, page, size int) (Paged[Expense], error) {
	if _, err := h.stay(from, to, false); err != nil {
		return Paged[Expense]{}, err
	}
	return onePage(ctx, h.db, `SELECT `+expenseColumns, `FROM expenses`, `date >= ? AND date < ? AND (? = 0 OR staff_id = ?)`,
		`date DESC, id DESC`, []any{from, to, staffID, staffID}, page, size, func(rows *sql.Rows) (Expense, error) { return scanExpense(rows) })
}

// ExpenseCategories is the hotel's categories, most used first, followed by
// the defaults it has not used yet.
func (h *Hotel) ExpenseCategories(ctx context.Context) ([]string, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT category FROM expenses WHERE voided = 0
		GROUP BY lower(category) ORDER BY COUNT(*) DESC, category LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, seen := []string{}, map[string]bool{}
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		out, seen[strings.ToLower(c)] = append(out, c), true
	}
	for _, c := range DefaultExpenseCategories {
		if !seen[strings.ToLower(c)] {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

// CategoryTotal is what was spent on one category.
type CategoryTotal struct {
	Category   string `json:"category"`
	AmountKobo int64  `json:"amount_kobo"`
	Count      int    `json:"count"`
}

// ExpenseReport is the period's expenses by category.
type ExpenseReport struct {
	From       string           `json:"from"`
	To         string           `json:"to"`
	TotalKobo  int64            `json:"total_kobo"`
	Count      int              `json:"count"`
	Categories []CategoryTotal  `json:"categories"`
	ByMethod   map[string]int64 `json:"by_method"`
}

// Expenses totals the expenses dated in [from, to) by category, biggest
// first. Voided expenses don't count.
func (h *Hotel) Expenses(ctx context.Context, from, to string) (ExpenseReport, error) {
	r := ExpenseReport{From: from, To: to, Categories: []CategoryTotal{}, ByMethod: map[string]int64{}}
	if _, err := h.stay(from, to, false); err != nil {
		return r, err
	}
	rows, err := h.db.QueryContext(ctx, `SELECT MIN(category), method, SUM(amount_kobo), COUNT(*) FROM `+spentRows+`
		WHERE date >= ? AND date < ? GROUP BY lower(category), method`, from, to)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	index := map[string]int{}
	for rows.Next() {
		var c, m string
		var kobo int64
		var n int
		if err := rows.Scan(&c, &m, &kobo, &n); err != nil {
			return r, err
		}
		key := strings.ToLower(c)
		i, ok := index[key]
		if !ok {
			i = len(r.Categories)
			index[key] = i
			r.Categories = append(r.Categories, CategoryTotal{Category: c})
		}
		r.Categories[i].AmountKobo += kobo
		r.Categories[i].Count += n
		r.ByMethod[m] += kobo
		r.TotalKobo += kobo
		r.Count += n
	}
	sortCategories(r.Categories)
	return r, rows.Err()
}

func sortCategories(c []CategoryTotal) {
	for i := 1; i < len(c); i++ { // a handful of categories: insertion sort
		for j := i; j > 0 && (c[j].AmountKobo > c[j-1].AmountKobo ||
			(c[j].AmountKobo == c[j-1].AmountKobo && c[j].Category < c[j-1].Category)); j-- {
			c[j], c[j-1] = c[j-1], c[j]
		}
	}
}

// Revenue is what the hotel earned in a period, before taxes.
type Revenue struct {
	RoomsKobo         int64 `json:"rooms_kobo"`
	BarRestaurantKobo int64 `json:"bar_restaurant_kobo"`
	OtherChargesKobo  int64 `json:"other_charges_kobo"`
	DiscountsKobo     int64 `json:"discounts_kobo"`
	// BarTaxKobo is the tax inside bar and restaurant prices; it belongs to
	// the government, so it is not earned.
	BarTaxKobo int64 `json:"bar_tax_kobo"`
	TotalKobo  int64 `json:"total_kobo"`
}

// MonthProfit is one month in the profit view.
type MonthProfit struct {
	Month        string `json:"month"` // YYYY-MM
	RevenueKobo  int64  `json:"revenue_kobo"`
	ExpensesKobo int64  `json:"expenses_kobo"`
	ProfitKobo   int64  `json:"profit_kobo"`
}

// ProfitReport is the profit view for a period, with the twelve months up
// to the period's last month for comparison.
type ProfitReport struct {
	From              string          `json:"from"`
	To                string          `json:"to"`
	Revenue           Revenue         `json:"revenue"`
	ExpensesKobo      int64           `json:"expenses_kobo"`
	Expenses          []CategoryTotal `json:"expenses"`
	ProfitKobo        int64           `json:"profit_kobo"`
	MarginPct         float64         `json:"margin_pct"` // profit as a share of revenue
	MoneyReceivedKobo int64           `json:"money_received_kobo"`
	Months            []MonthProfit   `json:"months"`
}

// revenue works out what was earned in [from, to).
func (h *Hotel) revenue(ctx context.Context, from, to string) (Revenue, int64, error) {
	var r Revenue
	s, err := h.Report(ctx, from, to)
	if err != nil {
		return r, 0, err
	}
	r.RoomsKobo, r.BarRestaurantKobo = s.RevenueKobo, s.PosSalesKobo
	var received int64
	for _, v := range s.Payments {
		received += v
	}
	fromUTC, _ := h.dayBoundsUTC(from)
	toUTC, _ := h.dayBoundsUTC(to)
	// Bar orders charged to a room are already in the bar and restaurant
	// sales; their bill lines carry the order's ORD- reference.
	err = h.db.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(CASE WHEN kind = 'charge' AND reference NOT LIKE 'ORD-%' THEN amount_kobo END), 0),
		COALESCE(SUM(CASE WHEN kind = 'discount' THEN amount_kobo END), 0)
		FROM folio_lines WHERE voided = 0 AND kind IN ('charge', 'discount') AND created_at >= ? AND created_at < ?`,
		fromUTC, toUTC).Scan(&r.OtherChargesKobo, &r.DiscountsKobo)
	if err != nil {
		return r, 0, err
	}
	// Credit notes to companies take away from income like a discount (T222).
	var credited int64
	if err := h.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(kobo), 0) FROM party_docs WHERE status = 'approved' AND kind = 'credit' AND account = 'discounts'
		AND date >= ? AND date < ?`, from, to).Scan(&credited); err != nil {
		return r, 0, err
	}
	r.DiscountsKobo += credited
	if _, r.BarTaxKobo, err = h.barTaxes(ctx, fromUTC, toUTC); err != nil {
		return r, 0, err
	}
	r.TotalKobo = r.RoomsKobo + r.BarRestaurantKobo + r.OtherChargesKobo - r.DiscountsKobo - r.BarTaxKobo
	return r, received, nil
}

// Profit is the profit view for [from, to).
func (h *Hotel) Profit(ctx context.Context, from, to string) (ProfitReport, error) {
	p := ProfitReport{From: from, To: to}
	if _, err := h.stay(from, to, false); err != nil {
		return p, err
	}
	var err error
	if p.Revenue, p.MoneyReceivedKobo, err = h.revenue(ctx, from, to); err != nil {
		return p, err
	}
	ex, err := h.Expenses(ctx, from, to)
	if err != nil {
		return p, err
	}
	p.ExpensesKobo, p.Expenses = ex.TotalKobo, ex.Categories
	p.ProfitKobo = p.Revenue.TotalKobo - p.ExpensesKobo
	if p.Revenue.TotalKobo > 0 {
		p.MarginPct = round1(100 * float64(p.ProfitKobo) / float64(p.Revenue.TotalKobo))
	}
	// The twelve months up to the one the period ends in.
	last := mustDate(to).AddDate(0, 0, -1)
	first := time.Date(last.Year(), last.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -11, 0)
	for m := first; !m.After(last); m = m.AddDate(0, 1, 0) {
		mFrom, mTo := m.Format(dateLayout), m.AddDate(0, 1, 0).Format(dateLayout)
		rev, _, err := h.revenue(ctx, mFrom, mTo)
		if err != nil {
			return p, err
		}
		var spent int64
		if err := h.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount_kobo), 0) FROM `+spentRows+`
			WHERE date >= ? AND date < ?`, mFrom, mTo).Scan(&spent); err != nil {
			return p, err
		}
		p.Months = append(p.Months, MonthProfit{Month: m.Format("2006-01"), RevenueKobo: rev.TotalKobo,
			ExpensesKobo: spent, ProfitKobo: rev.TotalKobo - spent})
	}
	return p, nil
}
