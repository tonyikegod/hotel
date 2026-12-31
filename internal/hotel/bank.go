package hotel

// Bank statements checked against the books (T200).
//
// A statement comes in from a file, each of its lines is matched with what
// the books say about the same account, and it is agreed once every line is
// matched and nothing is unexplained. It never posts anything: a bank charge
// the books don't have is written as a journal like any other, and then
// matched. An agreed statement is kept as it was; it can only be undone,
// with a reason, last one first.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// BankStatement is a bank's statement for one account and period.
type BankStatement struct {
	ID          int64  `json:"id"`
	Account     string `json:"account"`
	Name        string `json:"name"`
	From        string `json:"from"`
	To          string `json:"to"` // not included
	OpeningKobo int64  `json:"opening_kobo"`
	ClosingKobo int64  `json:"closing_kobo"`
	FileName    string `json:"file_name"`
	Status      string `json:"status"` // open | agreed | undone
	BooksKobo   int64  `json:"books_kobo"`
	WaitingKobo int64  `json:"waiting_kobo"`
	UndoReason  string `json:"undo_reason,omitempty"`
	CreatedName string `json:"created_name"`
	AgreedName  string `json:"agreed_name,omitempty"`
	AgreedAt    string `json:"agreed_at,omitempty"`
	CreatedAt   string `json:"created_at"`
	Lines       int    `json:"lines"`

	digest string
}

// BankEntry is an entry in the books on the account being checked.
type BankEntry struct {
	Source string `json:"source"` // payment:12
	Date   string `json:"date"`
	Kind   string `json:"kind"`
	Ref    string `json:"ref"`
	Memo   string `json:"memo"`
	Kobo   int64  `json:"kobo"`
	Left   int64  `json:"left_kobo"` // not matched yet
	// Early entries are from before the first statement: taken to have
	// reached the bank before it began, unless one of its lines says not.
	Early bool `json:"early,omitempty"`
}

// BankMatch joins a line with an entry in the books, for all or part of it.
type BankMatch struct {
	ID     int64  `json:"id"`
	Source string `json:"source"`
	Kobo   int64  `json:"kobo"`
	By     string `json:"by"`
	Date   string `json:"date"`
	Memo   string `json:"memo"`
	Gone   bool   `json:"gone"` // the books no longer hold that much of the entry
}

// CheckedLine is a statement line and what it was matched with.
type CheckedLine struct {
	BankLine
	Left    int64       `json:"left_kobo"`
	Matches []BankMatch `json:"matches"`
	// Offer is the one entry that fits: Sure when it carries the line's own
	// reference, otherwise only the amount and the days agree.
	Offer string `json:"offer,omitempty"`
	Sure  bool   `json:"sure,omitempty"`
	// Several entries fit and nothing says which: a person has to look.
	Several int `json:"several,omitempty"`
}

// BankCheck is a statement being checked.
type BankCheck struct {
	BankStatement
	Rows     []CheckedLine `json:"rows"`
	Entries  []BankEntry   `json:"entries"`   // in the books, not at the bank yet
	OpenRows int           `json:"open_rows"` // lines not matched in full
	Gone     int           `json:"gone"`
	// The books' balance when the period ended, what of it the bank doesn't
	// have yet, and what neither explains.
	BooksNow        int64  `json:"books_now_kobo"`
	WaitingNow      int64  `json:"waiting_now_kobo"`
	UnexplainedKobo int64  `json:"unexplained_kobo"`
	CanAgree        bool   `json:"can_agree"`
	Why             string `json:"why,omitempty"` // why it can't be agreed yet
}

const statementCols = `id, account, from_date, to_date, opening_kobo, closing_kobo, digest, file_name, status, books_kobo, waiting_kobo,
	undo_reason, created_name, agreed_name, agreed_at, created_at, (SELECT COUNT(*) FROM bank_lines l WHERE l.statement_id = bank_statements.id)`

