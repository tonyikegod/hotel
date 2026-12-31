package staffapi

// The hotel's accounts and the QuickBooks export (T133). Looking needs
// report.view. Making or undoing an export also takes data.export's care: the
// file leaves the hotel. Account names are a setting.

import (
	"mime"
	"net/http"
	"strconv"

	"hms/internal/hotel"
)

func (a *API) booksRoutes(m *routeMux) {
	m.HandleFunc("GET /api/v1/accounts/summary", a.with(hotel.PermReportView, a.booksSummary))
	m.HandleFunc("GET /api/v1/accounts/journal", a.with(hotel.PermReportView, a.booksJournal))
	m.HandleFunc("GET /api/v1/accounts/csv/{name}", a.with(hotel.PermReportView, a.booksCSV))
	m.HandleFunc("GET /api/v1/accounts/names", a.with(hotel.PermReportView, a.booksNames))
	m.HandleFunc("POST /api/v1/accounts/names", a.with(hotel.PermSettingsManage, a.saveBooksName))
	m.HandleFunc("GET /api/v1/accounts/exports", a.with(hotel.PermExport, a.booksExports))
	m.HandleFunc("GET /api/v1/accounts/corrections", a.with(hotel.PermExport, a.booksCorrections))
	m.HandleFunc("POST /api/v1/accounts/exports", a.with(hotel.PermExport, a.exportBooks))
	m.HandleFunc("GET /api/v1/accounts/exports/{id}/file", a.with(hotel.PermExport, a.booksFile))
	m.HandleFunc("POST /api/v1/accounts/exports/{id}/undo", a.with(hotel.PermExport, a.undoBooksExport))
}

func (a *API) booksSummary(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	from, to := monthRange(a.o.Hotel, r)
	b, err := a.o.Hotel.Books(r.Context(), from, to)
	a.ok(w, b, err)
}

func (a *API) booksJournal(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	from, to := monthRange(a.o.Hotel, r)
	page, size, _ := wantsPage(r)
	q := r.URL.Query()
	pg, err := a.o.Hotel.JournalPage(r.Context(), from, to, q.Get("account"), q.Get("kind"), page, size)
	a.ok(w, pg, err)
}

func (a *API) booksNames(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.LedgerAccounts(r.Context())
	a.ok(w, list, err)
}

func (a *API) saveBooksName(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Key  string `json:"key"`
		Name string `json:"name"`
		Code string `json:"code"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	list, err := a.o.Hotel.SaveLedgerAccount(r.Context(), req.Key, req.Name, req.Code)
	if err == nil {
		for _, x := range list {
			if x.Key == req.Key {
				a.record(r, st, "account_renamed", x.Name, "Was "+x.Default+" by default; number "+x.Code)
			}
		}
	}
	a.ok(w, list, err)
}

// booksCSV is the trial balance or the journal, for Excel.
func (a *API) booksCSV(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	from, to := monthRange(a.o.Hotel, r)
	side := func(k int64) (cell, cell) {
		if k >= 0 {
			return naira(k), text("")
		}
		return text(""), naira(-k)
	}
	var rows [][]cell
	switch r.PathValue("name") {
	case "trial-balance":
		b, err := a.o.Hotel.Books(r.Context(), from, to)
		if err != nil {
			a.fail(w, err)
			return
		}
		var debit, credit int64
		for _, t := range b.Accounts {
			d, c := side(t.NetKobo)
			debit, credit = debit+max(t.NetKobo, 0), credit+max(-t.NetKobo, 0)
			rows = append(rows, []cell{text(t.Code), text(t.Name), text(accountTypes[t.Type]), naira(t.DebitKobo), naira(t.CreditKobo), d, c})
		}
		rows = append(rows, []cell{text(""), text("Total"), text(""), naira(b.DebitKobo), naira(b.CreditKobo), naira(debit), naira(credit)})
		writeCSV(w, "Trial balance "+periodName(from, to)+".csv", []string{"Number", "Account", "Type", "All debits (₦)", "All credits (₦)",
			"Balance debit (₦)", "Balance credit (₦)"}, rows)
	case "journal":
		list, err := a.o.Hotel.Journal(r.Context(), from, to, r.URL.Query().Get("account"), r.URL.Query().Get("kind"))
		if err != nil {
			a.fail(w, err)
			return
		}
		for _, e := range list {
			for _, l := range e.Lines {
				d, c := side(l.Kobo)
				rows = append(rows, []cell{text(e.No), text(e.Date), text(entryKinds[e.Kind]), text(e.Ref), text(l.Account), d, c, text(l.Memo)})
			}
		}
		writeCSV(w, "Journal "+periodName(from, to)+".csv", []string{"Entry", "Date", "Kind", "Reference", "Account", "Debit (₦)", "Credit (₦)", "Details"}, rows)
	default:
		if !a.statementCSV(w, r, r.PathValue("name"), from, to) {
			a.fail(w, hotel.ErrNotFound)
		}
	}
}

var accountTypes = map[string]string{hotel.AccMoney: "Cash and bank", hotel.AccAsset: "Current asset", hotel.AccLiability: "Current liability",
	hotel.AccIncome: "Income", hotel.AccExpense: "Expense",
	hotel.AccFixed: "Property and equipment", hotel.AccLoan: "Long-term loan", hotel.AccEquity: "Owner's money", hotel.AccCost: "Cost of sales",
	hotel.AccOtherIncome: "Other income", hotel.AccOtherExpense: "Other cost"}

var entryKinds = map[string]string{"stay": "Guest bill", "payment": "Payment", "refund": "Refund", "sale": "Bar and restaurant",
	"expense": "Expense", "company": "Company account", "supplier": "Supplier account", "shift": "Cash shift", "journal": "Journal", "held": "Held back"}

func (a *API) booksExports(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.AccountingExports(r.Context())
	a.ok(w, list, err)
}

func (a *API) booksCorrections(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.Corrections(r.Context())
	a.ok(w, list, err)
}

func exportWhat(x hotel.AccountingExport) string {
	if x.Correction {
		return "Correction " + strconv.FormatInt(x.ID, 10)
	}
	return x.From + " up to " + x.To
}

func (a *API) exportBooks(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		From       string `json:"from"`
		To         string `json:"to"`
		Format     string `json:"format"`
		Detail     string `json:"detail"`
		DateStyle  string `json:"date_style"`
		Correction bool   `json:"correction"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	x, err := a.o.Hotel.ExportBooks(r.Context(), hotel.AccountingExport{From: req.From, To: req.To, Format: req.Format, Detail: req.Detail,
		DateStyle: req.DateStyle, Correction: req.Correction}, actor(st))
	if err == nil {
		a.record(r, st, "books_exported", exportWhat(x), "QuickBooks "+x.Format+", "+strconv.Itoa(x.Journals)+" journals")
	}
	a.ok(w, x, err)
}

func (a *API) undoBooksExport(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Reason string `json:"reason"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	x, err := a.o.Hotel.UndoExport(r.Context(), id, req.Reason, actor(st))
	if err == nil {
		a.record(r, st, "books_undone", exportWhat(x), req.Reason)
	}
	a.ok(w, x, err)
}

func (a *API) booksFile(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	name, data, err := a.o.Hotel.QuickBooksFile(r.Context(), id)
	if err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Cache-Control", "no-store")
	w.Write(data)
}
