package hotel

// What the store holds, in money, and what was used (T225).
//
// It is a comparison. The books still count what is bought as a cost on the
// day it is bought, and nothing here changes them. A hotel can see for months
// what valuing its stock would do before an accountant decides on it.
//
// It starts from a count somebody signed, with what those goods cost. After
// that each delivery comes in at its own cost, and what leaves takes the
// average cost of what is there:
//
//	cost = value held * quantity taken / quantity held, to the nearest kobo;
//	the last of an item takes every kobo that is left.
//
// The average is one for the whole hotel, so moving goods from the store to
// the bar changes no value. A sale that is cancelled comes back at what it
// left with, not at today's average.
//
// Nothing is guessed. An item with a delivery nobody gave a cost, or that left
// the store more often than it came, is named with the reason and left out of
// every total until that is put right or a new count is signed.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"slices"
	"sort"
	"strings"
	"time"
)

// maxStockKobo is more than any hotel's store is worth (₦100 billion).
const maxStockKobo = 100_000_000_000_00

// portion is a*b/d to the nearest kobo, halves up, with nothing lost on the
// way. a, b and d are not below zero and b is not above d.
func portion(a, b, d int64) int64 {
	if d <= 0 || b <= 0 || a <= 0 {
		return 0
	}
	if b >= d {
		return a
	}
	q, r := mulDiv(a, b, d)
	if r >= d-r {
		q++
	}
	return q
}

// mulDiv is a*b/d and what is left over, with room for any product. The
// answer must fit: b is not above d, or a*b/d is known to be small.
func mulDiv(a, b, d int64) (q, r int64) {
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	x, y := bits.Div64(hi, lo, uint64(d))
	return int64(x), int64(y)
}

// StockAmount is a quantity, in thousandths, and its cost.
type StockAmount struct {
	Units int64 `json:"units"`
	Kobo  int64 `json:"kobo"`
}

func (a *StockAmount) add(units, kobo int64) { a.Units += units; a.Kobo += kobo }

// StockFlow is what happened to an item, or to a whole part of the store.
type StockFlow struct {
	Opening  StockAmount `json:"opening"`
	Received StockAmount `json:"received"`
	SentBack StockAmount `json:"sent_back"`
	Used     StockAmount `json:"used"`   // sold or given out, less what came back
	Wasted   StockAmount `json:"wasted"` // written off as spoiled or broken
	Missing  StockAmount `json:"missing"`
	Found    StockAmount `json:"found"`
	Restated int64       `json:"restated_kobo"` // a new count gave it another value
	Closing  StockAmount `json:"closing"`
}

// CostKobo is what the stock used in the period cost, losses too.
func (f StockFlow) CostKobo() int64 {
	return f.Used.Kobo + f.Wasted.Kobo + f.Missing.Kobo - f.Found.Kobo
}

func (f *StockFlow) plus(o StockFlow) {
	f.Opening.add(o.Opening.Units, o.Opening.Kobo)
	f.Received.add(o.Received.Units, o.Received.Kobo)
	f.SentBack.add(o.SentBack.Units, o.SentBack.Kobo)
	f.Used.add(o.Used.Units, o.Used.Kobo)
	f.Wasted.add(o.Wasted.Units, o.Wasted.Kobo)
	f.Missing.add(o.Missing.Units, o.Missing.Kobo)
	f.Found.add(o.Found.Units, o.Found.Kobo)
	f.Closing.add(o.Closing.Units, o.Closing.Kobo)
	f.Restated += o.Restated
}

// balances says whether what was there and came is what left and stays.
func (f StockFlow) balances() bool {
	return f.Opening.Kobo+f.Received.Kobo-f.SentBack.Kobo+f.Restated-f.CostKobo() == f.Closing.Kobo
}

// Why an item can't be valued.
const (
	stockNoCost  = "no_cost"  // a delivery has no cost
	stockShort   = "short"    // more left than was there
	stockDiffers = "differs"  // the movements don't add up to the count
	stockTooBig  = "too_much" // an amount no hotel has
)

type stockMoveRow struct {
	id, item, dept, units, outlet int64
	kind, ref, date               string
	cost                          sql.NullInt64
}

type stockSold struct {
	ref                             string
	dept, units, kobo, back, backed int64 // back: units already returned, at backed kobo
}

// stockPool is one item as the movements are read.
type stockPool struct {
	StockAmount
	flow   StockFlow
	why    string // it can't be valued since move
	move   int64
	since  string
	sold   []stockSold // the latest sales, to give a cancelled one its own cost back
	guess  int64       // cancelled sales whose own cost wasn't found
	byDept map[int64]int64
	byOut  map[int64]int64
}

const stockRemembered = 500

func (p *stockPool) stop(why string, m stockMoveRow) {
	if p.why == "" {
		p.why, p.move, p.since = why, m.id, m.date
	}
}

// take is what units cost when they leave at the average.
func (p *stockPool) take(units int64) int64 {
	k := portion(p.Kobo, units, p.Units)
	p.Units, p.Kobo = p.Units-units, p.Kobo-k
	return k
}

// giveBack is what cancelled units had cost when they were sold: those of the
// same order, or else the latest sale of the same department (a bill that was
// split has another number). known is false when there is none.
func (p *stockPool) giveBack(m stockMoveRow) (kobo int64, exact, known bool) {
	left := m.units
	for pass := range 2 {
		for i := len(p.sold) - 1; i >= 0 && left > 0; i-- {
			s := &p.sold[i]
			if s.dept != m.dept || (s.ref == m.ref) != (pass == 0) || s.back == s.units {
				continue
			}
			n := min(left, s.units-s.back)
			k := portion(s.kobo, s.back+n, s.units) - s.backed
			s.back, s.backed, left, kobo = s.back+n, s.backed+k, left-n, kobo+k
			exact = pass == 0
		}
		if left == 0 {
			return kobo, exact, true
		}
	}
	return 0, false, false
}

