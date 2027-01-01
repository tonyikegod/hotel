package hotel

// Accounts of companies that pay later and suppliers who are paid later (T222).
//
// A guest's bill, or part of it, can be charged to a company. The money then
// owed by the guest is owed by the company: the income was already earned
// night by night and is not counted again. A supplier's bill counts as a cost
// on its date, though it is paid later.
//
// Entries are worked out from these records, like everything in the books:
//
//	company  charge    Dr companies owing      Cr guest accounts
//	         receipt   Dr bank, tax kept back  Cr companies owing
//	         credit    Dr discounts            Cr companies owing
//	         writeoff  Dr bad debts            Cr companies owing
//	supplier bill      Dr what it was for      Cr suppliers
//	         payment   Dr suppliers            Cr bank, tax to pay over
//	         credit    Dr suppliers            Cr what it was for
//
// "opening" is a debt from before these books began. It says whose part of
// the opening balances it is and makes no entry of its own.
//
// A supplier's bill for a running cost is also an expense, with "owed" as the
// way it was paid, so Expenses and Profit have it too.
//
// A payment settles the bills a person says it settles; the rest of it waits
// as money not yet put against anything. Nothing is guessed.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	keySuppliers = "std:suppliers"
	keyBadDebts  = "exp:bad debts"
	keyTaxHeld   = "std:whtcredit" // kept back by companies, for the hotel
	keyTaxOwed   = "std:wht"       // kept back from suppliers, to pay over
	paidLater    = "owed"          // the "method" of an expense a supplier waits for

	maxPartyKobo = 10_000_000_000_00 // ₦10 billion
)

// companyControls are the accounts a company's total can be in.
var companyControls = map[string]bool{"std:corporate": true, "std:government": true, "std:agents": true}

// Party is a company or a supplier with an account.
type Party struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"` // company | supplier
	Name      string `json:"name"`
	Phone     string `json:"phone"`
	Email     string `json:"email"`
	Address   string `json:"address"`
	TaxNo     string `json:"tax_no"`
	Control   string `json:"control"`
	TermsDays int    `json:"terms_days"`
	LimitKobo int64  `json:"limit_kobo"`
	Note      string `json:"note"`
	Active    bool   `json:"active"`

	// BalanceKobo is what they owe the hotel, or the hotel owes them. Below
	// zero they are ahead.
	BalanceKobo int64 `json:"balance_kobo"`
	OverdueKobo int64 `json:"overdue_kobo"`
	Waiting     int   `json:"waiting"` // records to approve
}

// PartyDoc is one record on such an account.
type PartyDoc struct {
	ID           int64  `json:"id"`
	PartyID      int64  `json:"party_id"`
	Number       string `json:"number"`
	Kind         string `json:"kind"`
	Status       string `json:"status"`
	Date         string `json:"date"`
	DueDate      string `json:"due_date"`
	Kobo         int64  `json:"kobo"`
	HeldKobo     int64  `json:"held_kobo"`
	Account      string `json:"account"`
	TheirRef     string `json:"their_ref"`
	Memo         string `json:"memo"`
	BookingRef   string `json:"booking_ref"`
	Disputed     string `json:"disputed"`
	CreatedBy    int64  `json:"created_by"`
	CreatedName  string `json:"created_name"`
	ApprovedName string `json:"approved_name"`
	EndReason    string `json:"end_reason"`
	EndName      string `json:"end_name"`
	CreatedAt    string `json:"created_at"`

	// SettledKobo: of a bill, how much is settled; of a payment, how much was
	// put against bills. Only approved payments count.
	SettledKobo int64 `json:"settled_kobo"`

	OrderID   int64  `json:"order_id"`   // the order a supplier's bill is for (purchases.go)
	MatchNote string `json:"match_note"` // how it differs from what came

	Party     string `json:"party,omitempty"`
	partyKind string
	expense   int64
	booking   int64
}

// bill says whether the record makes the account larger.
func (d PartyDoc) bill() bool { return d.Kind == "charge" || d.Kind == "bill" || d.Kind == "opening" }

// PartySettle is part of a payment put against one bill.
type PartySettle struct {
	ID   int64 `json:"id"`
	From int64 `json:"from"`
	To   int64 `json:"to"`
	Kobo int64 `json:"kobo"`
}

// ---- the accounts themselves ----

// What approved records add up to, and the part of bills past their day.
const partyBalance = `(SELECT COALESCE(SUM(CASE WHEN d.kind IN ('charge','bill','opening') THEN d.kobo ELSE -d.kobo END), 0)
	FROM party_docs d WHERE d.party_id = p.id AND d.status = 'approved')`

const settledOf = `(SELECT COALESCE(SUM(a.kobo), 0) FROM party_allocs a JOIN party_docs f ON f.id = a.from_doc
	WHERE a.to_doc = d.id AND a.undone = 0 AND f.status = 'approved')`

const partyCols = `SELECT p.id, p.kind, p.name, p.phone, p.email, p.address, p.tax_no, p.control, p.terms_days, p.limit_kobo, p.note, p.active,
	` + partyBalance + `, (SELECT COALESCE(SUM(d.kobo - ` + settledOf + `), 0) FROM party_docs d WHERE d.party_id = p.id AND d.status = 'approved'
		AND d.kind IN ('charge','bill','opening') AND d.due_date != '' AND d.due_date < ?1),
	(SELECT COUNT(*) FROM party_docs d WHERE d.party_id = p.id AND d.status = 'waiting')`

func scanParty(s interface{ Scan(...any) error }) (Party, error) {
	var p Party
	err := s.Scan(&p.ID, &p.Kind, &p.Name, &p.Phone, &p.Email, &p.Address, &p.TaxNo, &p.Control, &p.TermsDays, &p.LimitKobo, &p.Note, &p.Active,
		&p.BalanceKobo, &p.OverdueKobo, &p.Waiting)
	return p, err
}

func (h *Hotel) party(q queryer, id int64) (Party, error) {
	p, err := scanParty(q.QueryRow(partyCols+` FROM ledger_parties p WHERE p.id = ?2`, h.Today(), id))
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return p, err
}

