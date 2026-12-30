package staffapi

// Bank statements checked against the books (T200). A statement names the
// people who paid, so only those who write in the books see it, and the
// activity log keeps counts and totals, never a line of it.

import (
	"net/http"
	"strconv"

	"hms/internal/hotel"
)

func (a *API) bankRoutes(m *routeMux) {
	m.HandleFunc("GET /api/v1/accounts/bank", a.with(hotel.PermLedgerWrite, a.bankStatements))
	m.HandleFunc("GET /api/v1/accounts/bank/{id}", a.with(hotel.PermLedgerWrite, a.bankStatement))
	m.HandleFunc("POST /api/v1/accounts/bank/read", a.with(hotel.PermLedgerWrite, a.readBankFile))
	m.HandleFunc("POST /api/v1/accounts/bank", a.with(hotel.PermLedgerWrite, a.addBankStatement))
	m.HandleFunc("POST /api/v1/accounts/bank/{id}/match", a.with(hotel.PermLedgerWrite, a.matchBankLines))
	m.HandleFunc("POST /api/v1/accounts/bank/{id}/unmatch", a.with(hotel.PermLedgerWrite, a.unmatchBankLine))
	m.HandleFunc("POST /api/v1/accounts/bank/{id}/agree", a.with(hotel.PermLedgerPost, a.agreeBankStatement))
	m.HandleFunc("POST /api/v1/accounts/bank/{id}/undo", a.with(hotel.PermLedgerPost, a.undoBankStatement))
}

const bankFileMost = 5 << 20 // the file may be 2 MB, and a little more as JSON

func (a *API) bankStatements(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.BankStatements(r.Context())
	a.ok(w, list, err)
}

func (a *API) bankStatement(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	c, err := a.o.Hotel.BankStatement(r.Context(), pathID(r, "id"))
	a.ok(w, c, err)
}

func (a *API) readBankFile(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	var req struct {
		Text string `json:"text"`
	}
	if err := readJSONUpTo(w, r, &req, bankFileMost); err != nil {
		a.fail(w, err)
		return
	}
	f, err := hotel.ReadBankFile(req.Text)
	out := struct {
		hotel.BankFile
		Count int `json:"count"`
	}{f, len(f.Lines)}
	out.Lines = f.Lines[:min(len(f.Lines), 5)] // enough to see that it was understood
	a.ok(w, out, err)
}

func (a *API) addBankStatement(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Account     string `json:"account"`
		From        string `json:"from"`
		To          string `json:"to"` // not included
		OpeningKobo int64  `json:"opening_kobo"`
		ClosingKobo int64  `json:"closing_kobo"`
		FileName    string `json:"file_name"`
		Text        string `json:"text"`
	}
	if err := readJSONUpTo(w, r, &req, bankFileMost); err != nil {
		a.fail(w, err)
		return
	}
	c, err := a.o.Hotel.AddBankStatement(r.Context(), hotel.NewStatement{Account: req.Account, From: req.From, To: req.To,
		OpeningKobo: req.OpeningKobo, ClosingKobo: req.ClosingKobo, FileName: req.FileName, Text: req.Text}, actor(st))
	a.recordBank(r, st, "bank_added", c.BankStatement, strconv.Itoa(c.Lines)+" lines", err)
	a.ok(w, c, err)
}

func (a *API) recordBank(r *http.Request, st hotel.Staff, action string, s hotel.BankStatement, details string, err error) {
	if err == nil {
		a.record(r, st, action, s.Name, s.From+" to "+s.To+" (not included), closing ₦"+nairaPlain(s.ClosingKobo)+", "+details)
	}
}

func (a *API) matchBankLines(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Pairs []hotel.BankPair `json:"pairs"`
	}
	if err := readJSONUpTo(w, r, &req, 1<<20); err != nil {
		a.fail(w, err)
		return
	}
	c, err := a.o.Hotel.MatchBankLines(r.Context(), pathID(r, "id"), req.Pairs, actor(st))
	a.ok(w, c, err)
}

func (a *API) unmatchBankLine(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	var req struct {
		Line int64 `json:"line"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	c, err := a.o.Hotel.UnmatchBankLine(r.Context(), pathID(r, "id"), req.Line)
	a.ok(w, c, err)
}

func (a *API) agreeBankStatement(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	c, err := a.o.Hotel.AgreeBankStatement(r.Context(), pathID(r, "id"), actor(st))
	a.recordBank(r, st, "bank_agreed", c.BankStatement, "not at the bank yet ₦"+nairaPlain(c.WaitingKobo), err)
	a.ok(w, c, err)
}

func (a *API) undoBankStatement(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Reason string `json:"reason"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	s, err := a.o.Hotel.UndoBankStatement(r.Context(), pathID(r, "id"), req.Reason)
	a.recordBank(r, st, "bank_undone", s, req.Reason, err)
	a.ok(w, s, err)
}
