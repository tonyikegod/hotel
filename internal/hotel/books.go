package hotel

// The hotel's books: a double-entry journal (T133).
//
// Nothing new is typed in. Every entry is worked out from records the hotel
// already keeps, and its debits equal its credits to the kobo:
//
//   - a guest's bill, day by day: each night stayed, other charges,
//     discounts and the taxes on them, against the guest accounts;
//   - money received from and refunded to guests;
//   - bar and restaurant orders, with the tax inside their prices;
//   - expenses, by category;
//   - what companies and suppliers owe and are paid (parties.go);
//   - cash over or short when a cashier's shift is closed.
//
// "Guest accounts" is what guests owe less what they paid ahead. Over a whole
// stay its movement is exactly the balance of the guest's bill.
//
// A tax is worked out on a whole bill, not on each night. So each day gets
// the tax on the bill so far, less the tax already counted: the days always
// add up to the bill's own tax, whatever the rounding.
//
// Room income follows the same rule as the reports (nights of bookings that
// are going ahead, the stay's total spread evenly), up to today. Money kept
// from a cancelled booking or a no-show is income on the arrival day, as in
// the tax report.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Kinds of account.
const (
	AccMoney     = "money"     // cash and bank
	AccAsset     = "asset"     // current assets
	AccLiability = "liability" // current liabilities
	AccIncome    = "income"
	AccExpense   = "expense"
)

// LedgerAccount is one account in the hotel's books.
type LedgerAccount struct {
	Key     string `json:"key"`
	Code    string `json:"code"`
	Name    string `json:"name"`
	Default string `json:"default"` // its name until the hotel gives it one
	Type    string `json:"type"`
	Use     string `json:"use"`    // what goes in it, in plain words
	Active  bool   `json:"active"` // offered when a journal is written
	Custom  bool   `json:"custom"` // made by the hotel
	Auto    bool   `json:"auto"`   // daily work fills it by itself

	usual string // its kind until the hotel files it elsewhere
}

// JournalLine is one side of an entry: more than 0 is a debit, less than 0 a
// credit.
type JournalLine struct {
	Key     string `json:"key"`
	Account string `json:"account"`
	Kobo    int64  `json:"kobo"`
	Memo    string `json:"memo"`

	guest string // the booking a line on the guest accounts belongs to
}

// JournalEntry is one balanced entry.
type JournalEntry struct {
	No    string        `json:"no"` // 261203-0007: the day, and its place in it
	Date  string        `json:"date"`
	Kind  string        `json:"kind"` // stay | payment | refund | sale | expense | company | supplier | shift | journal | held
	Ref   string        `json:"ref"`
	Memo  string        `json:"memo"`
	Lines []JournalLine `json:"lines"`

	id int64
}

var entryRank = map[string]int{"stay": 1, "sale": 2, "payment": 3, "refund": 4, "expense": 5, "company": 5, "supplier": 5, "shift": 6, "journal": 7, "held": 8}

func (e *JournalEntry) add(key string, kobo int64, memo string) {
	if kobo != 0 {
		e.Lines = append(e.Lines, JournalLine{Key: key, Kobo: kobo, Memo: memo})
	}
}

func (e *JournalEntry) guest(kobo int64, memo, booking string) {
	if kobo != 0 {
		e.Lines = append(e.Lines, JournalLine{Key: "guests", Kobo: kobo, Memo: memo, guest: booking})
	}
}

func (e *JournalEntry) sum() (net int64) {
	for _, l := range e.Lines {
		net += l.Kobo
	}
	return net
}

// moneyKey is the account money paid with method goes into.
func moneyKey(method string) string {
	switch method {
	case "cash", "pos", "transfer", "paystack":
		return method
	}
	return "other"
}

func taxKey(name string) string     { return "tax:" + strings.ToLower(strings.TrimSpace(name)) }
func expenseKey(name string) string { return "exp:" + strings.ToLower(name) }

// ---- the chart of accounts ----

