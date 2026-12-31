package hotel

// Budgets (T223): what the hotel plans to earn and spend in each month of a
// financial year, beside what the books say. A budget never touches the
// books. Changing one makes a new version, which somebody approves; the older
// ones are kept.

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// BudgetRow is one account, month by month. Income and costs are both
// written as amounts above zero.
type BudgetRow struct {
	Key    string    `json:"key"`
	Name   string    `json:"name"`
	Type   string    `json:"type"`
	Plan   [12]int64 `json:"plan"`
	Actual [12]int64 `json:"actual"`
}

// Budget is a year's plan and how it went.
type Budget struct {
	ID           int64       `json:"id"` // 0: none yet
	Year         int         `json:"year"`
	Version      int         `json:"version"`
	Status       string      `json:"status"`
	Note         string      `json:"note"`
	CreatedBy    int64       `json:"created_by"`
	CreatedName  string      `json:"created_name"`
	ApprovedName string      `json:"approved_name"`
	Months       []string    `json:"months"` // YYYY-MM, in the order of the year
	Over         int         `json:"over"`   // how many of them are over
	Rows         []BudgetRow `json:"rows"`
	Waiting      int         `json:"waiting"` // the newest version, when it waits for approval
}

// yearDays is a financial year: its first day and the day after its last.
func (h *Hotel) yearDays(q queryer, year int) (from, to string, err error) {
	set, err := ledgerSettings(q)
	if err != nil {
		return "", "", err
	}
	if year < 2000 || year > 2100 {
		return "", "", invalid("choose a year")
	}
	d := time.Date(year, time.Month(set.YearMonth), 1, 0, 0, 0, 0, time.UTC)
	return d.Format(dateLayout), d.AddDate(1, 0, 0).Format(dateLayout), nil
}

// Budget reads a year. version 0 is the approved one, or the newest if none
// is approved.
func (h *Hotel) Budget(ctx context.Context, year, version int) (Budget, error) {
	b := Budget{Year: year, Rows: []BudgetRow{}, Months: []string{}}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return b, err
	}
	defer tx.Rollback()
	from, to, err := h.yearDays(tx, year)
	if err != nil {
		return b, err
	}
	first := mustDate(from)
	for i := range 12 {
		m := first.AddDate(0, i, 0).Format("2006-01")
		b.Months = append(b.Months, m)
		if m < h.Today()[:7] {
			b.Over++
		}
	}
	err = tx.QueryRow(`SELECT id, version, status, note, created_by, created_name, approved_name FROM ledger_budgets WHERE year = ?1 AND (version = ?2 OR ?2 = 0)
		ORDER BY status = 'approved' DESC, version DESC LIMIT 1`, year, version).Scan(&b.ID, &b.Version, &b.Status, &b.Note, &b.CreatedBy, &b.CreatedName, &b.ApprovedName)
	if errors.Is(err, sql.ErrNoRows) && version == 0 {
		err = nil
	} else if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return b, err
	}
	if err := tx.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM ledger_budgets WHERE year = ? AND status = 'waiting'`, year).Scan(&b.Waiting); err != nil {
		return b, err
	}
	accounts, err := chart(tx)
	if err != nil {
		return b, err
	}
	at := map[string]*BudgetRow{}
	for _, a := range accounts {
		if earns(a.Type) {
			at[a.Key] = &BudgetRow{Key: a.Key, Name: a.Name, Type: a.Type}
		}
	}
	rows, err := tx.Query(`SELECT account, month, kobo FROM ledger_budget_lines WHERE budget_id = ?`, b.ID)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var month int
		var kobo int64
		if err := rows.Scan(&key, &month, &kobo); err != nil {
			return b, err
		}
		if at[key] != nil {
			at[key].Plan[month-1] = kobo
		}
	}
	if err := rows.Err(); err != nil {
		return b, err
	}
	rows.Close()
	list, err := h.totals(tx, from, to)
	if err != nil {
		return b, err
	}
	for _, e := range list {
		i := monthsBetween(from[:7], e.Date[:7])
		for _, l := range e.Lines {
			if r := at[l.Key]; r != nil {
				if r.Type == AccIncome || r.Type == AccOtherIncome {
					r.Actual[i] -= l.Kobo
				} else {
					r.Actual[i] += l.Kobo
				}
			}
		}
	}
	for _, a := range accounts {
		if r := at[a.Key]; r != nil && (r.Plan != [12]int64{} || r.Actual != [12]int64{}) {
			b.Rows = append(b.Rows, *r)
		}
	}
	return b, nil
}

// SaveBudget keeps a new version of a year's plan.
func (h *Hotel) SaveBudget(ctx context.Context, year int, rows []BudgetRow, note string, approve, mayApprove bool, by Actor) (Budget, error) {
	note = strings.TrimSpace(note)
	if len(note) > 200 || len(rows) > 700 {
		return Budget{}, invalid("the note is too long")
	}
	var version int
	err := h.write(ctx, func(tx *sql.Tx) error {
		if _, _, err := h.yearDays(tx, year); err != nil {
			return err
		}
		accounts, err := chart(tx)
		if err != nil {
			return err
		}
		types, seen, any := typesOf(accounts), map[string]bool{}, false
		for _, r := range rows {
			if !earns(types[r.Key]) || seen[r.Key] {
				return invalid("a budget has income and costs, each account once")
			}
			seen[r.Key] = true
			for _, k := range r.Plan {
				if k < 0 || k > maxLineKobo {
					return invalid("a planned amount isn't possible; check the numbers")
				}
				any = any || k > 0
			}
		}
		if !any {
			return invalid("plan something first")
		}
		if err := tx.QueryRow(`SELECT COALESCE(MAX(version), 0) + 1 FROM ledger_budgets WHERE year = ?`, year).Scan(&version); err != nil {
			return err
		}
		now := h.now()
		// An older draft nobody approved gives way.
		if err := h.budgetsReplaced(tx, now, year, "waiting"); err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO ledger_budgets (year, version, status, note, created_by, created_name, created_at, updated_at) VALUES (?, ?, 'waiting', ?, ?, ?, ?, ?)`,
			year, version, note, by.ID, by.Name, ts(now), ts(now))
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		if err := logChange(tx, now, "ledger_budgets", id); err != nil {
			return err
		}
		for _, r := range rows {
			for i, k := range r.Plan {
				if k == 0 {
					continue
				}
				res, err := tx.Exec(`INSERT INTO ledger_budget_lines (budget_id, account, month, kobo) VALUES (?, ?, ?, ?)`, id, r.Key, i+1, k)
				if err != nil {
					return err
				}
				line, _ := res.LastInsertId()
				if err := logChange(tx, now, "ledger_budget_lines", line); err != nil {
					return err
				}
			}
		}
		set, err := ledgerSettings(tx)
		if err != nil {
			return err
		}
		if approve && mayApprove && !set.TwoPeople {
			return h.approveBudget(tx, year, version, by)
		}
		return nil
	})
	if err != nil {
		return Budget{}, err
	}
	return h.Budget(ctx, year, version)
}