// Parties lists the companies or the suppliers, those with something to look
// at first.
func (h *Hotel) Parties(ctx context.Context, kind, find string, page, size int) (Paged[Party], error) {
	return onePage(ctx, h.db, partyCols, `FROM ledger_parties p`, `p.kind = ?2 AND (?3 = '' OR instr(lower(p.name), lower(?3)) > 0) AND ?1 != ''`,
		`p.active DESC, 14 DESC, 13 DESC, p.name`, []any{h.Today(), kind, strings.TrimSpace(find)}, page, size,
		func(rows *sql.Rows) (Party, error) { return scanParty(rows) })
}

// SaveParty adds (ID 0) or changes an account. mayLimit says whether the
// person may decide how much a company may owe.
func (h *Hotel) SaveParty(ctx context.Context, p Party, mayLimit bool) (Party, error) {
	for _, s := range []*string{&p.Name, &p.Phone, &p.Email, &p.Address, &p.TaxNo, &p.Note} {
		*s = strings.Join(strings.Fields(*s), " ")
	}
	if p.Kind == "supplier" {
		p.Control, p.LimitKobo = keySuppliers, 0
	} else if p.Control == "" {
		p.Control = "std:corporate"
	}
	switch {
	case p.Kind != "company" && p.Kind != "supplier":
		return p, invalid("choose a company or a supplier")
	case p.Kind == "company" && !companyControls[p.Control]:
		return p, invalid("choose what kind of customer it is")
	case p.Name == "" || len(p.Name) > 100:
		return p, invalid("give the name, in up to 100 letters")
	case len(p.Phone) > 40 || len(p.Email) > 120 || len(p.Address) > 300 || len(p.TaxNo) > 40 || len(p.Note) > 500:
		return p, invalid("one of the details is too long")
	case p.TermsDays < 0 || p.TermsDays > 365:
		return p, invalid("days to pay are from 0 to 365")
	case p.LimitKobo < 0 || p.LimitKobo > maxPartyKobo:
		return p, invalid("that limit isn't possible; check the number")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		var other int64
		err := tx.QueryRow(`SELECT id FROM ledger_parties WHERE kind = ? AND lower(name) = lower(?) AND id != ?`, p.Kind, p.Name, p.ID).Scan(&other)
		if err == nil {
			return invalid("%s already has an account", p.Name)
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		now := h.now()
		if p.ID == 0 {
			if !mayLimit {
				p.LimitKobo = 0
			}
			res, err := tx.Exec(`INSERT INTO ledger_parties (kind, name, phone, email, address, tax_no, control, terms_days, limit_kobo, note, active, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?)`, p.Kind, p.Name, p.Phone, p.Email, p.Address, p.TaxNo, p.Control, p.TermsDays, p.LimitKobo, p.Note, ts(now), ts(now))
			if err != nil {
				return err
			}
			p.ID, _ = res.LastInsertId()
			return logChange(tx, now, "ledger_parties", p.ID)
		}
		old, err := h.party(tx, p.ID)
		if err != nil {
			return err
		}
		if old.Kind != p.Kind {
			return invalid("a company can't become a supplier: add another account")
		}
		if p.LimitKobo != old.LimitKobo && !mayLimit {
			return &Error{"not_allowed", "only someone who approves journals can change how much a company may owe"}
		}
		if p.Control != old.Control {
			var n int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM party_docs WHERE party_id = ?`, p.ID).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				return &Error{"bad_state", "the kind of customer can't change once something is on the account"}
			}
		}
		if !p.Active && old.Active && (old.BalanceKobo != 0 || old.Waiting > 0) {
			return &Error{"bad_state", "settle the account first: it isn't at zero, or something on it waits for approval"}
		}
		if _, err := tx.Exec(`UPDATE ledger_parties SET name = ?, phone = ?, email = ?, address = ?, tax_no = ?, control = ?, terms_days = ?, limit_kobo = ?,
			note = ?, active = ?, updated_at = ? WHERE id = ?`, p.Name, p.Phone, p.Email, p.Address, p.TaxNo, p.Control, p.TermsDays, p.LimitKobo, p.Note, p.Active, ts(now), p.ID); err != nil {
			return err
		}
		return logChange(tx, now, "ledger_parties", p.ID)
	})
	if err != nil {
		return p, err
	}
	return h.party(h.db, p.ID)
}

// ---- records ----

const docCols = `SELECT d.id, d.party_id, d.number, d.kind, d.status, d.date, d.due_date, d.kobo, d.held_kobo, d.account, d.their_ref, d.memo,
	COALESCE((SELECT ref FROM bookings WHERE id = d.booking_id), ''), d.disputed, d.created_by, d.created_name, d.approved_name, d.end_reason, d.end_name, d.created_at,
	CASE WHEN d.kind IN ('charge','bill','opening') THEN ` + settledOf + `
		ELSE (SELECT COALESCE(SUM(a.kobo), 0) FROM party_allocs a WHERE a.from_doc = d.id AND a.undone = 0) END,
	p.name, p.kind, d.expense_id, d.booking_id, d.order_id, d.match_note FROM party_docs d JOIN ledger_parties p ON p.id = d.party_id`

func scanDoc(s interface{ Scan(...any) error }) (PartyDoc, error) {
	var d PartyDoc
	err := s.Scan(&d.ID, &d.PartyID, &d.Number, &d.Kind, &d.Status, &d.Date, &d.DueDate, &d.Kobo, &d.HeldKobo, &d.Account, &d.TheirRef, &d.Memo,
		&d.BookingRef, &d.Disputed, &d.CreatedBy, &d.CreatedName, &d.ApprovedName, &d.EndReason, &d.EndName, &d.CreatedAt, &d.SettledKobo, &d.Party, &d.partyKind,
		&d.expense, &d.booking, &d.OrderID, &d.MatchNote)
	return d, err
}

func docsWhere(q queryer, where string, args ...any) ([]PartyDoc, error) {
	rows, err := q.Query(docCols+` WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PartyDoc{}
	for rows.Next() {
		d, err := scanDoc(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func loadDoc(q queryer, id int64) (PartyDoc, error) {
	list, err := docsWhere(q, `d.id = ?`, id)
	if err == nil && len(list) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return PartyDoc{}, err
	}
	return list[0], nil
}

// PartyDocs is one page of an account's records, newest first; id 0 lists
// what waits for approval on every account.
func (h *Hotel) PartyDocs(ctx context.Context, id int64, page, size int) (Paged[PartyDoc], error) {
	i := strings.LastIndex(docCols, " FROM party_docs d")
	return onePage(ctx, h.db, docCols[:i], docCols[i+1:], `(d.party_id = ?1 OR ?1 = 0 AND d.status = 'waiting')`, `d.date DESC, d.id DESC`, []any{id}, page, size,
		func(rows *sql.Rows) (PartyDoc, error) { return scanDoc(rows) })
}

// PartyAccount is a company's or supplier's page: who they are, the bills
// still open, and money not yet put against a bill.
type PartyAccount struct {
	Party
	Open   []PartyDoc    `json:"open"`   // approved bills not settled, oldest first
	Unused []PartyDoc    `json:"unused"` // approved payments and credits not used up
	Settle []PartySettle `json:"settle"` // what settled the open bills so far
}

// PartyAccount reads it.
func (h *Hotel) PartyAccount(ctx context.Context, id int64) (PartyAccount, error) {
	a := PartyAccount{Settle: []PartySettle{}}
	tx, err := h.reading(ctx)
	if err != nil {
		return a, err
	}
	defer tx.Rollback()
	if a.Party, err = h.party(tx, id); err != nil {
		return a, err
	}
	if a.Open, err = docsWhere(tx, `d.party_id = ? AND d.status = 'approved' AND d.kind IN ('charge','bill','opening') AND d.kobo > `+settledOf+`
		ORDER BY CASE d.due_date WHEN '' THEN d.date ELSE d.due_date END, d.id LIMIT 1000`, id); err != nil {
		return a, err
	}
	if a.Unused, err = docsWhere(tx, `d.party_id = ? AND d.status = 'approved' AND d.kind IN ('receipt','payment','credit') AND d.kobo >
		(SELECT COALESCE(SUM(a.kobo), 0) FROM party_allocs a WHERE a.from_doc = d.id AND a.undone = 0) ORDER BY d.date, d.id LIMIT 1000`, id); err != nil {
		return a, err
	}
	rows, err := tx.Query(`SELECT a.id, a.from_doc, a.to_doc, a.kobo FROM party_allocs a JOIN party_docs d ON d.id = a.from_doc
		WHERE d.party_id = ? AND a.undone = 0 ORDER BY a.id DESC LIMIT 1000`, id)
	if err != nil {
		return a, err
	}
	defer rows.Close()
	for rows.Next() {
		var s PartySettle
		if err := rows.Scan(&s.ID, &s.From, &s.To, &s.Kobo); err != nil {
			return a, err
		}
		a.Settle = append(a.Settle, s)
	}
	return a, rows.Err()
}

// NewPartyDoc is a record as it is written down.
type NewPartyDoc struct {
	PartyDoc
	Settle    []PartySettle `json:"settle"`     // To and Kobo: the bills it settles
	RequestID string        `json:"request_id"` // the same each time one tap is sent again
	Approve   bool          `json:"approve"`    // straight into the books, if the person may
}

var docsFor = map[string]string{"company": "charge opening receipt credit writeoff", "supplier": "bill opening payment credit"}

var docLetters = map[string]string{"charge": "CA", "bill": "SB", "opening": "OB", "receipt": "RC", "payment": "SP", "credit": "CN", "writeoff": "WO"}

// AddPartyDoc writes a record down. It counts once it is approved.
func (h *Hotel) AddPartyDoc(ctx context.Context, d NewPartyDoc, mayApprove bool, by Actor) (PartyDoc, error) {
	d.TheirRef, d.Memo = strings.TrimSpace(d.TheirRef), strings.TrimSpace(d.Memo)
	if d.Kind == "charge" {
		return PartyDoc{}, invalid("charge a guest's bill to a company from the bill")
	}
	if len(d.TheirRef) > 80 || len(d.Memo) > 200 || len(d.RequestID) > 64 || len(d.Settle) > 200 {
		return PartyDoc{}, invalid("the reference or the details are too long")
	}
	var id int64
	err := h.write(ctx, func(tx *sql.Tx) error {
		if same, err := repeatedDoc(tx, d.RequestID, d.PartyID, d.Kind, d.Kobo); err != nil || same != 0 {
			id = same
			return err
		}
		p, err := h.party(tx, d.PartyID)
		if err != nil {
			return err
		}
		if err := h.checkDoc(tx, p, &d); err != nil {
			return err
		}
		if d.Kind == "bill" && d.TheirRef != "" {
			var had string
			err := tx.QueryRow(`SELECT number FROM party_docs WHERE party_id = ? AND kind = 'bill' AND lower(their_ref) = lower(?) AND status IN ('waiting','approved')`,
				p.ID, d.TheirRef).Scan(&had)
			if err == nil {
				return &Error{"already_there", fmt.Sprintf("%s's bill %s was already entered, as %s", p.Name, d.TheirRef, had)}
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if d.MatchNote, err = h.matchOrder(tx, &d); err != nil {
			return err
		}
		if id, err = h.putDoc(tx, d.PartyDoc, d.RequestID, by); err != nil {
			return err
		}
		if err := h.settle(tx, id, d.Settle, by); err != nil {
			return err
		}
		if d.Approve && mayApprove {
			return h.approveDoc(tx, id, by)
		}
		return nil
	})
	if err != nil {
		return PartyDoc{}, err
	}
	return loadDoc(h.db, id)
}

// repeatedDoc finds the record an earlier copy of the same request made.
func repeatedDoc(tx *sql.Tx, request string, party int64, kind string, kobo int64) (int64, error) {
	if request == "" {
		return 0, nil
	}
	var id int64
	var same bool
	err := tx.QueryRow(`SELECT id, party_id = ? AND kind = ? AND kobo = ? FROM party_docs WHERE request_id = ?`, party, kind, kobo, request).Scan(&id, &same)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err == nil && !same {
		err = &Error{"conflict", "that request was used for something else. Look at the account, then try again"}
	}
	return id, err
}

// checkDoc makes sure a record can be written, and fills in what follows.
func (h *Hotel) checkDoc(tx *sql.Tx, p Party, d *NewPartyDoc) error {
	day, err := time.Parse(dateLayout, d.Date)
	switch {
	case !slices.Contains(strings.Fields(docsFor[p.Kind]), d.Kind):
		return invalid("that can't be recorded on this account")
	case !p.Active:
		return &Error{"bad_state", p.Name + "'s account is switched off"}
	case err != nil || day.Year() < 2000:
		return invalid("give it a date")
	case d.Date > h.Today():
		return invalid("it can't be dated in the future")
	case d.Kobo <= 0:
		return invalid("the amount must be more than zero")
	case d.Kobo > maxPartyKobo:
		return invalid("that amount is too large; check the number")
	case d.HeldKobo < 0 || d.HeldKobo >= d.Kobo:
		return invalid("the tax kept back must be less than the whole amount")
	case d.HeldKobo > 0 && d.Kind != "receipt" && d.Kind != "payment":
		return invalid("tax is kept back only from a payment")
	case d.Memo == "" && d.Kind != "bill" && d.Kind != "receipt" && d.Kind != "payment":
		return invalid("say what it is for")
	}
	accounts, err := chart(tx)
	if err != nil {
		return err
	}
	var acc LedgerAccount
	for _, a := range accounts {
		if a.Key == d.Account && a.Active {
			acc = a
		}
	}
	switch d.Kind {
	case "receipt", "payment":
		if acc.Type != AccMoney && !clearing[acc.Key] {
			return invalid("choose the cash or bank account the money went through")
		}
	case "bill", "credit":
		if p.Kind == "company" {
			d.Account = "discounts"
			break
		}
		switch acc.Type {
		case AccExpense, AccCost, AccFixed, AccAsset, AccOtherExpense:
		default:
			acc.Key = ""
		}
		if acc.Key == "" || acc.Key == "guests" || clearing[acc.Key] || companyControls[acc.Key] || strings.HasPrefix(acc.Key, "std:dep:") || acc.Key == "cashdiff" {
			return invalid("choose what the bill was for")
		}
	case "writeoff":
		d.Account = keyBadDebts
		if len(d.Settle) == 0 {
			return invalid("choose the bill that will never be paid")
		}
	default:
		d.Account = ""
	}
	if d.bill() {
		if d.DueDate == "" {
			d.DueDate = addDays(d.Date, p.TermsDays)
		}
		if _, err := time.Parse(dateLayout, d.DueDate); err != nil || d.DueDate < d.Date || d.DueDate > addDays(d.Date, 3650) {
			return invalid("the day to pay by must be on or after its date")
		}
	} else {
		d.DueDate = ""
	}
	if d.Kind == "opening" {
		return nil // it is inside the opening balances, whatever is closed since
	}
	return monthOpen(tx, d.Date)
}

func (h *Hotel) putDoc(tx *sql.Tx, d PartyDoc, request string, by Actor) (int64, error) {
	now, year := h.now(), d.Date[:4]
	start := docLetters[d.Kind] + "-" + year + "-"
	var n int64
	if err := tx.QueryRow(`SELECT COALESCE(MAX(CAST(substr(number, 9) AS INTEGER)), 0) FROM party_docs WHERE number LIKE ?`, start+"%").Scan(&n); err != nil {
		return 0, err
	}
	res, err := tx.Exec(`INSERT INTO party_docs (party_id, number, kind, status, date, due_date, kobo, held_kobo, account, their_ref, memo, booking_id,
		created_by, created_name, request_id, created_at, updated_at, order_id, match_note) VALUES (?, ?, ?, 'waiting', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.PartyID, fmt.Sprintf("%s%04d", start, n+1), d.Kind, d.Date, d.DueDate, d.Kobo, d.HeldKobo, d.Account, d.TheirRef, d.Memo, d.booking,
		by.ID, by.Name, request, ts(now), ts(now), d.OrderID, d.MatchNote)
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	return id, logChange(tx, now, "party_docs", id)
}

// settle puts a payment, credit or write-off against bills. Records still
// waiting for approval hold their part too, so one payment can't be promised
// twice.
func (h *Hotel) settle(tx *sql.Tx, from int64, list []PartySettle, by Actor) error {
	if len(list) == 0 {
		return nil
	}
	f, err := loadDoc(tx, from)
	if err != nil {
		return err
	}
	if f.bill() || f.Status != "waiting" && f.Status != "approved" {
		return invalid("only a payment, credit or write-off can settle a bill")
	}
	left := f.Kobo - f.SettledKobo
	now := h.now()
	for _, s := range list {
		if s.Kobo <= 0 || s.Kobo > maxPartyKobo {
			return invalid("say how much of each bill it settles")
		}
		to, err := loadDoc(tx, s.To)
		if err != nil {
			return err
		}
		if to.PartyID != f.PartyID || !to.bill() || to.Status != "approved" {
			return invalid("choose bills on this account that were approved")
		}
		var taken int64
		if err := tx.QueryRow(`SELECT COALESCE(SUM(a.kobo), 0) FROM party_allocs a JOIN party_docs f ON f.id = a.from_doc
			WHERE a.to_doc = ? AND a.undone = 0 AND f.status IN ('waiting','approved')`, s.To).Scan(&taken); err != nil {
			return err
		}
		if s.Kobo > to.Kobo-taken {
			return &Error{"too_much", fmt.Sprintf("only %s of %s is still open", nairaText(to.Kobo-taken), to.Number)}
		}
		if s.Kobo > left {
			return &Error{"too_much", fmt.Sprintf("%s has only %s left to put against bills", f.Number, nairaText(left))}
		}
		left -= s.Kobo
		res, err := tx.Exec(`INSERT INTO party_allocs (from_doc, to_doc, kobo, made_name, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
			from, s.To, s.Kobo, by.Name, ts(now), ts(now))
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		if err := logChange(tx, now, "party_allocs", id); err != nil {
			return err
		}
	}
	if f.Kind == "writeoff" && left != 0 {
		return invalid("a write-off must be the exact amount of the bills it closes")
	}
	return nil
}

// SettleParty puts money already on an account against its bills.
func (h *Hotel) SettleParty(ctx context.Context, from int64, list []PartySettle, by Actor) (PartyAccount, error) {
	var party int64
	err := h.write(ctx, func(tx *sql.Tx) error {
		d, err := loadDoc(tx, from)
		if err != nil {
			return err
		}
		if party = d.PartyID; len(list) == 0 {
			return invalid("choose the bills it settles")
		}
		return h.settle(tx, from, list, by)
	})
	if err != nil {
		return PartyAccount{}, err
	}
	return h.PartyAccount(ctx, party)
}

// UnsettleParty takes one settlement back; the money and the bill are open
// again. The books don't change: both are on the same account.
func (h *Hotel) UnsettleParty(ctx context.Context, id int64) (PartyAccount, error) {
	var party int64
	err := h.write(ctx, func(tx *sql.Tx) error {
		var kind string
		err := tx.QueryRow(`SELECT d.party_id, d.kind FROM party_allocs a JOIN party_docs d ON d.id = a.from_doc WHERE a.id = ? AND a.undone = 0`, id).Scan(&party, &kind)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if kind == "writeoff" {
			return &Error{"bad_state", "undo the write-off itself instead"}
		}
		return h.undoSettle(tx, `id = ?`, id)
	})
	if err != nil {
		return PartyAccount{}, err
	}
	return h.PartyAccount(ctx, party)
}

func (h *Hotel) undoSettle(tx *sql.Tx, where string, args ...any) error {
	ids, err := idsOf(tx, `SELECT id FROM party_allocs WHERE undone = 0 AND (`+where+`)`, args...)
	if err != nil {
		return err
	}
	now := h.now()
	for _, id := range ids {
		if _, err := tx.Exec(`UPDATE party_allocs SET undone = 1, updated_at = ? WHERE id = ?`, ts(now), id); err != nil {
			return err
		}
		if err := logChange(tx, now, "party_allocs", id); err != nil {
			return err
		}
	}
	return nil
}

// ApprovePartyDoc puts a record in the books.
func (h *Hotel) ApprovePartyDoc(ctx context.Context, id int64, by Actor) (PartyDoc, error) {
	if err := h.write(ctx, func(tx *sql.Tx) error { return h.approveDoc(tx, id, by) }); err != nil {
		return PartyDoc{}, err
	}
	return loadDoc(h.db, id)
}

func (h *Hotel) approveDoc(tx *sql.Tx, id int64, by Actor) error {
	d, err := loadDoc(tx, id)
	if err != nil {
		return err
	}
	if d.Status != "waiting" {
		return &Error{"bad_state", d.Number + " is already " + d.Status}
	}
	set, err := ledgerSettings(tx)
	if err != nil {
		return err
	}
	if set.TwoPeople && d.CreatedBy == by.ID && d.Kind != "charge" {
		return &Error{"not_allowed", "somebody else has to approve what you wrote"}
	}
	if d.Kind != "opening" {
		if err := monthOpen(tx, d.Date); err != nil {
			return err
		}
	}
	now := h.now()
	if d.Kind == "bill" && strings.HasPrefix(d.Account, "exp:") {
		// A running cost is an expense from its date on, paid later.
		name, memo := "", strings.TrimPrefix(d.Memo+", "+d.Party, ", ")
		accounts, err := chart(tx)
		if err != nil {
			return err
		}
		for _, a := range accounts {
			if a.Key == d.Account {
				name = a.Default
			}
		}
		if expenseKey(name) != d.Account { // the key is the name in small letters
			name = expenseCategory(strings.TrimPrefix(d.Account, "exp:"))
		}
		res, err := tx.Exec(`INSERT INTO expenses (date, category, description, amount_kobo, method, paid_by, receipt_ref, staff_id, staff_name, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, '', ?, ?, ?, ?, ?)`, d.Date, name, clipText(memo, 200), d.Kobo, paidLater, clipText(strings.TrimSpace(d.Number+" "+d.TheirRef), 80), d.CreatedBy, d.CreatedName, ts(now), ts(now))
		if err != nil {
			return err
		}
		d.expense, _ = res.LastInsertId()
		if err := logChange(tx, now, "expenses", d.expense); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE party_docs SET status = 'approved', expense_id = ?, approved_by = ?, approved_name = ?, approved_at = ?, updated_at = ? WHERE id = ?`,
		d.expense, by.ID, by.Name, ts(now), ts(now), id); err != nil {
		return err
	}
	return logChange(tx, now, "party_docs", id)
}

func clipText(s string, most int) string {
	for len(s) > most {
		r := []rune(s)
		s = string(r[:len(r)-1])
	}
	return s
}

// EndPartyDoc refuses a waiting record, or undoes an approved one, with a
// reason. What it settled, or what settled it, is open again.
func (h *Hotel) EndPartyDoc(ctx context.Context, id int64, reason string, by Actor) (PartyDoc, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 200 {
		return PartyDoc{}, invalid("give a short reason")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		d, err := loadDoc(tx, id)
		if err != nil {
			return err
		}
		status := "refused"
		switch d.Status {
		case "waiting":
		case "approved":
			status = "undone"
			if d.Kind != "opening" {
				if err := monthOpen(tx, d.Date); err != nil {
					return err
				}
			}
			var by string
			err := tx.QueryRow(`SELECT f.number FROM party_allocs a JOIN party_docs f ON f.id = a.from_doc
				WHERE a.to_doc = ? AND a.undone = 0 AND f.status IN ('waiting','approved') LIMIT 1`, id).Scan(&by)
			if err == nil {
				return &Error{"bad_state", fmt.Sprintf("%s settles %s. Take that back first", by, d.Number)}
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		default:
			return &Error{"bad_state", d.Number + " is already " + d.Status}
		}
		if err := h.undoSettle(tx, `from_doc = ?`, id); err != nil {
			return err
		}
		now := h.now()
		if d.expense != 0 {
			if _, err := tx.Exec(`UPDATE expenses SET voided = 1, void_reason = ?, updated_at = ? WHERE id = ?`, reason, ts(now), d.expense); err != nil {
				return err
			}
			if err := logChange(tx, now, "expenses", d.expense); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE party_docs SET status = ?, end_reason = ?, end_name = ?, updated_at = ? WHERE id = ?`, status, reason, by.Name, ts(now), id); err != nil {
			return err
		}
		return logChange(tx, now, "party_docs", id)
	})
	if err != nil {
		return PartyDoc{}, err
	}
	return loadDoc(h.db, id)
}

// DisputePartyDoc notes that they don't agree with a bill, or ("") that it is
// settled between them. Its amount stays owed; the reports show it apart.
func (h *Hotel) DisputePartyDoc(ctx context.Context, id int64, why string) (PartyDoc, error) {
	why = strings.TrimSpace(why)
	if len(why) > 200 {
		return PartyDoc{}, invalid("keep the reason under 200 letters")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		d, err := loadDoc(tx, id)
		if err != nil {
			return err
		}
		if !d.bill() || d.Status != "approved" {
			return invalid("only a bill in the books can be disputed")
		}
		now := h.now()
		if _, err := tx.Exec(`UPDATE party_docs SET disputed = ?, updated_at = ? WHERE id = ?`, why, ts(now), id); err != nil {
			return err
		}
		return logChange(tx, now, "party_docs", id)
	})
	if err != nil {
		return PartyDoc{}, err
	}
	return loadDoc(h.db, id)
}

// ---- a guest's bill, charged to a company ----

// ChargeCompany moves what a guest owes, or part of it, to a company's
// account. Past the company's limit it is refused, unless over is set by
// someone who may approve it, with the reason in memo.
func (h *Hotel) ChargeCompany(ctx context.Context, ref string, party, kobo int64, memo, theirRef, request string, over bool, by Actor) (Folio, PartyDoc, error) {
	memo, theirRef = strings.TrimSpace(memo), strings.TrimSpace(theirRef)
	if len(memo) > 200 || len(theirRef) > 80 || len(request) > 64 {
		return Folio{}, PartyDoc{}, invalid("the order number or the note is too long")
	}
	var id int64
	err := h.write(ctx, func(tx *sql.Tx) error {
		same, err := repeatedDoc(tx, request, party, "charge", kobo)
		if err != nil || same != 0 {
			id = same
			return err
		}
		p, err := h.party(tx, party)
		if err != nil {
			return err
		}
		if p.Kind != "company" || !p.Active {
			return invalid("choose a company with an account here")
		}
		b := PartyDoc{PartyID: party, Kind: "charge", Date: h.Today(), Kobo: kobo, TheirRef: theirRef, Memo: memo}
		var status string
		err = tx.QueryRow(`SELECT id, status FROM bookings WHERE ref = ?`, ref).Scan(&b.booking, &status)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if status != "checked_in" && status != "checked_out" {
			return &Error{"bad_state", "check the guest in first, then charge the company"}
		}
		f, err := folioTotals(tx, b.booking, status)
		if err != nil {
			return err
		}
		if kobo <= 0 || kobo > f.BalanceKobo {
			return &Error{"too_much", "charge between ₦1 and what is still to pay, " + nairaText(max(f.BalanceKobo, 0))}
		}
		if owes := p.BalanceKobo + kobo; owes > p.LimitKobo {
			if !over {
				return &Error{"over_limit", fmt.Sprintf("%s would owe %s, and may owe %s. Someone who approves journals can allow it", p.Name, nairaText(owes), nairaText(p.LimitKobo))}
			}
			if memo == "" {
				return invalid("say why the company may owe more than its limit")
			}
		}
		if err := h.dayOpen(tx, h.now()); err != nil {
			return err
		}
		if err := monthOpen(tx, b.Date); err != nil {
			return err
		}
		b.DueDate = addDays(b.Date, p.TermsDays)
		if id, err = h.putDoc(tx, b, request, by); err != nil {
			return err
		}
		return h.approveDoc(tx, id, by)
	})
	if err != nil {
		return Folio{}, PartyDoc{}, err
	}
	d, err := loadDoc(h.db, id)
	if err != nil {
		return Folio{}, d, err
	}
	f, err := h.Folio(ctx, ref)
	return f, d, err
}

// companyCharged is what companies took over of a booking's bill.
const companyCharged = `(SELECT COALESCE(SUM(d.kobo), 0) FROM party_docs d WHERE d.booking_id = ? AND d.booking_id != 0 AND d.kind = 'charge' AND d.status = 'approved')`

// CompanyCharge is one such part, for the bill.
type CompanyCharge struct {
	ID       int64  `json:"id"`
	Number   string `json:"number"`
	Company  string `json:"company"`
	Kobo     int64  `json:"kobo"`
	Date     string `json:"date"`
	TheirRef string `json:"their_ref"`
	By       string `json:"by"`
}

func companyCharges(q queryer, booking int64) ([]CompanyCharge, error) {
	list, err := docsWhere(q, `d.booking_id = ? AND d.kind = 'charge' AND d.status = 'approved' ORDER BY d.id`, booking)
	out := make([]CompanyCharge, 0, len(list))
	for _, d := range list {
		out = append(out, CompanyCharge{d.ID, d.Number, d.Party, d.Kobo, d.Date, d.TheirRef, d.CreatedName})
	}
	return out, err
}

// ---- the books ----

func (h *Hotel) partyEntries(q queryer, _ []taxRule, from, to, _, _ string) ([]JournalEntry, error) {
	return partyRows(q, `d.id, d.number, d.kind, d.date, d.kobo, d.held_kobo, d.account, d.their_ref, d.memo, p.kind, p.name, p.control, COALESCE(b.ref, '')`,
		`(SELECT * FROM party_docs WHERE `+postedDocs+`)`, `ORDER BY d.id`, from, to)
}

// partyTotals is partyEntries for adding up only: records that are alike on a
// day are one entry (books_totals.go).
func (h *Hotel) partyTotals(q queryer, _ []taxRule, from, to, _, _ string) ([]JournalEntry, error) {
	return partyRows(q, `MIN(d.id), '', d.kind, d.date, SUM(d.kobo), SUM(d.held_kobo), d.account, '', '', p.kind, '', p.control, COALESCE(b.ref, '')`,
		`(SELECT MIN(id) AS id, party_id, kind, date, SUM(kobo) AS kobo, SUM(held_kobo) AS held_kobo, account, booking_id
			FROM party_docs INDEXED BY party_docs_days WHERE `+postedDocs+` GROUP BY date, kind, account, party_id, booking_id)`,
		`GROUP BY d.date, d.kind, d.account, p.kind, p.control, b.ref ORDER BY 1`, from, to)
}

// postedDocs are the records the books take from here; the rest are entered
// elsewhere, as an expense or an opening balance.
const postedDocs = `status = 'approved' AND kind != 'opening' AND expense_id = 0 AND date >= ? AND date < ?`

func partyRows(q queryer, cols, docs, how, from, to string) ([]JournalEntry, error) {
	rows, err := q.Query(`SELECT `+cols+`
		FROM `+docs+` d JOIN ledger_parties p ON p.id = d.party_id LEFT JOIN bookings b ON b.id = d.booking_id `+how, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []JournalEntry
	for rows.Next() {
		var e JournalEntry
		var kind, account, theirs, memo, who, name, control, booking string
		var kobo, held int64
		if err := rows.Scan(&e.id, &e.Ref, &kind, &e.Date, &kobo, &held, &account, &theirs, &memo, &who, &name, &control, &booking); err != nil {
			return nil, err
		}
		e.Kind = who
		e.Memo = map[string]string{"charge": "Bill of " + booking + " charged to " + name, "receipt": "Payment from " + name, "payment": "Paid to " + name,
			"bill": "Bill from " + name, "writeoff": "Never to be paid by " + name}[kind]
		if kind == "credit" {
			e.Memo = "Credit note, " + name
		}
		for _, more := range []string{theirs, memo} {
			if more != "" {
				e.Memo += ", " + more
			}
		}
		switch {
		case kind == "charge":
			e.add(control, kobo, e.Memo)
			e.guest(-kobo, e.Memo, booking)
		case kind == "receipt":
			e.add(account, kobo-held, e.Memo)
			e.add(keyTaxHeld, held, "Withholding tax kept back, "+e.Memo)
			e.add(control, -kobo, e.Memo)
		case kind == "payment":
			e.add(control, kobo, e.Memo)
			e.add(account, held-kobo, e.Memo)
			e.add(keyTaxOwed, -held, "Withholding tax kept back, "+e.Memo)
		case kind == "bill":
			e.add(account, kobo, e.Memo)
			e.add(control, -kobo, e.Memo)
		case who == "supplier": // their credit
			e.add(control, kobo, e.Memo)
			e.add(account, -kobo, e.Memo)
		default: // the hotel's credit note, or a write-off
			e.add(account, kobo, e.Memo)
			e.add(control, -kobo, e.Memo)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// spentRows is every running cost with the day it counts: expenses, less what
// suppliers credited, and debts that will never be paid. Reports read this, so
// they agree with the books.
const spentRows = `(SELECT date, category, method, amount_kobo FROM expenses WHERE voided = 0
	UNION ALL SELECT date, upper(substr(account, 5, 1)) || substr(account, 6), '` + paidLater + `', CASE kind WHEN 'credit' THEN -kobo ELSE kobo END
	FROM party_docs WHERE status = 'approved' AND kind IN ('credit','writeoff') AND account LIKE 'exp:%')`

// companyMoney is what companies paid in, by the day it came and how, for the
// reports of money received. Tax they kept back is not money.
const companyMoney = `(SELECT date, CASE WHEN account IN ('cash','pos','transfer','paystack') THEN account ELSE 'other' END AS method, kobo - held_kobo AS kobo
	FROM party_docs WHERE status = 'approved' AND kind = 'receipt')`

// ---- who owes what ----

// PartyAge is one account's open bills, by how late they are.
type PartyAge struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Control  string `json:"control"`
	NotDue   int64  `json:"not_due"`
	Days30   int64  `json:"days_30"` // 1 to 30 days late
	Days60   int64  `json:"days_60"`
	Days90   int64  `json:"days_90"`
	Older    int64  `json:"older"`
	Disputed int64  `json:"disputed"` // not in the columns before
	Unused   int64  `json:"unused"`   // paid or credited, not yet put against a bill
	Total    int64  `json:"total"`
}

func (a *PartyAge) add(b PartyAge) {
	a.NotDue, a.Days30, a.Days60, a.Days90 = a.NotDue+b.NotDue, a.Days30+b.Days30, a.Days60+b.Days60, a.Days90+b.Days90
	a.Older, a.Disputed, a.Unused, a.Total = a.Older+b.Older, a.Disputed+b.Disputed, a.Unused+b.Unused, a.Total+b.Total
}

// ControlCheck compares accounts added up with the books.
type ControlCheck struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	PartyKobo int64  `json:"party_kobo"`
	BooksKobo int64  `json:"books_kobo"`
	OK        bool   `json:"ok"`
}

// PartyAges is the ageing report at the end of a day.
type PartyAges struct {
	Kind   string         `json:"kind"`
	AsOf   string         `json:"as_of"`
	Rows   []PartyAge     `json:"rows"`
	Total  PartyAge       `json:"total"`
	Checks []ControlCheck `json:"checks"`
}

// PartyAges works out how late every open bill was at the end of day asOf.
// Money counts from its own date, so an earlier day shows what stood then.
func (h *Hotel) PartyAges(ctx context.Context, kind, asOf string) (PartyAges, error) {
	r := PartyAges{Kind: kind, AsOf: asOf, Rows: []PartyAge{}, Checks: []ControlCheck{}}
	if docsFor[kind] == "" {
		return r, invalid("choose companies or suppliers")
	}
	if d, err := time.Parse(dateLayout, asOf); err != nil || asOf > h.Today() || d.Year() < 2000 {
		return r, invalid("choose a day up to today")
	}
	tx, err := h.reading(ctx)
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	// The database adds the columns up, so a few rows an account come back
	// however many bills there are. The records come from one index; what
	// settled them is taken off after.
	column := func(d string) string {
		return `CASE WHEN ` + d + `.kind NOT IN ('charge','bill','opening') THEN 5 WHEN ` + d + `.disputed != '' THEN 6
			WHEN ` + d + `.due_date = '' OR ` + d + `.due_date >= ?1 THEN 0 WHEN ` + d + `.due_date >= ?2 THEN 1 WHEN ` + d + `.due_date >= ?3 THEN 2 WHEN ` + d + `.due_date >= ?4 THEN 3 ELSE 4 END`
	}
	days := []any{asOf, addDays(asOf, -30), addDays(asOf, -60), addDays(asOf, -90)}
	owes := map[int64]*PartyAge{}
	put := func(party, column, kobo int64) {
		a := owes[party]
		if a == nil {
			a = &PartyAge{}
			owes[party] = a
		}
		*[]*int64{&a.NotDue, &a.Days30, &a.Days60, &a.Days90, &a.Older, &a.Unused, &a.Disputed}[column] += kobo
		if column == 5 {
			kobo = -kobo
		}
		a.Total += kobo
	}
	over := func(day string) string { // bills that were due before a day
		return `COALESCE(SUM(d.kobo) FILTER (WHERE d.due_date < ` + day + ` AND d.due_date != ''), 0)`
	}
	rows, err := tx.Query(`SELECT d.party_id, d.kind, d.disputed, SUM(d.kobo), `+over("?1")+`, `+over("?2")+`, `+over("?3")+`, `+over("?4")+`
		FROM party_docs d INDEXED BY party_docs_ages
		WHERE d.status = 'approved' AND d.date <= ?1 GROUP BY d.party_id, d.kind, d.disputed`, days...) // in the order of the index; the other kind of account is left out below
	if err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		var party, all, late, late30, late60, late90 int64
		var kind, disputed string
		if err := rows.Scan(&party, &kind, &disputed, &all, &late, &late30, &late60, &late90); err != nil {
			return r, err
		}
		switch {
		case !(PartyDoc{Kind: kind}).bill():
			put(party, 5, all)
		case disputed != "":
			put(party, 6, all)
		default:
			for i, kobo := range []int64{all - late, late - late30, late30 - late60, late60 - late90, late90} {
				put(party, int64(i), kobo)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return r, err
	}
	rows.Close()
	rows, err = tx.Query(`SELECT f.party_id, `+column("f")+`, t.party_id, `+column("t")+`, SUM(a.kobo)
		FROM party_allocs a CROSS JOIN party_docs f ON f.id = a.from_doc CROSS JOIN party_docs t ON t.id = a.to_doc
		WHERE a.undone = 0 AND f.status = 'approved' AND f.date <= ?1 AND t.status = 'approved' AND t.date <= ?1
		GROUP BY 1, 2, 3, 4`, days...)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		var from, fromColumn, to, toColumn, kobo int64
		if err := rows.Scan(&from, &fromColumn, &to, &toColumn, &kobo); err != nil {
			return r, err
		}
		put(from, fromColumn, -kobo)
		put(to, toColumn, -kobo)
	}
	if err := rows.Err(); err != nil {
		return r, err
	}
	rows.Close()
	rows, err = tx.Query(`SELECT id, name, control FROM ledger_parties WHERE kind = ? ORDER BY lower(name), id`, kind)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		var a PartyAge
		if err := rows.Scan(&a.ID, &a.Name, &a.Control); err != nil {
			return r, err
		}
		if o := owes[a.ID]; o != nil && *o != (PartyAge{}) {
			a.add(*o)
			r.Total.add(a)
			r.Rows = append(r.Rows, a)
		}
	}
	if err := rows.Err(); err != nil {
		return r, err
	}
	rows.Close()

	mark := addDays(asOf, 1)
	pos, err := h.positionsWith(tx, []string{mark}, "", mark, h.totals, nil)
	if err != nil {
		return r, err
	}
	accounts, err := chart(tx)
	if err != nil {
		return r, err
	}
	for _, a := range accounts {
		if kind == "company" && !companyControls[a.Key] || kind == "supplier" && a.Key != keySuppliers {
			continue
		}
		c := ControlCheck{Key: a.Key, Name: a.Name, BooksKobo: pos.at[mark].nets[a.Key]}
		if kind == "supplier" {
			c.BooksKobo = -c.BooksKobo
		}
		for _, x := range r.Rows {
			if x.Control == a.Key {
				c.PartyKobo += x.Total
			}
		}
		c.OK = c.PartyKobo == c.BooksKobo
		if c.PartyKobo != 0 || c.BooksKobo != 0 {
			r.Checks = append(r.Checks, c)
		}
	}
	return r, nil
}

// PartyRow is one line of an account's statement.
type PartyRow struct {
	Date        string `json:"date"`
	Number      string `json:"number"`
	Kind        string `json:"kind"`
	Details     string `json:"details"`
	DueDate     string `json:"due_date"`
	Kobo        int64  `json:"kobo"` // more than 0 makes the account larger
	BalanceKobo int64  `json:"balance_kobo"`
}

// PartyStatement is what to send a company, or to compare with a supplier's.
type PartyStatement struct {
	Party       Party      `json:"party"`
	From        string     `json:"from"`
	To          string     `json:"to"` // the last day, counted
	OpeningKobo int64      `json:"opening_kobo"`
	ClosingKobo int64      `json:"closing_kobo"`
	Rows        []PartyRow `json:"rows"`
}

// Sums are the bills and the payments and credits listed.
func (s PartyStatement) Sums() (more, less int64) {
	for _, r := range s.Rows {
		more, less = more+max(0, r.Kobo), less+max(0, -r.Kobo)
	}
	return more, less
}

// PartyStatement lists an account's approved records from one day to another.
func (h *Hotel) PartyStatement(ctx context.Context, id int64, from, to string) (PartyStatement, error) {
	s := PartyStatement{From: from, To: to, Rows: []PartyRow{}}
	a, err1 := time.Parse(dateLayout, from)
	b, err2 := time.Parse(dateLayout, to)
	if err1 != nil || err2 != nil || b.Before(a) || b.Sub(a) > 2*366*24*time.Hour {
		return s, invalid("choose dates up to two years apart")
	}
	tx, err := h.reading(ctx)
	if err != nil {
		return s, err
	}
	defer tx.Rollback()
	if s.Party, err = h.party(tx, id); err != nil {
		return s, err
	}
	if err := tx.QueryRow(`SELECT COALESCE(SUM(CASE WHEN kind IN ('charge','bill','opening') THEN kobo ELSE -kobo END), 0)
		FROM party_docs WHERE party_id = ? AND status = 'approved' AND date < ?`, id, from).Scan(&s.OpeningKobo); err != nil {
		return s, err
	}
	list, err := docsWhere(tx, `d.party_id = ? AND d.status = 'approved' AND d.date >= ? AND d.date <= ? ORDER BY d.date, d.id`, id, from, to)
	if err != nil {
		return s, err
	}
	s.ClosingKobo = s.OpeningKobo
	for _, d := range list {
		r := PartyRow{Date: d.Date, Number: d.Number, Kind: d.Kind, DueDate: d.DueDate, Kobo: d.Kobo}
		if !d.bill() {
			r.Kobo = -d.Kobo
		}
		var parts []string
		for _, p := range []string{d.BookingRef, d.TheirRef, d.Memo} {
			if p != "" {
				parts = append(parts, p)
			}
		}
		if d.HeldKobo > 0 {
			parts = append(parts, "of it "+nairaText(d.HeldKobo)+" withholding tax")
		}
		r.Details = strings.Join(parts, ", ")
		if r.Kobo > 0 && s.ClosingKobo > math.MaxInt64-r.Kobo {
			return s, errors.New("account " + strconv.FormatInt(id, 10) + " is too large")
		}
		s.ClosingKobo += r.Kobo
		r.BalanceKobo = s.ClosingKobo
		s.Rows = append(s.Rows, r)
	}
	return s, nil
}