func statementsWhere(q queryer, where string, args ...any) ([]BankStatement, error) {
	accounts, err := chart(q)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(`SELECT `+statementCols+` FROM bank_statements WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BankStatement{}
	for rows.Next() {
		var s BankStatement
		if err := rows.Scan(&s.ID, &s.Account, &s.From, &s.To, &s.OpeningKobo, &s.ClosingKobo, &s.digest, &s.FileName, &s.Status, &s.BooksKobo,
			&s.WaitingKobo, &s.UndoReason, &s.CreatedName, &s.AgreedName, &s.AgreedAt, &s.CreatedAt, &s.Lines); err != nil {
			return nil, err
		}
		s.Name = byKeyName(accounts, s.Account)
		out = append(out, s)
	}
	return out, rows.Err()
}

func oneStatement(q queryer, id int64) (BankStatement, error) {
	list, err := statementsWhere(q, `id = ?`, id)
	if err != nil {
		return BankStatement{}, err
	}
	if len(list) == 0 {
		return BankStatement{}, ErrNotFound
	}
	return list[0], nil
}

// BankStatements lists the statements of every account, newest first.
func (h *Hotel) BankStatements(ctx context.Context) ([]BankStatement, error) {
	return statementsWhere(h.db, `1 = 1 ORDER BY from_date DESC, id DESC LIMIT 200`)
}

// NewStatement is a statement about to be saved.
type NewStatement struct {
	Account     string
	From, To    string // To is not included
	OpeningKobo int64
	ClosingKobo int64
	FileName    string
	Text        string
}

// AddBankStatement reads a statement and keeps it, when it adds up.
func (h *Hotel) AddBankStatement(ctx context.Context, n NewStatement, by Actor) (BankCheck, error) {
	file, err := ReadBankFile(n.Text)
	if err != nil {
		return BankCheck{}, err
	}
	if _, _, err := h.period(n.From, n.To); err != nil {
		return BankCheck{}, err
	}
	switch {
	case file.Bad > 0:
		return BankCheck{}, invalid("%d rows of the file couldn't be read: %s", file.Bad, file.Errors[0].Problem)
	case n.To > addDays(h.Today(), 1):
		return BankCheck{}, invalid("a statement can't end after today")
	case file.From < n.From || file.Upto >= n.To:
		return BankCheck{}, invalid("the file has movements from %s to %s, outside the dates you gave", plainDay(file.From), plainDay(file.Upto))
	case n.OpeningKobo < -maxLineKobo || n.OpeningKobo > maxLineKobo || n.ClosingKobo < -maxLineKobo || n.ClosingKobo > maxLineKobo:
		return BankCheck{}, invalid("a balance is too large; check the number")
	case file.Balances && (file.OpeningKobo != n.OpeningKobo || file.ClosingKobo != n.ClosingKobo):
		return BankCheck{}, invalid("the opening or closing balance differs from the bank file")
	case n.OpeningKobo+file.InKobo-file.OutKobo != n.ClosingKobo:
		return BankCheck{}, invalid("it doesn't add up: ₦%s and the movements make ₦%s, not ₦%s. Check the two balances, or a page may be missing",
			plainKobo(n.OpeningKobo), plainKobo(n.OpeningKobo+file.InKobo-file.OutKobo), plainKobo(n.ClosingKobo))
	}
	var id int64
	err = h.write(ctx, func(tx *sql.Tx) error {
		accounts, err := chart(tx)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(accounts, func(a LedgerAccount) bool { return a.Key == n.Account })
		if i < 0 || !isBank(accounts[i]) {
			return invalid("choose the bank account the statement is for")
		}
		others, err := statementsWhere(tx, `account = ? AND status != 'undone' ORDER BY from_date`, n.Account)
		if err != nil {
			return err
		}
		for _, o := range others {
			switch {
			case o.digest == file.digest:
				return &Error{"conflict", "this file is here already, for " + plainDay(o.From) + " to " + plainDay(addDays(o.To, -1))}
			case o.From < n.To && n.From < o.To:
				return &Error{"conflict", "these dates overlap the statement for " + plainDay(o.From) + " to " + plainDay(addDays(o.To, -1))}
			case o.From >= n.To:
				return &Error{"conflict", "a later statement is here already. Undo that one first, then add them in order"}
			}
		}
		if len(others) > 0 {
			last := others[len(others)-1]
			if last.Status == "open" {
				return &Error{"conflict", "finish the statement for " + plainDay(last.From) + " to " + plainDay(addDays(last.To, -1)) + " first"}
			}
			if last.To != n.From {
				return &Error{"conflict", "the last statement ended on " + plainDay(addDays(last.To, -1)) + ", so this one has to start on " + plainDay(last.To)}
			}
			if last.ClosingKobo != n.OpeningKobo {
				return &Error{"conflict", "the last statement ended with ₦" + plainKobo(last.ClosingKobo) + ", so this one has to open with the same"}
			}
		}
		now := h.now()
		res, err := tx.Exec(`INSERT INTO bank_statements (account, from_date, to_date, opening_kobo, closing_kobo, digest, file_name, created_name, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, n.Account, n.From, n.To, n.OpeningKobo, n.ClosingKobo, file.digest, letterLimit(strings.TrimSpace(n.FileName), 100),
			by.Name, ts(now), ts(now))
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		if err := logChange(tx, now, "bank_statements", id); err != nil {
			return err
		}
		for _, l := range file.Lines {
			res, err := tx.Exec(`INSERT INTO bank_lines (statement_id, n, date, reference, details, kobo) VALUES (?, ?, ?, ?, ?, ?)`,
				id, l.N, l.Date, l.Reference, l.Details, l.Kobo)
			if err != nil {
				return err
			}
			line, _ := res.LastInsertId()
			if err := logChange(tx, now, "bank_lines", line); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return BankCheck{}, err
	}
	return h.BankStatement(ctx, id)
}

// isBank says whether a bank keeps a statement of the account.
func isBank(a LedgerAccount) bool { return a.Type == AccMoney && a.Key != "cash" && a.Active }

// BankStatement is a statement with its lines, what they were matched with
// and what fits the rest.
func (h *Hotel) BankStatement(ctx context.Context, id int64) (BankCheck, error) {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return BankCheck{}, err
	}
	defer tx.Rollback()
	return h.checkStatement(tx, id)
}