// chart is every account the hotel can have entries in, in order of code.
func chart(q queryer) ([]LedgerAccount, error) {
	out := []LedgerAccount{
		{Key: "cash", Code: "1000", Default: "Cash on Hand", Type: AccMoney, Use: "Cash received and paid out"},
		{Key: "transfer", Code: "1010", Default: "Hotel Bank Account", Type: AccMoney, Use: "Bank transfers received and paid"},
		{Key: "pos", Code: "1020", Default: "POS Card Clearing", Type: AccAsset, Use: "Card payments, until the bank pays them in"},
		{Key: "paystack", Code: "1030", Default: "Paystack Clearing", Type: AccAsset, Use: "Online payments, until Paystack pays them in"},
		{Key: "other", Code: "1040", Default: "Other Payments Clearing", Type: AccAsset, Use: "Money paid some other way"},
		{Key: "guests", Code: "1200", Default: "Guest Accounts", Type: AccAsset, Use: "What guests owe, less what they paid ahead"},
		{Key: "kept", Code: "4190", Default: "Cancellation Income", Type: AccIncome, Use: "Kept from cancelled bookings and no-shows"},
		{Key: "charges", Code: "4400", Default: "Other Guest Charges", Type: AccIncome, Use: "Laundry, late check-out and other charges on bills"},
		{Key: "discounts", Code: "4900", Default: "Discounts on Bills", Type: AccIncome, Use: "Discounts on guests' bills (takes away from income)"},
		{Key: "bardiscounts", Code: "4910", Default: "Bar Discounts", Type: AccIncome, Use: "Discounts on bar and restaurant orders (takes away from income)"},
		{Key: "barvoids", Code: "4920", Default: "Bar Charges Cancelled", Type: AccIncome, Use: "Bar items taken off a room bill afterwards (takes away from income)"},
		{Key: "cashdiff", Code: "6990", Default: "Cash Over and Short", Type: AccExpense, Use: "Differences when a cash shift is closed"},
	}
	more := func(query string, make func(n int, id, name string) LedgerAccount) error {
		rows, err := q.Query(query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for n := 0; rows.Next(); n++ {
			var id, name string
			if err := rows.Scan(&id, &name); err != nil {
				return err
			}
			out = append(out, make(n, id, name))
		}
		return rows.Err()
	}
	if err := more(`SELECT id, name FROM room_types ORDER BY id`, func(n int, id, name string) LedgerAccount {
		return LedgerAccount{Key: "rooms:" + id, Code: strconv.Itoa(4000 + n), Default: "Rooms - " + name, Type: AccIncome, Use: "Nights stayed in " + name + " rooms"}
	}); err != nil {
		return nil, err
	}
	if err := more(`SELECT id, name FROM outlets ORDER BY id`, func(n int, id, name string) LedgerAccount {
		return LedgerAccount{Key: "sales:" + id, Code: strconv.Itoa(4200 + n), Default: "Sales - " + name, Type: AccIncome, Use: "Orders at " + name + ", before tax"}
	}); err != nil {
		return nil, err
	}
	if err := more(`SELECT MIN(id), name FROM taxes GROUP BY lower(trim(name)) ORDER BY 1`, func(n int, _, name string) LedgerAccount {
		return LedgerAccount{Key: taxKey(name), Code: strconv.Itoa(2200 + n), Default: strings.TrimSpace(name) + " Payable", Type: AccLiability, Use: name + " charged to guests, to be paid over"}
	}); err != nil {
		return nil, err
	}
	// lower() in SQLite only knows English letters; Go's knows them all, so
	// the grouping is done here.
	rows, err := q.Query(`SELECT category FROM expenses GROUP BY category ORDER BY MIN(id)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		k := expenseKey(name)
		if seen[k] {
			continue
		}
		seen[k] = true
		code := strconv.Itoa(6000 + len(seen) - 1)
		if std, ok := stdByKey[k]; ok {
			code = std.code
		}
		out = append(out, LedgerAccount{Key: k, Code: code, Default: name, Type: AccExpense, Use: "Expenses recorded as " + name})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	auto := map[string]bool{}
	for i := range out {
		out[i].Active, out[i].Auto = true, true
		auto[out[i].Key] = true
	}
	for _, std := range stdAccounts {
		if !auto[std.key] {
			out = append(out, std.account())
		}
	}

	type given struct {
		name, code, typ string
		active          bool
	}
	names := map[string]given{}
	nrows, err := q.Query(`SELECT key, name, code, type, active, custom FROM ledger_accounts ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer nrows.Close()
	for nrows.Next() {
		var k string
		var g given
		var custom bool
		if err := nrows.Scan(&k, &g.name, &g.code, &g.typ, &g.active, &custom); err != nil {
			return nil, err
		}
		names[k] = g
		if custom {
			out = append(out, LedgerAccount{Key: k, Default: g.name, Type: g.typ, Use: "Added by the hotel", Custom: true})
		}
	}
	if err := nrows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	// Two accounts may share a name on purpose (they become one in
	// QuickBooks), but only if they are the same kind: an expense category
	// called "Discounts on Bills" gets a name of its own. The hotel's own
	// names are settled first.
	kind := map[string]string{}
	for i := range out {
		a := &out[i]
		a.Default, a.usual = accountName(a.Default), a.Type
		if g, ok := names[a.Key]; ok {
			a.Name, a.Active = g.name, g.active
			if g.code != "" {
				a.Code = g.code
			}
			if g.typ != "" {
				a.Type = g.typ
			}
			kind[strings.ToLower(a.Name)] = a.Type
		}
	}
	// Accounts with entries keep the names they had before the ready-made
	// ones came: those give way.
	order := make([]int, 0, len(out))
	for _, first := range []bool{true, false} {
		for i := range out {
			if out[i].Auto == first {
				order = append(order, i)
			}
		}
	}
	for _, i := range order {
		a := &out[i]
		if a.Name != "" {
			continue
		}
		a.Name = a.Default
		for n := 1; ; n++ {
			t, taken := kind[strings.ToLower(a.Name)]
			if !taken || t == a.Type {
				break
			}
			label := strings.ReplaceAll(a.Type, "_", " ")
			a.Name = a.Default + " (" + label + ")"
			if n > 1 {
				a.Name = fmt.Sprintf("%s (%s %d)", a.Default, label, n)
			}
		}
		kind[strings.ToLower(a.Name)] = a.Type
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out, nil
}

// accountName leaves out what QuickBooks doesn't take in an account's name:
// a colon there means "sub-account of".
func accountName(s string) string {
	s = strings.NewReplacer(":", "-", `"`, "'", "₦", "N").Replace(s)
	return strings.TrimLeft(strings.Join(strings.Fields(s), " "), "=+-@")
}

// LedgerAccounts lists the hotel's accounts.
func (h *Hotel) LedgerAccounts(ctx context.Context) ([]LedgerAccount, error) {
	return chart(h.db)
}

// SaveLedgerAccount gives an account the name and number it has in the
// hotel's QuickBooks. An empty name puts the usual one back.
func (h *Hotel) SaveLedgerAccount(ctx context.Context, key, name, code string) ([]LedgerAccount, error) {
	return h.ChangeLedgerAccount(ctx, AccountChange{Key: key, Name: name, Code: code})
}

// AccountChange is what a hotel says about one of its accounts. An empty Key
// adds an account. An empty Type leaves its kind as it is.
type AccountChange struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Code   string `json:"code"`
	Type   string `json:"type"`
	Active *bool  `json:"active"`
}

// ChangeLedgerAccount renames, renumbers, files elsewhere, switches off or
// adds an account. Accounts are never deleted: past entries need them.
func (h *Hotel) ChangeLedgerAccount(ctx context.Context, c AccountChange) ([]LedgerAccount, error) {
	name, code := strings.TrimSpace(c.Name), strings.TrimSpace(c.Code)
	if len([]rune(name)) > 60 || len(code) > 7 {
		return nil, invalid("the name can have 60 letters and the number 7 digits")
	}
	if name != "" && accountName(name) != name {
		return nil, invalid(`leave : and " out of the name, and don't start it with = + - or @`)
	}
	if strings.Trim(code, "0123456789") != "" {
		return nil, invalid("the account number can only have digits")
	}
	if c.Type != "" && !accTypes[c.Type] {
		return nil, invalid("choose what kind of account it is")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		all, err := chart(tx)
		if err != nil {
			return err
		}
		var acc *LedgerAccount
		if c.Key == "" {
			if name == "" || code == "" || c.Type == "" {
				return invalid("a new account needs a name, a number and a kind")
			}
			var n int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM ledger_accounts WHERE custom = 1`).Scan(&n); err != nil {
				return err
			}
			if n >= 500 {
				return invalid("there are already 500 accounts of your own")
			}
			acc = &LedgerAccount{Key: "own:" + strconv.Itoa(n+1), Type: c.Type, usual: c.Type, Active: true, Custom: true}
			for _, o := range all {
				if strings.EqualFold(o.Name, name) {
					return invalid("there is already an account called %s", o.Name)
				}
			}
		}
		for i := range all {
			if all[i].Key == c.Key {
				acc = &all[i]
			}
		}
		if acc == nil {
			return ErrNotFound
		}
		if name == "" {
			name = acc.Default
		}
		typ := acc.Type
		if c.Type != "" {
			typ = c.Type
		}
		if !canBecome(acc.usual, typ) {
			return invalid("%s can't be moved to that part of the books", acc.Name)
		}
		if typ != acc.Type && (moneyKey(acc.Key) == acc.Key || acc.Key == "guests" || strings.HasPrefix(acc.Key, "std:") && !acc.Custom) {
			return invalid("%s stays where it is: the statements depend on it", acc.Name)
		}
		active := acc.Active
		if c.Active != nil {
			active = *c.Active
		}
		if !active && acc.Auto {
			return invalid("%s is filled by daily work, so it can't be switched off", acc.Name)
		}
		for _, o := range all {
			if o.Key == acc.Key {
				continue
			}
			if strings.EqualFold(o.Name, name) && o.Type != typ {
				return invalid("%s is already the name of another kind of account", o.Name)
			}
			if code != "" && o.Code == code && code != acc.Code && !strings.EqualFold(o.Name, name) {
				return invalid("%s already has the number %s", o.Name, code)
			}
		}
		stored := "" // the usual kind isn't stored, so a later release can better it
		if acc.Custom || typ != acc.usual {
			stored = typ
		}
		now := h.now()
		var id int64
		err = tx.QueryRow(`SELECT id FROM ledger_accounts WHERE key = ?`, acc.Key).Scan(&id)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			res, err := tx.Exec(`INSERT INTO ledger_accounts (key, name, code, type, active, custom, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
				acc.Key, name, code, stored, active, acc.Custom, ts(now))
			if err != nil {
				return err
			}
			id, _ = res.LastInsertId()
		case err != nil:
			return err
		default:
			if _, err := tx.Exec(`UPDATE ledger_accounts SET name = ?, code = ?, type = ?, active = ?, updated_at = ? WHERE id = ?`,
				name, code, stored, active, ts(now), id); err != nil {
				return err
			}
		}
		return logChange(tx, now, "ledger_accounts", id)
	})
	if err != nil {
		return nil, err
	}
	return chart(h.db)
}

// ---- the journal ----

// stayBooks is a booking whose bill changes in the period.
type stayBooks struct {
	id                              int64
	ref, status, in, out, room, typ string
	total, fee                      int64
	days                            map[string]*stayDay
}

// stayDay is what one day adds to a bill.
type stayDay struct {
	room, kept, bar int64 // bar: items charged to the room, already in the bar's sales
	lines           []JournalLine
	charges, less   int64
	number, typ     string // the room that night, when the guest changed room
}

func (s *stayBooks) day(d string) *stayDay {
	if s.days[d] == nil {
		s.days[d] = &stayDay{}
	}
	return s.days[d]
}

// books is the journal for the hotel days [from, to), never past today: the
// one source of every figure in Accounts. In a closed month it agrees with
// what was closed; anything that changed there since is held back by an entry
// of its own until it is brought into an open month (periods.go).
func (h *Hotel) books(q queryer, from, to string) ([]JournalEntry, error) {
	out, err := h.worked(q, from, to)
	if err != nil {
		return nil, err
	}
	held, err := heldBack(q, out, from, to)
	if err != nil {
		return nil, err
	}
	return numbered(append(out, held...))
}

// worked is the journal as the records stand now, whatever was closed.
func (h *Hotel) worked(q queryer, from, to string) ([]JournalEntry, error) {
	return h.workedWith(q, from, to, h.saleEntries, h.partyEntries)
}

// entriesOf finds one kind of entry in a period.
type entriesOf func(q queryer, rules []taxRule, from, to, fromUTC, toUTC string) ([]JournalEntry, error)

func (h *Hotel) workedWith(q queryer, from, to string, sales, parties entriesOf) ([]JournalEntry, error) {
	if _, _, err := h.period(from, to); err != nil {
		return nil, err
	}
	if next := addDays(h.Today(), 1); to > next {
		to = next
	}
	out := []JournalEntry{}
	if to <= from {
		return out, nil
	}
	fromUTC, _ := h.dayBoundsUTC(from)
	toUTC, _ := h.dayBoundsUTC(to)
	rules, err := loadTaxRules(q)
	if err != nil {
		return nil, err
	}
	for _, f := range []entriesOf{
		h.stayEntries, h.guestMoney, sales, h.expenseEntries, parties, h.shiftEntries, h.postedEntries,
	} {
		list, err := f(q, rules, from, to, fromUTC, toUTC)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	return out, nil
}

// numbered puts entries in order, checks that each balances and gives it its
// number.
func numbered(out []JournalEntry) ([]JournalEntry, error) {
	sort.SliceStable(out, func(i, j int) bool {
		a, b := &out[i], &out[j]
		if a.Date != b.Date {
			return a.Date < b.Date
		}
		if a.Kind != b.Kind {
			return entryRank[a.Kind] < entryRank[b.Kind]
		}
		return a.id < b.id
	})
	day, n := "", 0
	for i := range out {
		e := &out[i]
		if err := e.balanced(); err != nil {
			return nil, err
		}
		sort.SliceStable(e.Lines, func(i, j int) bool { return e.Lines[i].Kobo > 0 && e.Lines[j].Kobo < 0 }) // debits first
		if e.Date != day {
			day, n = e.Date, 0
		}
		n++
		e.No = fmt.Sprintf("%s-%04d", shortDay(day), n)
	}
	return out, nil
}

// plainDay writes a day for people: 3 Dec 2026.
func plainDay(d string) string { return mustDate(d).Format("2 Jan 2006") }

func shortDay(d string) string { return d[2:4] + d[5:7] + d[8:10] }

// staysInPeriod picks the bookings whose bills change in the period: a night
// in it, a charge or discount dated in it, or a cancelled booking due then.
const staysInPeriod = `SELECT id FROM bookings WHERE status IN ('confirmed','checked_in','checked_out') AND check_in < ?2 AND check_out > ?1
	UNION SELECT id FROM bookings WHERE status IN ('cancelled','no_show') AND cancel_fee_kobo > 0 AND check_in >= ?1 AND check_in < ?2
	UNION SELECT booking_id FROM folio_lines WHERE kind IN ('charge','discount') AND created_at >= ?3 AND created_at < ?4`

func (h *Hotel) stayEntries(q queryer, rules []taxRule, from, to, fromUTC, toUTC string) ([]JournalEntry, error) {
	rows, err := q.Query(`SELECT b.id, b.ref, b.status, b.check_in, b.check_out, b.total_kobo, b.cancel_fee_kobo, r.number, r.room_type_id
		FROM bookings b JOIN rooms r ON r.id = b.room_id WHERE b.status != 'hold' AND b.id IN (`+staysInPeriod+`) ORDER BY b.id`,
		from, to, fromUTC, toUTC)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var stays []*stayBooks
	byID := map[int64]*stayBooks{}
	for rows.Next() {
		s := &stayBooks{days: map[string]*stayDay{}}
		if err := rows.Scan(&s.id, &s.ref, &s.status, &s.in, &s.out, &s.total, &s.fee, &s.room, &s.typ); err != nil {
			return nil, err
		}
		if s.status == "cancelled" || s.status == "no_show" {
			if s.in < to {
				s.day(s.in).kept = s.fee
			}
		} else if nights := int64(daysBetween(s.in, s.out)); nights > 0 {
			for n, d := int64(0), s.in; n < nights && d < to; n, d = n+1, addDays(d, 1) {
				amount := s.total / nights
				if n == nights-1 {
					amount += s.total % nights // as in the reports
				}
				s.day(d).room = amount
			}
		}
		stays, byID[s.id] = append(stays, s), s
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	// A guest who changed room earned each room's income on the nights spent
	// in it, so a later move never rewrites nights already in the books.
	moved, err := q.Query(`SELECT m.booking_id, m.from_date, m.to_date, r.number, r.room_type_id FROM booking_rooms m JOIN rooms r ON r.id = m.room_id
		WHERE m.dropped = 0 AND m.booking_id IN (`+staysInPeriod+`)`, from, to, fromUTC, toUTC)
	if err != nil {
		return nil, err
	}
	defer moved.Close()
	for moved.Next() {
		var id int64
		var a, b, number, typ string
		if err := moved.Scan(&id, &a, &b, &number, &typ); err != nil {
			return nil, err
		}
		if s := byID[id]; s != nil {
			for date, d := range s.days {
				if date >= a && date < b {
					d.number, d.typ = number, typ
				}
			}
		}
	}
	if err := moved.Err(); err != nil {
		return nil, err
	}
	moved.Close()

	// Everything on those bills so far, not only this period's lines: the
	// tax for a day depends on what came before it.
	lines, err := q.Query(`SELECT l.booking_id, l.kind, l.description, l.amount_kobo, l.reference, l.voided, l.created_at,
			l.kind = 'charge' AND l.reference LIKE 'ORD-%' AND EXISTS (SELECT 1 FROM orders o WHERE o.ref = l.reference AND o.charged_kobo > 0)
		FROM folio_lines l WHERE l.kind IN ('charge','discount') AND (l.voided = 0 OR l.reference LIKE 'ORD-%') AND l.created_at < ?4
			AND l.booking_id IN (`+staysInPeriod+`) ORDER BY l.id`, from, to, fromUTC, toUTC)
	if err != nil {
		return nil, err
	}
	defer lines.Close()
	for lines.Next() {
		var id, amount int64
		var kind, desc, ref, created string
		var voided, order bool
		if err := lines.Scan(&id, &kind, &desc, &amount, &ref, &voided, &created, &order); err != nil {
			return nil, err
		}
		s, date := byID[id], h.localDate(created)
		if s == nil || date == "" || voided && !order {
			continue
		}
		d := s.day(date)
		switch {
		case voided: // sold by the bar, then taken off the guest's bill
			d.lines = append(d.lines, JournalLine{Key: "barvoids", Kobo: amount, Memo: "Taken off the bill: " + desc})
		case kind == "discount":
			d.less += amount
			d.lines = append(d.lines, JournalLine{Key: "discounts", Kobo: amount, Memo: desc})
		default:
			d.charges += amount
			if strings.HasPrefix(ref, "ORD-") {
				d.bar += amount
			}
			if !order { // an order's own entry has the sale
				d.lines = append(d.lines, JournalLine{Key: "charges", Kobo: -amount, Memo: desc})
			}
		}
	}
	if err := lines.Err(); err != nil {
		return nil, err
	}

	var out []JournalEntry
	for _, s := range stays {
		days := make([]string, 0, len(s.days))
		for d := range s.days {
			days = append(days, d)
		}
		sort.Strings(days)
		var room, charges, bar, less int64
		counted := map[string]int64{} // each tax so far
		for _, date := range days {
			d := s.days[date]
			room, charges, bar, less = room+d.room, charges+d.charges, bar+d.bar, less+d.less
			now := map[string]int64{}
			names := map[string]string{}
			taxes, _ := taxLines(rules, s.in, room, charges, bar, less)
			for _, t := range taxes {
				now[taxKey(t.Name)] += t.AmountKobo
				names[taxKey(t.Name)] = t.Name
			}
			number, typ := s.room, s.typ
			if d.number != "" {
				number, typ = d.number, d.typ
			}
			where := s.ref + ", room " + number
			e := JournalEntry{Date: date, Kind: "stay", Ref: s.ref, Memo: "Bill of " + where, id: s.id}
			e.add("rooms:"+typ, -d.room, "Night of "+plainDay(date)+", "+where)
			e.add("kept", -d.kept, "Kept from a "+strings.ReplaceAll(s.status, "_", "-")+" booking, "+s.ref)
			for _, l := range d.lines {
				e.add(l.Key, l.Kobo, l.Memo+", "+s.ref)
			}
			for _, k := range mergedKeys(now, counted) {
				name := names[k]
				if name == "" {
					name = strings.TrimPrefix(k, "tax:")
				}
				e.add(k, counted[k]-now[k], name+", "+where)
			}
			counted = now
			e.guest(-e.sum(), "Bill of "+where, s.ref)
			if date >= from && date < to && len(e.Lines) > 0 {
				out = append(out, e)
			}
		}
	}
	return out, nil
}

func mergedKeys(a, b map[string]int64) []string {
	all := map[string]int64{}
	for k := range a {
		all[k] = 0
	}
	for k := range b {
		all[k] = 0
	}
	return sortedKeys(all)
}

func (h *Hotel) guestMoney(q queryer, _ []taxRule, _, _, fromUTC, toUTC string) ([]JournalEntry, error) {
	rows, err := q.Query(`SELECT l.id, l.kind, l.description, l.amount_kobo, l.method, l.reference, l.staff_name, l.created_at, b.ref
		FROM folio_lines l JOIN bookings b ON b.id = l.booking_id
		WHERE l.kind IN ('payment','refund') AND l.voided = 0 AND l.created_at >= ? AND l.created_at < ? ORDER BY l.id`, fromUTC, toUTC)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []JournalEntry
	for rows.Next() {
		var e JournalEntry
		var desc, method, slip, who, created string
		var amount int64
		if err := rows.Scan(&e.id, &e.Kind, &desc, &amount, &method, &slip, &who, &created, &e.Ref); err != nil {
			return nil, err
		}
		e.Date, e.Memo = h.localDate(created), desc+", "+e.Ref
		if slip != "" {
			e.Memo += ", " + slip
		}
		if who != "" {
			e.Memo += ", by " + who
		}
		if e.Kind == "refund" {
			amount = -amount
		}
		e.add(moneyKey(method), amount, e.Memo)
		e.guest(-amount, e.Memo, e.Ref)
		out = append(out, e)
	}
	return out, rows.Err()
}

// barTaxInside is each tax inside sales made at prices that include it,
// under the rules in force on day (see barTaxes).
func barTaxInside(rules []taxRule, day string, sales int64, add func(key string, kobo int64)) {
	den := int64(10000)
	var in []taxRule
	for _, r := range rules {
		if r.inBar && r.applies == "all" && r.from <= day && (r.to == "" || day < r.to) {
			in = append(in, r)
			den += int64(r.RateBP)
		}
	}
	for _, r := range in {
		add(taxKey(r.Name), (2*sales*int64(r.RateBP)+den)/(2*den))
	}
}

func (h *Hotel) saleEntries(q queryer, rules []taxRule, _, _, fromUTC, toUTC string) ([]JournalEntry, error) {
	const closed = `o.status IN ('paid','charged') AND o.closed_at >= ? AND o.closed_at < ?`
	pays, err := q.Query(`SELECT p.order_id, p.method, SUM(p.amount_kobo) FROM order_payments p JOIN orders o ON o.id = p.order_id
		WHERE `+closed+` GROUP BY p.order_id, p.method ORDER BY p.order_id, p.method`, fromUTC, toUTC)
	if err != nil {
		return nil, err
	}
	defer pays.Close()
	type paid struct {
		method string
		kobo   int64
	}
	paidFor := map[int64][]paid{}
	for pays.Next() {
		var id int64
		var p paid
		if err := pays.Scan(&id, &p.method, &p.kobo); err != nil {
			return nil, err
		}
		paidFor[id] = append(paidFor[id], p)
	}
	if err := pays.Err(); err != nil {
		return nil, err
	}
	pays.Close()

	rows, err := q.Query(`SELECT o.id, o.ref, o.outlet_id, t.name, o.subtotal_kobo, o.total_kobo, o.charged_kobo, o.closed_at,
			o.discount_reason, COALESCE(b.ref, ''), COALESCE(b.check_in, '')
		FROM orders o JOIN outlets t ON t.id = o.outlet_id LEFT JOIN bookings b ON b.id = o.booking_id
		WHERE `+closed+` ORDER BY o.id`, fromUTC, toUTC)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []JournalEntry
	for rows.Next() {
		var e JournalEntry
		var outletID, outlet, closedAt, why, booking, checkIn string
		var subtotal, total, charged int64
		if err := rows.Scan(&e.id, &e.Ref, &outletID, &outlet, &subtotal, &total, &charged, &closedAt, &why, &booking, &checkIn); err != nil {
			return nil, err
		}
		subtotal = max(subtotal, total)
		e.Kind, e.Date, e.Memo = "sale", h.localDate(closedAt), outlet+" order "+e.Ref
		left := total - charged
		for _, p := range paidFor[e.id] {
			e.add(moneyKey(p.method), p.kobo, e.Memo)
			left -= p.kobo
		}
		e.add("other", left, e.Memo+", payment not recorded")
		e.guest(charged, e.Memo+", charged to "+booking, booking)
		e.add("bardiscounts", subtotal-total, e.Memo+", discount "+why)
		tax := map[string]int64{}
		add := func(k string, v int64) { tax[k] += v }
		barTaxInside(rules, e.Date, total-charged, add)
		day := checkIn // the rest of that guest's bill follows the same rules
		if day == "" {
			day = e.Date
		}
		barTaxInside(rules, day, charged, add)
		var inside int64
		for _, k := range sortedKeys(tax) {
			e.add(k, -tax[k], strings.TrimPrefix(k, "tax:")+" inside the price, "+e.Ref)
			inside += tax[k]
		}
		e.add("sales:"+outletID, -(subtotal - inside), e.Memo)
		if len(e.Lines) > 0 {
			out = append(out, e)
		}
	}
	return out, rows.Err()
}

func (h *Hotel) expenseEntries(q queryer, _ []taxRule, from, to, _, _ string) ([]JournalEntry, error) {
	rows, err := q.Query(`SELECT `+expenseColumns+` FROM expenses WHERE voided = 0 AND date >= ? AND date < ? ORDER BY id`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []JournalEntry
	for rows.Next() {
		x, err := scanExpense(rows)
		if err != nil {
			return nil, err
		}
		memo := x.Category
		for _, more := range []string{x.Description, x.ReceiptRef} {
			if more != "" {
				memo += ", " + more
			}
		}
		if x.PaidBy != "" {
			memo += ", paid by " + x.PaidBy
		}
		e := JournalEntry{Date: x.Date, Kind: "expense", Ref: "EXP-" + strconv.FormatInt(x.ID, 10), Memo: memo, id: x.ID}
		e.add(expenseKey(x.Category), x.AmountKobo, memo)
		from := moneyKey(x.Method)
		if x.Method == paidLater { // a supplier's bill (parties.go)
			from = keySuppliers
		}
		e.add(from, -x.AmountKobo, memo)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (h *Hotel) shiftEntries(q queryer, _ []taxRule, _, _, fromUTC, toUTC string) ([]JournalEntry, error) {
	rows, err := q.Query(`SELECT `+shiftCols+` FROM shifts WHERE closed_at != '' AND closed_at >= ? AND closed_at < ?
		AND counted_cash_kobo != expected_cash_kobo ORDER BY id`, fromUTC, toUTC)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []JournalEntry
	for rows.Next() {
		s, err := scanShift(rows)
		if err != nil {
			return nil, err
		}
		memo := "Cash over, " + s.StaffName + "'s shift"
		if s.CashDiffKobo < 0 {
			memo = "Cash short, " + s.StaffName + "'s shift"
		}
		if s.Note != "" {
			memo += ": " + s.Note
		}
		e := JournalEntry{Date: h.localDate(s.ClosedAt), Kind: "shift", Ref: "SHIFT-" + strconv.FormatInt(s.ID, 10), Memo: memo, id: s.ID}
		e.add("cash", s.CashDiffKobo, memo)
		e.add("cashdiff", -s.CashDiffKobo, memo)
		out = append(out, e)
	}
	return out, rows.Err()
}

// ---- reading the books ----

// named puts the hotel's account names on the lines.
func named(list []JournalEntry, accounts []LedgerAccount) {
	names := map[string]string{}
	for _, a := range accounts {
		names[a.Key] = a.Name
	}
	for i := range list {
		for j := range list[i].Lines {
			l := &list[i].Lines[j]
			l.Account = names[l.Key]
		}
	}
}

// journal is the period's entries with their account names, read at one
// moment.
func (h *Hotel) journal(ctx context.Context, from, to string) ([]JournalEntry, []LedgerAccount, error) {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	accounts, err := chart(tx)
	if err != nil {
		return nil, nil, err
	}
	list, err := h.books(tx, from, to)
	if err != nil {
		return nil, nil, err
	}
	named(list, accounts)
	return list, accounts, nil
}

// Journal is the period's entries, oldest first. account keeps only those
// that touch the account of that name, kind only one kind of entry.
func (h *Hotel) Journal(ctx context.Context, from, to, account, kind string) ([]JournalEntry, error) {
	list, _, err := h.journal(ctx, from, to)
	if err != nil || account == "" && kind == "" {
		return list, err
	}
	out := []JournalEntry{}
	for _, e := range list {
		if kind != "" && e.Kind != kind {
			continue
		}
		hit := account == ""
		for _, l := range e.Lines {
			hit = hit || l.Account == account
		}
		if hit {
			out = append(out, e)
		}
	}
	return out, nil
}

// JournalPage is one page of Journal.
func (h *Hotel) JournalPage(ctx context.Context, from, to, account, kind string, page, size int) (Paged[JournalEntry], error) {
	list, err := h.Journal(ctx, from, to, account, kind)
	if err != nil {
		return Paged[JournalEntry]{}, err
	}
	out := Paged[JournalEntry]{Total: len(list)}
	var offset int
	out.Page, out.Size, offset = pageBounds(page, size, out.Total)
	out.Items = list[min(offset, len(list)):min(offset+out.Size, len(list))]
	return out, nil
}

// TrialLine is one account in the trial balance.
type TrialLine struct {
	Code       string `json:"code"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	DebitKobo  int64  `json:"debit_kobo"`
	CreditKobo int64  `json:"credit_kobo"`
	NetKobo    int64  `json:"net_kobo"` // debits less credits
	Lines      int    `json:"lines"`
}

// BooksCheck compares the books with one of the hotel's reports.
type BooksCheck struct {
	Name       string `json:"name"`
	BooksKobo  int64  `json:"books_kobo"`
	ReportKobo int64  `json:"report_kobo"`
	OK         bool   `json:"ok"`
}

// BooksDay is what one day earned and spent.
type BooksDay struct {
	Date         string `json:"date"`
	IncomeKobo   int64  `json:"income_kobo"`
	ExpensesKobo int64  `json:"expenses_kobo"`
}

// Books is the period's trial balance and profit, checked against the
// reports.
type Books struct {
	From         string       `json:"from"`
	To           string       `json:"to"`   // not included
	Upto         string       `json:"upto"` // the last day counted: never past today
	Entries      int          `json:"entries"`
	Accounts     []TrialLine  `json:"accounts"`
	DebitKobo    int64        `json:"debit_kobo"`
	CreditKobo   int64        `json:"credit_kobo"`
	IncomeKobo   int64        `json:"income_kobo"`
	ExpensesKobo int64        `json:"expenses_kobo"`
	ProfitKobo   int64        `json:"profit_kobo"`
	Days         []BooksDay   `json:"days"` // every day counted, also the empty ones
	Checks       []BooksCheck `json:"checks"`
	NotArrived   int          `json:"not_arrived"` // bookings counted as income whose guest never checked in
}

func trial(list []JournalEntry, accounts []LedgerAccount) []TrialLine {
	byKey := map[string]*TrialLine{}
	byName := map[string]*TrialLine{}
	var order []*TrialLine
	for _, a := range accounts { // in order of code; the same name is one account
		t := byName[strings.ToLower(a.Name)]
		if t == nil {
			t = &TrialLine{Code: a.Code, Name: a.Name, Type: a.Type}
			byName[strings.ToLower(a.Name)] = t
			order = append(order, t)
		}
		byKey[a.Key] = t
	}
	for _, e := range list {
		for _, l := range e.Lines {
			t := byKey[l.Key]
			if t == nil {
				continue
			}
			if l.Kobo > 0 {
				t.DebitKobo += l.Kobo
			} else {
				t.CreditKobo -= l.Kobo
			}
			t.NetKobo += l.Kobo
			t.Lines++
		}
	}
	out := []TrialLine{}
	for _, t := range order {
		if t.Lines > 0 {
			out = append(out, *t)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}

// Books reports the period's trial balance and profit.
func (h *Hotel) Books(ctx context.Context, from, to string) (Books, error) {
	b := Books{From: from, To: to, Checks: []BooksCheck{}, Days: []BooksDay{}}
	list, accounts, err := h.journal(ctx, from, to)
	if err != nil {
		return b, err
	}
	end := min(to, addDays(h.Today(), 1))
	b.Upto, b.Entries, b.Accounts = addDays(end, -1), len(list), trial(list, accounts)
	if end <= from {
		return b, nil
	}
	for _, t := range b.Accounts {
		b.DebitKobo += t.DebitKobo
		b.CreditKobo += t.CreditKobo
		switch t.Type {
		case AccIncome, AccOtherIncome:
			b.IncomeKobo -= t.NetKobo
		case AccExpense, AccCost, AccOtherExpense:
			b.ExpensesKobo += t.NetKobo
		}
	}
	b.ProfitKobo = b.IncomeKobo - b.ExpensesKobo
	types := map[string]string{}
	for _, a := range accounts {
		types[a.Key] = a.Type
	}
	for d := from; d < end; d = addDays(d, 1) {
		b.Days = append(b.Days, BooksDay{Date: d})
	}
	for _, e := range list {
		d := &b.Days[daysBetween(from, e.Date)]
		for _, l := range e.Lines {
			switch types[l.Key] {
			case AccIncome, AccOtherIncome:
				d.IncomeKobo -= l.Kobo
			case AccExpense, AccCost, AccOtherExpense:
				d.ExpensesKobo += l.Kobo
			}
		}
	}

	// The same figures from the reports, which add them up another way.
	rev, received, err := h.revenue(ctx, from, end)
	if err != nil {
		return b, err
	}
	ex, err := h.Expenses(ctx, from, end)
	if err != nil {
		return b, err
	}
	var rooms, bar, other, spent, money, orders int64
	for _, e := range list {
		if e.Kind == "journal" || e.Kind == "held" {
			continue // the reports know nothing of these
		}
		if e.Kind == "sale" {
			orders++
		}
		for _, l := range e.Lines {
			switch {
			case strings.HasPrefix(l.Key, "rooms:"):
				rooms -= l.Kobo
			case strings.HasPrefix(l.Key, "sales:"), l.Key == "bardiscounts":
				bar -= l.Kobo
			case l.Key == "charges", l.Key == "discounts":
				other -= l.Kobo
			case strings.HasPrefix(l.Key, "exp:"):
				spent += l.Kobo
			case e.Kind == "company" && (types[l.Key] == AccMoney || clearing[l.Key]):
				money += l.Kobo
			case moneyKey(l.Key) == l.Key && e.Kind != "expense" && e.Kind != "shift" && e.Kind != "supplier":
				money += l.Kobo
			}
		}
	}
	check := func(name string, books, report, within int64) {
		b.Checks = append(b.Checks, BooksCheck{name, books, report, abs64(books-report) <= within})
	}
	check("Rooms", rooms, rev.RoomsKobo, 0)
	// The books round the tax inside each order to the kobo, the report only
	// once: they may differ by a kobo or two an order.
	check("Bar and restaurant, before tax", bar, rev.BarRestaurantKobo-rev.BarTaxKobo, 2*orders)
	check("Other charges less discounts", other, rev.OtherChargesKobo-rev.DiscountsKobo, 0)
	check("Expenses", spent, ex.TotalKobo, 0)
	check("Money received", money, received, 0)
	err = h.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM bookings WHERE status = 'confirmed' AND check_in < ? AND check_out > ?`,
		min(end, h.Today()), from).Scan(&b.NotArrived)
	return b, err
}

// ---- what was sent to QuickBooks ----

// dayNets is the net of each account (by key) for each day.
type dayNets map[string]map[string]int64

func (d dayNets) add(day, key string, kobo int64) {
	if d[day] == nil {
		d[day] = map[string]int64{}
	}
	if d[day][key] += kobo; d[day][key] == 0 {
		delete(d[day], key)
		if len(d[day]) == 0 {
			delete(d, day)
		}
	}
}

func (d dayNets) days() []string {
	out := make([]string, 0, len(d))
	for k := range d {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (d dayNets) debits() (sum int64) {
	for _, m := range d {
		for _, v := range m {
			sum += max(v, 0)
		}
	}
	return sum
}

func netsOf(list []JournalEntry) dayNets {
	d := dayNets{}
	for _, e := range list {
		for _, l := range e.Lines {
			d.add(e.Date, l.Key, l.Kobo)
		}
	}
	return d
}

func sameNets(a, b dayNets) bool {
	x, _ := json.Marshal(a) // map keys are written in order
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// AccountingExport is one file made for QuickBooks.
type AccountingExport struct {
	ID         int64  `json:"id"`
	From       string `json:"from"`
	To         string `json:"to"`         // not included
	Format     string `json:"format"`     // online | desktop
	Detail     string `json:"detail"`     // day: one journal a day | entry: one for each entry
	DateStyle  string `json:"date_style"` // dmy | mdy
	Correction bool   `json:"correction"`
	Journals   int    `json:"journals"`
	TotalKobo  int64  `json:"total_kobo"`
	StaffName  string `json:"staff_name"`
	Undone     bool   `json:"undone"`
	UndoReason string `json:"undo_reason"`
	CreatedAt  string `json:"created_at"`

	nets dayNets
}

const exportCols = `id, from_date, to_date, format, detail, date_style, correction, journals, total_kobo, snapshot, staff_name,
	undone, undo_reason, created_at`

func scanExport(s interface{ Scan(...any) error }) (AccountingExport, error) {
	var x AccountingExport
	var snap string
	err := s.Scan(&x.ID, &x.From, &x.To, &x.Format, &x.Detail, &x.DateStyle, &x.Correction, &x.Journals, &x.TotalKobo, &snap,
		&x.StaffName, &x.Undone, &x.UndoReason, &x.CreatedAt)
	if err != nil {
		return x, err
	}
	return x, json.Unmarshal([]byte(snap), &x.nets)
}

func exportsWhere(q queryer, where string, args ...any) ([]AccountingExport, error) {
	rows, err := q.Query(`SELECT `+exportCols+` FROM accounting_exports WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AccountingExport{}
	for rows.Next() {
		x, err := scanExport(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// AccountingExports lists the exports, newest first.
func (h *Hotel) AccountingExports(ctx context.Context) ([]AccountingExport, error) {
	return exportsWhere(h.db, `1 = 1 ORDER BY id DESC LIMIT 200`)
}

// AccountingExport loads one export.
func (h *Hotel) accountingExport(q queryer, id int64) (AccountingExport, error) {
	list, err := exportsWhere(q, `id = ?`, id)
	if err == nil && len(list) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return AccountingExport{}, err
	}
	return list[0], nil
}

// corrections is what changed on days already sent to QuickBooks in the last
// year: the books as they are now, less everything sent.
func (h *Hotel) corrections(q queryer) (dayNets, error) {
	diff := dayNets{}
	list, err := exportsWhere(q, `undone = 0 AND to_date > ? ORDER BY id`, addDays(h.Today(), -MaxReportDays))
	if err != nil {
		return nil, err
	}
	// Only days of the exports read here: a correction can also hold older ones.
	covered := func(day string) bool {
		for _, x := range list {
			if !x.Correction && x.From <= day && day < x.To {
				return true
			}
		}
		return false
	}
	for _, x := range list {
		for day, m := range x.nets {
			if !covered(day) {
				continue
			}
			for k, v := range m {
				diff.add(day, k, -v)
			}
		}
		if x.Correction {
			continue
		}
		now, err := h.books(q, x.From, x.To)
		if err != nil {
			return nil, err
		}
		for day, m := range netsOf(now) {
			for k, v := range m {
				diff.add(day, k, v)
			}
		}
	}
	return diff, nil
}

// CorrectionDay is a day already sent whose figures changed afterwards.
type CorrectionDay struct {
	Date  string        `json:"date"`
	Lines []JournalLine `json:"lines"`
}

// Corrections lists what changed on days already sent to QuickBooks.
func (h *Hotel) Corrections(ctx context.Context) ([]CorrectionDay, error) {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	accounts, err := chart(tx)
	if err != nil {
		return nil, err
	}
	diff, err := h.corrections(tx)
	if err != nil {
		return nil, err
	}
	out := []CorrectionDay{}
	for _, d := range diff.days() {
		out = append(out, CorrectionDay{d, dayLines(diff[d], accounts, "")})
	}
	return out, nil
}

// dayLines turns a day's nets into lines, one for each account name, in
// order of code.
func dayLines(m map[string]int64, accounts []LedgerAccount, memo string) []JournalLine {
	out := []JournalLine{}
	at := map[string]int{}
	for _, a := range accounts {
		v := m[a.Key]
		if v == 0 {
			continue
		}
		i, ok := at[strings.ToLower(a.Name)]
		if !ok {
			i = len(out)
			at[strings.ToLower(a.Name)] = i
			out = append(out, JournalLine{Key: a.Key, Account: a.Name, Memo: memo})
		}
		out[i].Kobo += v
	}
	kept := out[:0]
	for _, l := range out {
		if l.Kobo != 0 {
			kept = append(kept, l)
		}
	}
	return kept
}

// ExportBooks records an export for QuickBooks. A period's days must be
// finished and not sent before; a correction sends what changed since.
func (h *Hotel) ExportBooks(ctx context.Context, x AccountingExport, by Actor) (AccountingExport, error) {
	if x.Format != "online" && x.Format != "desktop" {
		return x, invalid("choose QuickBooks Online or QuickBooks Desktop")
	}
	if x.DateStyle != "dmy" && x.DateStyle != "mdy" {
		return x, invalid("choose how dates are written")
	}
	if x.Correction {
		x.Detail = "day"
	} else if x.Detail != "day" && x.Detail != "entry" {
		return x, invalid("choose one journal a day, or one for each entry")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		today, now := h.Today(), h.now()
		if x.Correction {
			diff, err := h.corrections(tx)
			if err != nil {
				return err
			}
			days := diff.days()
			if len(days) == 0 {
				return invalid("nothing has changed since the last export")
			}
			x.nets, x.From, x.To, x.Journals = diff, days[0], addDays(days[len(days)-1], 1), len(days)
		} else {
			if _, _, err := h.period(x.From, x.To); err != nil {
				return err
			}
			if x.To > today {
				return invalid("today isn't finished: choose days up to yesterday")
			}
			old, err := exportsWhere(tx, `undone = 0 AND correction = 0 AND from_date < ? AND to_date > ? ORDER BY id LIMIT 1`, x.To, x.From)
			if err != nil {
				return err
			}
			if len(old) > 0 {
				o := old[0]
				return &Error{"already_exported", fmt.Sprintf("%s to %s was already exported on %s by %s. Choose other days, "+
					"or undo that export first if it was never imported.", plainDay(o.From), plainDay(addDays(o.To, -1)), plainDay(h.localDate(o.CreatedAt)), o.StaffName)}
			}
			list, err := h.books(tx, x.From, x.To)
			if err != nil {
				return err
			}
			if len(list) == 0 {
				return invalid("there is nothing to export for these days")
			}
			x.nets, x.Journals = netsOf(list), len(list)
			if x.Detail == "day" {
				x.Journals = len(x.nets)
			}
		}
		x.TotalKobo = x.nets.debits()
		snap, err := json.Marshal(x.nets)
		if err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO accounting_exports (from_date, to_date, format, detail, date_style, correction, journals,
			total_kobo, snapshot, staff_name, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			x.From, x.To, x.Format, x.Detail, x.DateStyle, x.Correction, x.Journals, x.TotalKobo, string(snap), by.Name, ts(now), ts(now))
		if err != nil {
			return err
		}
		x.ID, _ = res.LastInsertId()
		return logChange(tx, now, "accounting_exports", x.ID)
	})
	if err != nil {
		return x, err
	}
	return h.accountingExport(h.db, x.ID)
}

// UndoExport says an export was never imported into QuickBooks (or was taken
// out again), so its days can be exported once more. It is kept, marked.
func (h *Hotel) UndoExport(ctx context.Context, id int64, reason string, by Actor) (AccountingExport, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 200 {
		return AccountingExport{}, invalid("give a short reason")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		x, err := h.accountingExport(tx, id)
		if err != nil {
			return err
		}
		if x.Undone {
			return &Error{"bad_state", "that export was already undone"}
		}
		// A correction only makes sense on top of what it corrects.
		var later int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM accounting_exports WHERE undone = 0 AND correction = 1 AND id > ?`, id).Scan(&later); err != nil {
			return err
		}
		if later > 0 {
			return &Error{"bad_state", "a correction was exported after this one: undo the correction first"}
		}
		now := h.now()
		if _, err := tx.Exec(`UPDATE accounting_exports SET undone = 1, undo_reason = ?, updated_at = ? WHERE id = ?`,
			reason+" — "+by.Name, ts(now), id); err != nil {
			return err
		}
		return logChange(tx, now, "accounting_exports", id)
	})
	if err != nil {
		return AccountingExport{}, err
	}
	return h.accountingExport(h.db, id)
}