// apply works one movement out. in says it belongs to the period reported.
// When what it does changes, so must stockMarkRules (stockmarks.go).
func (p *stockPool) apply(m stockMoveRow, in bool) {
	if p.why != "" || m.units == 0 || m.kind == "transfer" || m.kind == "dispatch" {
		return
	}
	f := &p.flow
	if !in {
		f = &StockFlow{}
	}
	used := func(kobo int64) {
		if in {
			p.byDept[m.dept] += kobo
			if m.outlet != 0 {
				p.byOut[m.outlet] += kobo
			}
		}
	}
	come := func(kobo int64) bool {
		if kobo < 0 || kobo > maxStockKobo || p.Kobo > maxStockKobo || m.units > math.MaxInt64/4 || p.Units > math.MaxInt64/4 {
			p.stop(stockTooBig, m)
			return false
		}
		p.Units, p.Kobo = p.Units+m.units, p.Kobo+kobo
		return true
	}
	if m.units > 0 {
		switch m.kind {
		case "sale_void":
			k, exact, known := p.giveBack(m)
			if !known {
				if !m.cost.Valid {
					p.stop(stockNoCost, m)
					return
				}
				k = m.cost.Int64
			} else if !exact {
				p.guess++
			}
			if come(k) {
				f.Used.add(-m.units, -k)
				used(-k)
			}
		case "count":
			var k int64
			switch {
			case m.cost.Valid:
				k = m.cost.Int64
			case p.Units > 0: // found: worth what the others are
				if m.units > p.Units {
					// more than there was: the average is no evidence of that much
					p.stop(stockNoCost, m)
					return
				}
				k = portion(p.Kobo, m.units, p.Units)
			default:
				p.stop(stockNoCost, m)
				return
			}
			if come(k) {
				f.Found.add(m.units, k)
				used(-k)
			}
		default: // receive
			if !m.cost.Valid {
				p.stop(stockNoCost, m)
				return
			}
			if come(m.cost.Int64) {
				f.Received.add(m.units, m.cost.Int64)
			}
		}
		return
	}
	n := -m.units
	if n > p.Units {
		p.stop(stockShort, m)
		return
	}
	if m.cost.Valid && m.cost.Int64 <= 0 { // sent back to the supplier, at the price it came
		k := -m.cost.Int64
		p.Units, p.Kobo = p.Units-n, p.Kobo-k
		f.SentBack.add(n, k)
		// The average may have moved since it came. What is left can't be
		// worth less than nothing, nor anything when nothing is left: the
		// difference belongs to what was used.
		if p.Units == 0 || p.Kobo < 0 {
			f.Used.add(0, p.Kobo)
			used(p.Kobo)
			p.Kobo = 0
		}
		return
	}
	k := p.take(n)
	used(k)
	switch m.kind {
	case "waste":
		f.Wasted.add(n, k)
	case "count":
		f.Missing.add(n, k)
	default:
		f.Used.add(n, k)
		if m.kind == "sale" {
			p.sold = append(p.sold, stockSold{ref: m.ref, dept: m.dept, units: n, kobo: k})
			if len(p.sold) >= 2*stockRemembered {
				p.sold = append(p.sold[:0], p.sold[len(p.sold)-stockRemembered:]...)
			}
		}
	}
}

// ---- the parts of the store ----

// StockPart is a part of the store, with its accounts if it were valued.
type StockPart struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Asset string `json:"asset"`
	Cost  string `json:"cost"`
}

// StockParts are the parts a category can belong to.
var StockParts = []StockPart{
	{"food", "Food", "std:food", "std:foodused"},
	{"alcohol", "Beer, wine and spirits", "std:drinks", "std:alcohol"},
	{"soft", "Soft drinks and water", "std:drinks", "std:soft"},
	{"rooms", "Room supplies", "std:hkstock", "std:roomsupplies"},
	{"repairs", "Repairs and spare parts", "std:parts", "exp:repairs"},
	{"fuel", "Diesel and fuel", "std:fuelstock", "exp:diesel"},
	{"packs", "Packaging", "std:food", "std:packaging"},
	{"other", "Other things used up", "std:hkstock", "exp:supplies"},
}

func stockPart(key string) *StockPart {
	for i := range StockParts {
		if StockParts[i].Key == key {
			return &StockParts[i]
		}
	}
	return nil
}

// StockPolicy says which part each category is, and which costs in the books
// are goods for the store.
type StockPolicy struct {
	ID           int64             `json:"id"`
	Status       string            `json:"status"`
	Parts        map[string]string `json:"parts"`  // category, small letters → part
	Bought       []string          `json:"bought"` // accounts
	CreatedBy    int64             `json:"created_by"`
	CreatedName  string            `json:"created_name"`
	ApprovedName string            `json:"approved_name"`
	CreatedAt    string            `json:"created_at"`
}

func stockPolicies(q queryer, where string, args ...any) ([]StockPolicy, error) {
	rows, err := q.Query(`SELECT id, status, parts, bought, created_by, created_name, approved_name, created_at FROM stock_policies WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StockPolicy
	for rows.Next() {
		var p StockPolicy
		var parts, bought string
		if err := rows.Scan(&p.ID, &p.Status, &parts, &bought, &p.CreatedBy, &p.CreatedName, &p.ApprovedName, &p.CreatedAt); err != nil {
			return nil, err
		}
		if err := errors.Join(json.Unmarshal([]byte(parts), &p.Parts), json.Unmarshal([]byte(bought), &p.Bought)); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func category(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// SaveStockPolicy writes a new version; it counts once approved.
func (h *Hotel) SaveStockPolicy(ctx context.Context, p StockPolicy, approve, mayApprove bool, by Actor) (StockPolicy, error) {
	parts := map[string]string{}
	for k, v := range p.Parts {
		if v == "" {
			continue
		}
		if stockPart(v) == nil || len(k) > 100 {
			return p, invalid("choose the part of the store for %s", k)
		}
		parts[category(k)] = v
	}
	if len(parts) > 300 || len(p.Bought) > 50 {
		return p, invalid("that is too many categories or accounts")
	}
	var id int64
	err := h.write(ctx, func(tx *sql.Tx) error {
		accounts, err := chart(tx)
		if err != nil {
			return err
		}
		types, bought := typesOf(accounts), []string{}
		for _, k := range p.Bought {
			if t := types[k]; t != AccExpense && t != AccCost {
				return invalid("only a cost can be goods for the store")
			}
			if !slices.Contains(bought, k) {
				bought = append(bought, k)
			}
		}
		a, _ := json.Marshal(parts) // keys come in order
		b, _ := json.Marshal(bought)
		now := h.now()
		if err := h.setStatus(tx, now, "stock_policies", "waiting", "replaced"); err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO stock_policies (status, parts, bought, created_by, created_name, created_at, updated_at) VALUES ('waiting', ?, ?, ?, ?, ?, ?)`,
			string(a), string(b), by.ID, by.Name, ts(now), ts(now))
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		set, err := ledgerSettings(tx)
		if err != nil {
			return err
		}
		if approve && mayApprove && !set.TwoPeople {
			return h.approveStockPolicy(tx, id, by)
		}
		return logChange(tx, now, "stock_policies", id)
	})
	if err != nil {
		return p, err
	}
	list, err := stockPolicies(h.db, `id = ?`, id)
	if err != nil {
		return p, err
	}
	return list[0], nil
}

