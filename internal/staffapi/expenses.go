package staffapi

// Expenses and the profit view (BACKLOG T20). The front desk can record an
// expense (diesel bought at night, say) but sees only what they recorded
// today and yesterday: the full list, the report and profit, which include
// salaries, are for admins.

import (
	"net/http"
	"strconv"
	"time"

	"hms/internal/hotel"
)

func (a *API) expenseRoutes(m *routeMux) {
	m.HandleFunc("GET /api/v1/expenses", a.with(hotel.PermExpenseRecord, a.listExpenses))
	m.HandleFunc("POST /api/v1/expenses", a.with(hotel.PermExpenseRecord, a.addExpense))
	m.HandleFunc("GET /api/v1/expenses/categories", a.with(hotel.PermExpenseRecord, a.expenseCategories))
	m.HandleFunc("POST /api/v1/expenses/{id}/void", a.with(hotel.PermExpenseVoid, a.voidExpense))
	m.HandleFunc("GET /api/v1/reports/expenses", a.with(hotel.PermReportView, a.expenseReport))
	m.HandleFunc("GET /api/v1/reports/profit", a.with(hotel.PermReportView, a.profitReport))
	m.HandleFunc("GET /api/v1/reports/csv/expenses", a.with(hotel.PermReportView, a.expensesCSV))
}

func (a *API) listExpenses(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	from, to := monthRange(a.o.Hotel, r)
	var staffID int64
	if !st.Can(hotel.PermExpenseAll) {
		today, _ := time.Parse("2006-01-02", a.o.Hotel.Today())
		from, to = today.AddDate(0, 0, -1).Format("2006-01-02"), today.AddDate(0, 0, 1).Format("2006-01-02")
		staffID = st.ID
	}
	if page, size, ok := wantsPage(r); ok {
		pg, err := a.o.Hotel.ExpensesPage(r.Context(), from, to, staffID, page, size)
		a.ok(w, pg, err)
		return
	}
	list, err := a.o.Hotel.ListExpenses(r.Context(), from, to, staffID)
	a.ok(w, list, err)
}

func (a *API) addExpense(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var e hotel.Expense
	if err := readJSON(w, r, &e); err != nil {
		a.fail(w, err)
		return
	}
	e, err := a.o.Hotel.AddExpense(r.Context(), e, actor(st))
	if err == nil {
		a.record(r, st, "expense_added", e.Category, e.Date+" "+e.Method+" "+strconv.FormatInt(e.AmountKobo/100, 10)+" "+e.Description)
	}
	a.ok(w, e, err)
}

func (a *API) expenseCategories(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.ExpenseCategories(r.Context())
	a.ok(w, list, err)
}

func (a *API) voidExpense(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Reason string `json:"reason"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	e, err := a.o.Hotel.VoidExpense(r.Context(), id, req.Reason)
	if err == nil {
		a.record(r, st, "expense_voided", e.Category, e.Date+" "+strconv.FormatInt(e.AmountKobo/100, 10)+": "+e.VoidReason)
	}
	a.ok(w, e, err)
}

func (a *API) expenseReport(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	from, to := monthRange(a.o.Hotel, r)
	rep, err := a.o.Hotel.Expenses(r.Context(), from, to)
	a.ok(w, rep, err)
}

func (a *API) profitReport(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	from, to := monthRange(a.o.Hotel, r)
	rep, err := a.o.Hotel.Profit(r.Context(), from, to)
	a.ok(w, rep, err)
}

// expensesCSV is every expense in the period, for the accountant, with a
// total row. Voided ones are listed but not added up.
func (a *API) expensesCSV(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	from, to := monthRange(a.o.Hotel, r)
	list, err := a.o.Hotel.ListExpenses(r.Context(), from, to, 0)
	if err != nil {
		a.fail(w, err)
		return
	}
	var rows [][]cell
	var total int64
	for i := len(list) - 1; i >= 0; i-- { // oldest first
		e := list[i]
		status := ""
		if e.Voided {
			status = "Voided: " + e.VoidReason
		} else {
			total += e.AmountKobo
		}
		rows = append(rows, []cell{text(e.Date), text(e.Category), text(e.Description), naira(e.AmountKobo),
			text(methodName(e.Method)), text(e.PaidBy), text(e.ReceiptRef), text(e.StaffName), text(status)})
	}
	rows = append(rows, []cell{text("Total"), text(""), text(""), naira(total)})
	writeCSV(w, "Expenses "+periodName(from, to)+".csv", []string{"Date", "Category", "Description", "Amount (₦)",
		"Paid with", "Paid by", "Receipt", "Recorded by", "Voided"}, rows)
}