const (
	bankBefore = 35  // days before the first statement still looked at
	bankAfter  = 7   // days after a line its entry may be dated
	bankOldest = 400 // days an entry can wait for the bank
)

// bankEntries are the entries on an account from one day to another: the
// journal's own lines, so they can't disagree with the balance.
func (h *Hotel) bankEntries(q queryer, account, from, to string) ([]BankEntry, error) {
	var out []BankEntry
	at := map[string]int{}
	for day := from; day < to; {
		next := min(addDays(day, 92), to)
		list, err := h.books(q, day, next)
		if err != nil {
			return nil, err
		}
		for _, e := range list {
			for _, l := range e.Lines {
				if l.Key != account {
					continue
				}
				source := fmt.Sprintf("%s:%d", e.Kind, e.id)
				if e.Kind == "held" {
					source = "held:" + e.Date
				}
				i, ok := at[source]
				if !ok {
					i, at[source] = len(out), len(out)
					out = append(out, BankEntry{Source: source, Date: e.Date, Kind: e.Kind, Ref: e.Ref, Memo: l.Memo})
				}
				out[i].Kobo += l.Kobo
				out[i].Left += l.Kobo
			}
		}
		day = next
	}
	return out, nil
}

func (h *Hotel) checkStatement(q queryer, id int64) (BankCheck, error) {
	c := BankCheck{Rows: []CheckedLine{}, Entries: []BankEntry{}}
	var err error
	if c.BankStatement, err = oneStatement(q, id); err != nil {
		return c, err
	}
	first := c.From
	if err := q.QueryRow(`SELECT COALESCE(MIN(from_date), '') FROM bank_statements WHERE account = ? AND status != 'undone' AND from_date <= ?`, c.Account, c.From).
		Scan(&first); err != nil {
		return c, err
	}
	if first == "" { // this one was undone
		first = c.From
	}
	since := max(addDays(first, -bankBefore), addDays(c.From, -bankOldest))
	entries, err := h.bankEntries(q, c.Account, since, addDays(c.To, bankAfter))
	if err != nil {
		return c, err
	}
	at := make(map[string]int, len(entries))
	for i := range entries {
		at[entries[i].Source], entries[i].Early = i, entries[i].Date < first
	}

	lines, err := q.Query(`SELECT id, n, date, reference, details, kobo FROM bank_lines WHERE statement_id = ? ORDER BY date, n`, id)
	if err != nil {
		return c, err
	}
	defer lines.Close()
	row := map[int64]int{}
	for lines.Next() {
		l := CheckedLine{Matches: []BankMatch{}}
		if err := lines.Scan(&l.ID, &l.N, &l.Date, &l.Reference, &l.Details, &l.Kobo); err != nil {
			return c, err
		}
		l.Left, row[l.ID] = l.Kobo, len(c.Rows)
		c.Rows = append(c.Rows, l)
	}
	if err := lines.Err(); err != nil {
		return c, err
	}
	lines.Close()

	// What this account's statements up to this one have taken of each entry.
	taken, err := q.Query(`SELECT m.id, m.line_id, m.source, m.kobo, m.made_name, l.statement_id FROM bank_matches m JOIN bank_lines l ON l.id = m.line_id
		JOIN bank_statements s ON s.id = l.statement_id
		WHERE m.undone = 0 AND s.account = ?1 AND (s.id = ?2 OR s.status != 'undone' AND s.from_date < ?3) ORDER BY m.id`, c.Account, id, c.From)
	if err != nil {
		return c, err
	}
	defer taken.Close()
	var later int64 // at the bank by then, in the books a few days after
	for taken.Next() {
		var m BankMatch
		var line, statement int64
		if err := taken.Scan(&m.ID, &line, &m.Source, &m.Kobo, &m.By, &statement); err != nil {
			return c, err
		}
		i, ok := at[m.Source]
		if ok {
			e := &entries[i]
			e.Left -= m.Kobo
			m.Date, m.Memo = e.Date, e.Memo
			if e.Date >= c.To {
				later += m.Kobo
			}
			ok = (e.Left < 0) == (e.Kobo < 0) || e.Left == 0
		}
		if statement != id {
			continue
		}
		m.Gone = !ok
		if m.Gone {
			c.Gone++
		}
		r := &c.Rows[row[line]]
		r.Left -= m.Kobo
		r.Matches = append(r.Matches, m)
	}
	if err := taken.Err(); err != nil {
		return c, err
	}
	taken.Close()

	pos, err := h.positions(q, []string{c.To}, "", c.To, nil)
	if err != nil {
		return c, err
	}
	c.BooksNow = pos.at[c.To].nets[c.Account]
	for _, e := range entries {
		if e.Left == 0 {
			continue
		}
		c.Entries = append(c.Entries, e)
		if e.Date < c.To && !e.Early {
			c.WaitingNow += e.Left
		}
	}
	var missing int64
	for i := range c.Rows {
		if c.Rows[i].Left != 0 {
			c.OpenRows++
			missing += c.Rows[i].Left
		}
	}
	c.UnexplainedKobo = c.ClosingKobo - (c.BooksNow - c.WaitingNow + later + missing)
	offers(c.Rows, c.Entries)
	switch {
	case c.Status != "open":
	case c.OpenRows > 0:
		c.Why = "Some lines aren't matched yet"
	case c.Gone > 0:
		c.Why = "The books changed under a match: undo it and match the line again"
	case c.UnexplainedKobo != 0:
		c.Why = "The balances still differ by ₦" + plainKobo(abs64(c.UnexplainedKobo)) + " and no line explains it. Check the opening balances, and payments changed since the last statement"
	default:
		c.CanAgree = true
	}
	return c, nil
}

