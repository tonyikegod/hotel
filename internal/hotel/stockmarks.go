package hotel

// Notes of what the store held at some movement (T241), so that a hotel with
// years of movements since its signed count doesn't read them all again for
// each report.
//
// A note is exactly what stockValues had worked out after one movement. It is
// never the truth: triggers in the database (migration 0049) delete it in the
// same step that changes anything it came from, such as the cost of an old
// delivery or a refused count, and a report that doesn't agree with what the
// store holds works everything out again without notes.

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"slices"
)

const (
	// stockMarkRules changes whenever stockPool.apply, or what a note holds,
	// changes, so that older notes aren't used.
	stockMarkRules = 1

	stockMarksKept = 12      // from the signed count on
	stockViewsKept = 3       // half way through a report looked at before
	stockMarkMost  = 4 << 20 // bytes
)

// Tests make these small.
var (
	stockMarkEvery int64 = 20_000 // movements between notes, or more for a long history
	stockMarkLeast int64 = 5_000  // a note saves at least this many
)

type stockMark struct {
	opening int64
	from    string // the first moment of the period, when it is inside one
	last    int64
	maxDate string
	moves   int
	state   []byte
}

// stockMarkFor is the latest note a report can go on from: everything in it
// lies before the period, or it is from the same period. Counts signed after
// the first must come after it.
func stockMarkFor(q queryer, opening StockOpening, next []StockOpening, v stockValues, fromUTC, toUTC string) (*stockMark, map[int64]*stockPool, error) {
	limit := int64(1<<63 - 1)
	for _, o := range next {
		limit = min(limit, o.after)
	}
	before := fromUTC
	if opening.Date >= v.from {
		before = "" // the period starts with the count
	}
	m := &stockMark{opening: opening.ID}
	err := q.QueryRow(`SELECT from_utc, last_id, max_date, moves, state FROM stock_marks
		WHERE rules = ?1 AND opening_id = ?2 AND last_id <= ?3 AND last_id > ?4 AND (from_utc = '' AND max_date < ?5 OR from_utc = ?6 AND max_date < ?7)
		ORDER BY last_id DESC, from_utc LIMIT 1`, stockMarkRules, opening.ID, limit, opening.after, before, fromUTC, toUTC).
		Scan(&m.from, &m.last, &m.maxDate, &m.moves, &m.state)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	pools, err := stockPoolsOf(m.state)
	if err != nil { // damaged: work it out again
		return nil, nil, nil
	}
	return m, pools, nil
}

// saveStockMarks keeps the notes of a report, unless something they were
// worked out from has changed since it read the records. Without them the
// next report is only slower, so a failure is no error.
func (h *Hotel) saveStockMarks(ctx context.Context, v stockValues) {
	if len(v.marks) == 0 {
		return
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		var changed int64
		if err := tx.QueryRow(`SELECT n FROM stock_marks_changed`).Scan(&changed); err != nil || changed != v.changed {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM stock_marks WHERE rules != ? OR opening_id NOT IN (SELECT id FROM stock_openings WHERE status = 'approved')`, stockMarkRules); err != nil {
			return err
		}
		for _, m := range v.marks {
			if _, err := tx.Exec(`INSERT OR REPLACE INTO stock_marks (rules, opening_id, from_utc, last_id, max_date, moves, state) VALUES (?, ?, ?, ?, ?, ?, ?)`,
				stockMarkRules, m.opening, m.from, m.last, m.maxDate, m.moves, m.state); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`DELETE FROM stock_marks WHERE from_utc != '' AND id NOT IN (SELECT id FROM stock_marks WHERE from_utc != '' ORDER BY id DESC LIMIT ?)`, stockViewsKept); err != nil {
			return err
		}
		// Of the others, drop the one the next makes least use of, so that
		// what is left lies evenly over the whole history.
		ids, lasts := []int64{}, []int64{}
		rows, err := tx.Query(`SELECT id, last_id FROM stock_marks WHERE from_utc = '' ORDER BY last_id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, last int64
			if err := rows.Scan(&id, &last); err != nil {
				return err
			}
			ids, lasts = append(ids, id), append(lasts, last)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
		for len(ids) > stockMarksKept {
			worst, gap := 0, int64(1<<63-1)
			for i := range len(ids) - 1 { // the newest stays
				start := int64(0)
				if i > 0 {
					start = lasts[i-1]
				}
				if g := lasts[i+1] - start; g < gap {
					worst, gap = i, g
				}
			}
			if _, err := tx.Exec(`DELETE FROM stock_marks WHERE id = ?`, ids[worst]); err != nil {
				return err
			}
			ids, lasts = slices.Delete(ids, worst, worst+1), slices.Delete(lasts, worst, worst+1)
		}
		return nil
	})
	if err != nil && ctx.Err() == nil {
		slog.Warn("notes of the store's value not kept", "err", err)
	}
}

