package staffapi

// Orders to suppliers, the equipment list, budgets, and what a manager says
// about a cash difference (T223).

import (
	"net/http"
	"strconv"

	"hms/internal/hotel"
)

func (a *API) planningRoutes(m *routeMux) {
	m.HandleFunc("GET /api/v1/accounts/purchases", a.with(hotel.PermLedgerWrite, a.purchases))
	m.HandleFunc("GET /api/v1/accounts/purchases/{id}", a.with(hotel.PermLedgerWrite, a.purchase))
	m.HandleFunc("POST /api/v1/accounts/purchases", a.with(hotel.PermLedgerWrite, a.orderGoods))
	m.HandleFunc("POST /api/v1/accounts/purchases/{id}/receive", a.with(hotel.PermLedgerWrite, a.receiveGoods))
	m.HandleFunc("POST /api/v1/accounts/purchases/{id}/approve", a.with(hotel.PermLedgerPost, a.approvePurchase))
	m.HandleFunc("POST /api/v1/accounts/purchases/{id}/end", a.with(hotel.PermLedgerPost, a.endPurchase))

	m.HandleFunc("GET /api/v1/accounts/equipment", a.with(hotel.PermReportView, a.equipment))
	m.HandleFunc("POST /api/v1/accounts/equipment", a.with(hotel.PermLedgerWrite, a.saveEquipment))
	m.HandleFunc("POST /api/v1/accounts/equipment/{id}/gone", a.with(hotel.PermLedgerWrite, a.equipmentGone))
	m.HandleFunc("GET /api/v1/accounts/depreciation", a.with(hotel.PermReportView, a.depreciation))
	m.HandleFunc("POST /api/v1/accounts/depreciation", a.with(hotel.PermLedgerWrite, a.writeDepreciation))

	m.HandleFunc("GET /api/v1/accounts/budget", a.with(hotel.PermReportView, a.budget))
	m.HandleFunc("POST /api/v1/accounts/budget", a.with(hotel.PermLedgerWrite, a.saveBudget))
	m.HandleFunc("POST /api/v1/accounts/budget/approve", a.with(hotel.PermLedgerPost, a.approveBudget))

	m.HandleFunc("POST /api/v1/shifts/{id}/review", a.with(hotel.PermShiftAll, a.reviewShift))
}

func (a *API) purchases(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	page, size, _ := wantsPage(r)
	party, _ := strconv.ParseInt(r.URL.Query().Get("party"), 10, 64)
	p, err := a.o.Hotel.Purchases(r.Context(), party, page, size)
	a.ok(w, p, err)
}

func (a *API) purchase(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	p, err := a.o.Hotel.Purchase(r.Context(), pathID(r, "id"))
	a.ok(w, p, err)
}

func (a *API) recordPurchase(r *http.Request, st hotel.Staff, action string, p hotel.Purchase, more string, err error) {
	if err == nil {
		details := p.Party + ", ₦" + nairaPlain(p.OrderedKobo) + ", " + p.Status
		if more != "" {
			details += ". " + more
		}
		a.record(r, st, action, p.Number, details)
	}
}

func (a *API) orderGoods(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Party     int64                `json:"party_id"`
		Account   string               `json:"account"`
		Memo      string               `json:"memo"`
		WantedOn  string               `json:"wanted_on"`
		Lines     []hotel.PurchaseLine `json:"lines"`
		RequestID string               `json:"request_id"`
		Approve   bool                 `json:"approve"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	p, err := a.o.Hotel.OrderGoods(r.Context(), hotel.Purchase{PartyID: req.Party, Account: req.Account, Memo: req.Memo, WantedOn: req.WantedOn, Lines: req.Lines},
		req.RequestID, req.Approve, st.Can(hotel.PermLedgerPost), actor(st))
	a.recordPurchase(r, st, "goods_ordered", p, "", err)
	a.ok(w, p, err)
}

func (a *API) receiveGoods(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Came []hotel.GoodsCame `json:"came"`
		Note string            `json:"note"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	p, err := a.o.Hotel.ReceiveGoods(r.Context(), pathID(r, "id"), req.Came, req.Note, actor(st))
	a.recordPurchase(r, st, "goods_received", p, "Came so far: ₦"+nairaPlain(p.GotKobo), err)
	a.ok(w, p, err)
}

func (a *API) approvePurchase(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	p, err := a.o.Hotel.ApprovePurchase(r.Context(), pathID(r, "id"), actor(st))
	a.recordPurchase(r, st, "goods_approved", p, "", err)
	a.ok(w, p, err)
}

func (a *API) endPurchase(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req reasonBody
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	p, err := a.o.Hotel.EndPurchase(r.Context(), pathID(r, "id"), req.Reason, actor(st))
	a.recordPurchase(r, st, "goods_ended", p, req.Reason, err)
	a.ok(w, p, err)
}

// ---- equipment ----

