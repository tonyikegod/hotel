package staffapi

// The full ledger (T164): financial statements, each account's page,
// written journals, opening balances and closing months. Reading needs
// report.view, like the rest of Accounts; each kind of change has its own
// permission, so the person who writes a journal need not be the one who
// approves it.

import (
	"net/http"
	"regexp"
	"strings"
	"time"

	"hms/internal/hotel"
)

func (a *API) ledgerRoutes(m *routeMux) {
	m.HandleFunc("GET /api/v1/accounts/statements", a.with(hotel.PermReportView, a.statements))
	m.HandleFunc("GET /api/v1/accounts/statements/pdf", a.with(hotel.PermReportView, a.statementsPDF))
	m.HandleFunc("GET /api/v1/accounts/ledger", a.with(hotel.PermReportView, a.ledgerPage))
	m.HandleFunc("GET /api/v1/accounts/rules", a.with(hotel.PermReportView, a.ledgerRules))
	m.HandleFunc("POST /api/v1/accounts/rules", a.with(hotel.PermSettingsManage, a.saveLedgerRules))
	m.HandleFunc("POST /api/v1/accounts/chart", a.with(hotel.PermLedgerAccounts, a.saveChart))

	m.HandleFunc("GET /api/v1/accounts/written", a.with(hotel.PermReportView, a.writtenJournals))
	m.HandleFunc("GET /api/v1/accounts/written/{id}", a.with(hotel.PermReportView, a.writtenJournal))
	m.HandleFunc("POST /api/v1/accounts/written", a.with(hotel.PermLedgerWrite, a.saveJournal))
	m.HandleFunc("POST /api/v1/accounts/written/{id}/discard", a.with(hotel.PermLedgerWrite, a.discardJournal))
	m.HandleFunc("POST /api/v1/accounts/written/{id}/post", a.with(hotel.PermLedgerPost, a.postJournal))
	m.HandleFunc("POST /api/v1/accounts/written/{id}/back", a.with(hotel.PermLedgerPost, a.sendBackJournal))
	m.HandleFunc("POST /api/v1/accounts/written/{id}/reverse", a.with(hotel.PermLedgerPost, a.reverseJournal))
	m.HandleFunc("POST /api/v1/accounts/opening/read", a.with(hotel.PermLedgerWrite, a.readOpening))
	m.HandleFunc("GET /api/v1/accounts/opening/hint", a.with(hotel.PermReportView, a.openingHint))

	m.HandleFunc("GET /api/v1/accounts/closing", a.with(hotel.PermReportView, a.closing))
	m.HandleFunc("POST /api/v1/accounts/closing", a.with(hotel.PermLedgerClose, a.closeMonth))
	m.HandleFunc("POST /api/v1/accounts/closing/late", a.with(hotel.PermLedgerClose, a.bringLate))
	m.HandleFunc("POST /api/v1/accounts/closing/{id}/reopen", a.with(hotel.PermLedgerClose, a.reopenMonth))
}

func (a *API) statements(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	from, to := monthRange(a.o.Hotel, r)
	s, err := a.o.Hotel.Statements(r.Context(), from, to)
	a.ok(w, s, err)
}

func (a *API) ledgerPage(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	from, to := monthRange(a.o.Hotel, r)
	page, size, _ := wantsPage(r)
	q := r.URL.Query()
	p, err := a.o.Hotel.Ledger(r.Context(), q.Get("key"), from, to, q.Get("find"), page, size)
	a.ok(w, p, err)
}

func (a *API) ledgerRules(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	s, err := a.o.Hotel.LedgerSettings(r.Context())
	a.ok(w, s, err)
}

func (a *API) saveLedgerRules(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req hotel.LedgerSettings
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	s, err := a.o.Hotel.SaveLedgerSettings(r.Context(), req)
	if err == nil {
		two := "one person may write and approve a journal"
		if s.TwoPeople {
			two = "a second person approves each journal"
		}
		a.record(r, st, "ledger_rules", "Accounts", "Year starts in "+time.Month(s.YearMonth).String()+"; "+two)
	}
	a.ok(w, s, err)
}

