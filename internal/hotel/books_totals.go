package hotel

// Adding up bar and restaurant sales without reading every order (T199).
//
// Balances only need what each day added to each account. Orders are by far
// the most entries a hotel has, so for those days SQLite groups the orders
// that are alike and each group is worked out once. The rules are the ones in
// saleEntries, tax rounded for each order: TestSaleTotalsMatchEveryOrder
// holds the two to the same kobo.

import (
	"fmt"
	"strings"
	"time"
)

// totals is the journal for [from, to) for adding up only: sales are one
// entry a day, and nothing is numbered. Every other entry is as in books.
func (h *Hotel) totals(q queryer, from, to string) ([]JournalEntry, error) {
	return h.checkedEntries(q, from, to, h.saleTotals, h.partyTotals)
}

// statementEntries preserves each order and payment for gross debit, credit
// and cash-flow classification. No statement consumes a display sequence,
// so skip sorting every journal and constructing every daily entry number.
func (h *Hotel) statementEntries(q queryer, from, to string) ([]JournalEntry, error) {
	return h.checkedEntries(q, from, to, h.saleEntries, h.partyEntries)
}

func (h *Hotel) checkedEntries(q queryer, from, to string, sales, parties entriesOf) ([]JournalEntry, error) {
	out, err := h.workedWith(q, from, to, sales, parties)
	if err != nil {
		return nil, err
	}
	held, err := heldBack(q, out, from, to)
	if err != nil {
		return nil, err
	}
	out = append(out, held...)
	for i := range out {
		if err := out[i].balanced(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// clockShift is how far the hotel's clock is ahead of UTC, as SQLite takes
// it, or false when it changes between the two days (summer time).
func (h *Hotel) clockShift(from, to string) (string, bool) {
	_, first := mustLocal(from, h.Location).Zone()
	for d := from; d <= to; d = addDays(d, 1) {
		if _, o := mustLocal(d, h.Location).Zone(); o != first {
			return "", false
		}
	}
	return fmt.Sprintf("%+d seconds", first), true
}

func mustLocal(date string, loc *time.Location) time.Time {
	t, _ := time.ParseInLocation(dateLayout, date, loc)
	return t
}

func (h *Hotel) saleTotals(q queryer, rules []taxRule, from, to, fromUTC, toUTC string) ([]JournalEntry, error) {
	shift, ok := h.clockShift(from, to)
	if !ok {
		return h.saleEntries(q, rules, from, to, fromUTC, toUTC)
	}
	const closed = `o.status IN ('paid','charged') AND o.closed_at >= ?2 AND o.closed_at < ?3`
	var out []JournalEntry
	at := map[string]int{}
	entry := func(day string) *JournalEntry {
		i, ok := at[day]
		if !ok {
			i, at[day] = len(out), len(out)
			out = append(out, JournalEntry{Date: day, Kind: "sale", Memo: "Sales of the day"})
		}
		return &out[i]
	}

	rows, err := q.Query(`SELECT date(o.closed_at, ?1), o.outlet_id, max(o.subtotal_kobo, o.total_kobo), o.total_kobo, o.charged_kobo,
			CASE WHEN o.charged_kobo != 0 THEN COALESCE(b.ref, '') ELSE '' END, CASE WHEN o.charged_kobo != 0 THEN COALESCE(b.check_in, '') ELSE '' END, COUNT(*)
		FROM orders o JOIN outlets t ON t.id = o.outlet_id LEFT JOIN bookings b ON b.id = o.booking_id
		WHERE `+closed+` GROUP BY 1, 2, 3, 4, 5, 6, 7`, shift, fromUTC, toUTC)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var date, outletID, booking, checkIn string
		var subtotal, total, charged, n int64
		if err := rows.Scan(&date, &outletID, &subtotal, &total, &charged, &booking, &checkIn, &n); err != nil {
			return nil, err
		}
		e := entry(date)
		e.add("other", n*(total-charged), e.Memo) // less what was paid, below
		e.guest(n*charged, e.Memo, booking)
		e.add("bardiscounts", n*(subtotal-total), e.Memo)
		var inside int64
		add := func(k string, v int64) {
			e.add(k, -n*v, e.Memo)
			inside += v
		}
		barTaxInside(rules, date, total-charged, add)
		if checkIn == "" {
			checkIn = date
		}
		barTaxInside(rules, checkIn, charged, add)
		e.add("sales:"+outletID, -n*(subtotal-inside), e.Memo)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	pays, err := q.Query(`SELECT date(o.closed_at, ?1), p.method, SUM(p.amount_kobo)
		FROM order_payments p JOIN orders o ON o.id = p.order_id WHERE `+closed+` GROUP BY 1, 2`, shift, fromUTC, toUTC)
	if err != nil {
		return nil, err
	}
	defer pays.Close()
	for pays.Next() {
		var date, method string
		var kobo int64
		if err := pays.Scan(&date, &method, &kobo); err != nil {
			return nil, err
		}
		e := entry(date)
		e.add(moneyKey(method), kobo, e.Memo)
		e.add("other", -kobo, e.Memo)
	}
	return out, pays.Err()
}

// balanced refuses an entry whose two sides differ.
func (e *JournalEntry) balanced() error {
	net, err := entryDifference(e.Lines)
	if err == nil && net != 0 { // can't happen; never let it reach QuickBooks
		err = fmt.Errorf("journal entry %s on %s is out by %d kobo", strings.TrimSpace(e.Kind+" "+e.Ref), e.Date, net)
	}
	return err
}
