package staffapi

// What the store holds in money, profit by department, a month's salaries,
// and goods that came without a bill (T225 to T227).

import (
	"net/http"
	"strconv"

	"hms/internal/hotel"
)

func (a *API) departmentRoutes(m *routeMux) {
	m.HandleFunc("GET /api/v1/accounts/stock-value", a.with(hotel.PermReportView, a.stockValue))
	m.HandleFunc("GET /api/v1/accounts/stock-openings", a.with(hotel.PermLedgerWrite, a.stockOpenings))
	m.HandleFunc("GET /api/v1/accounts/stock-openings/{id}", a.with(hotel.PermLedgerWrite, a.stockOpening))
	m.HandleFunc("POST /api/v1/accounts/stock-openings", a.with(hotel.PermLedgerWrite, a.signStock))
	m.HandleFunc("POST /api/v1/accounts/stock-openings/{id}/end", a.with(hotel.PermLedgerPost, a.endStockOpening))
	m.HandleFunc("GET /api/v1/accounts/stock-deliveries", a.with(hotel.PermLedgerWrite, a.stockDeliveries))
	m.HandleFunc("POST /api/v1/accounts/stock-deliveries/{id}/cost", a.with(hotel.PermLedgerWrite, a.stockCost))
	m.HandleFunc("GET /api/v1/accounts/stock-policy", a.with(hotel.PermReportView, a.stockPolicy))
	m.HandleFunc("POST /api/v1/accounts/stock-policy", a.with(hotel.PermLedgerWrite, a.saveStockPolicy))
	m.HandleFunc("POST /api/v1/accounts/stock-policy/{id}/approve", a.with(hotel.PermLedgerPost, a.approveStockPolicy))

	m.HandleFunc("GET /api/v1/accounts/departments", a.with(hotel.PermReportView, a.departmentProfit))
	m.HandleFunc("GET /api/v1/accounts/share-rules", a.with(hotel.PermReportView, a.shareRules))
	m.HandleFunc("POST /api/v1/accounts/share-rules", a.with(hotel.PermLedgerWrite, a.saveShareRule))
	m.HandleFunc("POST /api/v1/accounts/share-rules/{id}/end", a.with(hotel.PermLedgerPost, a.endShareRule))

	m.HandleFunc("GET /api/v1/accounts/payroll", a.with(hotel.PermPayroll, a.payroll))
	m.HandleFunc("POST /api/v1/accounts/payroll", a.with(hotel.PermPayroll, a.writePayroll))
	m.HandleFunc("POST /api/v1/accounts/payroll/read", a.with(hotel.PermPayroll, a.readPayroll))

	m.HandleFunc("GET /api/v1/accounts/todo", a.with(hotel.PermReportView, a.accountsTodo))
	m.HandleFunc("GET /api/v1/accounts/unbilled", a.with(hotel.PermLedgerWrite, a.unbilled))
}

func (a *API) stockValue(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	from, to := monthRange(a.o.Hotel, r)
	v, err := a.o.Hotel.StockValued(r.Context(), from, to)
	if err != nil || r.URL.Query().Get("format") != "csv" {
		a.ok(w, v, err)
		return
	}
	rows := [][]cell{}
	for _, x := range v.Items {
		part := "Not sorted yet"
		for _, p := range hotel.StockParts {
			if p.Key == x.Part {
				part = p.Name
			}
		}
		out := []cell{text(x.Name), text(x.Unit), text(part)}
		for _, q := range []hotel.StockAmount{x.Opening, x.Received, x.SentBack, x.Used, x.Wasted, x.Missing, x.Found, x.Closing} {
			out = append(out, qty(float64(q.Units)/1000), naira(q.Kobo))
		}
		rows = append(rows, append(out, naira(x.Restated), naira(x.Cost), text("")))
	}
	for _, x := range v.Unvalued {
		out := []cell{text(x.Name), text(""), text("Not valued")}
		for range 18 {
			out = append(out, text(""))
		}
		rows = append(rows, append(out, text(stockWhy[x.Why]+", "+x.Since)))
	}
	head := []string{"Item", "Unit", "Part of the store"}
	for _, n := range []string{"At the start", "Received", "Sent back", "Used", "Wasted", "Missing", "Found", "At the end"} {
		head = append(head, n, n+" (₦)")
	}
	writeCSV(w, "Stock value, comparison only, "+v.From+" to "+v.To+".csv", append(head, "New count (₦)", "Cost of what was used (₦)", "Why not"), rows)
}

