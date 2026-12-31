package staffapi

// Companies that pay later and suppliers who are paid later (T222). Reading
// needs ledger.write, as the pages name who owes what. Whoever may approve
// journals approves these too.

import (
	"net/http"
	"regexp"
	"time"

	"hms/internal/hotel"
)

func (a *API) partyRoutes(m *routeMux) {
	m.HandleFunc("GET /api/v1/accounts/parties", a.with(hotel.PermLedgerWrite, a.parties))
	m.HandleFunc("POST /api/v1/accounts/parties", a.with(hotel.PermLedgerWrite, a.saveParty))
	m.HandleFunc("GET /api/v1/accounts/parties/{id}", a.with(hotel.PermLedgerWrite, a.partyAccount))
	m.HandleFunc("GET /api/v1/accounts/parties/{id}/records", a.with(hotel.PermLedgerWrite, a.partyDocs))
	m.HandleFunc("GET /api/v1/accounts/parties/{id}/statement", a.with(hotel.PermLedgerWrite, a.partyStatement))
	m.HandleFunc("GET /api/v1/accounts/party-ages", a.with(hotel.PermLedgerWrite, a.partyAges))
	m.HandleFunc("POST /api/v1/accounts/party-records", a.with(hotel.PermLedgerWrite, a.addPartyDoc))
	m.HandleFunc("POST /api/v1/accounts/party-records/{id}/settle", a.with(hotel.PermLedgerWrite, a.settleParty))
	m.HandleFunc("POST /api/v1/accounts/party-settlements/{id}/undo", a.with(hotel.PermLedgerWrite, a.unsettleParty))
	m.HandleFunc("POST /api/v1/accounts/party-records/{id}/dispute", a.with(hotel.PermLedgerWrite, a.disputeParty))
	m.HandleFunc("POST /api/v1/accounts/party-records/{id}/approve", a.with(hotel.PermLedgerPost, a.approveParty))
	m.HandleFunc("POST /api/v1/accounts/party-records/{id}/end", a.with(hotel.PermLedgerPost, a.endParty))

	m.HandleFunc("GET /api/v1/companies", a.with(hotel.PermCompanyCharge, a.chargeCompanies))
	m.HandleFunc("POST /api/v1/bookings/{ref}/company", a.with(hotel.PermCompanyCharge, a.chargeCompany))
}

func (a *API) parties(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	page, size, _ := wantsPage(r)
	q := r.URL.Query()
	p, err := a.o.Hotel.Parties(r.Context(), q.Get("kind"), q.Get("find"), page, size)
	a.ok(w, p, err)
}

func (a *API) saveParty(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req hotel.Party
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	p, err := a.o.Hotel.SaveParty(r.Context(), req, st.Can(hotel.PermLedgerPost))
	if err == nil {
		details := "Pays within " + days(p.TermsDays)
		if p.Kind == "company" {
			details += ", may owe ₦" + nairaPlain(p.LimitKobo)
		}
		if !p.Active {
			details = "Switched off"
		}
		a.record(r, st, p.Kind+"_account", p.Name, details)
	}
	a.ok(w, p, err)
}

func days(n int) string {
	switch n {
	case 0:
		return "the same day"
	case 1:
		return "1 day"
	}
	return count(n).v + " days"
}

func (a *API) partyAccount(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	p, err := a.o.Hotel.PartyAccount(r.Context(), pathID(r, "id"))
	a.ok(w, p, err)
}

func (a *API) partyDocs(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	page, size, _ := wantsPage(r)
	p, err := a.o.Hotel.PartyDocs(r.Context(), pathID(r, "id"), page, size)
	a.ok(w, p, err)
}