// setStatus moves every row of a table from one status to another.
func (h *Hotel) setStatus(tx *sql.Tx, now time.Time, table, from, to string) error {
	ids, err := idsOf(tx, `SELECT id FROM `+table+` WHERE status = ?`, from)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := tx.Exec(`UPDATE `+table+` SET status = ?, updated_at = ? WHERE id = ?`, to, ts(now), id); err != nil {
			return err
		}
		if err := logChange(tx, now, table, id); err != nil {
			return err
		}
	}
	return nil
}

// waitingFor reads who wrote a row that waits, and refuses its writer when
// two people are needed.
func (h *Hotel) waitingFor(tx *sql.Tx, table, what string, id int64, by Actor) error {
	var writer int64
	var status string
	err := tx.QueryRow(`SELECT created_by, status FROM `+table+` WHERE id = ?`, id).Scan(&writer, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if status != "waiting" {
		return &Error{"bad_state", what + " isn't waiting for approval any more"}
	}
	set, err := ledgerSettings(tx)
	if err != nil {
		return err
	}
	if set.TwoPeople && writer == by.ID {
		return &Error{"not_allowed", "somebody else has to approve what you wrote"}
	}
	return nil
}

func (h *Hotel) approveStockPolicy(tx *sql.Tx, id int64, by Actor) error {
	if err := h.waitingFor(tx, "stock_policies", "that choice", id, by); err != nil {
		return err
	}
	now := h.now()
	if err := h.setStatus(tx, now, "stock_policies", "approved", "replaced"); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE stock_policies SET status = 'approved', approved_name = ?, updated_at = ? WHERE id = ?`, by.Name, ts(now), id); err != nil {
		return err
	}
	return logChange(tx, now, "stock_policies", id)
}

// ApproveStockPolicy makes a waiting version the one that counts.
func (h *Hotel) ApproveStockPolicy(ctx context.Context, id int64, by Actor) error {
	return h.write(ctx, func(tx *sql.Tx) error { return h.approveStockPolicy(tx, id, by) })
}

// ---- the signed count ----

// StockOpeningLine is one item of a signed count.
type StockOpeningLine struct {
	Item  int64  `json:"item"`
	Name  string `json:"name"`
	Unit  string `json:"unit"`
	Units int64  `json:"units"`
	Kobo  int64  `json:"kobo"`
}

// StockOpening is a count with its cost, which the values start from.
type StockOpening struct {
	ID           int64              `json:"id"`
	Date         string             `json:"date"`
	Status       string             `json:"status"`
	Note         string             `json:"note"`
	TotalKobo    int64              `json:"total_kobo"`
	CreatedBy    int64              `json:"created_by"`
	CreatedName  string             `json:"created_name"`
	ApprovedName string             `json:"approved_name"`
	EndReason    string             `json:"end_reason"`
	CreatedAt    string             `json:"created_at"`
	Lines        []StockOpeningLine `json:"lines,omitempty"`

	after int64
}

func stockOpenings(q queryer, where string, args ...any) ([]StockOpening, error) {
	rows, err := q.Query(`SELECT id, date, after_id, status, note, total_kobo, created_by, created_name, approved_name, end_reason, created_at FROM stock_openings WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StockOpening{}
	for rows.Next() {
		var o StockOpening
		if err := rows.Scan(&o.ID, &o.Date, &o.after, &o.Status, &o.Note, &o.TotalKobo, &o.CreatedBy, &o.CreatedName, &o.ApprovedName, &o.EndReason, &o.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func openingLines(q queryer, id int64) ([]StockOpeningLine, error) {
	rows, err := q.Query(`SELECT l.item_id, s.name, s.unit, l.units, l.kobo FROM stock_opening_lines l JOIN stock_items s ON s.id = l.item_id WHERE l.opening_id = ? ORDER BY s.name, s.id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StockOpeningLine{}
	for rows.Next() {
		var l StockOpeningLine
		if err := rows.Scan(&l.Item, &l.Name, &l.Unit, &l.Units, &l.Kobo); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// StockOpening reads one signed count with its lines.
func (h *Hotel) StockOpening(ctx context.Context, id int64) (StockOpening, error) {
	list, err := stockOpenings(h.db, `id = ?`, id)
	if err == nil && len(list) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return StockOpening{}, err
	}
	list[0].Lines, err = openingLines(h.db, id)
	return list[0], err
}

// SaveStockOpening signs what the store holds now, with what it cost. Every
// item the store holds must be on it, with the quantity the store has at this
// moment: if something was sold while the list was filled in, it is looked at
// again.
func (h *Hotel) SaveStockOpening(ctx context.Context, lines []StockOpeningLine, note string, approve, mayApprove bool, by Actor) (StockOpening, error) {
	note = strings.TrimSpace(note)
	if note == "" || len(note) > 300 {
		return StockOpening{}, invalid("say where the costs come from, such as the suppliers' bills of November")
	}
	var id int64
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		given := map[int64]StockOpeningLine{}
		for _, l := range lines {
			if _, twice := given[l.Item]; twice {
				return invalid("an item is on the list twice")
			}
			given[l.Item] = l
		}
		rows, err := tx.Query(`SELECT id, name, CAST(round(on_hand * 1000) AS INTEGER) FROM stock_items ORDER BY id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		var total int64
		var keep []StockOpeningLine
		for rows.Next() {
			var l StockOpeningLine
			if err := rows.Scan(&l.Item, &l.Name, &l.Units); err != nil {
				return err
			}
			g, ok := given[l.Item]
			switch {
			case l.Units < 0:
				return invalid("the store has less than nothing of %s. Count it first", l.Name)
			case l.Units == 0:
				if ok && g.Units != 0 {
					return &Error{"bad_state", "the count of " + l.Name + " has changed. Look at the list again"}
				}
				continue
			case !ok:
				return invalid("%s isn't on the list. Say what it cost", l.Name)
			case g.Units != l.Units:
				return &Error{"bad_state", "the count of " + l.Name + " has changed. Look at the list again"}
			case g.Kobo < 0 || g.Kobo > maxStockKobo || total > maxStockKobo-g.Kobo:
				return invalid("check what %s cost", l.Name)
			}
			l.Kobo = g.Kobo
			total += l.Kobo
			keep = append(keep, l)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
		if len(keep) == 0 {
			return invalid("the store holds nothing to value yet")
		}
		var after int64
		if err := tx.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM stock_journal`).Scan(&after); err != nil {
			return err
		}
		if err := h.setStatus(tx, now, "stock_openings", "waiting", "refused"); err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO stock_openings (date, after_id, status, note, total_kobo, created_by, created_name, created_at, updated_at)
			VALUES (?, ?, 'waiting', ?, ?, ?, ?, ?, ?)`, h.Today(), after, note, total, by.ID, by.Name, ts(now), ts(now))
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		if err := logChange(tx, now, "stock_openings", id); err != nil {
			return err
		}
		for _, l := range keep {
			res, err := tx.Exec(`INSERT INTO stock_opening_lines (opening_id, item_id, units, kobo) VALUES (?, ?, ?, ?)`, id, l.Item, l.Units, l.Kobo)
			if err != nil {
				return err
			}
			line, _ := res.LastInsertId()
			if err := logChange(tx, now, "stock_opening_lines", line); err != nil {
				return err
			}
		}
		set, err := ledgerSettings(tx)
		if err != nil {
			return err
		}
		if approve && mayApprove && !set.TwoPeople {
			return h.endStockOpening(tx, id, "", by)
		}
		return nil
	})
	if err != nil {
		return StockOpening{}, err
	}
	return h.StockOpening(ctx, id)
}

// EndStockOpening approves a signed count, or refuses it with a reason.
func (h *Hotel) EndStockOpening(ctx context.Context, id int64, refuse string, by Actor) (StockOpening, error) {
	refuse = strings.TrimSpace(refuse)
	if len(refuse) > 200 {
		return StockOpening{}, invalid("give a shorter reason")
	}
	if err := h.write(ctx, func(tx *sql.Tx) error { return h.endStockOpening(tx, id, refuse, by) }); err != nil {
		return StockOpening{}, err
	}
	return h.StockOpening(ctx, id)
}

func (h *Hotel) endStockOpening(tx *sql.Tx, id int64, refuse string, by Actor) error {
	status := "approved"
	if refuse != "" {
		status = "refused"
	}
	if refuse == "" {
		if err := h.waitingFor(tx, "stock_openings", "that count", id, by); err != nil {
			return err
		}
	} else {
		var was string
		if err := tx.QueryRow(`SELECT status FROM stock_openings WHERE id = ?`, id).Scan(&was); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if was == "refused" {
			return &Error{"bad_state", "that count is already refused"}
		}
	}
	now := h.now()
	if _, err := tx.Exec(`UPDATE stock_openings SET status = ?, approved_name = CASE WHEN ?1 = 'approved' THEN ? ELSE approved_name END, end_reason = ?, updated_at = ? WHERE id = ?`,
		status, by.Name, refuse, ts(now), id); err != nil {
		return err
	}
	return logChange(tx, now, "stock_openings", id)
}

// ---- what deliveries cost ----

// costOf keeps what the movement just written cost.
func (h *Hotel) costOf(tx *sql.Tx, now time.Time, move, kobo int64, source, note string, by Actor) error {
	res, err := tx.Exec(`INSERT INTO stock_costs (journal_id, kobo, source, note, staff_name, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		move, kobo, source, note, by.Name, ts(now), ts(now))
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	return logChange(tx, now, "stock_costs", id)
}

// StockToCost is a delivery without a cost, or one somebody typed.
type StockToCost struct {
	Move      int64  `json:"move"`
	Item      string `json:"item"`
	Unit      string `json:"unit"`
	Units     int64  `json:"units"`
	Kind      string `json:"kind"`
	Date      string `json:"date"`
	Note      string `json:"note"`
	StaffName string `json:"staff_name"`
	Kobo      int64  `json:"kobo"`
	Known     bool   `json:"known"`
	CostNote  string `json:"cost_note"`
}

// StockDeliveries lists what came in since the signed count: those without a
// cost, or all of them.
func (h *Hotel) StockDeliveries(ctx context.Context, missing bool, page, size int) (Paged[StockToCost], error) {
	where := `j.units > 0 AND j.kind IN ('receive','count','sale_void') AND j.id > (SELECT COALESCE((SELECT after_id FROM stock_openings WHERE status = 'approved' ORDER BY id DESC LIMIT 1), 9223372036854775807))`
	if missing { // a count or a cancelled sale has a cost of its own unless the value says otherwise
		var ids []string
		tx, err := h.reading(ctx)
		if err != nil {
			return Paged[StockToCost]{}, err
		}
		defer tx.Rollback()
		v, err := h.stockValues(tx, h.Today(), addDays(h.Today(), 1))
		if err != nil {
			return Paged[StockToCost]{}, err
		}
		tx.Rollback()
		h.saveStockMarks(ctx, v)
		for _, p := range v.pools {
			if p.why == stockNoCost {
				ids = append(ids, fmt.Sprint(p.move))
			}
		}
		where += ` AND c.id IS NULL AND (j.kind = 'receive' OR j.id IN (` + strings.Join(append(ids, "0"), ",") + `))`
	} else {
		where += ` AND (j.kind = 'receive' OR c.id IS NOT NULL)`
	}
	return onePage(ctx, h.db, `SELECT j.id, s.name, s.unit, j.units, j.kind, j.created_at, j.note, j.staff_name, COALESCE(c.kobo, 0), c.id IS NOT NULL, COALESCE(c.note, '')`,
		`FROM stock_journal j JOIN stock_items s ON s.id = j.item_id LEFT JOIN stock_costs c ON c.journal_id = j.id AND c.undone = 0`, where, `j.id DESC`, nil, page, size,
		func(rows *sql.Rows) (d StockToCost, err error) {
			err = rows.Scan(&d.Move, &d.Item, &d.Unit, &d.Units, &d.Kind, &d.Date, &d.Note, &d.StaffName, &d.Kobo, &d.Known, &d.CostNote)
			d.Date = h.localDate(d.Date)
			return d, err
		})
}

// SetStockCost types what a delivery cost altogether, or with take takes a
// typed cost back so it can be typed again.
func (h *Hotel) SetStockCost(ctx context.Context, move, kobo int64, note string, take bool, by Actor) error {
	note = strings.TrimSpace(note)
	if note == "" || len(note) > 200 {
		return invalid("say where it comes from, such as the bill's number, or why it was free")
	}
	return h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		var units int64
		var kind string
		err := tx.QueryRow(`SELECT units, kind FROM stock_journal WHERE id = ?`, move).Scan(&units, &kind)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if units <= 0 || kind != "receive" && kind != "count" && kind != "sale_void" {
			return invalid("only what came in has a cost of its own")
		}
		var id int64
		var source string
		err = tx.QueryRow(`SELECT id, source FROM stock_costs WHERE journal_id = ? AND undone = 0`, move).Scan(&id, &source)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if take {
			if id == 0 {
				return &Error{"bad_state", "it has no cost to take back"}
			}
			if source == "order" {
				return &Error{"bad_state", "its cost comes from the order. Send the goods back on the order instead"}
			}
			if _, err := tx.Exec(`UPDATE stock_costs SET undone = 1, note = note || ?, updated_at = ? WHERE id = ?`, " (taken back by "+by.Name+": "+note+")", ts(now), id); err != nil {
				return err
			}
			return logChange(tx, now, "stock_costs", id)
		}
		if id != 0 {
			return &Error{"bad_state", "it already has a cost. Take that back first"}
		}
		if kobo < 0 || kobo > maxStockKobo {
			return invalid("check the amount")
		}
		return h.costOf(tx, now, move, kobo, "typed", note, by)
	})
}

// ---- the values ----

type stockValues struct {
	from, to string // from isn't before the first signed count
	pools    map[int64]*stockPool
	moves    int
	starts   string // the first signed count

	// For the next report to go on from (stockmarks.go).
	marks   []stockMark
	changed int64 // what marks were worked out from, as it was
	marked  bool  // this one went on from a mark itself
}

// stockValues replays the movements from the last count signed before the
// period up to the end of it, or from a note of them when there is one. The
// caller keeps the new notes once it has stopped reading.
func (h *Hotel) stockValues(q queryer, from, to string) (stockValues, error) {
	v, err := h.stockValuesFrom(q, from, to, true)
	if err != nil || !v.marked {
		return v, err
	}
	// Should a note ever be wrong, what it leads to doesn't add up or isn't what
	// the store holds. Then nothing of it is used.
	right := true
	for _, p := range v.pools {
		right = right && p.why != stockDiffers && (p.why != "" || p.flow.balances())
	}
	if right && to > h.Today() {
		rows, err := q.Query(`SELECT id, CAST(round(on_hand * 1000) AS INTEGER) FROM stock_items`)
		if err != nil {
			return v, err
		}
		defer rows.Close()
		for rows.Next() {
			var id, held int64
			if err := rows.Scan(&id, &held); err != nil {
				return v, err
			}
			p := v.pools[id]
			right = right && (p == nil || p.why != "" || p.Units == held)
		}
		if err := rows.Err(); err != nil {
			return v, err
		}
		rows.Close()
	}
	if !right {
		return h.stockValuesFrom(q, from, to, false)
	}
	return v, nil
}

func (h *Hotel) stockValuesFrom(q queryer, from, to string, marks bool) (stockValues, error) {
	v := stockValues{from: from, to: to, pools: map[int64]*stockPool{}}
	signed, err := stockOpenings(q, `status = 'approved' AND date < ? ORDER BY after_id, id`, to)
	if err != nil || len(signed) == 0 {
		return v, err
	}
	v.starts = signed[0].Date
	first := 0
	for i, o := range signed {
		if o.Date < from { // one signed during the first day is met on the way
			first = i
		}
	}
	signed = signed[first:]
	v.from = max(from, signed[0].Date)
	pool := func(item int64) *stockPool {
		p := v.pools[item]
		if p == nil {
			p = &stockPool{byDept: map[int64]int64{}, byOut: map[int64]int64{}}
			v.pools[item] = p
		}
		return p
	}
	begun := false
	begin := func() { // the period starts: what is there now is its opening
		if !begun {
			begun = true
			for _, p := range v.pools {
				p.flow.Opening = p.StockAmount
			}
		}
	}
	// open puts a signed count in place of what was worked out.
	open := func(o StockOpening) error {
		lines, err := openingLines(q, o.ID)
		if err != nil {
			return err
		}
		if o.Date >= v.from && o.ID != signed[0].ID {
			begin()
		}
		has := map[int64]bool{}
		for _, l := range lines {
			has[l.Item] = true
			p := pool(l.Item)
			if begun && p.why == "" {
				p.flow.Restated += l.Kobo - p.Kobo
				if p.Units != l.Units {
					p.stop(stockDiffers, stockMoveRow{id: o.after, date: o.Date})
					continue
				}
			}
			if p.why != "" && begun { // what happened before the count in this period stays unknown
				continue
			}
			p.why, p.StockAmount, p.sold = "", StockAmount{l.Units, l.Kobo}, nil
		}
		for id, p := range v.pools {
			if !has[id] && (p.Units != 0 || p.why != "") {
				if begun {
					p.stop(stockDiffers, stockMoveRow{id: o.after, date: o.Date})
				} else {
					p.why, p.StockAmount, p.sold = "", StockAmount{}, nil
				}
			}
		}
		return nil
	}
	next, after := signed[1:], signed[0].after
	fromUTC, _ := h.dayBoundsUTC(v.from)
	toUTC, _ := h.dayBoundsUTC(to)
	now := stockMark{opening: signed[0].ID} // the last movement applied
	if marks {
		if err := q.QueryRow(`SELECT n FROM stock_marks_changed`).Scan(&v.changed); err != nil {
			return v, err
		}
		m, pools, err := stockMarkFor(q, signed[0], next, v, fromUTC, toUTC)
		if err != nil {
			return v, err
		}
		if m != nil {
			v.pools, v.moves, v.marked, after, begun = pools, m.moves, true, m.last, m.from != ""
			now.last, now.maxDate, now.moves = m.last, m.maxDate, m.moves
		}
	}
	if !v.marked {
		if err := open(signed[0]); err != nil {
			return v, err
		}
		if signed[0].Date >= v.from {
			begin()
		}
	}
	every, noted, opened := stockMarkEvery, now.moves, false
	if marks {
		var newest int64
		if err := q.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM stock_journal`).Scan(&newest); err != nil {
			return v, err
		}
		every = max(every, (newest-signed[0].after)/stockMarksKept)
	}
	// note keeps what is worked out so far, if it saves the next report enough.
	note := func(least int64) {
		if !marks || opened || int64(now.moves-noted) < least {
			return
		}
		noted = now.moves
		m := now
		if begun {
			m.from = fromUTC
		}
		if m.state = stockStateOf(v.pools); len(m.state) <= stockMarkMost {
			v.marks = append(v.marks, m)
		}
	}
	rows, err := q.Query(`SELECT j.id, j.item_id, j.department_id, j.units, j.kind, j.ref, j.created_at, c.kobo,
			CASE WHEN j.created_at >= ? AND j.ref LIKE 'ORD-%' THEN COALESCE((SELECT outlet_id FROM orders WHERE ref = j.ref), 0) ELSE 0 END
		FROM stock_journal j LEFT JOIN stock_costs c ON c.journal_id = j.id AND c.undone = 0
		WHERE j.id > ? AND j.kind NOT IN ('transfer','dispatch') AND j.units != 0 ORDER BY j.id`, fromUTC, after)
	if err != nil {
		return v, err
	}
	defer rows.Close()
	var list []stockMoveRow // read first: with one connection a second question would wait for ever
	flush := func() error {
		for _, m := range list {
			for len(next) > 0 && m.id > next[0].after {
				if err := open(next[0]); err != nil {
					return err
				}
				next, opened = next[1:], true
			}
			in := m.date >= fromUTC
			if in && !begun {
				note(stockMarkLeast)
				begin()
			}
			pool(m.item).apply(m, in)
			now.last, now.maxDate, now.moves = m.id, max(now.maxDate, m.date), now.moves+1
			if !begun {
				note(every)
			}
		}
		v.moves += len(list)
		list = list[:0]
		return nil
	}
	for rows.Next() {
		var m stockMoveRow
		if err := rows.Scan(&m.id, &m.item, &m.dept, &m.units, &m.kind, &m.ref, &m.date, &m.cost, &m.outlet); err != nil {
			return v, err
		}
		if m.date >= toUTC {
			break
		}
		list = append(list, m)
		if len(next) == 0 && len(list) == 4096 {
			if err := flush(); err != nil {
				return v, err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return v, err
	}
	rows.Close()
	if err := flush(); err != nil {
		return v, err
	}
	note(stockMarkLeast)
	for _, o := range next {
		if err := open(o); err != nil {
			return v, err
		}
	}
	begin()
	for _, p := range v.pools {
		p.flow.Closing = p.StockAmount
		if p.since != "" && len(p.since) > 10 {
			p.since = h.localDate(p.since)
		}
	}
	return v, nil
}

// StockValueRow is one part of the store.
type StockValueRow struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	StockFlow
	Cost int64 `json:"cost_kobo"`
}

// StockValueItem is one item.
type StockValueItem struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Unit string `json:"unit"`
	Part string `json:"part"`
	StockFlow
	Cost int64 `json:"cost_kobo"`
}

// StockUnvalued is an item left out, and why.
type StockUnvalued struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Why   string `json:"why"`
	Since string `json:"since"`
}

// StockOutlet is what an outlet sold, and what the goods in it cost.
type StockOutlet struct {
	Name      string `json:"name"`
	SalesKobo int64  `json:"sales_kobo"`
	CostKobo  int64  `json:"cost_kobo"`
	CostBP    int64  `json:"cost_bp"` // cost in hundredths of a percent of sales; -1: no sales
}

// StockValue is a period's stock in money, beside what the books count.
type StockValue struct {
	From     string           `json:"from"`
	To       string           `json:"to"`     // not included
	Starts   string           `json:"starts"` // the first signed count; "": none yet
	Policy   *StockPolicy     `json:"policy"`
	Total    StockValueRow    `json:"total"`
	Parts    []StockValueRow  `json:"parts"`
	Items    []StockValueItem `json:"items"`
	Unvalued []StockUnvalued  `json:"unvalued"`
	Depts    []NamedKobo      `json:"departments"`
	Outlets  []StockOutlet    `json:"outlets"`
	Guessed  int64            `json:"guessed"` // cancelled sales given back at another sale's cost
	Moves    int              `json:"moves"`

	BooksKobo    int64         `json:"books_kobo"`    // goods for the store the books count as a cost now
	ValuedKobo   int64         `json:"valued_kobo"`   // the same if stock were valued
	ChangeKobo   int64         `json:"change_kobo"`   // what profit would change by
	NotBilled    int64         `json:"not_billed"`    // came on orders, no bill yet, at the end
	WouldBe      []JournalLine `json:"would_be"`      // the entry it would take; never posted
	Complete     bool          `json:"complete"`      // every item is valued and sorted
	Unsorted     int           `json:"unsorted"`      // items whose category belongs to no part
	OutsideStore int64         `json:"outside_store"` // in the books, but no delivery to the store shows it
}

// NamedKobo is an amount with a name.
type NamedKobo struct {
	Name string `json:"name"`
	Kobo int64  `json:"kobo"`
}

// StockValued works a period out. It reads everything at one moment.
func (h *Hotel) StockValued(ctx context.Context, from, to string) (StockValue, error) {
	out := StockValue{From: from, To: to, Parts: []StockValueRow{}, Items: []StockValueItem{}, Unvalued: []StockUnvalued{}, Depts: []NamedKobo{}, Outlets: []StockOutlet{}, WouldBe: []JournalLine{}}
	if _, _, err := h.period(from, to); err != nil {
		return out, err
	}
	out.To = min(to, addDays(h.Today(), 1))
	if out.To <= from {
		return out, invalid("those days haven't come yet")
	}
	tx, err := h.reading(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	policies, err := stockPolicies(tx, `status = 'approved' ORDER BY id DESC LIMIT 1`)
	if err != nil {
		return out, err
	}
	if len(policies) > 0 {
		out.Policy = &policies[0]
	}
	v, err := h.stockValues(tx, from, out.To)
	if err != nil {
		return out, err
	}
	defer func() { // after everything is read: one connection may be all there is
		tx.Rollback()
		h.saveStockMarks(ctx, v)
	}()
	out.Starts, out.Moves = v.starts, v.moves
	if out.Starts == "" {
		return out, nil
	}
	out.From = v.from
	if err := h.stockRows(tx, &out, v); err != nil {
		return out, err
	}
	accounts, err := chart(tx)
	if err != nil {
		return out, err
	}
	return out, h.stockBesideBooks(tx, &out, accounts)
}

func (h *Hotel) stockRows(tx *sql.Tx, out *StockValue, v stockValues) error {
	rows, err := tx.Query(`SELECT id, name, unit, category, CAST(round(on_hand * 1000) AS INTEGER) FROM stock_items ORDER BY name, id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	now := out.To > h.Today()
	parts := map[string]*StockValueRow{}
	depts, outlets := map[int64]int64{}, map[int64]int64{}
	out.Complete = out.Policy != nil
	for rows.Next() {
		var it StockValueItem
		var cat string
		var onHand int64
		if err := rows.Scan(&it.ID, &it.Name, &it.Unit, &cat, &onHand); err != nil {
			return err
		}
		p := v.pools[it.ID]
		if p == nil {
			if now && onHand != 0 {
				p = &stockPool{}
			} else {
				continue
			}
		}
		if now && p.why == "" && p.Units != onHand {
			p.why, p.since = stockDiffers, h.Today()
		}
		if p.why != "" {
			out.Unvalued = append(out.Unvalued, StockUnvalued{it.ID, it.Name, p.why, p.since})
			out.Complete = false
			continue
		}
		if p.flow == (StockFlow{}) {
			continue
		}
		if out.Policy != nil {
			it.Part = out.Policy.Parts[category(cat)]
		}
		if it.Part == "" {
			out.Unsorted++
			out.Complete = false
		}
		it.StockFlow, it.Cost = p.flow, p.flow.CostKobo()
		if !it.balances() {
			return fmt.Errorf("stock value of item %d doesn't add up: %+v", it.ID, it.StockFlow)
		}
		out.Items = append(out.Items, it)
		out.Guessed += p.guess
		part := parts[it.Part]
		if part == nil {
			part = &StockValueRow{Key: it.Part, Name: "Not sorted yet"}
			if s := stockPart(it.Part); s != nil {
				part.Name = s.Name
			}
			parts[it.Part] = part
		}
		part.plus(it.StockFlow)
		out.Total.plus(it.StockFlow)
		for d, k := range p.byDept {
			depts[d] += k
		}
		for o, k := range p.byOut {
			outlets[o] += k
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	out.Total.Name, out.Total.Cost = "Together", out.Total.CostKobo()
	for _, s := range append(slices.Clone(StockParts), StockPart{}) {
		if p := parts[s.Key]; p != nil {
			p.Cost = p.CostKobo()
			out.Parts = append(out.Parts, *p)
		}
	}
	names := func(table string, m map[int64]int64, each func(name string, id, kobo int64)) error {
		rows, err := tx.Query(`SELECT id, name FROM ` + table + ` ORDER BY id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				return err
			}
			each(name, id, m[id])
		}
		return rows.Err()
	}
	if err := names("departments", depts, func(name string, _, kobo int64) {
		if kobo != 0 {
			out.Depts = append(out.Depts, NamedKobo{name, kobo})
		}
	}); err != nil {
		return err
	}
	sales := map[int64]int64{}
	fromUTC, _ := h.dayBoundsUTC(out.From)
	toUTC, _ := h.dayBoundsUTC(out.To)
	srows, err := tx.Query(`SELECT outlet_id, COALESCE(SUM(total_kobo), 0) FROM orders WHERE status IN ('paid','charged') AND closed_at >= ? AND closed_at < ? GROUP BY outlet_id`, fromUTC, toUTC)
	if err != nil {
		return err
	}
	defer srows.Close()
	for srows.Next() {
		var id, k int64
		if err := srows.Scan(&id, &k); err != nil {
			return err
		}
		sales[id] = k
	}
	if err := srows.Err(); err != nil {
		return err
	}
	srows.Close()
	return names("outlets", outlets, func(name string, id, kobo int64) {
		if kobo == 0 && sales[id] == 0 {
			return
		}
		o := StockOutlet{Name: name, SalesKobo: sales[id], CostKobo: kobo, CostBP: -1}
		if o.SalesKobo > 0 && kobo >= 0 && kobo < math.MaxInt64/20000 {
			o.CostBP = (20000*kobo + o.SalesKobo) / (2 * o.SalesKobo)
		}
		out.Outlets = append(out.Outlets, o)
	})
}