// letters keeps what a reference is made of, so "BK-9B2F H7" is "BK9B2FH7".
func letters(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' {
			return r - 32
		}
		if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

// Normalize each entry once per check. An amount shared by many rooms
// must not cause the same narration to be split again for every bank row.
type bankWords struct {
	text  string
	codes []string
}

func bankSlip(s string) bool {
	return len(s) >= 6 && strings.ContainsAny(s, "0123456789")
}

func entryWords(e BankEntry) bankWords {
	ref := letters(e.Ref)
	w := bankWords{text: ref + "|" + letters(e.Memo)}
	if len(ref) >= 6 {
		w.codes = append(w.codes, ref)
	}
	for _, word := range strings.FieldsFunc(e.Memo, func(r rune) bool { return r == ',' || r == ' ' || r == ':' }) {
		if code := letters(word); bankSlip(code) && code != ref {
			w.codes = append(w.codes, code)
		}
	}
	return w
}

func lineWords(l BankLine) (string, string) {
	own := letters(l.Reference)
	text := own + "|" + letters(l.Details)
	if !bankSlip(own) {
		own = ""
	}
	return own, text
}

func (w bankWords) matches(own, text string) bool {
	if own != "" && strings.Contains(w.text, own) {
		return true
	}
	for _, code := range w.codes {
		if strings.Contains(text, code) {
			return true
		}
	}
	return false
}