func (a *API) saveChart(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req hotel.AccountChange
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	list, err := a.o.Hotel.ChangeLedgerAccount(r.Context(), req)
	if err == nil {
		what := "Added"
		if req.Key != "" {
			what = "Changed"
		}
		if req.Active != nil && !*req.Active {
			what = "Switched off"
		}
		name := req.Name
		for _, x := range list {
			if x.Key == req.Key {
				name = x.Name
			}
		}
		a.record(r, st, "ledger_account", name, what+" "+strings.TrimSpace(req.Code+" "+accountTypes[req.Type]))
	}
	a.ok(w, list, err)
}

// ---- written journals ----

func (a *API) writtenJournals(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	page, size, _ := wantsPage(r)
	p, err := a.o.Hotel.WrittenJournals(r.Context(), r.URL.Query().Get("status"), page, size)
	a.ok(w, p, err)
}

func (a *API) writtenJournal(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	j, err := a.o.Hotel.WrittenJournal(r.Context(), pathID(r, "id"))
	a.ok(w, j, err)
}

func (a *API) saveJournal(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		ID    int64  `json:"id"`
		Date  string `json:"date"`
		Kind  string `json:"kind"`
		Memo  string `json:"memo"`
		Send  bool   `json:"send"`
		Lines []struct {
			Key  string `json:"key"`
			Kobo int64  `json:"kobo"`
			Memo string `json:"memo"`
		} `json:"lines"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	j := hotel.Journal{ID: req.ID, Date: req.Date, Kind: req.Kind, Memo: req.Memo}
	for _, l := range req.Lines {
		j.Lines = append(j.Lines, hotel.JournalLine{Key: l.Key, Kobo: l.Kobo, Memo: l.Memo})
	}
	j, err := a.o.Hotel.SaveJournal(r.Context(), j, req.Send, actor(st))
	a.recordJournal(r, st, "journal_saved", j, err)
	a.ok(w, j, err)
}

func (a *API) recordJournal(r *http.Request, st hotel.Staff, action string, j hotel.Journal, err error) {
	if err != nil {
		return
	}
	details := "₦" + nairaPlain(j.TotalKobo) + ", " + j.Memo
	if j.Note != "" {
		details += " (" + j.Note + ")"
	}
	a.record(r, st, action, j.Number, details)
}

func (a *API) postJournal(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	j, err := a.o.Hotel.PostJournal(r.Context(), pathID(r, "id"), actor(st))
	a.recordJournal(r, st, "journal_posted", j, err)
	a.ok(w, j, err)
}

type reasonBody struct {
	Reason string `json:"reason"`
	Date   string `json:"date"`
}

func (a *API) discardJournal(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req reasonBody
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	j, err := a.o.Hotel.SendBackJournal(r.Context(), pathID(r, "id"), req.Reason, true)
	a.recordJournal(r, st, "journal_discarded", j, err)
	a.ok(w, j, err)
}

func (a *API) sendBackJournal(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req reasonBody
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	j, err := a.o.Hotel.SendBackJournal(r.Context(), pathID(r, "id"), req.Reason, false)
	a.recordJournal(r, st, "journal_sent_back", j, err)
	a.ok(w, j, err)
}

func (a *API) reverseJournal(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req reasonBody
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	j, err := a.o.Hotel.ReverseJournal(r.Context(), pathID(r, "id"), req.Date, req.Reason, actor(st))
	a.recordJournal(r, st, "journal_reversed", j, err)
	a.ok(w, j, err)
}

func (a *API) readOpening(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	var req struct {
		Text string `json:"text"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	f, err := a.o.Hotel.ReadOpening(r.Context(), req.Text)
	a.ok(w, f, err)
}

func (a *API) openingHint(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	x, err := a.o.Hotel.OpeningHint(r.Context(), r.URL.Query().Get("date"))
	a.ok(w, x, err)
}

// ---- closing months ----

func (a *API) closing(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	c, err := a.o.Hotel.Closing(r.Context())
	a.ok(w, c, err)
}