// stockBesideBooks compares with what the books count now. Goods bought and
// never seen by the store (a taxi, or fish that went straight to the pot)
// stay a cost either way.
func (h *Hotel) stockBesideBooks(tx *sql.Tx, out *StockValue, accounts []LedgerAccount) error {
	var bought map[string]bool
	if out.Policy != nil {
		bought = map[string]bool{}
		for _, k := range out.Policy.Bought {
			bought[k] = true
		}
	}
	list, err := h.totals(tx, out.From, out.To)
	if err != nil {
		return err
	}
	for _, e := range list {
		for _, l := range e.Lines {
			if bought[l.Key] {
				out.BooksKobo += l.Kobo
			}
		}
	}
	in := out.Total.Received.Kobo - out.Total.SentBack.Kobo
	out.OutsideStore = out.BooksKobo - in
	// Goods that never went through the store stay a cost. Goods that came
	// and aren't in the books yet cost nothing until they are used.
	out.ValuedKobo = out.Total.Cost + max(0, out.OutsideStore)
	out.ChangeKobo = out.BooksKobo - out.ValuedKobo
	owed, err := h.unbilled(tx, addDays(out.To, -1))
	if err != nil {
		return err
	}
	out.NotBilled = owed.NotBilled
	// The entry it would take, to show an accountant. Nothing posts it.
	net := map[string]int64{}
	for _, p := range out.Parts {
		s := stockPart(p.Key)
		if s == nil {
			continue
		}
		lost := p.Wasted.Kobo + p.Missing.Kobo - p.Found.Kobo
		net[s.Asset] += p.Received.Kobo - p.SentBack.Kobo - p.Cost
		net[s.Cost] += p.Used.Kobo
		net["std:losses"] += lost
	}
	for _, a := range accounts {
		if k := net[a.Key]; k != 0 {
			out.WouldBe = append(out.WouldBe, JournalLine{Key: a.Key, Account: a.Name, Kobo: k})
		}
	}
	// What came is out of the costs it is in now; the rest is owed until its
	// bill comes.
	var came int64
	for _, p := range out.Parts {
		if p.Key != "" {
			came += p.Received.Kobo - p.SentBack.Kobo
		}
	}
	expensed := max(0, min(came, out.BooksKobo))
	if expensed != 0 {
		out.WouldBe = append(out.WouldBe, JournalLine{Account: "Goods bought, now counted as a cost at once", Kobo: -expensed})
	}
	if k := came - expensed; k != 0 {
		out.WouldBe = append(out.WouldBe, JournalLine{Account: "Owed for goods that came, not in the books yet", Kobo: -k})
	}
	sort.SliceStable(out.WouldBe, func(i, j int) bool { return out.WouldBe[i].Kobo > 0 && out.WouldBe[j].Kobo < 0 })
	return nil
}

