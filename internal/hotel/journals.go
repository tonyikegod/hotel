package hotel

// Journals people write (T164): opening balances, money moved between the
// hotel's own accounts, corrections, equipment, loans. Daily work never needs
// one.
//
// A journal is a draft until it is sent for approval, and counts only once
// somebody with the right to approve posts it. A posted journal is never
// changed or deleted (the database refuses, too): it is reversed by another
// journal that says why.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Journal is a written journal.
type Journal struct {
	ID          int64         `json:"id"`
	Number      string        `json:"number"`
	Date        string        `json:"date"`
	Kind        string        `json:"kind"`
	Memo        string        `json:"memo"`
	Status      string        `json:"status"`
	TotalKobo   int64         `json:"total_kobo"`
	ReversalOf  int64         `json:"reversal_of"`
	ReversedBy  int64         `json:"reversed_by"`
	Note        string        `json:"note"`
	CreatedBy   int64         `json:"created_by"`
	CreatedName string        `json:"created_name"`
	PostedName  string        `json:"posted_name"`
	CreatedAt   string        `json:"created_at"`
	PostedAt    string        `json:"posted_at"`
	Lines       []JournalLine `json:"lines"`
	Source      string        `json:"source"` // what made it, such as dep:2026-12 (equipment.go)
}

const (
	maxJournalLines = 200
	maxLineKobo     = 1_000_000_000_000_00 // ₦1 trillion: adding 200 of them can't overflow
)

var journalKinds = map[string]bool{"opening": true, "general": true, "transfer": true, "adjusting": true}

const journalCols = `id, number, date, kind, memo, status, total_kobo, reversal_of, reversed_by, note, created_by, created_name,
	posted_name, created_at, posted_at, source`

func scanJournal(s interface{ Scan(...any) error }) (Journal, error) {
	j := Journal{Lines: []JournalLine{}}
	err := s.Scan(&j.ID, &j.Number, &j.Date, &j.Kind, &j.Memo, &j.Status, &j.TotalKobo, &j.ReversalOf, &j.ReversedBy, &j.Note,
		&j.CreatedBy, &j.CreatedName, &j.PostedName, &j.CreatedAt, &j.PostedAt, &j.Source)
	return j, err
}