func (a *API) addPartyDoc(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Party     int64               `json:"party_id"`
		Kind      string              `json:"kind"`
		Date      string              `json:"date"`
		DueDate   string              `json:"due_date"`
		Kobo      int64               `json:"kobo"`
		HeldKobo  int64               `json:"held_kobo"`
		Account   string              `json:"account"`
		TheirRef  string              `json:"their_ref"`
		Memo      string              `json:"memo"`
		OrderID   int64               `json:"order_id"`
		Settle    []hotel.PartySettle `json:"settle"`
		RequestID string              `json:"request_id"`
		Approve   bool                `json:"approve"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	d, err := a.o.Hotel.AddPartyDoc(r.Context(), hotel.NewPartyDoc{PartyDoc: hotel.PartyDoc{PartyID: req.Party, Kind: req.Kind, Date: req.Date, DueDate: req.DueDate,
		Kobo: req.Kobo, HeldKobo: req.HeldKobo, Account: req.Account, TheirRef: req.TheirRef, Memo: req.Memo, OrderID: req.OrderID},
		Settle: req.Settle, RequestID: req.RequestID, Approve: req.Approve}, st.Can(hotel.PermLedgerPost), actor(st))
	a.recordParty(r, st, "party_record", d, err)
	a.ok(w, d, err)
}

func (a *API) recordParty(r *http.Request, st hotel.Staff, action string, d hotel.PartyDoc, err error) {
	if err != nil {
		return
	}
	details := d.Party + ", ₦" + nairaPlain(d.Kobo) + ", " + d.Status
	if d.EndReason != "" {
		details += " (" + d.EndReason + ")"
	}
	a.record(r, st, action, d.Number, details)
}

func (a *API) settleParty(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Settle []hotel.PartySettle `json:"settle"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	p, err := a.o.Hotel.SettleParty(r.Context(), pathID(r, "id"), req.Settle, actor(st))
	if err == nil {
		a.record(r, st, "party_settled", p.Name, "Money put against "+count(len(req.Settle)).v+" bill(s)")
	}
	a.ok(w, p, err)
}

func (a *API) unsettleParty(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	p, err := a.o.Hotel.UnsettleParty(r.Context(), pathID(r, "id"))
	if err == nil {
		a.record(r, st, "party_unsettled", p.Name, "A settlement was taken back")
	}
	a.ok(w, p, err)
}

func (a *API) disputeParty(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req reasonBody
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	d, err := a.o.Hotel.DisputePartyDoc(r.Context(), pathID(r, "id"), req.Reason)
	if err == nil {
		what := "No longer disputed"
		if d.Disputed != "" {
			what = "Disputed: " + d.Disputed
		}
		a.record(r, st, "party_disputed", d.Number, d.Party+". "+what)
	}
	a.ok(w, d, err)
}

func (a *API) approveParty(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	d, err := a.o.Hotel.ApprovePartyDoc(r.Context(), pathID(r, "id"), actor(st))
	a.recordParty(r, st, "party_approved", d, err)
	a.ok(w, d, err)
}

func (a *API) endParty(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req reasonBody
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	d, err := a.o.Hotel.EndPartyDoc(r.Context(), pathID(r, "id"), req.Reason, actor(st))
	a.recordParty(r, st, "party_ended", d, err)
	a.ok(w, d, err)
}

func (a *API) partyAges(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	q := r.URL.Query()
	asOf := q.Get("as_of")
	if asOf == "" {
		asOf = a.o.Hotel.Today()
	}
	v, err := a.o.Hotel.PartyAges(r.Context(), q.Get("kind"), asOf)
	if err != nil || q.Get("format") != "csv" {
		a.ok(w, v, err)
		return
	}
	rows := [][]cell{}
	line := func(x hotel.PartyAge) []cell {
		out := []cell{text(x.Name)}
		for _, k := range []int64{x.NotDue, x.Days30, x.Days60, x.Days90, x.Older, x.Disputed, -x.Unused, x.Total} {
			out = append(out, naira(k))
		}
		return out
	}
	for _, x := range v.Rows {
		rows = append(rows, line(x))
	}
	v.Total.Name = "Total"
	rows = append(rows, line(v.Total))
	for _, c := range v.Checks {
		rows = append(rows, []cell{text("In the books, " + c.Name), text(""), text(""), text(""), text(""), text(""), text(""), text(""), naira(c.BooksKobo)})
	}
	name := map[string]string{"company": "Companies owing", "supplier": "Owed to suppliers"}[v.Kind]
	writeCSV(w, name+" "+asOf+".csv", []string{"Name", "Not due yet (₦)", "1-30 days late (₦)", "31-60 days (₦)", "61-90 days (₦)", "Over 90 days (₦)", "Disputed (₦)",
		"Not put against a bill (₦)", "Total (₦)"}, rows)
}