var stockWhy = map[string]string{"no_cost": "A delivery has no cost", "short": "More left than was there", "differs": "The movements don't add up to the count", "too_much": "An amount is too large"}

func (a *API) stockOpenings(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	v, err := a.o.Hotel.StockOpenings(r.Context())
	a.ok(w, v, err)
}

func (a *API) stockOpening(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	v, err := a.o.Hotel.StockOpening(r.Context(), pathID(r, "id"))
	a.ok(w, v, err)
}

func (a *API) signStock(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Lines   []hotel.StockOpeningLine `json:"lines"`
		Note    string                   `json:"note"`
		Approve bool                     `json:"approve"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	v, err := a.o.Hotel.SaveStockOpening(r.Context(), req.Lines, req.Note, req.Approve, st.Can(hotel.PermLedgerPost), actor(st))
	if err == nil {
		a.record(r, st, "stock_count_signed", v.Date, "₦"+nairaPlain(v.TotalKobo)+", "+v.Status)
	}
	a.ok(w, v, err)
}

func (a *API) endStockOpening(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Refuse string `json:"refuse"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	v, err := a.o.Hotel.EndStockOpening(r.Context(), pathID(r, "id"), req.Refuse, actor(st))
	if err == nil {
		a.record(r, st, "stock_count_"+v.Status, v.Date, "₦"+nairaPlain(v.TotalKobo)+" "+req.Refuse)
	}
	a.ok(w, v, err)
}

func (a *API) stockDeliveries(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	page, size, _ := wantsPage(r)
	v, err := a.o.Hotel.StockDeliveries(r.Context(), r.URL.Query().Get("all") == "", page, size)
	a.ok(w, v, err)
}

func (a *API) stockCost(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Kobo int64  `json:"kobo"`
		Note string `json:"note"`
		Undo bool   `json:"undo"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	id := pathID(r, "id")
	err := a.o.Hotel.SetStockCost(r.Context(), id, req.Kobo, req.Note, req.Undo, actor(st))
	if err == nil {
		details := "₦" + nairaPlain(req.Kobo) + ", " + req.Note
		if req.Undo {
			details = "Taken back: " + req.Note
		}
		a.record(r, st, "stock_cost", "Delivery "+strconv.FormatInt(id, 10), details)
	}
	a.ok(w, map[string]bool{"ok": true}, err)
}

func (a *API) stockPolicy(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	v, err := a.o.Hotel.StockPolicy(r.Context())
	a.ok(w, v, err)
}

func (a *API) saveStockPolicy(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		hotel.StockPolicy
		Approve bool `json:"approve"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	v, err := a.o.Hotel.SaveStockPolicy(r.Context(), req.StockPolicy, req.Approve, st.Can(hotel.PermLedgerPost), actor(st))
	if err == nil {
		a.record(r, st, "stock_policy", "Version "+strconv.FormatInt(v.ID, 10), v.Status)
	}
	a.ok(w, v, err)
}

func (a *API) approveStockPolicy(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	id := pathID(r, "id")
	err := a.o.Hotel.ApproveStockPolicy(r.Context(), id, actor(st))
	if err == nil {
		a.record(r, st, "stock_policy", "Version "+strconv.FormatInt(id, 10), "approved")
	}
	a.ok(w, map[string]bool{"ok": true}, err)
}

// ---- profit by department ----

