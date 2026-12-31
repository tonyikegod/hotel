package hotel

// The equipment list and its depreciation (T223). The hotel says what each
// thing cost, what it will be worth at the end, over how many months it is
// used up and from which month: none of that is decided here. The same amount
// is taken off every month, to the kobo by the last one. A month's
// depreciation is an ordinary journal that somebody approves.

import (
	"context"
	"database/sql"
	"fmt"
	"math/big"
	"strings"
	"time"
)

// Equipment is one thing on the list.
type Equipment struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Account    string `json:"account"`
	DepAccount string `json:"dep_account"`
	CostKobo   int64  `json:"cost_kobo"`
	EndKobo    int64  `json:"end_kobo"`
	BeforeKobo int64  `json:"before_kobo"`
	Months     int    `json:"months"`
	FirstMonth string `json:"first_month"`
	BoughtOn   string `json:"bought_on"`
	Place      string `json:"place"`
	Serial     string `json:"serial"`
	Note       string `json:"note"`
	Dropped    bool   `json:"dropped"`

	UsedKobo   int64  `json:"used_kobo"`   // before these books, and by posted journals
	WorthKobo  int64  `json:"worth_kobo"`  // cost less used up; 0 once it is gone
	MonthKobo  int64  `json:"month_kobo"`  // what a month takes off
	LastMonth  string `json:"last_month"`  // the last month taken off, posted or waiting
	GoneOn     string `json:"gone_on"`     // sold or scrapped
	GoneNumber string `json:"gone_number"` // by this journal
	pending    int64  // in journals still waiting
}

// usedBy is what is used up when n of its months are over: the same each
// month, and exactly all of it at the end.
func (e Equipment) usedBy(n int) int64 {
	n = min(max(n, 0), e.Months)
	base := big.NewInt(e.CostKobo - e.EndKobo - e.BeforeKobo)
	return e.BeforeKobo + base.Mul(base, big.NewInt(int64(n))).Div(base, big.NewInt(int64(e.Months))).Int64()
}

func monthsBetween(a, b string) int { // YYYY-MM
	x, _ := time.Parse("2006-01", a)
	y, _ := time.Parse("2006-01", b)
	return (y.Year()-x.Year())*12 + int(y.Month()) - int(x.Month())
}

const liveJournal = `j.status IN ('draft','waiting','posted') AND j.reversed_by = 0`