func sameReference(l BankLine, e BankEntry) bool {
	return entryWords(e).matches(lineWords(l))
}

// offers only suggests a unique candidate that no other line wants.
// Exact references still outrank nearby dates. Never apply a suggestion.
func offers(rows []CheckedLine, entries []BankEntry) {
	type candidate struct {
		index int
		words bankWords
	}
	byKobo := map[int64][]candidate{}
	for i := range rows {
		l := &rows[i]
		l.Offer, l.Sure, l.Several = "", false, 0
		if l.Left == l.Kobo {
			byKobo[l.Kobo] = nil
		}
	}
	for j := range entries {
		e := &entries[j]
		if _, ok := byKobo[e.Left]; ok && e.Kind != "held" {
			byKobo[e.Left] = append(byKobo[e.Left], candidate{j, entryWords(*e)})
		}
	}
	fits := make([]int, len(rows))
	wanted := map[int]int{}
	for i := range rows {
		l := &rows[i]
		fits[i] = -1
		group := byKobo[l.Kobo]
		if l.Left != l.Kobo || len(group) == 0 {
			continue
		}
		own, text := lineWords(l.BankLine)
		first, last := addDays(l.Date, -bankAfter), addDays(l.Date, bankAfter)
		var sure, near, exactIndex, nearIndex int
		for _, c := range group {
			j := c.index
			if c.words.matches(own, text) {
				sure++
				exactIndex = j
			} else if sure == 0 && entries[j].Date >= first && entries[j].Date <= last {
				near++
				nearIndex = j
			}
		}
		switch {
		case sure == 1:
			fits[i], l.Sure = exactIndex, true
		case sure > 1:
			l.Several = sure
		case near == 1:
			fits[i] = nearIndex
		case near > 1:
			l.Several = near
		}
		if fits[i] >= 0 {
			wanted[fits[i]]++
		}
	}
	for i, j := range fits {
		if j < 0 {
			continue
		}
		if wanted[j] > 1 {
			rows[i].Sure, rows[i].Several = false, wanted[j]
			continue
		}
		rows[i].Offer = entries[j].Source
	}
}

