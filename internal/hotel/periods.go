package hotel

// Closing months in Accounts (T164).
//
// Closing keeps the month's figures as they were. Work at the desk never
// stops for it: a stay can still be shortened or a bill corrected. When that
// changes a closed month, the closed figures stay (heldBack) and the
// difference waits, listed, until someone brings it into the open month with
// one journal. An expense can't be dated in a closed month: it is recorded
// on today's date instead.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// LedgerClose is a closed period.
type LedgerClose struct {
	ID           int64  `json:"id"`
	From         string `json:"from"`
	To           string `json:"to"` // not included
	ProfitKobo   int64  `json:"profit_kobo"`
	Note         string `json:"note"`
	ClosedName   string `json:"closed_name"`
	Reopened     bool   `json:"reopened"`
	ReopenReason string `json:"reopen_reason"`
	ReopenedName string `json:"reopened_name"`
	CreatedAt    string `json:"created_at"`

	days             dayNets
	balances, guests map[string]int64
}

// closesWhere reads closed periods with their figures.
func closesWhere(q queryer, where string, args ...any) ([]LedgerClose, error) {
	return readCloses(q, `days, balances, guests`, where, args...)
}

func readCloses(q queryer, figures, where string, args ...any) ([]LedgerClose, error) {
	rows, err := q.Query(`SELECT id, from_date, to_date, profit_kobo, note, closed_name, reopened, reopen_reason, reopened_name, created_at,
		`+figures+` FROM ledger_closes WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LedgerClose{}
	for rows.Next() {
		var c LedgerClose
		var days, balances, guests string
		if err := rows.Scan(&c.ID, &c.From, &c.To, &c.ProfitKobo, &c.Note, &c.ClosedName, &c.Reopened, &c.ReopenReason, &c.ReopenedName,
			&c.CreatedAt, &days, &balances, &guests); err != nil {
			return nil, err
		}
		if err := errors.Join(json.Unmarshal([]byte(days), &c.days), json.Unmarshal([]byte(balances), &c.balances),
			json.Unmarshal([]byte(guests), &c.guests)); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// closedUpto is the day after the last closed one, or "".
func closedUpto(q queryer) (to string, err error) {
	err = q.QueryRow(`SELECT COALESCE(MAX(to_date), '') FROM ledger_closes WHERE reopened = 0`).Scan(&to)
	return to, err
}

// monthOpen refuses a date in a closed month.
func monthOpen(q queryer, date string) error {
	to, err := closedUpto(q)
	if err == nil && date < to {
		err = &Error{"day_closed", fmt.Sprintf("the accounts are closed up to %s. Use a later date, or ask whoever closes the accounts to reopen the month",
			plainDay(addDays(to, -1)))}
	}
	return err
}

// heldBack is, for each closed day in [from, to), the difference between the
// day as it was closed and as the records show it now.
func heldBack(q queryer, now []JournalEntry, from, to string) ([]JournalEntry, error) {
	closes, err := closesWhere(q, `reopened = 0 AND from_date < ? AND to_date > ? ORDER BY from_date`, to, from)
	if err != nil {
		return nil, err
	}
	return heldBy(closes, now, from, to), nil
}

// heldBy is heldBack with the closed periods in [from, to) already read.
func heldBy(closes []LedgerClose, now []JournalEntry, from, to string) []JournalEntry {
	if len(closes) == 0 {
		return nil
	}
	diff := dayNets{}
	last := closes[len(closes)-1].To
	for _, c := range closes {
		for day, m := range c.days {
			if day >= from && day < to {
				for k, v := range m {
					diff.add(day, k, v)
				}
			}
		}
	}
	for _, e := range now {
		if e.Date >= closes[0].From && e.Date < last {
			for _, l := range e.Lines {
				diff.add(e.Date, l.Key, -l.Kobo)
			}
		}
	}
	var out []JournalEntry
	for _, day := range diff.days() {
		e := JournalEntry{Date: day, Kind: "held", Ref: "CLOSED", Memo: "Changed after the month was closed: held back until it is brought into an open month"}
		for _, k := range sortedKeys(diff[day]) {
			e.add(k, diff[day][k], e.Memo)
		}
		out = append(out, e)
	}
	return out
}

// lateChanges is what changed in closed months and isn't in an open month
// yet: what heldBack holds back, less what was already brought in.
func (h *Hotel) lateChanges(q queryer) (net map[string]int64, days []CorrectionDay, err error) {
	net = map[string]int64{}
	closes, err := closesWhere(q, `reopened = 0 ORDER BY from_date`)
	if err != nil || len(closes) == 0 {
		return net, nil, err
	}
	accounts, err := chart(q)
	if err != nil {
		return nil, nil, err
	}
	for i, c := range closes {
		for a := c.From; a < c.To; {
			b := min(addDays(a, 92), c.To)
			now, err := h.workedWith(q, a, b, h.saleTotals, h.partyTotals)
			if err != nil {
				return nil, nil, err
			}
			for _, e := range heldBy(closes[i:i+1], now, a, b) {
				m := map[string]int64{}
				for _, l := range e.Lines {
					net[l.Key] -= l.Kobo
					m[l.Key] = -l.Kobo
				}
				days = append(days, CorrectionDay{e.Date, dayLines(m, accounts, "")})
			}
			a = b
		}
	}
	rows, err := q.Query(`SELECT l.account, SUM(l.kobo) FROM journals j JOIN journal_lines l ON l.journal_id = j.id
		WHERE j.status = 'posted' AND j.kind = 'late' GROUP BY l.account`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var v int64
		if err := rows.Scan(&k, &v); err != nil {
			return nil, nil, err
		}
		net[k] -= v
	}
	for k, v := range net {
		if v == 0 {
			delete(net, k)
		}
	}
	if len(net) == 0 { // everything found was brought in before
		days = nil
	}
	return net, days, rows.Err()
}

// MonthCheck is one thing to look at before a month is closed.
type MonthCheck struct {
	Name   string `json:"name"`
	Detail string `json:"detail"`
	State  string `json:"state"` // ok | look | stop
	Go     string `json:"go"`    // the screen where it is put right
}

// Closing is what the closing screen shows.
type Closing struct {
	From    string          `json:"from"` // the next period to close
	To      string          `json:"to"`   // not included; "" when there is nothing to close yet
	Checks  []MonthCheck    `json:"checks"`
	CanGo   bool            `json:"can_go"`
	Closes  []LedgerClose   `json:"closes"` // newest first
	Late    []JournalLine   `json:"late"`   // changes waiting to be brought into an open month
	LateFor []CorrectionDay `json:"late_days"`
}

// nextClose is the next period to close: from the start of the books, or the
// day after the last close, to the end of that month.
func (h *Hotel) nextClose(q queryer) (from, to string, err error) {
	if from, err = closedUpto(q); err != nil {
		return "", "", err
	}
	if from == "" {
		if from, _, err = h.booksStart(q); err != nil || from == "" {
			return "", "", err
		}
	}
	to = mustDate(from[:8]+"01").AddDate(0, 1, 0).Format(dateLayout)
	if to > h.Today() {
		to = ""
	}
	return from, to, nil
}

// Closing lists what to check before the next month is closed, and what was
// closed already.
func (h *Hotel) Closing(ctx context.Context) (Closing, error) {
	c := Closing{Checks: []MonthCheck{}, Closes: []LedgerClose{}, Late: []JournalLine{}, LateFor: []CorrectionDay{}}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return c, err
	}
	defer tx.Rollback()
	if c.Closes, err = readCloses(tx, `'{}', '{}', '{}'`, `1 = 1 ORDER BY id DESC LIMIT 60`); err != nil {
		return c, err
	}
	accounts, err := chart(tx)
	if err != nil {
		return c, err
	}
	net, days, err := h.lateChanges(tx)
	if err != nil {
		return c, err
	}
	c.Late = dayLines(net, accounts, "")
	c.LateFor = append(c.LateFor, days...)
	if c.From, c.To, err = h.nextClose(tx); err != nil || c.To == "" {
		return c, err
	}
	c.Checks, err = h.monthChecks(tx, c.From, c.To, len(net) > 0, accounts)
	c.CanGo = err == nil
	for _, x := range c.Checks {
		c.CanGo = c.CanGo && x.State != "stop"
	}
	return c, err
}

func (h *Hotel) monthChecks(q queryer, from, to string, late bool, accounts []LedgerAccount) ([]MonthCheck, error) {
	out := []MonthCheck{}
	add := func(bad bool, state, name, good, detail, where string) {
		if !bad {
			state, detail, where = "ok", good, ""
		}
		out = append(out, MonthCheck{name, detail, state, where})
	}
	fromUTC, _ := h.dayBoundsUTC(from)
	toUTC, _ := h.dayBoundsUTC(to)
	count := func(query string, args ...any) (n int, err error) {
		err = q.QueryRow(query, args...).Scan(&n)
		return n, err
	}
	some := func(n int, one, many string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %s", n, many)
	}

	waiting, err := count(`SELECT COUNT(*) FROM journals WHERE status IN ('draft','waiting') AND date < ?`, to)
	if err != nil {
		return nil, err
	}
	add(waiting > 0, "stop", "Journals", "Every journal is posted", some(waiting, "journal isn't posted yet", "journals aren't posted yet"), "written")

	parties, err := count(`SELECT COUNT(*) FROM party_docs WHERE status = 'waiting' AND date < ?`, to)
	if err != nil {
		return nil, err
	}
	if parties > 0 {
		add(true, "stop", "Companies and suppliers", "", some(parties, "record waits for approval", "records wait for approval"), "suppliers")
	}

	shifts, err := count(`SELECT COUNT(*) FROM shifts WHERE closed_at = '' AND opened_at < ?`, toUTC)
	if err != nil {
		return nil, err
	}
	add(shifts > 0, "stop", "Cash shifts", "Every shift is closed and counted", some(shifts, "shift is still open", "shifts are still open"), "shifts")

	short, err := count(`SELECT COUNT(*) FROM shifts WHERE closed_at >= ? AND closed_at < ? AND counted_cash_kobo != expected_cash_kobo AND review = ''`, fromUTC, toUTC)
	if err != nil {
		return nil, err
	}
	add(short > 0, "look", "Cash over or short", "Every difference was looked at", some(short, "difference has no manager's decision", "differences have no manager's decision"), "shifts")

	never, err := count(`SELECT COUNT(*) FROM bookings WHERE status = 'confirmed' AND check_in >= ? AND check_in < ?`, from, to)
	if err != nil {
		return nil, err
	}
	add(never > 0, "look", "Guests who never came", "None are counted as income",
		some(never, "booking counts as income though the guest never checked in", "bookings count as income though the guests never checked in"), "")

	orders, err := count(`SELECT COUNT(*) FROM orders WHERE status = 'open' AND created_at >= ? AND created_at < ?`, fromUTC, toUTC)
	if err != nil {
		return nil, err
	}
	add(orders > 0, "look", "Bar and restaurant orders", "None were left open", some(orders, "order is still open", "orders are still open"), "pos")

	add(late, "look", "Earlier closed months", "Nothing changed since they were closed", "Something changed since they were closed: bring it into this month", "")

	pos, err := h.positions(q, []string{to}, "", to, nil)
	if err != nil {
		return nil, err
	}
	at := pos.at[to]
	add(!pos.hasOpening, "look", "Opening balances", "They are in", "None were entered, so the balance sheet only knows what happened in this system", "opening")
	var below, held []string
	var fixed bool
	for _, a := range accounts {
		v := at.nets[a.Key]
		switch {
		case (a.Type == AccMoney) && v < 0:
			below = append(below, a.Name)
		case clearing[a.Key] && v > 0:
			held = append(held, a.Name)
		}
		fixed = fixed || a.Type == AccFixed && v > 0
	}
	add(len(below) > 0, "look", "Cash and bank", "No account is below zero",
		strings.Join(below, " and ")+" shows less than nothing. Money moved in was probably not recorded", "written")
	add(len(held) > 0, "look", "Card and online payments", "All were recorded as paid into the bank",
		strings.Join(held, " and ")+": record what the bank received, and the charges", "written")
	if fixed {
		n, err := count(`SELECT COUNT(*) FROM journals j JOIN journal_lines l ON l.journal_id = j.id
			WHERE j.status = 'posted' AND l.account = 'exp:depreciation' AND j.date >= ? AND j.date < ?`, from, to)
		if err != nil {
			return nil, err
		}
		add(n == 0, "look", "Depreciation", "It is posted", "There is equipment in the books but no depreciation this month", "written")
	}
	return out, nil
}

// CloseMonth closes the next period, which must be from to to.
func (h *Hotel) CloseMonth(ctx context.Context, from, to, note string, by Actor) (LedgerClose, error) {
	note = strings.TrimSpace(note)
	if len(note) > 300 {
		return LedgerClose{}, invalid("the note is too long")
	}
	var id int64
	err := h.write(ctx, func(tx *sql.Tx) error {
		a, b, err := h.nextClose(tx)
		if err != nil {
			return err
		}
		if b == "" {
			return &Error{"too_early", "there is no finished month to close yet"}
		}
		if a != from || b != to {
			return &Error{"conflict", "the next period to close is " + plainDay(a) + " to " + plainDay(addDays(b, -1)) + ". Look at it again"}
		}
		accounts, err := chart(tx)
		if err != nil {
			return err
		}
		checks, err := h.monthChecks(tx, a, b, false, accounts)
		if err != nil {
			return err
		}
		for _, c := range checks {
			if c.State == "stop" {
				return &Error{"bad_state", c.Name + ": " + c.Detail}
			}
		}
		days := dayNets{}
		pos, err := h.positions(tx, []string{a, b}, a, b, func(e JournalEntry) {
			if e.Date >= a {
				for _, l := range e.Lines {
					days.add(e.Date, l.Key, l.Kobo)
				}
			}
		})
		if err != nil {
			return err
		}
		types := typesOf(accounts)
		var profit int64
		for _, m := range days {
			for k, v := range m {
				if earns(types[k]) {
					profit -= v
				}
			}
		}
		var parts [3][]byte
		for i, v := range []any{days, pos.at[b].nets, pos.at[b].guests} {
			if parts[i], err = json.Marshal(v); err != nil {
				return err
			}
		}
		now := h.now()
		res, err := tx.Exec(`INSERT INTO ledger_closes (from_date, to_date, days, balances, guests, profit_kobo, note, closed_name, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, a, b, string(parts[0]), string(parts[1]), string(parts[2]), profit, note, by.Name, ts(now), ts(now))
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		return logChange(tx, now, "ledger_closes", id)
	})
	if err != nil {
		return LedgerClose{}, err
	}
	list, err := closesWhere(h.db, `id = ?`, id)
	if err != nil {
		return LedgerClose{}, err
	}
	return list[0], nil
}

