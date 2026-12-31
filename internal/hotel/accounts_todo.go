package hotel

import "context"

// AccountsTodo is one thing somebody should look at in Accounts. Tab is the
// page it is put right on.
type AccountsTodo struct {
	Key  string `json:"key"`
	Tab  string `json:"tab"`
	N    int    `json:"n"`
	Kobo int64  `json:"kobo"`
	Name string `json:"name"` // the month, or the only account it is about
}

// AccountsTodoFor lists what waits for this person, most pressing first. It
// only counts: nothing is changed, and nothing is worked out twice. What
// they may not do anything about is left out.
func (h *Hotel) AccountsTodoFor(ctx context.Context, st Staff) ([]AccountsTodo, error) {
	out := []AccountsTodo{}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	set, err := ledgerSettings(tx)
	if err != nil {
		return nil, err
	}
	today := h.Today()
	if st.Can(PermLedgerPost) {
		mine := int64(0) // two people: nobody approves what they wrote
		if set.TwoPeople {
			mine = st.ID
		}
		for _, w := range []struct{ tab, from string }{
			{"journals", `journals d WHERE d.status = 'waiting'`},
			{"companies", `party_docs d JOIN ledger_parties p ON p.id = d.party_id WHERE d.status = 'waiting' AND p.kind = 'company'`},
			{"suppliers", `party_docs d JOIN ledger_parties p ON p.id = d.party_id WHERE d.status = 'waiting' AND p.kind = 'supplier'`},
			{"orders", `purchase_orders d WHERE d.status = 'waiting'`},
			{"budget", `ledger_budgets d WHERE d.status = 'waiting'`},
			{"departments", `share_rules d WHERE d.status = 'waiting'`},
			{"counts", `stock_openings d WHERE d.status = 'waiting'`},
			{"sorting", `stock_policies d WHERE d.status = 'waiting'`},
		} {
			t := AccountsTodo{Key: "approve", Tab: w.tab}
			if err := tx.QueryRow(`SELECT COUNT(*) FROM `+w.from+` AND (?1 = 0 OR d.created_by != ?1)`, mine).Scan(&t.N); err != nil {
				return nil, err
			}
			if t.N > 0 {
				out = append(out, t)
			}
		}
	}
	if st.Can(PermLedgerWrite) {
		for _, p := range []struct{ kind, key, tab, by string }{
			{"company", "late", "companies", addDays(today, -1)},
			{"supplier", "pay", "suppliers", addDays(today, 3)},
		} {
			t := AccountsTodo{Key: p.key, Tab: p.tab}
			if err := tx.QueryRow(`SELECT COUNT(DISTINCT party_id), COALESCE(SUM(open), 0), COALESCE(CASE WHEN COUNT(DISTINCT party_id) = 1 THEN MAX(name) END, '') FROM (
				SELECT d.party_id, p.name, d.kobo - `+settledOf+` AS open
				FROM party_docs d JOIN ledger_parties p ON p.id = d.party_id
				WHERE p.kind = ? AND d.status = 'approved' AND d.kind IN ('charge','bill','opening') AND d.disputed = '' AND d.due_date != '' AND d.due_date <= ?)
				WHERE open > 0`, p.kind, p.by).Scan(&t.N, &t.Kobo, &t.Name); err != nil {
				return nil, err
			}
			if t.N > 0 {
				out = append(out, t)
			}
		}
		u, err := h.unbilled(tx, today)
		if err != nil {
			return nil, err
		}
		t := AccountsTodo{Key: "unbilled", Tab: "unbilled", Kobo: u.NotBilled}
		for _, r := range u.Rows {
			if r.DiffKobo > 0 {
				t.N++
			}
		}
		if t.N > 0 {
			out = append(out, t)
		}
		for _, c := range []AccountsTodo{{Key: "cost", Tab: "deliveries"}, {Key: "bank", Tab: "bank"}} {
			q := `SELECT COUNT(*) FROM bank_statements WHERE status = 'open'`
			if c.Key == "cost" {
				q = `SELECT COUNT(*) FROM stock_journal j WHERE j.units > 0 AND j.kind = 'receive'
					AND j.id > (SELECT after_id FROM stock_openings WHERE status = 'approved' ORDER BY id DESC LIMIT 1)
					AND NOT EXISTS (SELECT 1 FROM stock_costs c WHERE c.journal_id = j.id AND c.undone = 0)`
			}
			if err := tx.QueryRow(q).Scan(&c.N); err != nil {
				return nil, err
			}
			if c.N > 0 {
				out = append(out, c)
			}
		}
	}
	last := mustDate(today[:8]+"01").AddDate(0, -1, 0).Format("2006-01")
	if st.Can(PermPayroll) { // only a hotel that began writing salaries here is told one is missing
		t := AccountsTodo{Key: "salaries", Tab: "salaries", N: 1, Name: last}
		var used, done bool
		if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM payroll_lines WHERE month < ?1), EXISTS (SELECT 1 FROM journals j WHERE j.source = 'pay:' || ?1 AND `+liveJournal+`)`, last).Scan(&used, &done); err != nil {
			return nil, err
		}
		if used && !done {
			out = append(out, t)
		}
	}
	if st.Can(PermLedgerClose) {
		from, to, err := h.nextClose(tx)
		if err != nil {
			return nil, err
		}
		if to != "" {
			t := AccountsTodo{Key: "close", Tab: "closing", Name: from[:7]}
			for m := mustDate(from[:8] + "01"); m.AddDate(0, 1, 0).Format(dateLayout) <= today; m = m.AddDate(0, 1, 0) {
				t.N++
			}
			out = append(out, t)
		}
	}
	return out, nil
}