func (h *Hotel) budgetsReplaced(tx *sql.Tx, now time.Time, year int, status string) error {
	ids, err := idsOf(tx, `SELECT id FROM ledger_budgets WHERE year = ? AND status = ?`, year, status)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := tx.Exec(`UPDATE ledger_budgets SET status = 'replaced', updated_at = ? WHERE id = ?`, ts(now), id); err != nil {
			return err
		}
		if err := logChange(tx, now, "ledger_budgets", id); err != nil {
			return err
		}
	}
	return nil
}

// ApproveBudget makes a waiting version the year's budget.
func (h *Hotel) ApproveBudget(ctx context.Context, year, version int, by Actor) (Budget, error) {
	if err := h.write(ctx, func(tx *sql.Tx) error { return h.approveBudget(tx, year, version, by) }); err != nil {
		return Budget{}, err
	}
	return h.Budget(ctx, year, version)
}

func (h *Hotel) approveBudget(tx *sql.Tx, year, version int, by Actor) error {
	var id, writer int64
	err := tx.QueryRow(`SELECT id, created_by FROM ledger_budgets WHERE year = ? AND version = ? AND status = 'waiting'`, year, version).Scan(&id, &writer)
	if errors.Is(err, sql.ErrNoRows) {
		return &Error{"bad_state", "that budget isn't waiting for approval any more"}
	}
	if err != nil {
		return err
	}
	set, err := ledgerSettings(tx)
	if err != nil {
		return err
	}
	if set.TwoPeople && writer == by.ID {
		return &Error{"not_allowed", "somebody else has to approve what you wrote"}
	}
	now := h.now()
	if err := h.budgetsReplaced(tx, now, year, "approved"); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE ledger_budgets SET status = 'approved', approved_name = ?, updated_at = ? WHERE id = ?`, by.Name, ts(now), id); err != nil {
		return err
	}
	return logChange(tx, now, "ledger_budgets", id)
}