func (a *API) closeMonth(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		From string `json:"from"`
		To   string `json:"to"`
		Note string `json:"note"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	c, err := a.o.Hotel.CloseMonth(r.Context(), req.From, req.To, req.Note, actor(st))
	if err == nil {
		a.record(r, st, "month_closed", periodName(c.From, c.To), "Profit ₦"+nairaPlain(c.ProfitKobo))
	}
	a.ok(w, c, err)
}

func (a *API) reopenMonth(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req reasonBody
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	c, err := a.o.Hotel.ReopenMonth(r.Context(), pathID(r, "id"), req.Reason, actor(st))
	if err == nil {
		a.record(r, st, "month_reopened", periodName(c.From, c.To), req.Reason)
	}
	a.ok(w, c, err)
}

func (a *API) bringLate(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	j, err := a.o.Hotel.BringLateChanges(r.Context(), actor(st))
	a.recordJournal(r, st, "journal_posted", j, err)
	a.ok(w, j, err)
}

// ---- downloads ----

// stRow is one line of a printed statement.
type stRow struct {
	name      string
	now, then int64
	head, sum bool
	last      bool // the closing total
}

type stTable struct {
	title, now, then string
	change           bool // print the difference too
	rows             []stRow
}

// statementTables lays the statements out once, for CSV and PDF alike.
func statementTables(s hotel.Statements) map[string]stTable {
	day := func(d string) string { t, _ := time.Parse("2006-01-02", d); return t.Format("2 Jan 2006") }
	back := func(d string) string {
		t, _ := time.Parse("2006-01-02", d)
		return t.AddDate(0, 0, -1).Format("2006-01-02")
	}
	before := func(d string) string { return day(back(d)) }
	part := func(t *stTable, p hotel.StatementPart, total string) {
		if len(p.Lines) == 0 {
			return
		}
		t.rows = append(t.rows, stRow{name: p.Name, head: true})
		for _, l := range p.Lines {
			t.rows = append(t.rows, stRow{name: l.Name, now: l.Kobo, then: l.BeforeKobo})
		}
		t.rows = append(t.rows, stRow{name: total, now: p.Kobo, then: p.BeforeKobo, sum: true})
	}
	sum := func(t *stTable, name string, x hotel.Sum, last bool) {
		t.rows = append(t.rows, stRow{name: name, now: x.Kobo, then: x.BeforeKobo, sum: true, last: last})
	}
	span := func(from, last string) string { // 1 to 27 Dec 2026
		a, b := day(from), day(last)
		next, _ := time.Parse("2006-01-02", last)
		if next = next.AddDate(0, 0, 1); from[8:] == "01" && next.Day() == 1 { // whole months
			a, b = strings.TrimPrefix(a, "1 "), next.AddDate(0, 0, -1).Format("Jan 2006")
			if a == b {
				return a
			}
			if from[:4] == last[:4] {
				a = a[:3]
			}
			return a + " to " + b
		}
		if from[:7] == last[:7] {
			a, _, _ = strings.Cut(a, " ")
		} else if from[:4] == last[:4] {
			a = a[:len(a)-5]
		}
		return a + " to " + b
	}
	period := span(s.From, s.Upto)

	pl := stTable{title: "Profit and loss", change: true, now: period, then: span(s.BeforeFrom, back(s.BeforeTo))}
	part(&pl, s.Profit[0], "Total income")
	part(&pl, s.Profit[1], "Total cost of sales")
	if len(s.Profit[1].Lines) > 0 {
		sum(&pl, "Gross profit", s.Gross, false)
	}
	part(&pl, s.Profit[2], "Total running costs")
	if len(s.Profit[3].Lines)+len(s.Profit[4].Lines) > 0 {
		sum(&pl, "Operating profit", s.Operating, false)
	}
	part(&pl, s.Profit[3], "Total other income")
	part(&pl, s.Profit[4], "Total other costs")
	sum(&pl, "Profit before tax", s.BeforeTax, s.IncomeTax == hotel.Sum{})
	if (s.IncomeTax != hotel.Sum{}) {
		pl.rows = append(pl.rows, stRow{name: "Company income tax", now: s.IncomeTax.Kobo, then: s.IncomeTax.BeforeKobo})
		sum(&pl, "Profit after tax", s.NetProfit, true)
	}

	bs := stTable{title: "Balance sheet", now: day(s.Upto), then: before(s.From)}
	for _, p := range s.Balance[:3] {
		part(&bs, p, "Total "+strings.ToLower(p.Name))
	}
	sum(&bs, "Everything the hotel has", s.Assets, true)
	for _, p := range s.Balance[3:5] {
		part(&bs, p, "Total "+strings.ToLower(p.Name))
	}
	part(&bs, s.Balance[5], "Total owner's money")
	sum(&bs, "Everything owed, and the owner's money", hotel.Sum{Kobo: s.Liabilities.Kobo + s.Equity.Kobo, BeforeKobo: s.Liabilities.BeforeKobo + s.Equity.BeforeKobo}, true)

	cf := stTable{title: "Cash flow", now: period}
	cf.rows = append(cf.rows, stRow{name: "Money in hand and at the bank at the start", now: s.CashOpening, sum: true})
	for _, p := range s.Cash {
		part(&cf, p, "From "+strings.ToLower(p.Name))
	}
	cf.rows = append(cf.rows, stRow{name: "Money in hand and at the bank at the end", now: s.CashClosing, sum: true, last: true})

	ow := stTable{title: "Changes in the owner's money", now: period}
	for i, l := range s.Owner {
		end := i == 0 || i == len(s.Owner)-1
		ow.rows = append(ow.rows, stRow{name: l.Name, now: l.Kobo, sum: end, last: i > 0 && end})
	}
	return map[string]stTable{"profit-and-loss": pl, "balance-sheet": bs, "cash-flow": cf, "owners-money": ow}
}

// statementCSV writes one statement, or the full trial balance, or one
// account's page. It says false if name is none of them.
func (a *API) statementCSV(w http.ResponseWriter, r *http.Request, name, from, to string) bool {
	h, period := a.o.Hotel, periodName(from, to)
	switch name {
	case "ledger":
		p, list, err := h.LedgerAll(r.Context(), r.URL.Query().Get("key"), from, to, r.URL.Query().Get("find"))
		if err != nil {
			a.fail(w, err)
			return true
		}
		rows := [][]cell{{text(from), text(""), text(""), text(""), text("Opening balance"), text(""), text(""), text(""), naira(p.OpeningKobo)}}
		for _, l := range list {
			debit, credit := text(""), text("")
			if l.Kobo > 0 {
				debit = naira(l.Kobo)
			} else {
				credit = naira(-l.Kobo)
			}
			rows = append(rows, []cell{text(l.Date), text(l.No), text(entryKinds[l.Kind]), text(l.Ref), text(l.Memo), text(strings.Join(l.Against, "; ")), debit, credit, naira(l.BalanceKobo)})
		}
		file := regexp.MustCompile(`[^A-Za-z0-9 ._-]+`).ReplaceAllString(p.Account.Code+" "+p.Account.Name+" "+period, "")
		writeCSV(w, file+".csv", []string{"Date", "Entry", "Kind", "Reference", "Details", "Other accounts", "Debit (₦)", "Credit (₦)", "Balance (₦)"}, rows)
		return true
	case "full-trial-balance", "profit-and-loss", "balance-sheet", "cash-flow", "owners-money":
	default:
		return false
	}
	s, err := h.Statements(r.Context(), from, to)
	if err != nil {
		a.fail(w, err)
		return true
	}
	if name == "full-trial-balance" {
		var rows [][]cell
		var sums [6]int64
		for _, t := range s.Trial {
			row := []cell{text(t.Code), text(t.Name), text(accountTypes[t.Type])}
			for i, v := range []int64{max(t.OpeningKobo, 0), max(-t.OpeningKobo, 0), t.DebitKobo, t.CreditKobo, max(t.ClosingKobo, 0), max(-t.ClosingKobo, 0)} {
				sums[i] += v
				row = append(row, naira(v))
			}
			rows = append(rows, row)
		}
		row := []cell{text(""), text("Total"), text("")}
		for _, v := range sums {
			row = append(row, naira(v))
		}
		writeCSV(w, "Trial balance with opening "+period+".csv", []string{"Number", "Account", "Type", "Opening debit (₦)", "Opening credit (₦)",
			"Debits (₦)", "Credits (₦)", "Closing debit (₦)", "Closing credit (₦)"}, append(rows, row))
		return true
	}
	t := statementTables(s)[name]
	rows := [][]cell{}
	for _, x := range t.rows {
		row := []cell{text(x.name), naira(x.now)}
		if x.head {
			row[1] = text("")
		}
		if t.then != "" {
			row = append(row, naira(x.then))
			if x.head {
				row[2] = text("")
			}
		}
		rows = append(rows, row)
	}
	for _, n := range s.Notes {
		rows = append(rows, []cell{text("Note: " + n)})
	}
	head := []string{t.title, t.now + " (₦)"}
	if t.then != "" {
		head = append(head, t.then+" (₦)")
	}
	writeCSV(w, t.title+" "+period+".csv", head, rows)
	return true
}