// StockToCount is what the store holds now, to sign with its cost.
type StockToCount struct {
	Openings []StockOpening     `json:"openings"`
	Items    []StockOpeningLine `json:"items"`
}

// StockOpenings lists the signed counts, newest first, and what the store
// holds now. No cost is suggested: the price on the item is today's, and what
// is on the shelf may have been bought for another.
func (h *Hotel) StockOpenings(ctx context.Context) (StockToCount, error) {
	out := StockToCount{Items: []StockOpeningLine{}}
	tx, err := h.reading(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if out.Openings, err = stockOpenings(tx, `1 = 1 ORDER BY id DESC LIMIT 24`); err != nil {
		return out, err
	}
	rows, err := tx.Query(`SELECT id, name, unit, CAST(round(on_hand * 1000) AS INTEGER) FROM stock_items WHERE round(on_hand * 1000) != 0 ORDER BY name, id`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var l StockOpeningLine
		if err := rows.Scan(&l.Item, &l.Name, &l.Unit, &l.Units); err != nil {
			return out, err
		}
		out.Items = append(out.Items, l)
	}
	return out, rows.Err()
}

// StockSorting is how the categories are sorted now, what waits, and what
// there is to sort.
type StockSorting struct {
	Now        *StockPolicy    `json:"now"`
	Waiting    *StockPolicy    `json:"waiting"`
	Parts      []StockPart     `json:"parts"`
	Categories []string        `json:"categories"`
	Accounts   []LedgerAccount `json:"accounts"`
}

// StockPolicy reads it.
func (h *Hotel) StockPolicy(ctx context.Context) (StockSorting, error) {
	out := StockSorting{Parts: StockParts, Categories: []string{}, Accounts: []LedgerAccount{}}
	tx, err := h.reading(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	list, err := stockPolicies(tx, `status IN ('approved','waiting') ORDER BY id`)
	if err != nil {
		return out, err
	}
	for i := range list {
		if list[i].Status == "approved" {
			out.Now = &list[i]
		} else {
			out.Waiting = &list[i]
		}
	}
	rows, err := tx.Query(`SELECT DISTINCT category FROM stock_items ORDER BY category`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return out, err
		}
		if c = category(c); !slices.Contains(out.Categories, c) {
			out.Categories = append(out.Categories, c)
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	rows.Close()
	all, err := chart(tx)
	for _, a := range all {
		if a.Type == AccExpense || a.Type == AccCost {
			out.Accounts = append(out.Accounts, a)
		}
	}
	return out, err
}