func loadJournal(q queryer, id int64) (Journal, error) {
	j, err := scanJournal(q.QueryRow(`SELECT `+journalCols+` FROM journals WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return j, ErrNotFound
	}
	if err != nil {
		return j, err
	}
	rows, err := q.Query(`SELECT account, kobo, memo FROM journal_lines WHERE journal_id = ? ORDER BY id`, id)
	if err != nil {
		return j, err
	}
	defer rows.Close()
	for rows.Next() {
		var l JournalLine
		if err := rows.Scan(&l.Key, &l.Kobo, &l.Memo); err != nil {
			return j, err
		}
		j.Lines = append(j.Lines, l)
	}
	return j, rows.Err()
}

// WrittenJournal is one journal with its account names.
func (h *Hotel) WrittenJournal(ctx context.Context, id int64) (Journal, error) {
	j, err := loadJournal(h.db, id)
	if err != nil {
		return j, err
	}
	accounts, err := chart(h.db)
	if err != nil {
		return j, err
	}
	one := []JournalEntry{{Lines: j.Lines}}
	named(one, accounts)
	return j, nil
}

// WrittenJournals lists journals, newest first. status "" leaves out the
// discarded ones.
func (h *Hotel) WrittenJournals(ctx context.Context, status string, page, size int) (Paged[Journal], error) {
	return onePage(ctx, h.db, `SELECT `+journalCols, `FROM journals`, `(status = ?1 OR ?1 = '' AND status != 'discarded')`,
		`CASE status WHEN 'waiting' THEN 0 WHEN 'draft' THEN 1 ELSE 2 END, date DESC, id DESC`, []any{status}, page, size,
		func(rows *sql.Rows) (Journal, error) { return scanJournal(rows) })
}

// checkJournal makes sure a journal can be saved. It returns all its debits.
func (h *Hotel) checkJournal(tx *sql.Tx, j *Journal) (int64, error) {
	j.Memo = strings.TrimSpace(j.Memo)
	d, err := time.Parse(dateLayout, j.Date)
	switch {
	case err != nil:
		return 0, invalid("give the journal a date")
	case j.Date > h.Today():
		return 0, invalid("a journal can't be dated in the future")
	case d.Year() < 2000:
		return 0, invalid("that date is too long ago")
	case !journalKinds[j.Kind]:
		return 0, invalid("choose what kind of journal it is")
	case j.Memo == "" || len(j.Memo) > 200:
		return 0, invalid("say what the journal is for, in up to 200 letters")
	case len(j.Lines) < 2:
		return 0, invalid("a journal needs at least two lines")
	case len(j.Lines) > maxJournalLines:
		return 0, invalid("a journal can have at most %d lines", maxJournalLines)
	}
	accounts, err := chart(tx)
	if err != nil {
		return 0, err
	}
	known := map[string]LedgerAccount{}
	for _, a := range accounts {
		known[a.Key] = a
	}
	var debit, credit int64
	for i := range j.Lines {
		l := &j.Lines[i]
		l.Memo = strings.TrimSpace(l.Memo)
		a, ok := known[l.Key]
		switch {
		case !ok:
			return 0, invalid("choose an account on line %d", i+1)
		case !a.Active:
			return 0, invalid("%s is switched off: choose another account on line %d", a.Name, i+1)
		case l.Kobo == 0:
			return 0, invalid("line %d has no amount", i+1)
		case abs64(l.Kobo) > maxLineKobo || l.Kobo == -l.Kobo:
			return 0, invalid("the amount on line %d is too large; check the number", i+1)
		case len(l.Memo) > 200:
			return 0, invalid("the details on line %d are too long", i+1)
		case j.Kind == "opening" && earns(a.Type):
			return 0, invalid("%s is not an opening balance. Put the profit made before this date in the account for profit from earlier years", a.Name)
		case j.Kind == "transfer" && a.Type != AccMoney && !clearing[a.Key] && a.Key != "exp:bank charges" && a.Key != "exp:payment charges":
			return 0, invalid("money can be moved between cash and bank accounts, with bank or payment charges. %s isn't one of those: write a general journal", a.Name)
		}
		if l.Kobo > 0 {
			debit += l.Kobo
		} else {
			credit -= l.Kobo
		}
	}
	if debit != credit {
		return 0, &Error{"not_balanced", fmt.Sprintf("debits are ₦%s and credits ₦%s: they must be equal", plainKobo(debit), plainKobo(credit))}
	}
	return debit, nil
}

// SaveJournal writes a new draft (ID 0) or changes one. send also asks for
// it to be approved.
func (h *Hotel) SaveJournal(ctx context.Context, j Journal, send bool, by Actor) (Journal, error) {
	err := h.write(ctx, func(tx *sql.Tx) error {
		total, err := h.checkJournal(tx, &j)
		if err != nil {
			return err
		}
		if err := monthOpen(tx, j.Date); err != nil {
			return err
		}
		status := "draft"
		if send {
			status = "waiting"
		}
		j.ID, err = h.putJournal(tx, j, status, total, by)
		return err
	})
	if err != nil {
		return j, err
	}
	return h.WrittenJournal(ctx, j.ID)
}

func (h *Hotel) putJournal(tx *sql.Tx, j Journal, status string, total int64, by Actor) (int64, error) {
	now := h.now()
	if j.ID == 0 {
		var n int64
		year := j.Date[:4]
		if err := tx.QueryRow(`SELECT COALESCE(MAX(CAST(substr(number, 9) AS INTEGER)), 0) FROM journals WHERE number LIKE ?`,
			"JV-"+year+"-%").Scan(&n); err != nil {
			return 0, err
		}
		res, err := tx.Exec(`INSERT INTO journals (number, date, kind, memo, status, total_kobo, reversal_of, created_by, created_name,
			created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, fmt.Sprintf("JV-%s-%04d", year, n+1), j.Date, j.Kind, j.Memo,
			status, total, j.ReversalOf, by.ID, by.Name, ts(now), ts(now))
		if err != nil {
			return 0, err
		}
		j.ID, _ = res.LastInsertId()
	} else {
		old, err := loadJournal(tx, j.ID)
		if err != nil {
			return 0, err
		}
		if old.Status != "draft" && old.Status != "waiting" {
			return 0, &Error{"bad_state", old.Number + " is " + old.Status + ": it can't be changed"}
		}
		if old.Source != "" {
			return 0, &Error{"bad_state", old.Number + " was worked out from the equipment list. Discard it, put the list right, and write it again"}
		}
		// Whoever changes it answers for it, so with two people needed the
		// one who changed it can't approve it either.
		if _, err := tx.Exec(`UPDATE journals SET date = ?, kind = ?, memo = ?, status = ?, total_kobo = ?, note = '', created_by = ?,
			created_name = ?, updated_at = ? WHERE id = ?`, j.Date, j.Kind, j.Memo, status, total, by.ID, by.Name, ts(now), j.ID); err != nil {
			return 0, err
		}
		ids, err := idsOf(tx, `SELECT id FROM journal_lines WHERE journal_id = ?`, j.ID)
		if err != nil {
			return 0, err
		}
		for _, id := range ids {
			if _, err := tx.Exec(`DELETE FROM journal_lines WHERE id = ?`, id); err != nil {
				return 0, err
			}
			if err := logDelete(tx, now, "journal_lines", id); err != nil {
				return 0, err
			}
		}
	}
	if err := logChange(tx, now, "journals", j.ID); err != nil {
		return 0, err
	}
	for _, l := range j.Lines {
		res, err := tx.Exec(`INSERT INTO journal_lines (journal_id, account, kobo, memo) VALUES (?, ?, ?, ?)`, j.ID, l.Key, l.Kobo, l.Memo)
		if err != nil {
			return 0, err
		}
		id, _ := res.LastInsertId()
		if err := logChange(tx, now, "journal_lines", id); err != nil {
			return 0, err
		}
	}
	return j.ID, nil
}

func idsOf(tx *sql.Tx, query string, args ...any) ([]int64, error) {
	rows, err := tx.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// post makes a journal count. The caller has checked who may.
func (h *Hotel) post(tx *sql.Tx, id int64, by Actor) error {
	now := h.now()
	if _, err := tx.Exec(`UPDATE journals SET status = 'posted', note = '', posted_by = ?, posted_name = ?, posted_at = ?, updated_at = ? WHERE id = ?`,
		by.ID, by.Name, ts(now), ts(now), id); err != nil {
		return err
	}
	return logChange(tx, now, "journals", id)
}

// PostJournal approves a journal: from now on it counts.
func (h *Hotel) PostJournal(ctx context.Context, id int64, by Actor) (Journal, error) {
	err := h.write(ctx, func(tx *sql.Tx) error {
		j, err := loadJournal(tx, id)
		if err != nil {
			return err
		}
		if j.Status != "waiting" && j.Status != "draft" {
			return &Error{"bad_state", j.Number + " is already " + j.Status}
		}
		set, err := ledgerSettings(tx)
		if err != nil {
			return err
		}
		if set.TwoPeople && j.CreatedBy == by.ID {
			return &Error{"not_allowed", "somebody else has to approve a journal you wrote"}
		}
		total, err := h.checkJournal(tx, &j) // accounts may have changed since
		if err != nil {
			return err
		}
		if total != j.TotalKobo {
			return fmt.Errorf("journal %s adds up to %d, not %d", j.Number, total, j.TotalKobo)
		}
		if err := monthOpen(tx, j.Date); err != nil {
			return err
		}
		if j.Kind == "opening" {
			if err := openingAllowed(tx); err != nil {
				return err
			}
		}
		return h.post(tx, id, by)
	})
	if err != nil {
		return Journal{}, err
	}
	return h.WrittenJournal(ctx, id)
}

// openingAllowed: one set of opening balances at a time, and none under a
// closed month.
func openingAllowed(tx *sql.Tx) error {
	var n, closed int
	if err := tx.QueryRow(`SELECT (SELECT COUNT(*) FROM journals WHERE kind = 'opening' AND status = 'posted' AND reversal_of = 0 AND reversed_by = 0),
		(SELECT COUNT(*) FROM ledger_closes WHERE reopened = 0)`).Scan(&n, &closed); err != nil {
		return err
	}
	if closed > 0 {
		return &Error{"bad_state", "reopen the closed months first: opening balances change every figure after them"}
	}
	if n > 0 {
		return &Error{"bad_state", "opening balances are already in. Reverse them first if they were wrong"}
	}
	return nil
}

// SendBackJournal returns a journal to its writer with a reason; discard
// drops one that was never posted. It is kept, marked.
func (h *Hotel) SendBackJournal(ctx context.Context, id int64, reason string, discard bool) (Journal, error) {
	reason = strings.TrimSpace(reason)
	if len(reason) > 200 || reason == "" && !discard {
		return Journal{}, invalid("give a short reason")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		j, err := loadJournal(tx, id)
		if err != nil {
			return err
		}
		if j.Status != "waiting" && !(discard && j.Status == "draft") {
			return &Error{"bad_state", j.Number + " is " + j.Status}
		}
		status := "draft"
		if discard {
			status = "discarded"
		}
		now := h.now()
		if _, err := tx.Exec(`UPDATE journals SET status = ?, note = ?, updated_at = ? WHERE id = ?`, status, reason, ts(now), id); err != nil {
			return err
		}
		return logChange(tx, now, "journals", id)
	})
	if err != nil {
		return Journal{}, err
	}
	return h.WrittenJournal(ctx, id)
}

// ReverseJournal takes a posted journal back with an opposite one, dated
// date ("" for today; opening balances are taken back on their own day).
func (h *Hotel) ReverseJournal(ctx context.Context, id int64, date, reason string, by Actor) (Journal, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 150 {
		return Journal{}, invalid("give a short reason")
	}
	var made int64
	err := h.write(ctx, func(tx *sql.Tx) error {
		j, err := loadJournal(tx, id)
		if err != nil {
			return err
		}
		switch {
		case j.Status != "posted":
			return &Error{"bad_state", j.Number + " was never posted: change or discard it instead"}
		case j.ReversedBy != 0:
			return &Error{"bad_state", j.Number + " was already reversed"}
		case j.ReversalOf != 0:
			return &Error{"bad_state", j.Number + " is itself a reversal. Write the first journal again instead"}
		}
		if date == "" {
			date = h.Today()
		}
		if j.Kind == "opening" {
			date = j.Date
			var closed int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM ledger_closes WHERE reopened = 0`).Scan(&closed); err != nil {
				return err
			}
			if closed > 0 {
				return &Error{"bad_state", "reopen the closed months first: opening balances change every figure after them"}
			}
		}
		if _, err := time.Parse(dateLayout, date); err != nil || date < j.Date || date > h.Today() {
			return invalid("reverse it on a day from %s up to today", plainDay(j.Date))
		}
		if err := monthOpen(tx, date); err != nil {
			return err
		}
		back := Journal{Date: date, Kind: j.Kind, Memo: "Reverses " + j.Number + ": " + reason, ReversalOf: j.ID}
		for _, l := range j.Lines {
			l.Kobo = -l.Kobo
			back.Lines = append(back.Lines, l)
		}
		if made, err = h.putJournal(tx, back, "waiting", j.TotalKobo, by); err != nil {
			return err
		}
		if err := h.post(tx, made, by); err != nil {
			return err
		}
		now := h.now()
		if _, err := tx.Exec(`UPDATE journals SET reversed_by = ?, note = ?, updated_at = ? WHERE id = ?`, made, reason, ts(now), id); err != nil {
			return err
		}
		return logChange(tx, now, "journals", id)
	})
	if err != nil {
		return Journal{}, err
	}
	return h.WrittenJournal(ctx, made)
}

// postedEntries puts posted journals in the hotel's journal. Opening
// balances aren't something that happened that day: the statements add them
// (statements.go), and QuickBooks has its own.
func (h *Hotel) postedEntries(q queryer, _ []taxRule, from, to, _, _ string) ([]JournalEntry, error) {
	rows, err := q.Query(`SELECT j.id, j.number, j.date, j.memo, l.account, l.kobo, l.memo FROM journals j JOIN journal_lines l ON l.journal_id = j.id
		WHERE j.status = 'posted' AND j.kind != 'opening' AND j.date >= ? AND j.date < ? ORDER BY j.id, l.id`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []JournalEntry
	for rows.Next() {
		var e JournalEntry
		var l JournalLine
		if err := rows.Scan(&e.id, &e.Ref, &e.Date, &e.Memo, &l.Key, &l.Kobo, &l.Memo); err != nil {
			return nil, err
		}
		if l.Memo == "" {
			l.Memo = e.Memo
		}
		if n := len(out); n == 0 || out[n-1].id != e.id {
			e.Kind = "journal"
			out = append(out, e)
		}
		last := &out[len(out)-1]
		last.Lines = append(last.Lines, l)
	}
	return out, rows.Err()
}

// ---- settings ----

// LedgerSettings are the hotel's bookkeeping rules.
type LedgerSettings struct {
	YearMonth int  `json:"year_month"` // the month the financial year starts in
	TwoPeople bool `json:"two_people"` // whoever wrote a journal can't approve it
}

func ledgerSettings(q queryer) (LedgerSettings, error) {
	s := LedgerSettings{YearMonth: 1}
	err := q.QueryRow(`SELECT year_month, two_people FROM ledger_settings WHERE id = 1`).Scan(&s.YearMonth, &s.TwoPeople)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return s, err
}

// LedgerSettings reads the bookkeeping rules.
func (h *Hotel) LedgerSettings(ctx context.Context) (LedgerSettings, error) {
	return ledgerSettings(h.db)
}

// SaveLedgerSettings changes them.
func (h *Hotel) SaveLedgerSettings(ctx context.Context, s LedgerSettings) (LedgerSettings, error) {
	if s.YearMonth < 1 || s.YearMonth > 12 {
		return s, invalid("choose the month your financial year starts in")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		if _, err := tx.Exec(`INSERT INTO ledger_settings (id, year_month, two_people, updated_at) VALUES (1, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET year_month = excluded.year_month, two_people = excluded.two_people, updated_at = excluded.updated_at`,
			s.YearMonth, s.TwoPeople, ts(now)); err != nil {
			return err
		}
		return logChange(tx, now, "ledger_settings", 1)
	})
	return s, err
}