// MatchBankLines matches lines with entries of the books. Each line takes as
// much of each entry as both have left, in the order given.
func (h *Hotel) MatchBankLines(ctx context.Context, id int64, pairs []BankPair, by Actor) (BankCheck, error) {
	if len(pairs) == 0 || len(pairs) > maxBankRows {
		return BankCheck{}, invalid("choose what to match")
	}
	var out BankCheck
	err := h.write(ctx, func(tx *sql.Tx) error {
		c, err := h.checkStatement(tx, id)
		if err != nil {
			return err
		}
		if c.Status != "open" {
			return &Error{"bad_state", "this statement is finished. Undo it to change its matches"}
		}
		row, entry := map[int64]*CheckedLine{}, map[string]*BankEntry{}
		for i := range c.Rows {
			row[c.Rows[i].ID] = &c.Rows[i]
		}
		for i := range c.Entries {
			entry[c.Entries[i].Source] = &c.Entries[i]
		}
		now := h.now()
		for _, p := range pairs {
			l, e := row[p.Line], entry[p.Source]
			switch {
			case l == nil:
				return invalid("that line isn't on this statement")
			case l.Left == 0:
				return &Error{"conflict", "that line is matched already"}
			case e == nil || e.Left == 0:
				return &Error{"conflict", "that entry is matched already, or no longer in the books"}
			case (l.Left > 0) != (e.Left > 0):
				return invalid("one is money in and the other money out")
			}
			kobo := l.Left
			if abs64(e.Left) < abs64(kobo) {
				kobo = e.Left
			}
			l.Left, e.Left = l.Left-kobo, e.Left-kobo
			res, err := tx.Exec(`INSERT INTO bank_matches (line_id, source, kobo, made_name, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
				l.ID, e.Source, kobo, by.Name, ts(now), ts(now))
			if err != nil {
				return err
			}
			m, _ := res.LastInsertId()
			if err := logChange(tx, now, "bank_matches", m); err != nil {
				return err
			}
		}
		out, err = h.checkStatement(tx, id)
		return err
	})
	return out, err
}

// BankPair is a line and the entry it is.
type BankPair struct {
	Line   int64  `json:"line"`
	Source string `json:"source"`
}

// UnmatchBankLine takes back what a line was matched with.
func (h *Hotel) UnmatchBankLine(ctx context.Context, id, line int64) (BankCheck, error) {
	var out BankCheck
	err := h.write(ctx, func(tx *sql.Tx) error {
		s, err := oneStatement(tx, id)
		if err != nil {
			return err
		}
		if s.Status != "open" {
			return &Error{"bad_state", "this statement is finished. Undo it to change its matches"}
		}
		ids, err := idsOf(tx, `SELECT m.id FROM bank_matches m JOIN bank_lines l ON l.id = m.line_id WHERE l.statement_id = ? AND l.id = ? AND m.undone = 0`, id, line)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return ErrNotFound
		}
		now := h.now()
		for _, m := range ids {
			if _, err := tx.Exec(`UPDATE bank_matches SET undone = 1, updated_at = ? WHERE id = ?`, ts(now), m); err != nil {
				return err
			}
			if err := logChange(tx, now, "bank_matches", m); err != nil {
				return err
			}
		}
		out, err = h.checkStatement(tx, id)
		return err
	})
	return out, err
}

// AgreeBankStatement finishes a statement whose every line is explained.
func (h *Hotel) AgreeBankStatement(ctx context.Context, id int64, by Actor) (BankCheck, error) {
	var out BankCheck
	err := h.write(ctx, func(tx *sql.Tx) error {
		c, err := h.checkStatement(tx, id)
		if err != nil {
			return err
		}
		if c.Status != "open" {
			return &Error{"bad_state", "this statement is finished already"}
		}
		if !c.CanAgree {
			return &Error{"bad_state", c.Why}
		}
		now := h.now()
		if _, err := tx.Exec(`UPDATE bank_statements SET status = 'agreed', books_kobo = ?, waiting_kobo = ?, agreed_name = ?, agreed_at = ?, updated_at = ? WHERE id = ?`,
			c.BooksNow, c.WaitingNow, by.Name, ts(now), ts(now), id); err != nil {
			return err
		}
		if err := logChange(tx, now, "bank_statements", id); err != nil {
			return err
		}
		out, err = h.checkStatement(tx, id)
		return err
	})
	return out, err
}

// UndoBankStatement puts a statement aside, with a reason, so it can come in
// again. Only the last one of an account: later ones start where it ended.
func (h *Hotel) UndoBankStatement(ctx context.Context, id int64, reason string) (BankStatement, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 200 {
		return BankStatement{}, invalid("give a short reason")
	}
	var out BankStatement
	err := h.write(ctx, func(tx *sql.Tx) error {
		s, err := oneStatement(tx, id)
		if err != nil {
			return err
		}
		if s.Status == "undone" {
			return &Error{"bad_state", "this statement was undone already"}
		}
		var last int64
		err = tx.QueryRow(`SELECT id FROM bank_statements WHERE account = ? AND status != 'undone' ORDER BY from_date DESC LIMIT 1`, s.Account).Scan(&last)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if last != id {
			return &Error{"bad_state", "undo the later statement of this account first"}
		}
		now := h.now()
		if _, err := tx.Exec(`UPDATE bank_statements SET status = 'undone', undo_reason = ?, updated_at = ? WHERE id = ?`, reason, ts(now), id); err != nil {
			return err
		}
		out, err = oneStatement(tx, id)
		if err != nil {
			return err
		}
		return logChange(tx, now, "bank_statements", id)
	})
	return out, err
}