func equipment(q queryer, where string, args ...any) ([]Equipment, error) {
	rows, err := q.Query(`SELECT a.id, a.name, a.account, a.dep_account, a.cost_kobo, a.end_kobo, a.before_kobo, a.months, a.first_month, a.bought_on, a.place, a.serial, a.note, a.dropped,
		COALESCE((SELECT SUM(m.kobo) FROM ledger_asset_months m JOIN journals j ON j.id = m.journal_id WHERE m.asset_id = a.id AND `+liveJournal+` AND j.status = 'posted'), 0),
		COALESCE((SELECT SUM(m.kobo) FROM ledger_asset_months m JOIN journals j ON j.id = m.journal_id WHERE m.asset_id = a.id AND `+liveJournal+` AND j.status != 'posted'), 0),
		COALESCE((SELECT MAX(m.month) FROM ledger_asset_months m JOIN journals j ON j.id = m.journal_id WHERE m.asset_id = a.id AND `+liveJournal+`), ''),
		COALESCE((SELECT j.date || '|' || j.number FROM journals j WHERE j.source = 'gone:' || a.id AND `+liveJournal+`), '')
		FROM ledger_assets a WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Equipment{}
	for rows.Next() {
		var e Equipment
		var gone string
		if err := rows.Scan(&e.ID, &e.Name, &e.Account, &e.DepAccount, &e.CostKobo, &e.EndKobo, &e.BeforeKobo, &e.Months, &e.FirstMonth, &e.BoughtOn, &e.Place, &e.Serial,
			&e.Note, &e.Dropped, &e.UsedKobo, &e.pending, &e.LastMonth, &gone); err != nil {
			return nil, err
		}
		e.UsedKobo += e.BeforeKobo
		e.GoneOn, e.GoneNumber, _ = strings.Cut(gone, "|")
		if e.GoneOn == "" {
			e.WorthKobo = e.CostKobo - e.UsedKobo
		}
		e.MonthKobo = e.usedBy(1) - e.BeforeKobo
		out = append(out, e)
	}
	return out, rows.Err()
}

// EquipmentList is the list with its totals beside the books.
type EquipmentList struct {
	Items  []Equipment    `json:"items"`
	Checks []ControlCheck `json:"checks"` // costs and value used up, against each account
}

// Equipment reads the list.
func (h *Hotel) Equipment(ctx context.Context) (EquipmentList, error) {
	out := EquipmentList{Checks: []ControlCheck{}}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if out.Items, err = equipment(tx, `a.dropped = 0 ORDER BY a.name, a.id LIMIT 2000`); err != nil {
		return out, err
	}
	list := map[string]int64{}
	for _, e := range out.Items {
		if e.GoneOn != "" && !goneWaits(tx, e.GoneNumber) {
			continue
		}
		list[e.Account] += e.CostKobo
		list[e.DepAccount] -= e.UsedKobo
	}
	mark := addDays(h.Today(), 1)
	pos, err := h.positions(tx, []string{mark}, "", mark, nil)
	if err != nil {
		return out, err
	}
	accounts, err := chart(tx)
	if err != nil {
		return out, err
	}
	for _, a := range accounts {
		if v, books := list[a.Key], pos.at[mark].nets[a.Key]; a.Type == AccFixed && (v != 0 || books != 0) {
			out.Checks = append(out.Checks, ControlCheck{a.Key, a.Name, v, books, v == books})
		}
	}
	return out, nil
}

func goneWaits(q queryer, number string) bool {
	var status string
	q.QueryRow(`SELECT status FROM journals WHERE number = ?`, number).Scan(&status)
	return status != "posted"
}

// SaveEquipment adds (ID 0) or changes a thing. Once a month was taken off,
// its figures stay: drop it, or sell it, and enter it again.
func (h *Hotel) SaveEquipment(ctx context.Context, e Equipment, by Actor) (Equipment, error) {
	for _, s := range []*string{&e.Name, &e.Place, &e.Serial, &e.Note} {
		*s = strings.TrimSpace(*s)
	}
	_, err1 := time.Parse(dateLayout, e.BoughtOn)
	_, err2 := time.Parse("2006-01", e.FirstMonth)
	switch {
	case e.Name == "" || len(e.Name) > 120 || len(e.Place) > 120 || len(e.Serial) > 80 || len(e.Note) > 300:
		return e, invalid("give it a name, in up to 120 letters")
	case err1 != nil || e.BoughtOn > h.Today() || e.BoughtOn < "1950":
		return e, invalid("say when it was bought")
	case e.CostKobo <= 0 || e.CostKobo > maxLineKobo:
		return e, invalid("say what it cost")
	case e.EndKobo < 0 || e.BeforeKobo < 0 || e.EndKobo > e.CostKobo || e.BeforeKobo > e.CostKobo-e.EndKobo:
		return e, invalid("what is used up and what it is worth at the end can't be more than it cost")
	case e.Months < 1 || e.Months > 1200:
		return e, invalid("say over how many months it is used up")
	case err2 != nil || e.FirstMonth < e.BoughtOn[:7]:
		return e, invalid("its first month of depreciation can't be before it was bought")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		accounts, err := chart(tx)
		if err != nil {
			return err
		}
		cost, dep := false, false
		for _, a := range accounts {
			if a.Type == AccFixed && a.Active {
				isDep := strings.HasPrefix(a.Key, "std:dep:")
				cost = cost || a.Key == e.Account && !isDep
				dep = dep || a.Key == e.DepAccount && (isDep || a.Custom) && a.Key != e.Account
			}
		}
		if !cost || !dep {
			return invalid("choose what kind of equipment it is, and the account for its depreciation")
		}
		now := h.now()
		if e.ID == 0 {
			res, err := tx.Exec(`INSERT INTO ledger_assets (name, account, dep_account, cost_kobo, end_kobo, before_kobo, months, first_month, bought_on, place, serial, note, created_name, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, e.Name, e.Account, e.DepAccount, e.CostKobo, e.EndKobo, e.BeforeKobo, e.Months, e.FirstMonth, e.BoughtOn,
				e.Place, e.Serial, e.Note, by.Name, ts(now), ts(now))
			if err != nil {
				return err
			}
			e.ID, _ = res.LastInsertId()
			return logChange(tx, now, "ledger_assets", e.ID)
		}
		old, err := oneEquipment(tx, e.ID)
		if err != nil {
			return err
		}
		if (old.LastMonth != "" || old.GoneOn != "") && (e.Dropped || old.Account != e.Account || old.DepAccount != e.DepAccount || old.CostKobo != e.CostKobo || old.EndKobo != e.EndKobo ||
			old.BeforeKobo != e.BeforeKobo || old.Months != e.Months || old.FirstMonth != e.FirstMonth) {
			return &Error{"bad_state", "depreciation was already taken off it, so its figures can't change. Reverse those journals first"}
		}
		if _, err := tx.Exec(`UPDATE ledger_assets SET name = ?, account = ?, dep_account = ?, cost_kobo = ?, end_kobo = ?, before_kobo = ?, months = ?, first_month = ?, bought_on = ?,
			place = ?, serial = ?, note = ?, dropped = ?, updated_at = ? WHERE id = ?`, e.Name, e.Account, e.DepAccount, e.CostKobo, e.EndKobo, e.BeforeKobo, e.Months, e.FirstMonth, e.BoughtOn,
			e.Place, e.Serial, e.Note, e.Dropped, ts(now), e.ID); err != nil {
			return err
		}
		return logChange(tx, now, "ledger_assets", e.ID)
	})
	if err != nil {
		return e, err
	}
	return oneEquipment(h.db, e.ID)
}