var partyKinds = map[string]string{"charge": "Guest's bill", "bill": "Bill", "opening": "Owed from before", "receipt": "Payment received", "payment": "Payment made",
	"credit": "Credit note", "writeoff": "Written off"}

func (a *API) partyStatement(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	q := r.URL.Query()
	from, to := q.Get("from"), q.Get("to")
	s, err := a.o.Hotel.PartyStatement(r.Context(), pathID(r, "id"), from, to)
	if err == nil && q.Get("format") == "pdf" {
		a.partyPDF(w, r, st, s)
		return
	}
	if err != nil || q.Get("format") != "csv" {
		a.ok(w, s, err)
		return
	}
	rows := [][]cell{{text(from), text(""), text("At the start"), text(""), text(""), text(""), text(""), naira(s.OpeningKobo)}}
	for _, x := range s.Rows {
		more, less := text(""), text("")
		if x.Kobo > 0 {
			more = naira(x.Kobo)
		} else {
			less = naira(-x.Kobo)
		}
		rows = append(rows, []cell{text(x.Date), text(x.Number), text(partyKinds[x.Kind]), text(x.Details), text(x.DueDate), more, less, naira(x.BalanceKobo)})
	}
	more, less := s.Sums()
	rows = append(rows, []cell{text(to), text(""), text("At the end"), text(""), text(""), naira(more), naira(less), naira(s.ClosingKobo)})
	file := regexp.MustCompile(`[^A-Za-z0-9 ._-]+`).ReplaceAllString("Statement "+s.Party.Name+" "+from+" to "+to, "")
	writeCSV(w, file+".csv", []string{"Date", "Number", "What", "Details", "Pay by", "Bills (₦)", "Payments and credits (₦)", "Balance (₦)"}, rows)
}

// ---- the front desk ----

// chargeCompanies is only what the desk needs to choose one.
func (a *API) chargeCompanies(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	p, err := a.o.Hotel.Parties(r.Context(), "company", r.URL.Query().Get("find"), 1, 50)
	type company struct {
		ID       int64  `json:"id"`
		Name     string `json:"name"`
		LeftKobo int64  `json:"left_kobo"` // what may still be charged
	}
	out := []company{}
	for _, x := range p.Items {
		if x.Active {
			out = append(out, company{x.ID, x.Name, max(0, x.LimitKobo-x.BalanceKobo)})
		}
	}
	a.ok(w, out, err)
}

func (a *API) chargeCompany(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Company   int64  `json:"company"`
		Kobo      int64  `json:"kobo"`
		Memo      string `json:"memo"`
		TheirRef  string `json:"their_ref"`
		RequestID string `json:"request_id"`
		Over      bool   `json:"over"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	f, d, err := a.o.Hotel.ChargeCompany(r.Context(), r.PathValue("ref"), req.Company, req.Kobo, req.Memo, req.TheirRef, req.RequestID,
		req.Over && st.Can(hotel.PermLedgerPost), actor(st))
	if err == nil {
		details := d.Party + ", ₦" + nairaPlain(d.Kobo) + ", to pay by " + mustDay(d.DueDate)
		if req.Over && d.Memo != "" {
			details += ". Over the limit: " + d.Memo
		}
		a.record(r, st, "company_charged", r.PathValue("ref"), details)
	}
	a.ok(w, f, err)
}

func mustDay(d string) string {
	t, err := time.Parse("2006-01-02", d)
	if err != nil {
		return d
	}
	return t.Format("2 Jan 2006")
}
