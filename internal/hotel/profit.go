package hotel

// Profit by department (T226): the books of a period, shared among the parts
// of the hotel that earn. It only reads the books, and its total is always
// theirs, to the kobo.
//
// Income has a department of its own. A cost has one only when a rule the
// hotel approved gives it one, or when it is a month's salaries written by
// department (payroll.go). What no rule covers is shown as "not given to a
// department": it is never spread quietly.

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"
)

// Centres that aren't an outlet ("outlet:3").
const (
	centreRooms    = "rooms"
	centreServices = "services"
	centreShared   = "shared"
	centreNone     = ""
)

// Centre is a part of the hotel income and costs can belong to.
type Centre struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

func centres(q queryer) ([]Centre, error) {
	out := []Centre{{centreRooms, "Rooms"}}
	rows, err := q.Query(`SELECT 'outlet:' || id, name FROM outlets ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c Centre
		if err := rows.Scan(&c.Key, &c.Name); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return append(out, Centre{centreServices, "Laundry and other services"}, Centre{centreShared, "Shared by the whole hotel"}), rows.Err()
}

// ownCentre is the department an account belongs to by what it is.
func ownCentre(key string) (string, bool) {
	switch {
	case strings.HasPrefix(key, "rooms:"), key == "kept":
		return centreRooms, true
	case strings.HasPrefix(key, "sales:"):
		return "outlet:" + key[len("sales:"):], true
	case key == "charges":
		return centreServices, true
	}
	return "", false
}

// ShareLine gives part of an account to a department.
type ShareLine struct {
	Account string `json:"account"`
	Centre  string `json:"centre"`
	BP      int64  `json:"bp"` // 10000: all of it
}

// ShareRule is how costs are shared from a day on.
type ShareRule struct {
	ID           int64       `json:"id"`
	FromDate     string      `json:"from_date"`
	Status       string      `json:"status"`
	Spread       string      `json:"spread"` // shared costs: none (shown apart) or income (by what each earns)
	Note         string      `json:"note"`
	CreatedBy    int64       `json:"created_by"`
	CreatedName  string      `json:"created_name"`
	ApprovedName string      `json:"approved_name"`
	CreatedAt    string      `json:"created_at"`
	Lines        []ShareLine `json:"lines"`
}

func shareRules(q queryer, where string, args ...any) ([]ShareRule, error) {
	rows, err := q.Query(`SELECT r.id, r.from_date, r.status, r.spread, r.note, r.created_by, r.created_name, r.approved_name, r.created_at, l.account, l.centre, l.bp
		FROM share_rules r LEFT JOIN share_rule_lines l ON l.rule_id = r.id WHERE `+where+`, l.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ShareRule{}
	for rows.Next() {
		r := ShareRule{Lines: []ShareLine{}}
		var acc, centre sql.NullString
		var bp sql.NullInt64
		if err := rows.Scan(&r.ID, &r.FromDate, &r.Status, &r.Spread, &r.Note, &r.CreatedBy, &r.CreatedName, &r.ApprovedName, &r.CreatedAt, &acc, &centre, &bp); err != nil {
			return nil, err
		}
		if n := len(out); n == 0 || out[n-1].ID != r.ID {
			out = append(out, r)
		}
		if acc.Valid {
			last := &out[len(out)-1]
			last.Lines = append(last.Lines, ShareLine{acc.String, centre.String, bp.Int64})
		}
	}
	return out, rows.Err()
}

// SharingRules are the versions there are, newest first, with the
// departments and accounts a rule can use.
type SharingRules struct {
	Rules    []ShareRule     `json:"rules"`
	Centres  []Centre        `json:"centres"`
	Accounts []LedgerAccount `json:"accounts"`
}

// ShareRules lists the versions of the sharing rules.
func (h *Hotel) ShareRules(ctx context.Context) (SharingRules, error) {
	var out SharingRules
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if out.Rules, err = shareRules(tx, `r.id IN (SELECT id FROM share_rules ORDER BY id DESC LIMIT 20) ORDER BY r.id DESC`); err != nil {
		return out, err
	}
	if out.Centres, err = centres(tx); err != nil {
		return out, err
	}
	all, err := chart(tx)
	for _, a := range all {
		if _, own := ownCentre(a.Key); earns(a.Type) && !own {
			out.Accounts = append(out.Accounts, a)
		}
	}
	return out, err
}

// SaveShareRule writes a new version of the rules. It counts from a day on,
// once approved, and never for a month that is closed.
func (h *Hotel) SaveShareRule(ctx context.Context, r ShareRule, approve, mayApprove bool, by Actor) (ShareRule, error) {
	r.Note = strings.TrimSpace(r.Note)
	d, perr := time.Parse(dateLayout, r.FromDate)
	switch {
	case perr != nil || d.Day() != 1:
		return r, invalid("choose the month it starts")
	case r.Spread != "none" && r.Spread != "income":
		return r, invalid("choose what happens to shared costs")
	case r.Note == "" || len(r.Note) > 300:
		return r, invalid("say why the costs are shared this way")
	case len(r.Lines) == 0 || len(r.Lines) > 500:
		return r, invalid("give at least one account to a department")
	}
	var id int64
	err := h.write(ctx, func(tx *sql.Tx) error {
		if err := monthOpen(tx, r.FromDate); err != nil {
			return err
		}
		accounts, err := chart(tx)
		if err != nil {
			return err
		}
		types, names := typesOf(accounts), map[string]string{}
		for _, a := range accounts {
			names[a.Key] = a.Name
		}
		known, err := centres(tx)
		if err != nil {
			return err
		}
		sum, seen := map[string]int64{}, map[ShareLine]bool{}
		for _, l := range r.Lines {
			_, own := ownCentre(l.Account)
			pair := ShareLine{Account: l.Account, Centre: l.Centre}
			switch {
			case !earns(types[l.Account]) || own:
				return invalid("that account can't be shared")
			case !slices.ContainsFunc(known, func(c Centre) bool { return c.Key == l.Centre }):
				return invalid("choose the department for %s", names[l.Account])
			case l.BP <= 0 || l.BP > 10000 || seen[pair]:
				return invalid("check the shares of %s", names[l.Account])
			}
			seen[pair] = true
			sum[l.Account] += l.BP
		}
		for k, n := range sum {
			if n != 10000 {
				return invalid("the shares of %s must add up to 100%%", names[k])
			}
		}
		now := h.now()
		if err := h.setStatus(tx, now, "share_rules", "waiting", "refused"); err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO share_rules (from_date, status, spread, note, created_by, created_name, created_at, updated_at) VALUES (?, 'waiting', ?, ?, ?, ?, ?, ?)`,
			r.FromDate, r.Spread, r.Note, by.ID, by.Name, ts(now), ts(now))
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		if err := logChange(tx, now, "share_rules", id); err != nil {
			return err
		}
		for _, l := range r.Lines {
			res, err := tx.Exec(`INSERT INTO share_rule_lines (rule_id, account, centre, bp) VALUES (?, ?, ?, ?)`, id, l.Account, l.Centre, l.BP)
			if err != nil {
				return err
			}
			line, _ := res.LastInsertId()
			if err := logChange(tx, now, "share_rule_lines", line); err != nil {
				return err
			}
		}
		set, err := ledgerSettings(tx)
		if err != nil {
			return err
		}
		if approve && mayApprove && !set.TwoPeople {
			return h.endShareRule(tx, id, false, by)
		}
		return nil
	})
	if err != nil {
		return r, err
	}
	return h.shareRule(id)
}

func (h *Hotel) shareRule(id int64) (ShareRule, error) {
	list, err := shareRules(h.db, `r.id = ? ORDER BY r.id`, id)
	if err == nil && len(list) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return ShareRule{}, err
	}
	return list[0], nil
}

// EndShareRule approves waiting rules, or refuses them.
func (h *Hotel) EndShareRule(ctx context.Context, id int64, refuse bool, by Actor) (ShareRule, error) {
	if err := h.write(ctx, func(tx *sql.Tx) error { return h.endShareRule(tx, id, refuse, by) }); err != nil {
		return ShareRule{}, err
	}
	return h.shareRule(id)
}

func (h *Hotel) endShareRule(tx *sql.Tx, id int64, refuse bool, by Actor) error {
	var from, status string
	err := tx.QueryRow(`SELECT from_date, status FROM share_rules WHERE id = ?`, id).Scan(&from, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	to := "approved"
	if refuse {
		if to = "refused"; status != "waiting" {
			return &Error{"bad_state", "those rules aren't waiting for approval any more"}
		}
	} else if err := h.waitingFor(tx, "share_rules", "that rule", id, by); err != nil {
		return err
	} else if err := monthOpen(tx, from); err != nil {
		return err
	}
	now := h.now()
	if _, err := tx.Exec(`UPDATE share_rules SET status = ?, approved_name = ?, updated_at = ? WHERE id = ?`, to, by.Name, ts(now), id); err != nil {
		return err
	}
	return logChange(tx, now, "share_rules", id)
}

// ---- the report ----

// share splits k by weight so the parts add up to k exactly: each gets its
// whole kobo, and the kobo left go to the largest remainders.
func share(k int64, weights []int64) []int64 {
	out := make([]int64, len(weights))
	var total int64
	for _, w := range weights {
		total += w
	}
	if total <= 0 || k == 0 {
		return out
	}
	sign, n := int64(1), k
	if k < 0 {
		sign, n = -1, -k
	}
	type rest struct {
		i int
		r int64
	}
	var rests []rest
	left := n
	for i, w := range weights {
		if w <= 0 {
			continue
		}
		q, r := mulDiv(n, w, total)
		out[i], left = q, left-q
		rests = append(rests, rest{i, r})
	}
	sort.SliceStable(rests, func(a, b int) bool { return rests[a].r > rests[b].r })
	for _, x := range rests {
		if left == 0 {
			break
		}
		out[x.i]++
		left--
	}
	for i := range out {
		out[i] *= sign
	}
	return out
}

// CentreLine is one account in a department.
type CentreLine struct {
	Key        string `json:"key"`
	Name       string `json:"name"`
	Income     bool   `json:"income"`
	Kobo       int64  `json:"kobo"` // income or cost, the way it is usually read
	BudgetKobo int64  `json:"budget_kobo"`
}

// CentreProfit is what one department earned.
type CentreProfit struct {
	Centre
	IncomeKobo int64        `json:"income_kobo"`
	CostKobo   int64        `json:"cost_kobo"`
	OwnKobo    int64        `json:"own_kobo"`    // income less its own costs
	SharedKobo int64        `json:"shared_kobo"` // its part of the shared costs
	ProfitKobo int64        `json:"profit_kobo"`
	BudgetKobo int64        `json:"budget_kobo"` // the profit planned, before shared costs
	MarginBP   int64        `json:"margin_bp"`   // own profit in hundredths of a percent of income
	Lines      []CentreLine `json:"lines"`
}

// CentreReport is the hotel's profit by department.
type CentreReport struct {
	From      string         `json:"from"`
	To        string         `json:"to"` // not included
	Centres   []CentreProfit `json:"centres"`
	Total     CentreProfit   `json:"total"`
	Rules     []ShareRule    `json:"rules"` // used in the period
	NoRule    bool           `json:"no_rule"`
	HasBudget bool           `json:"has_budget"`

	RoomsSold  int   `json:"rooms_sold"`
	RoomsAvail int   `json:"rooms_available"`
	RevPARKobo int64 `json:"revpar_kobo"` // room income for each room there was, each night
	ProfitPAR  int64 `json:"profit_par_kobo"`
}

// payrollMatches compares the unsigned allocations with either the expense
// or its reversal. Subtract each amount so a bad total cannot wrap around.
func payrollMatches(posted int64, parts map[string]int64) bool {
	remaining := abs64(posted)
	for _, k := range parts {
		if k < 0 || k > remaining {
			return false
		}
		remaining -= k
	}
	return remaining == 0
}

// ProfitByCentre works a period out.
func (h *Hotel) ProfitByCentre(ctx context.Context, from, to string) (CentreReport, error) {
	out := CentreReport{From: from, To: to, Centres: []CentreProfit{}, Rules: []ShareRule{}}
	if _, _, err := h.period(from, to); err != nil {
		return out, err
	}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	// Count only nights on the same snapshot as the books. The full
	// performance report also groups folio receipts and POS sales.
	if err := tx.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM rooms WHERE active = 1) * CAST(julianday(?2) - julianday(?1) AS INTEGER),
		COALESCE(SUM(CAST(julianday(min(check_out, ?2)) - julianday(max(check_in, ?1)) AS INTEGER)), 0)
		FROM bookings WHERE check_in < ?2 AND check_out > ?1 AND check_out > check_in
		AND status NOT IN ('cancelled', 'no_show', 'hold')`, from, to).Scan(&out.RoomsAvail, &out.RoomsSold); err != nil {
		return out, err
	}
	accounts, err := chart(tx)
	if err != nil {
		return out, err
	}
	known, err := centres(tx)
	if err != nil {
		return out, err
	}
	known = append(known, Centre{centreNone, "Not given to a department"})
	rules, err := shareRules(tx, `r.status = 'approved' AND r.from_date < ? ORDER BY r.from_date, r.id`, to)
	if err != nil {
		return out, err
	}
	types := typesOf(accounts)
	place := map[string]int{}
	for i, c := range known {
		place[c.Key] = i
	}
	ruleOn := func(date string) int {
		return sort.Search(len(rules), func(i int) bool { return rules[i].FromDate > date }) - 1
	}
	split := make([]map[string][]ShareLine, len(rules))
	for i, r := range rules {
		split[i] = map[string][]ShareLine{}
		for _, l := range r.Lines {
			split[i][l.Account] = append(split[i][l.Account], l)
		}
	}
	type cell struct {
		centre int
		key    string
	}
	books, plan := map[cell]int64{}, map[cell]int64{}
	// Amounts are added up by rule before they are shared, so rounding never
	// grows with the number of entries.
	type heap struct {
		rule int
		key  string
	}
	give := func(into map[cell]int64, heaps map[heap]int64, sharedBy map[int]int64) {
		for hp, k := range heaps {
			if c, own := ownCentre(hp.key); own {
				i, ok := place[c]
				if !ok {
					i = place[centreNone]
				}
				into[cell{i, hp.key}] += k
				continue
			}
			var lines []ShareLine
			if hp.rule >= 0 {
				lines = split[hp.rule][hp.key]
			}
			if len(lines) == 0 {
				into[cell{place[centreNone], hp.key}] += k
				continue
			}
			w := make([]int64, len(lines))
			for i, l := range lines {
				w[i] = l.BP
			}
			for i, part := range share(k, w) {
				c, ok := place[lines[i].Centre]
				if !ok {
					c = place[centreNone]
				}
				into[cell{c, hp.key}] += part
				if sharedBy != nil && c == place[centreShared] {
					sharedBy[hp.rule] += part
				}
			}
		}
	}
	pay, err := payrollShares(tx, from, to)
	if err != nil {
		return out, err
	}
	list, err := h.totals(tx, from, to)
	if err != nil {
		return out, err
	}
	heaps, used := map[heap]int64{}, map[int]bool{}
	sharedBy := map[int]int64{} // shared costs by rule: each version says what happens to them
	for _, e := range list {
		rule := ruleOn(e.Date)
		for _, l := range e.Lines {
			if !earns(types[l.Key]) {
				continue
			}
			if e.Kind == "journal" {
				if own, ok := pay[e.id][l.Key]; ok { // salaries written by department
					sign := int64(1)
					if l.Kobo < 0 {
						sign = -1
					}
					if !payrollMatches(l.Kobo, own) {
						return out, errors.New("department salaries do not match the posted journal")
					}
					for c, k := range own {
						i, ok := place[c]
						if !ok {
							i = place[centreNone]
						}
						books[cell{i, l.Key}] += sign * k
						if c == centreShared {
							sharedBy[rule] += sign * k
							if k != 0 {
								used[rule] = true
							}
						}
					}
					continue
				}
			}
			heaps[heap{rule, l.Key}] += l.Kobo
			used[rule] = true
		}
	}
	give(books, heaps, sharedBy)
	for i, r := range rules {
		if used[i] {
			out.Rules = append(out.Rules, r)
		}
	}
	out.NoRule = len(out.Rules) == 0
	planned, has, err := h.budgetOver(tx, from, to)
	if err != nil {
		return out, err
	}
	out.HasBudget = has
	ph := map[heap]int64{}
	for month, byAccount := range planned {
		for key, k := range byAccount {
			ph[heap{ruleOn(month + "-01"), key}] += k
		}
	}
	give(plan, ph, nil)

	list2 := make([]CentreProfit, len(known))
	for i, c := range known {
		list2[i].Centre, list2[i].Lines = c, []CentreLine{}
	}
	out.Total.Lines = []CentreLine{}
	for _, a := range accounts {
		income := a.Type == AccIncome || a.Type == AccOtherIncome
		for i := range list2 {
			k, b := books[cell{i, a.Key}], plan[cell{i, a.Key}]
			if k == 0 && b == 0 {
				continue
			}
			p := &list2[i]
			if income { // the books keep income below zero; a budget above
				p.IncomeKobo -= k
				p.BudgetKobo += b
				p.Lines = append(p.Lines, CentreLine{a.Key, a.Name, true, -k, b})
			} else {
				p.CostKobo += k
				p.BudgetKobo -= b
				p.Lines = append(p.Lines, CentreLine{a.Key, a.Name, false, k, b})
			}
		}
	}
	shared := place[centreShared]
	earners := make([]int64, len(list2))
	for i := range list2 {
		if i != shared && known[i].Key != centreNone {
			earners[i] = max(0, list2[i].IncomeKobo)
		}
	}
	for r, k := range sharedBy {
		if r < 0 || rules[r].Spread != "income" {
			continue
		}
		var given int64
		for i, part := range share(k, earners) {
			list2[i].SharedKobo += part
			given += part
		}
		list2[shared].SharedKobo -= given
	}
	for i := range list2 {
		p := &list2[i]
		p.finish()
		if len(p.Lines) > 0 || p.SharedKobo != 0 {
			out.Centres = append(out.Centres, *p)
		}
		out.Total.IncomeKobo += p.IncomeKobo
		out.Total.CostKobo += p.CostKobo
		out.Total.SharedKobo += p.SharedKobo
		out.Total.BudgetKobo += p.BudgetKobo
	}
	out.Total.Name = "The whole hotel"
	out.Total.finish()
	if out.RoomsAvail > 0 {
		var rooms int64
		for _, p := range out.Centres {
			if p.Key == centreRooms {
				rooms = p.IncomeKobo
			}
		}
		out.RevPARKobo, out.ProfitPAR = perRoom(rooms, out.RoomsAvail), perRoom(out.Total.ProfitKobo, out.RoomsAvail)
	}
	return out, nil
}

func perRoom(k int64, n int) int64 {
	if n <= 0 {
		return 0
	}
	d := int64(n)
	q, r := k/d, k%d
	if abs64(r) >= d-abs64(r) {
		if r < 0 {
			return q - 1
		}
		return q + 1
	}
	return q
}

func (p *CentreProfit) finish() {
	p.OwnKobo = p.IncomeKobo - p.CostKobo
	p.ProfitKobo = p.OwnKobo - p.SharedKobo
	if p.IncomeKobo > 0 && abs64(p.OwnKobo)/p.IncomeKobo < 1000 { // beyond that a percentage says nothing
		q, r := mulDiv(abs64(p.OwnKobo), 10000, p.IncomeKobo)
		if r >= p.IncomeKobo-r {
			q++
		}
		if p.MarginBP = q; p.OwnKobo < 0 {
			p.MarginBP = -q
		}
	}
}

// budgetOver is the approved budget of a period made of whole months, by
// month and account. has is false when a month has no budget, or the period
// starts or ends inside a month: half a budget compared with a whole month
// would mislead.
func (h *Hotel) budgetOver(q queryer, from, to string) (map[string]map[string]int64, bool, error) {
	a, b := mustDate(from), mustDate(to)
	if a.Day() != 1 || b.Day() != 1 {
		return nil, false, nil
	}
	out := map[string]map[string]int64{}
	for m := a; m.Before(b); m = m.AddDate(0, 1, 0) {
		day := m.Format(dateLayout)
		found := false
		for _, year := range []int{m.Year(), m.Year() + 1, m.Year() - 1} {
			first, end, err := h.yearDays(q, year)
			if err != nil {
				return nil, false, err
			}
			if day < first || day >= end {
				continue
			}
			rows, err := q.Query(`SELECT l.account, l.kobo FROM ledger_budget_lines l JOIN ledger_budgets b ON b.id = l.budget_id
				WHERE b.year = ? AND b.status = 'approved' AND l.month = ?`, year, monthsBetween(first[:7], day[:7])+1)
			if err != nil {
				return nil, false, err
			}
			byAccount := map[string]int64{}
			for rows.Next() {
				var key string
				var k int64
				if err := rows.Scan(&key, &k); err != nil {
					rows.Close()
					return nil, false, err
				}
				byAccount[key] += k
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return nil, false, err
			}
			if len(byAccount) > 0 {
				out[day[:7]], found = byAccount, true
			}
			break
		}
		if !found {
			return nil, false, nil
		}
	}
	return out, len(out) > 0, nil
}