// ReopenMonth opens the last closed period again, with a reason.
func (h *Hotel) ReopenMonth(ctx context.Context, id int64, reason string, by Actor) (LedgerClose, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 200 {
		return LedgerClose{}, invalid("give a short reason")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		list, err := closesWhere(tx, `reopened = 0 ORDER BY to_date DESC LIMIT 1`)
		if err != nil {
			return err
		}
		if len(list) == 0 || list[0].ID != id {
			return &Error{"bad_state", "only the last closed month can be reopened"}
		}
		// Late changes were brought into an open month because this one was
		// closed. Reopened, the month shows them itself: they'd count twice.
		var number string
		err = tx.QueryRow(`SELECT number FROM journals WHERE status = 'posted' AND kind = 'late' AND reversal_of = 0 AND reversed_by = 0 AND date >= ?
			ORDER BY id DESC LIMIT 1`, list[0].To).Scan(&number)
		if err == nil {
			return &Error{"bad_state", "reverse " + number + " first: it holds changes to closed months, and they would count twice"}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		now := h.now()
		if _, err := tx.Exec(`UPDATE ledger_closes SET reopened = 1, reopen_reason = ?, reopened_name = ?, updated_at = ? WHERE id = ?`,
			reason, by.Name, ts(now), id); err != nil {
			return err
		}
		return logChange(tx, now, "ledger_closes", id)
	})
	if err != nil {
		return LedgerClose{}, err
	}
	list, err := closesWhere(h.db, `id = ?`, id)
	if err != nil {
		return LedgerClose{}, err
	}
	return list[0], nil
}

// BringLateChanges posts one journal, dated today, with everything that
// changed in closed months and isn't in an open one yet.
func (h *Hotel) BringLateChanges(ctx context.Context, by Actor) (Journal, error) {
	var id int64
	err := h.write(ctx, func(tx *sql.Tx) error {
		net, days, err := h.lateChanges(tx)
		if err != nil {
			return err
		}
		if len(net) == 0 {
			return &Error{"bad_state", "nothing has changed in the closed months"}
		}
		j := Journal{Date: h.Today(), Kind: "late", Memo: "Changes to closed months"}
		if len(days) > 0 {
			j.Memo += ", " + plainDay(days[0].Date) + " to " + plainDay(days[len(days)-1].Date)
		}
		var total int64
		for _, k := range sortedKeys(net) {
			j.Lines = append(j.Lines, JournalLine{Key: k, Kobo: net[k]})
			total += max(net[k], 0)
		}
		if id, err = h.putJournal(tx, j, "waiting", total, by); err != nil {
			return err
		}
		return h.post(tx, id, by)
	})
	if err != nil {
		return Journal{}, err
	}
	return h.WrittenJournal(ctx, id)
}
