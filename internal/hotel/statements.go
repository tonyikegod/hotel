package hotel

// The hotel's financial statements (T164): profit and loss, balance sheet,
// cash flow, changes in the owner's money, and the trial balance with its
// opening and closing figures. All of them come from the one journal
// (books), read once, so they can't disagree with each other. What the
// figures leave out is said in Notes, never guessed.

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

// position is what every account stood at when a day began.
type position struct {
	nets   map[string]int64
	guests map[string]int64 // each booking's part of the guest accounts, leaving out noughts
}

func (p *position) add(l JournalLine) {
	if p.nets[l.Key] += l.Kobo; p.nets[l.Key] == 0 {
		delete(p.nets, l.Key)
	}
	if l.Key == "guests" && l.guest != "" {
		if p.guests[l.guest] += l.Kobo; p.guests[l.guest] == 0 {
			delete(p.guests, l.guest)
		}
	}
}

func copied(m map[string]int64) map[string]int64 {
	out := make(map[string]int64, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

type positions struct {
	start      string // the first day of the books; "" when there is nothing yet
	hasOpening bool
	at         map[string]position
}

// booksStart is the first day the books cover: the day of the opening
// balances, or else the first day with anything in it.
func (h *Hotel) booksStart(q queryer) (start string, hasOpening bool, err error) {
	if err = q.QueryRow(`SELECT COALESCE(MAX(date), '') FROM journals WHERE kind = 'opening' AND status = 'posted' AND reversal_of = 0 AND reversed_by = 0`).
		Scan(&start); err != nil || start != "" {
		return start, start != "", err
	}
	for _, x := range []struct {
		query string
		stamp bool
	}{
		{`SELECT COALESCE(MIN(check_in), '') FROM bookings WHERE status IN ('confirmed','checked_in','checked_out') OR cancel_fee_kobo > 0`, false},
		{`SELECT COALESCE(MIN(date), '') FROM expenses WHERE voided = 0`, false},
		{`SELECT COALESCE(MIN(date), '') FROM journals WHERE status = 'posted' AND kind != 'opening'`, false},
		{`SELECT COALESCE(MIN(date), '') FROM party_docs WHERE status = 'approved' AND kind != 'opening'`, false},
		{`SELECT COALESCE(MIN(created_at), '') FROM folio_lines`, true},
		{`SELECT COALESCE(MIN(closed_at), '') FROM orders WHERE status IN ('paid','charged')`, true},
		{`SELECT COALESCE(MIN(closed_at), '') FROM shifts WHERE closed_at != ''`, true},
	} {
		var d string
		if err := q.QueryRow(x.query).Scan(&d); err != nil {
			return "", false, err
		}
		if x.stamp {
			d = h.localDate(d)
		}
		if d != "" && (start == "" || d < start) {
			start = d
		}
	}
	if start > h.Today() { // only bookings still to come
		start = ""
	}
	return start, false, nil
}

// positions works out every account's balance at the start of each day in
// marks, in one pass. Closed months keep their balances, so the pass starts
// at the last one before since, or before the first mark no closed month
// answers. each, if given, sees every entry from since up to the last mark
// (and perhaps some before it); before the day detail, a day's sales come as
// one entry (totals), which is all that adding up needs.
func (h *Hotel) positions(q queryer, marks []string, since, detail string, each func(JournalEntry)) (positions, error) {
	return h.positionsWith(q, marks, since, detail, h.books, each)
}

type positionReader func(queryer, string, string) ([]JournalEntry, error)

func (h *Hotel) positionsWith(q queryer, marks []string, since, detail string, full positionReader, each func(JournalEntry)) (positions, error) {
	p := positions{at: map[string]position{}}
	var err error
	if p.start, p.hasOpening, err = h.booksStart(q); err != nil {
		return p, err
	}
	marks = slices.Clone(marks)
	sort.Strings(marks)
	now := position{map[string]int64{}, map[string]int64{}}
	if p.start == "" {
		for _, m := range marks {
			p.at[m] = now
		}
		return p, nil
	}
	marks = slices.Compact(marks)
	last := marks[len(marks)-1]
	if since == "" {
		since = last
	}
	for i := 0; i < len(marks); {
		done, err := closesWhere(q, `reopened = 0 AND to_date = ?`, marks[i])
		if err != nil {
			return p, err
		}
		if len(done) == 0 {
			since = min(since, marks[i])
			i++
			continue
		}
		p.at[marks[i]] = position{done[0].balances, done[0].guests}
		marks = slices.Delete(marks, i, i+1)
	}
	if len(marks) == 0 || marks[len(marks)-1] != last {
		marks = append(marks, last) // each has to see everything up to it
	}
	day := p.start
	closes, err := closesWhere(q, `reopened = 0 AND to_date <= ? ORDER BY to_date DESC LIMIT 1`, since)
	if err != nil {
		return p, err
	}
	if len(closes) > 0 {
		day, now = closes[0].To, position{copied(closes[0].balances), copied(closes[0].guests)}
	} else {
		// Before its first day the hotel has no balances, only an empty book.
		for len(marks) > 0 && marks[0] < p.start {
			p.at[marks[0]] = position{map[string]int64{}, map[string]int64{}}
			marks = marks[1:]
		}
		rows, err := q.Query(`SELECT l.account, l.kobo FROM journals j JOIN journal_lines l ON l.journal_id = j.id
			WHERE j.kind = 'opening' AND j.status = 'posted' AND j.reversal_of = 0 AND j.reversed_by = 0`)
		if err != nil {
			return p, err
		}
		defer rows.Close()
		for rows.Next() {
			var l JournalLine
			if err := rows.Scan(&l.Key, &l.Kobo); err != nil {
				return p, err
			}
			now.add(l)
		}
		if err := rows.Err(); err != nil {
			return p, err
		}
		rows.Close()
	}
	for _, m := range marks {
		for day < m {
			next := min(addDays(day, 92), m) // a quarter at a time keeps memory small
			read := full
			if day < detail {
				read, next = h.totals, min(next, detail)
			}
			list, err := read(q, day, next)
			if err != nil {
				return p, err
			}
			for _, e := range list {
				for _, l := range e.Lines {
					now.add(l)
				}
				if each != nil {
					each(e)
				}
			}
			day = next
		}
		p.at[m] = position{copied(now.nets), copied(now.guests)}
	}
	return p, nil
}

func typesOf(accounts []LedgerAccount) map[string]string {
	m := make(map[string]string, len(accounts))
	for _, a := range accounts {
		m[a.Key] = a.Type
	}
	return m
}

// StatementLine is one line of a statement, with the period before beside it.
type StatementLine struct {
	Key        string `json:"key"` // the account, or "" for a line that isn't one
	Code       string `json:"code"`
	Name       string `json:"name"`
	Kobo       int64  `json:"kobo"`
	BeforeKobo int64  `json:"before_kobo"`
}

// StatementPart is a group of lines and their total.
type StatementPart struct {
	Key        string          `json:"key"`
	Name       string          `json:"name"`
	Lines      []StatementLine `json:"lines"`
	Kobo       int64           `json:"kobo"`
	BeforeKobo int64           `json:"before_kobo"`
}

func (p *StatementPart) add(l StatementLine) {
	if l.Kobo != 0 || l.BeforeKobo != 0 {
		p.Lines = append(p.Lines, l)
		p.Kobo += l.Kobo
		p.BeforeKobo += l.BeforeKobo
	}
}

// Sum is a figure worked out from the parts, with the period before.
type Sum struct {
	Kobo       int64 `json:"kobo"`
	BeforeKobo int64 `json:"before_kobo"`
}

// TrialRow is one account in the full trial balance.
type TrialRow struct {
	Key         string `json:"key"`
	Code        string `json:"code"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	OpeningKobo int64  `json:"opening_kobo"`
	DebitKobo   int64  `json:"debit_kobo"`
	CreditKobo  int64  `json:"credit_kobo"`
	ClosingKobo int64  `json:"closing_kobo"`
}

// Statements are a period's financial statements.
type Statements struct {
	From       string `json:"from"`
	To         string `json:"to"` // not included
	Upto       string `json:"upto"`
	BeforeFrom string `json:"before_from"`
	BeforeTo   string `json:"before_to"` // not included
	Start      string `json:"start"`     // the first day of the books
	HasOpening bool   `json:"has_opening"`
	State      string `json:"state"` // closed | open | running (today is in it)

	// Profit and loss.
	Profit      []StatementPart `json:"profit"`
	Gross       Sum             `json:"gross"`
	Operating   Sum             `json:"operating"`
	BeforeTax   Sum             `json:"before_tax"`
	NetProfit   Sum             `json:"net_profit"`
	Income      Sum             `json:"income"`
	IncomeTax   Sum             `json:"income_tax"`
	MoneyInHand Sum             `json:"money_in_hand"`

	// Balance sheet at the end of the period; "before" is when it began.
	Balance     []StatementPart `json:"balance"`
	Assets      Sum             `json:"assets"`
	Liabilities Sum             `json:"liabilities"`
	Equity      Sum             `json:"equity"`
	Balanced    bool            `json:"balanced"`

	// Cash flow.
	Cash        []StatementPart `json:"cash"`
	CashOpening int64           `json:"cash_opening_kobo"`
	CashClosing int64           `json:"cash_closing_kobo"`

	// The owner's money, from the start of the period to its end.
	Owner []StatementLine `json:"owner"`

	Trial []TrialRow `json:"trial"`
	Notes []string   `json:"notes"`
}

// yearStart is the first day of the financial year date is in.
func yearStart(date string, month int) string {
	d := mustDate(date)
	y := d.Year()
	if int(d.Month()) < month {
		y--
	}
	return time.Date(y, time.Month(month), 1, 0, 0, 0, 0, time.UTC).Format(dateLayout)
}

// periodBefore is the period to compare [from, to) with: the same number of
// whole months before it, or of days.
func periodBefore(from, to string) (string, string) {
	a, b := mustDate(from), mustDate(to)
	if a.Day() == 1 && b.Day() == 1 {
		months := (b.Year()-a.Year())*12 + int(b.Month()) - int(a.Month())
		return a.AddDate(0, -months, 0).Format(dateLayout), from
	}
	return addDays(from, -daysBetween(from, to)), from
}

// Statements works out the financial statements for [from, to).
func (h *Hotel) Statements(ctx context.Context, from, to string) (Statements, error) {
	s := Statements{From: from, To: to, Notes: []string{}, Trial: []TrialRow{}, Owner: []StatementLine{}}
	if _, _, err := h.period(from, to); err != nil {
		return s, err
	}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return s, err
	}
	defer tx.Rollback()
	set, err := ledgerSettings(tx)
	if err != nil {
		return s, err
	}
	accounts, err := chart(tx)
	if err != nil {
		return s, err
	}
	types := typesOf(accounts)
	end := max(from, min(to, addDays(h.Today(), 1)))
	s.Upto = addDays(end, -1)
	s.BeforeFrom, s.BeforeTo = periodBefore(from, to)
	year := yearStart(max(from, s.Upto), set.YearMonth)
	yearThen := yearStart(addDays(from, -1), set.YearMonth) // the year the period before ended in
	marks := []string{s.BeforeFrom, from, end, yearThen}
	if year < end {
		marks = append(marks, year)
	}

	debits, credits := map[string]int64{}, map[string]int64{}
	earned, earnedBefore := map[string]int64{}, map[string]int64{}
	flow := newCashFlow(types)
	held := false
	p, err := h.positionsWith(tx, marks, s.BeforeFrom, from, h.statementEntries, func(e JournalEntry) {
		switch {
		case e.Date >= from:
			held = held || e.Kind == "held"
			for _, l := range e.Lines {
				if l.Kobo > 0 {
					debits[l.Key] += l.Kobo
				} else {
					credits[l.Key] -= l.Kobo
				}
				if earns(types[l.Key]) {
					earned[l.Key] -= l.Kobo
				}
			}
			flow.add(e)
		case e.Date >= s.BeforeFrom:
			for _, l := range e.Lines {
				if earns(types[l.Key]) {
					earnedBefore[l.Key] -= l.Kobo
				}
			}
		}
	})
	if err != nil {
		return s, err
	}
	s.Start, s.HasOpening = p.start, p.hasOpening
	closed, err := closedUpto(tx)
	if err != nil {
		return s, err
	}
	switch {
	case to <= closed:
		s.State = "closed"
	case to > h.Today():
		s.State = "running"
	default:
		s.State = "open"
	}
	opening, closing := p.at[from], p.at[end]
	if s.HasOpening && from <= p.start && end > p.start {
		// The opening balances were there before anything happened.
		first, err := h.positions(tx, []string{p.start}, "", p.start, nil)
		if err != nil {
			return s, err
		}
		opening = first.at[p.start]
	}

	// Profit and loss: income positive, costs positive, profit the difference.
	part := func(key, name, typ string, sign int64, skip string) StatementPart {
		out := StatementPart{Key: key, Name: name, Lines: []StatementLine{}}
		for _, a := range accounts {
			if a.Type == typ && a.Key != skip {
				out.add(StatementLine{a.Key, a.Code, a.Name, sign * earned[a.Key], sign * earnedBefore[a.Key]})
			}
		}
		return out
	}
	income := part("income", "Income", AccIncome, 1, "")
	cost := part("cost", "Cost of sales", AccCost, -1, "")
	expense := part("expense", "Running costs", AccExpense, -1, "")
	otherIn := part("other_income", "Other income", AccOtherIncome, 1, "")
	otherOut := part("other_expense", "Other costs", AccOtherExpense, -1, keyIncomeTax)
	s.Profit = []StatementPart{income, cost, expense, otherIn, otherOut}
	s.Income = Sum{income.Kobo, income.BeforeKobo}
	s.Gross = Sum{income.Kobo - cost.Kobo, income.BeforeKobo - cost.BeforeKobo}
	s.Operating = Sum{s.Gross.Kobo - expense.Kobo, s.Gross.BeforeKobo - expense.BeforeKobo}
	s.BeforeTax = Sum{s.Operating.Kobo + otherIn.Kobo - otherOut.Kobo, s.Operating.BeforeKobo + otherIn.BeforeKobo - otherOut.BeforeKobo}
	s.IncomeTax = Sum{-earned[keyIncomeTax], -earnedBefore[keyIncomeTax]}
	s.NetProfit = Sum{s.BeforeTax.Kobo - s.IncomeTax.Kobo, s.BeforeTax.BeforeKobo - s.IncomeTax.BeforeKobo}

	// Balance sheet. Profit isn't an account: it is worked out from the year
	// so far, and earlier years' joins the account for it.
	made := func(at position) (sum int64) {
		for k, v := range at.nets {
			if earns(types[k]) {
				sum -= v
			}
		}
		return sum
	}
	thisYear := func(at position, day, yearFrom string) (now, earlier int64) {
		now = made(at)
		if yearFrom < day && yearFrom > p.start {
			earlier = made(p.at[yearFrom])
		}
		return now - earlier, earlier
	}
	profitNow, earlierNow := thisYear(closing, end, year)
	profitThen, earlierThen := thisYear(opening, from, yearThen)
	owedNow, aheadNow := splitGuests(closing)
	owedThen, aheadThen := splitGuests(opening)
	bal := map[string]*StatementPart{}
	for _, x := range [][2]string{{"money", "Cash and bank"}, {"asset", "Owed to the hotel, stock and paid ahead"}, {"fixed", "Property and equipment"},
		{"liability", "To pay within a year"}, {"loan", "To pay later"}, {"equity", "Owner's money"}} {
		bal[x[0]] = &StatementPart{Key: x[0], Name: x[1], Lines: []StatementLine{}}
	}
	for _, a := range accounts {
		now, then := closing.nets[a.Key], opening.nets[a.Key]
		switch {
		case a.Key == "guests":
			bal["asset"].add(StatementLine{a.Key, a.Code, "Guests owe", owedNow, owedThen})
			bal["liability"].add(StatementLine{a.Key, a.Code, "Guests paid ahead", aheadNow, aheadThen})
		case a.Type == AccMoney || clearing[a.Key]:
			bal["money"].add(StatementLine{a.Key, a.Code, a.Name, now, then})
		case a.Type == AccAsset, a.Type == AccFixed:
			bal[a.Type].add(StatementLine{a.Key, a.Code, a.Name, now, then})
		case a.Type == AccLiability, a.Type == AccLoan:
			bal[a.Type].add(StatementLine{a.Key, a.Code, a.Name, -now, -then})
		case a.Key == keyRetained:
			bal["equity"].add(StatementLine{a.Key, a.Code, a.Name, earlierNow - now, earlierThen - then})
		case a.Type == AccEquity:
			bal["equity"].add(StatementLine{a.Key, a.Code, a.Name, -now, -then})
		}
	}
	bal["equity"].add(StatementLine{Name: "Profit this year so far", Kobo: profitNow, BeforeKobo: profitThen})
	for _, k := range []string{"money", "asset", "fixed", "liability", "loan", "equity"} {
		s.Balance = append(s.Balance, *bal[k])
	}
	total := func(keys ...string) (t Sum) {
		for _, k := range keys {
			t.Kobo += bal[k].Kobo
			t.BeforeKobo += bal[k].BeforeKobo
		}
		return t
	}
	s.Assets, s.Liabilities, s.Equity = total("money", "asset", "fixed"), total("liability", "loan"), total("equity")
	s.MoneyInHand = total("money")
	s.Balanced = s.Assets.Kobo == s.Liabilities.Kobo+s.Equity.Kobo && s.Assets.BeforeKobo == s.Liabilities.BeforeKobo+s.Equity.BeforeKobo
	if !s.Balanced { // each entry balances, so this can't happen: say so rather than show it
		return s, fmt.Errorf("balance sheet at %s: assets %d, liabilities and equity %d", s.Upto, s.Assets.Kobo, s.Liabilities.Kobo+s.Equity.Kobo)
	}

	s.CashOpening, s.CashClosing = s.MoneyInHand.BeforeKobo, s.MoneyInHand.Kobo
	s.Cash = flow.parts(accounts)
	var moved int64
	for _, c := range s.Cash {
		moved += c.Kobo
	}
	if from >= p.start && s.CashOpening+moved != s.CashClosing {
		return s, fmt.Errorf("cash flow for %s: %d and %d don't make %d", from, s.CashOpening, moved, s.CashClosing)
	}

	// The owner's money: what it was, the period's profit, what the owner
	// put in or took out, what it is.
	s.Owner = append(s.Owner, StatementLine{Name: "At the start", Kobo: s.Equity.BeforeKobo})
	s.Owner = append(s.Owner, StatementLine{Name: "Profit for the period", Kobo: s.NetProfit.Kobo})
	for _, a := range accounts {
		if v := opening.nets[a.Key] - closing.nets[a.Key]; a.Type == AccEquity && v != 0 {
			s.Owner = append(s.Owner, StatementLine{a.Key, a.Code, a.Name, v, 0})
		}
	}
	s.Owner = append(s.Owner, StatementLine{Name: "At the end", Kobo: s.Equity.Kobo})

	for _, a := range accounts {
		r := TrialRow{a.Key, a.Code, a.Name, a.Type, opening.nets[a.Key], debits[a.Key], credits[a.Key], closing.nets[a.Key]}
		if r.OpeningKobo != 0 || r.DebitKobo != 0 || r.CreditKobo != 0 || r.ClosingKobo != 0 {
			s.Trial = append(s.Trial, r)
		}
	}
	return s, h.statementNotes(tx, &s, accounts, held, closing)
}

// splitGuests is what guests owe and what they paid ahead, booking by
// booking. What isn't tied to a booking (an opening balance) goes where its
// sign says.
func splitGuests(p position) (owed, ahead int64) {
	rest := p.nets["guests"]
	for _, v := range p.guests {
		rest -= v
		if v > 0 {
			owed += v
		} else {
			ahead -= v
		}
	}
	if rest > 0 {
		return owed + rest, ahead
	}
	return owed, ahead - rest
}

// statementNotes says what the figures leave out.
func (h *Hotel) statementNotes(q queryer, s *Statements, accounts []LedgerAccount, held bool, closing position) error {
	note := func(format string, a ...any) { s.Notes = append(s.Notes, fmt.Sprintf(format, a...)) }
	if s.Start == "" {
		note("Nothing has been recorded yet.")
		return nil
	}
	if !s.HasOpening {
		note("No opening balances were entered. The balance sheet starts from nothing on %s, so cash, debts and equipment from before that day are missing.", plainDay(s.Start))
	} else if s.From < s.Start {
		note("The books start on %s, the day of the opening balances. Nothing before that day is counted here.", plainDay(s.Start))
	}
	var drafts int
	if err := q.QueryRow(`SELECT COUNT(*) FROM journals WHERE status IN ('draft','waiting') AND date < ?`, s.To).Scan(&drafts); err != nil {
		return err
	}
	if drafts == 1 {
		note("1 journal isn't posted yet, so it is not in these figures.")
	} else if drafts > 1 {
		note("%d journals aren't posted yet, so they are not in these figures.", drafts)
	}
	if held {
		note("Something changed in a closed month after it was closed. These figures are as they were closed.")
	}
	var below []string
	var equipment, stock bool
	for _, a := range accounts {
		v := closing.nets[a.Key]
		if a.Type == AccMoney && v < 0 {
			below = append(below, a.Name)
		}
		equipment = equipment || a.Type == AccFixed && v > 0
		stock = stock || strings.HasPrefix(a.Code, "13") && v != 0
	}
	if len(below) > 0 {
		note("%s is below zero. Money was probably moved into it without a journal, or its opening balance is missing.", strings.Join(below, " and "))
	}
	if !stock {
		note("Stock left in the store isn't valued. What was bought counts as spent when it is recorded as an expense.")
	}
	if equipment {
		used := false
		for _, l := range s.Profit[2].Lines {
			used = used || l.Key == "exp:depreciation" && l.Kobo != 0
		}
		if !used {
			note("There is equipment in the books, but no depreciation in this period.")
		}
	}
	return nil
}

// ---- cash flow ----

// cashFlow sorts what moved cash by why it moved. Money moved between the
// hotel's own cash and bank accounts cancels itself out.
type cashFlow struct {
	types map[string]string
	sums  map[string]int64 // by the account on the other side
}

func newCashFlow(types map[string]string) *cashFlow {
	return &cashFlow{types, map[string]int64{}}
}

func (c *cashFlow) isCash(key string) bool { return c.types[key] == AccMoney || clearing[key] }

func (c *cashFlow) add(e JournalEntry) {
	touched := false
	for _, l := range e.Lines {
		touched = touched || c.isCash(l.Key)
	}
	if !touched {
		return
	}
	for _, l := range e.Lines { // the entry balances, so the other lines are the cash, turned round
		if !c.isCash(l.Key) {
			c.sums[l.Key] -= l.Kobo
		}
	}
}

func (c *cashFlow) parts(accounts []LedgerAccount) []StatementPart {
	run := StatementPart{Key: "running", Name: "Running the hotel", Lines: []StatementLine{}}
	buy := StatementPart{Key: "investing", Name: "Property and equipment", Lines: []StatementLine{}}
	fund := StatementPart{Key: "financing", Name: "Owner and loans", Lines: []StatementLine{}}
	for _, a := range accounts {
		l := StatementLine{a.Key, a.Code, a.Name, c.sums[a.Key], 0}
		switch {
		case a.Key == "guests":
			l.Name = "Guests' payments, less refunds"
			run.add(l)
		case a.Type == AccFixed:
			buy.add(l)
		case a.Type == AccEquity, a.Type == AccLoan, a.Key == "std:shortloan", a.Key == "std:overdraft":
			fund.add(l)
		default:
			run.add(l)
		}
	}
	return []StatementPart{run, buy, fund}
}

// ---- the general ledger ----

// LedgerRow is one line in an account's page.
type LedgerRow struct {
	Date        string   `json:"date"`
	No          string   `json:"no"`
	Kind        string   `json:"kind"`
	Ref         string   `json:"ref"`
	Memo        string   `json:"memo"`
	Against     []string `json:"against"` // the accounts on the other side
	Kobo        int64    `json:"kobo"`
	BalanceKobo int64    `json:"balance_kobo"`
	JournalID   int64    `json:"journal_id,omitempty"` // the written journal it came from
}

// LedgerPage is an account's entries with a running balance.
type LedgerPage struct {
	Account     LedgerAccount    `json:"account"`
	From        string           `json:"from"`
	To          string           `json:"to"`
	OpeningKobo int64            `json:"opening_kobo"`
	DebitKobo   int64            `json:"debit_kobo"`
	CreditKobo  int64            `json:"credit_kobo"`
	ClosingKobo int64            `json:"closing_kobo"`
	Rows        Paged[LedgerRow] `json:"rows"`
}

// Ledger is one account's page of the general ledger for [from, to), oldest
// first. find keeps lines with those words in the details or reference; the
// balances stay those of the whole account.
func (h *Hotel) Ledger(ctx context.Context, key, from, to, find string, page, size int) (LedgerPage, error) {
	out := LedgerPage{From: from, To: to, Rows: Paged[LedgerRow]{Items: []LedgerRow{}}}
	rows, err := h.ledgerRows(ctx, &out, key, from, to, find)
	if err != nil {
		return out, err
	}
	out.Rows.Total = len(rows)
	var offset int
	out.Rows.Page, out.Rows.Size, offset = pageBounds(page, size, len(rows))
	out.Rows.Items = append(out.Rows.Items, rows[min(offset, len(rows)):min(offset+out.Rows.Size, len(rows))]...)
	return out, nil
}

// LedgerAll is every line of Ledger, for a download.
func (h *Hotel) LedgerAll(ctx context.Context, key, from, to, find string) (LedgerPage, []LedgerRow, error) {
	out := LedgerPage{From: from, To: to}
	rows, err := h.ledgerRows(ctx, &out, key, from, to, find)
	return out, rows, err
}

func (h *Hotel) ledgerRows(ctx context.Context, out *LedgerPage, key, from, to, find string) ([]LedgerRow, error) {
	if _, _, err := h.period(from, to); err != nil {
		return nil, err
	}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	accounts, err := chart(tx)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	found := false
	for _, a := range accounts {
		names[a.Key] = a.Name
		if a.Key == key {
			out.Account, found = a, true
		}
	}
	if !found {
		return nil, ErrNotFound
	}
	find = strings.ToLower(strings.TrimSpace(find))
	rows := []LedgerRow{}
	end := max(from, min(to, addDays(h.Today(), 1)))
	var running int64
	p, err := h.positions(tx, []string{from, end}, from, from, func(e JournalEntry) {
		if e.Date < from {
			return
		}
		for _, l := range e.Lines {
			if l.Key != key {
				continue
			}
			if l.Kobo > 0 {
				out.DebitKobo += l.Kobo
			} else {
				out.CreditKobo -= l.Kobo
			}
			running += l.Kobo
			if find != "" && !strings.Contains(strings.ToLower(e.Ref+" "+e.No+" "+l.Memo), find) {
				continue
			}
			r := LedgerRow{Date: e.Date, No: e.No, Kind: e.Kind, Ref: e.Ref, Memo: l.Memo, Kobo: l.Kobo, BalanceKobo: running, Against: []string{}}
			if e.Kind == "journal" {
				r.JournalID = e.id
			}
			for _, o := range e.Lines {
				if n := names[o.Key]; (o.Kobo > 0) != (l.Kobo > 0) {
					if !slices.Contains(r.Against, n) {
						r.Against = append(r.Against, n)
					}
				}
			}
			rows = append(rows, r)
		}
	})
	if err != nil {
		return nil, err
	}
	out.ClosingKobo = p.at[end].nets[key]
	out.OpeningKobo = out.ClosingKobo - running // the opening balances' own day included
	for i := range rows {
		rows[i].BalanceKobo += out.OpeningKobo
	}
	return rows, nil
}