func oneEquipment(q queryer, id int64) (Equipment, error) {
	list, err := equipment(q, `a.id = ?`, id)
	if err == nil && len(list) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return Equipment{}, err
	}
	return list[0], nil
}

// madeJournal writes a journal the system worked out, and posts it when the
// person may approve what they asked for; otherwise it waits.
func (h *Hotel) madeJournal(tx *sql.Tx, j Journal, source string, post bool, by Actor) (int64, error) {
	total, err := h.checkJournal(tx, &j)
	if err != nil {
		return 0, err
	}
	if err := monthOpen(tx, j.Date); err != nil {
		return 0, err
	}
	id, err := h.putJournal(tx, j, "waiting", total, by)
	if err != nil {
		return 0, err
	}
	now := h.now()
	if _, err := tx.Exec(`UPDATE journals SET source = ?, updated_at = ? WHERE id = ?`, source, ts(now), id); err != nil {
		return 0, err
	}
	set, err := ledgerSettings(tx)
	if err != nil {
		return 0, err
	}
	if post && !set.TwoPeople {
		return id, h.post(tx, id, by)
	}
	return id, logChange(tx, now, "journals", id)
}

// MonthDepreciation is a month's depreciation: what it would take off, or
// with write, the journal for it. A month that was skipped is caught up.
func (h *Hotel) MonthDepreciation(ctx context.Context, month string, write, post bool, by Actor) (list []Equipment, total int64, made Journal, err error) {
	first, perr := time.Parse("2006-01", month)
	today := h.Today()
	if perr != nil || month > today[:7] {
		return nil, 0, made, invalid("choose a month up to this one")
	}
	date := min(first.AddDate(0, 1, -1).Format(dateLayout), today)
	list = []Equipment{}
	work := func(tx *sql.Tx) (map[int64]int64, error) {
		var last string
		if err := tx.QueryRow(`SELECT COALESCE(MAX(m.month), '') FROM ledger_asset_months m JOIN journals j ON j.id = m.journal_id WHERE ` + liveJournal).Scan(&last); err != nil {
			return nil, err
		}
		if last != "" && month <= last {
			return nil, &Error{"bad_state", "depreciation is already written up to " + first.AddDate(0, monthsBetween(month, last), 0).Format("January 2006")}
		}
		all, err := equipment(tx, `a.dropped = 0 AND a.first_month <= ? ORDER BY a.account, a.name, a.id`, month)
		if err != nil {
			return nil, err
		}
		took := map[int64]int64{}
		for _, e := range all {
			if e.GoneOn != "" {
				continue
			}
			k := e.usedBy(monthsBetween(e.FirstMonth, month)+1) - e.UsedKobo - e.pending
			if k <= 0 {
				continue
			}
			e.MonthKobo = k
			took[e.ID], total = k, total+k
			list = append(list, e)
		}
		return took, nil
	}
	if !write {
		tx, err := h.db.BeginTx(ctx, nil)
		if err != nil {
			return nil, 0, made, err
		}
		defer tx.Rollback()
		_, err = work(tx)
		return list, total, made, err
	}
	var id int64
	err = h.write(ctx, func(tx *sql.Tx) error {
		took, err := work(tx)
		if err != nil {
			return err
		}
		if total == 0 {
			return invalid("nothing on the list loses value in that month")
		}
		byAccount := map[string]int64{}
		for _, e := range list {
			byAccount[e.DepAccount] -= took[e.ID]
		}
		name := first.Format("January 2006")
		j := Journal{Date: date, Kind: "adjusting", Memo: "Depreciation, " + name, Lines: []JournalLine{{Key: "exp:depreciation", Kobo: total, Memo: name}}}
		for _, k := range sortedKeys(byAccount) {
			j.Lines = append(j.Lines, JournalLine{Key: k, Kobo: byAccount[k], Memo: name})
		}
		if id, err = h.madeJournal(tx, j, "dep:"+month, post, by); err != nil {
			return err
		}
		for _, e := range list {
			res, err := tx.Exec(`INSERT INTO ledger_asset_months (asset_id, journal_id, month, kobo) VALUES (?, ?, ?, ?)`, e.ID, id, month, took[e.ID])
			if err != nil {
				return err
			}
			mid, _ := res.LastInsertId()
			if err := logChange(tx, h.now(), "ledger_asset_months", mid); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, 0, made, err
	}
	made, err = h.WrittenJournal(ctx, id)
	return list, total, made, err
}

// EquipmentGone writes the journal for something sold (gotKobo into account
// into) or scrapped (nothing). Its cost and what was used up leave the books,
// and the difference is a gain or a loss.
func (h *Hotel) EquipmentGone(ctx context.Context, id int64, date string, gotKobo int64, into, why string, post bool, by Actor) (Journal, error) {
	why = strings.TrimSpace(why)
	if gotKobo < 0 || gotKobo > maxLineKobo || why == "" || len(why) > 120 {
		return Journal{}, invalid("say what became of it, and what was paid for it")
	}
	var made int64
	err := h.write(ctx, func(tx *sql.Tx) error {
		e, err := oneEquipment(tx, id)
		if err != nil {
			return err
		}
		switch {
		case e.Dropped || e.GoneOn != "":
			return &Error{"bad_state", e.Name + " is already gone"}
		case e.pending != 0:
			return &Error{"bad_state", "a month of its depreciation still waits for approval. Approve or discard that first"}
		case date < e.BoughtOn || e.LastMonth != "" && date[:min(7, len(date))] < e.LastMonth:
			return invalid("it can't be gone before it was bought, or before the last month taken off it")
		}
		if gotKobo > 0 {
			accounts, err := chart(tx)
			if err != nil {
				return err
			}
			ok := false
			for _, a := range accounts {
				ok = ok || a.Key == into && (a.Type == AccMoney || clearing[a.Key])
			}
			if !ok {
				return invalid("choose where the money went")
			}
		}
		j := Journal{Date: date, Kind: "general", Memo: e.Name + ": " + why}
		add := func(key string, kobo int64) {
			if kobo != 0 {
				j.Lines = append(j.Lines, JournalLine{Key: key, Kobo: kobo, Memo: e.Name})
			}
		}
		add(into, gotKobo)
		add(e.DepAccount, e.UsedKobo)
		add(e.Account, -e.CostKobo)
		if diff := e.CostKobo - e.UsedKobo - gotKobo; diff > 0 {
			add("std:loss", diff)
		} else {
			add("std:gain", diff)
		}
		made, err = h.madeJournal(tx, j, fmt.Sprintf("gone:%d", id), post, by)
		return err
	})
	if err != nil {
		return Journal{}, err
	}
	return h.WrittenJournal(ctx, made)
}