func (a *API) equipment(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	l, err := a.o.Hotel.Equipment(r.Context())
	if err != nil || r.URL.Query().Get("format") != "csv" {
		a.ok(w, l, err)
		return
	}
	rows := [][]cell{}
	for _, e := range l.Items {
		rows = append(rows, []cell{text(e.Name), text(e.Serial), text(e.Place), text(e.BoughtOn), naira(e.CostKobo), naira(e.UsedKobo), naira(e.WorthKobo), naira(e.MonthKobo), text(e.LastMonth), text(e.GoneOn)})
	}
	writeCSV(w, "Equipment "+a.o.Hotel.Today()+".csv", []string{"Name", "Serial number", "Where it is", "Bought", "Cost (₦)", "Used up (₦)", "Worth now (₦)", "A month (₦)", "Last month taken off", "Gone on"}, rows)
}

func (a *API) saveEquipment(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req hotel.Equipment
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	e, err := a.o.Hotel.SaveEquipment(r.Context(), req, actor(st))
	if err == nil {
		details := "₦" + nairaPlain(e.CostKobo) + " over " + strconv.Itoa(e.Months) + " months from " + e.FirstMonth
		if e.Dropped {
			details = "Taken off the list"
		}
		a.record(r, st, "equipment_saved", e.Name, details)
	}
	a.ok(w, e, err)
}

func (a *API) equipmentGone(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Date string `json:"date"`
		Kobo int64  `json:"kobo"`
		Into string `json:"into"`
		Why  string `json:"why"`
		Post bool   `json:"post"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	j, err := a.o.Hotel.EquipmentGone(r.Context(), pathID(r, "id"), req.Date, req.Kobo, req.Into, req.Why, req.Post && st.Can(hotel.PermLedgerPost), actor(st))
	a.recordJournal(r, st, "equipment_gone", j, err)
	a.ok(w, j, err)
}

type depreciationView struct {
	Items     []hotel.Equipment `json:"items"`
	TotalKobo int64             `json:"total_kobo"`
	Journal   *hotel.Journal    `json:"journal,omitempty"`
}

func (a *API) depreciation(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	list, total, _, err := a.o.Hotel.MonthDepreciation(r.Context(), r.URL.Query().Get("month"), false, false, actor(st))
	a.ok(w, depreciationView{Items: list, TotalKobo: total}, err)
}

func (a *API) writeDepreciation(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Month string `json:"month"`
		Post  bool   `json:"post"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	list, total, j, err := a.o.Hotel.MonthDepreciation(r.Context(), req.Month, true, req.Post && st.Can(hotel.PermLedgerPost), actor(st))
	a.recordJournal(r, st, "depreciation", j, err)
	a.ok(w, depreciationView{list, total, &j}, err)
}

// ---- budgets ----

func (a *API) budget(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	q := r.URL.Query()
	year, _ := strconv.Atoi(q.Get("year"))
	version, _ := strconv.Atoi(q.Get("version"))
	b, err := a.o.Hotel.Budget(r.Context(), year, version)
	if err != nil || q.Get("format") != "csv" {
		a.ok(w, b, err)
		return
	}
	head := []string{"Account", "Kind"}
	for _, m := range b.Months {
		head = append(head, m+" planned (₦)", m+" actual (₦)")
	}
	rows := [][]cell{}
	for _, x := range b.Rows {
		row := []cell{text(x.Name), text(accountTypes[x.Type])}
		for i := range x.Plan {
			row = append(row, naira(x.Plan[i]), naira(x.Actual[i]))
		}
		rows = append(rows, row)
	}
	writeCSV(w, "Budget "+strconv.Itoa(year)+".csv", head, rows)
}

func (a *API) saveBudget(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Year int    `json:"year"`
		Note string `json:"note"`
		Rows []struct {
			Key  string    `json:"key"`
			Plan [12]int64 `json:"plan"`
		} `json:"rows"`
		Approve bool `json:"approve"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	rows := make([]hotel.BudgetRow, 0, len(req.Rows))
	for _, x := range req.Rows {
		rows = append(rows, hotel.BudgetRow{Key: x.Key, Plan: x.Plan})
	}
	b, err := a.o.Hotel.SaveBudget(r.Context(), req.Year, rows, req.Note, req.Approve, st.Can(hotel.PermLedgerPost), actor(st))
	a.recordBudget(r, st, "budget_saved", b, err)
	a.ok(w, b, err)
}

func (a *API) recordBudget(r *http.Request, st hotel.Staff, action string, b hotel.Budget, err error) {
	if err == nil {
		a.record(r, st, action, "Budget "+strconv.Itoa(b.Year), "Version "+strconv.Itoa(b.Version)+", "+b.Status)
	}
}

func (a *API) approveBudget(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Year    int `json:"year"`
		Version int `json:"version"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	b, err := a.o.Hotel.ApproveBudget(r.Context(), req.Year, req.Version, actor(st))
	a.recordBudget(r, st, "budget_approved", b, err)
	a.ok(w, b, err)
}

// ---- cash differences ----

func (a *API) reviewShift(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Decision string `json:"decision"`
		Note     string `json:"note"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	s, err := a.o.Hotel.ReviewShift(r.Context(), pathID(r, "id"), req.Decision, req.Note, actor(st)) // written to the activity log by the hotel core
	a.ok(w, s, err)
}