// ---- a note as bytes: numbers as varints, packed, with gzip's checksum ----

func stockStateOf(pools map[int64]*stockPool) []byte {
	var b []byte
	num := func(list ...int64) {
		for _, n := range list {
			b = binary.AppendVarint(b, n)
		}
	}
	text := func(s string) { num(int64(len(s))); b = append(b, s...) }
	sums := func(m map[int64]int64) {
		num(int64(len(m)))
		for k, v := range m {
			num(k, v)
		}
	}
	num(int64(len(pools)))
	for id, p := range pools {
		f := p.flow
		num(id, p.Units, p.Kobo, p.move, p.guess, f.Restated)
		for _, a := range f.amounts() {
			num(a.Units, a.Kobo)
		}
		text(p.why)
		text(p.since)
		sums(p.byDept)
		sums(p.byOut)
		num(int64(len(p.sold)))
		for _, s := range p.sold {
			text(s.ref)
			num(s.dept, s.units, s.kobo, s.back, s.backed)
		}
	}
	var out bytes.Buffer
	z, _ := gzip.NewWriterLevel(&out, gzip.BestSpeed)
	z.Write(b) // into memory: can't fail
	z.Close()
	return out.Bytes()
}

// amounts are the flow's amounts, always in this order.
func (f *StockFlow) amounts() []*StockAmount {
	return []*StockAmount{&f.Opening, &f.Received, &f.SentBack, &f.Used, &f.Wasted, &f.Missing, &f.Found, &f.Closing}
}

func stockPoolsOf(state []byte) (map[int64]*stockPool, error) {
	z, err := gzip.NewReader(bytes.NewReader(state))
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(z, 64<<20))
	if err != nil {
		return nil, err
	}
	bad := errors.New("a damaged note")
	num := func() int64 {
		n, size := binary.Varint(b)
		if size <= 0 {
			err, b = bad, nil
			return 0
		}
		b = b[size:]
		return n
	}
	count := func() int64 { // never more than there are bytes
		n := num()
		if n < 0 || n > int64(len(b)) {
			err = bad
			return 0
		}
		return n
	}
	text := func() string {
		n := count()
		s := string(b[:n])
		b = b[n:]
		return s
	}
	sums := func() map[int64]int64 {
		m := map[int64]int64{}
		for range count() {
			k := num()
			m[k] = num()
		}
		return m
	}
	pools := map[int64]*stockPool{}
	for range count() {
		p := &stockPool{}
		pools[num()] = p
		p.Units, p.Kobo, p.move, p.guess, p.flow.Restated = num(), num(), num(), num(), num()
		for _, a := range p.flow.amounts() {
			a.Units, a.Kobo = num(), num()
		}
		p.why, p.since = text(), text()
		p.byDept, p.byOut = sums(), sums()
		n := count()
		p.sold = make([]stockSold, 0, n)
		for range n {
			p.sold = append(p.sold, stockSold{text(), num(), num(), num(), num(), num()})
		}
		if err != nil {
			break
		}
	}
	if err == nil && len(b) != 0 {
		err = bad
	}
	return pools, err
}