func (a *API) departmentProfit(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	from, to := monthRange(a.o.Hotel, r)
	v, err := a.o.Hotel.ProfitByCentre(r.Context(), from, to)
	if err != nil || r.URL.Query().Get("format") != "csv" {
		a.ok(w, v, err)
		return
	}
	rows := [][]cell{}
	for _, c := range v.Centres {
		for _, l := range c.Lines {
			kind := "Cost"
			if l.Income {
				kind = "Income"
			}
			rows = append(rows, []cell{text(c.Name), text(kind), text(l.Name), naira(l.Kobo)})
		}
		if c.SharedKobo != 0 {
			rows = append(rows, []cell{text(c.Name), text("Cost"), text("Part of the shared costs"), naira(c.SharedKobo)})
		}
		rows = append(rows, []cell{text(c.Name), text("Profit"), text(""), naira(c.ProfitKobo)})
	}
	rows = append(rows, []cell{text(v.Total.Name), text("Profit"), text("As in the books"), naira(v.Total.ProfitKobo)})
	writeCSV(w, "Profit by department "+periodName(from, to)+".csv", []string{"Department", "What", "Account", "Amount (₦)"}, rows)
}

func (a *API) shareRules(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	v, err := a.o.Hotel.ShareRules(r.Context())
	a.ok(w, v, err)
}

func (a *API) saveShareRule(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		hotel.ShareRule
		Approve bool `json:"approve"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	v, err := a.o.Hotel.SaveShareRule(r.Context(), req.ShareRule, req.Approve, st.Can(hotel.PermLedgerPost), actor(st))
	if err == nil {
		a.record(r, st, "share_rule", "From "+v.FromDate, v.Status+". "+v.Note)
	}
	a.ok(w, v, err)
}

func (a *API) endShareRule(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Refuse bool `json:"refuse"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	v, err := a.o.Hotel.EndShareRule(r.Context(), pathID(r, "id"), req.Refuse, actor(st))
	if err == nil {
		a.record(r, st, "share_rule", "From "+v.FromDate, v.Status)
	}
	a.ok(w, v, err)
}

// ---- salaries ----

func (a *API) payroll(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	v, err := a.o.Hotel.Payroll(r.Context(), r.URL.Query().Get("month"))
	a.ok(w, v, err)
}

func (a *API) writePayroll(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Month string              `json:"month"`
		Lines []hotel.PayrollLine `json:"lines"`
		Sure  bool                `json:"sure"`
		Post  bool                `json:"post"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	v, err := a.o.Hotel.WritePayroll(r.Context(), req.Month, req.Lines, req.Sure, req.Post && st.Can(hotel.PermLedgerPost), actor(st))
	if err == nil { // no amounts: more people see the activity log than salaries
		details := strconv.Itoa(len(v.Lines)) + " departments"
		if v.Journal != nil {
			details += ", " + v.Journal.Number + ", " + v.Journal.Status
		}
		a.record(r, st, "payroll_written", v.Month, details)
	}
	a.ok(w, v, err)
}

func (a *API) readPayroll(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	var req struct {
		File string `json:"file"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	v, err := a.o.Hotel.ReadPayroll(r.Context(), req.File)
	a.ok(w, v, err)
}

func (a *API) unbilled(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	asOf := r.URL.Query().Get("as_of")
	if asOf == "" {
		asOf = a.o.Hotel.Today()
	}
	v, err := a.o.Hotel.Unbilled(r.Context(), asOf)
	if err != nil || r.URL.Query().Get("format") != "csv" {
		a.ok(w, v, err)
		return
	}
	rows := [][]cell{}
	for _, x := range v.Rows {
		rows = append(rows, []cell{text(x.Number), text(x.Party), text(x.Since), naira(x.GotKobo), naira(x.BilledKobo), naira(x.DiffKobo)})
	}
	rows = append(rows, []cell{text("Came, not billed"), text(""), text(""), text(""), text(""), naira(v.NotBilled)}, []cell{text("Billed, didn't come"), text(""), text(""), text(""), text(""), naira(-v.NotCome)})
	writeCSV(w, "Came without a bill "+asOf+".csv", []string{"Order", "Supplier", "First delivery", "Came (₦)", "Billed (₦)", "Difference (₦)"}, rows)
}

// accountsTodo is what waits for this person: it depends on what they may do.
func (a *API) accountsTodo(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	v, err := a.o.Hotel.AccountsTodoFor(r.Context(), st)
	a.ok(w, v, err)
}
