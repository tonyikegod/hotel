package hotel

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"math/rand/v2"
	"reflect"
	"testing"
	"time"
)

// Every stock test keeps notes as often as it can, and value() compares each
// answer with one worked out from the beginning.
func init() { stockMarkEvery, stockMarkLeast = 7, 3 }

// withoutNotes is the same report from the signed count on.
func sameWithoutNotes(t *testing.T, h *Hotel, from, to string) {
	t.Helper()
	a, err := h.stockValues(h.db, from, to)
	must(t, err)
	b, err := h.stockValuesFrom(h.db, from, to, false)
	must(t, err)
	if a.from != b.from || a.starts != b.starts || a.moves != b.moves || len(a.pools) != len(b.pools) {
		t.Fatalf("%s to %s: with notes %+v\nwithout %+v", from, to, a, b)
	}
	for id, p := range b.pools {
		if !samePool(a.pools[id], p) {
			t.Fatalf("%s to %s, item %d, marked %v:\nwith    %+v\nwithout %+v", from, to, id, a.marked, a.pools[id], p)
		}
	}
}

func samePool(a, b *stockPool) bool {
	if a == nil || len(a.sold) != len(b.sold) {
		return false
	}
	x, y := *a, *b
	if len(x.sold) == 0 {
		x.sold, y.sold = nil, nil
	}
	return reflect.DeepEqual(x, y)
}

// Notes never change a figure, whatever is put right afterwards: costs of old
// deliveries typed, taken back and typed again, counts signed and refused,
// reports of any days in any order.
func TestStockNotesChangeNothing(t *testing.T) {
	ctx := context.Background()
	used, kept := 0, 0
	for seed := uint64(1); seed <= 6; seed++ {
		r := rand.New(rand.NewPCG(seed, 241))
		h, c, it := stockHotel(t, "Star", "Rice", "Gin", "Soap")
		begin := h.Today()
		put := func(item, n int64, kind, ref string) {
			must(t, h.write(ctx, func(tx *sql.Tx) error {
				return h.departmentMove(tx, h.now(), 1, item, float64(n)/1000, kind, "x", ref, owner)
			}))
		}
		held := func(item int64) (n int64) {
			must(t, h.db.QueryRow(`SELECT CAST(round(on_hand * 1000) AS INTEGER) FROM stock_items WHERE id = ?`, item).Scan(&n))
			return n
		}
		count := func() {
			var lines []StockOpeningLine
			for _, s := range it {
				if n := held(s.ID); n > 0 {
					lines = append(lines, StockOpeningLine{Item: s.ID, Units: n, Kobo: r.Int64N(900_000_00)})
				}
			}
			sign(t, h, lines...)
		}
		for _, s := range it {
			put(s.ID, 50_000, "receive", "")
		}
		count()
		var deliveries []int64
		serial := 0
		for range 300 {
			s := it[r.IntN(len(it))].ID
			switch k := r.IntN(20); {
			case k < 10:
				if have := held(s); have > 0 {
					serial++
					put(s, -(1 + r.Int64N(min(have, 4000))), "sale", fmt.Sprint("ORD-", serial))
				}
			case k == 10 && serial > 0:
				put(s, 1+r.Int64N(500), "sale_void", fmt.Sprint("ORD-", 1+r.IntN(serial)))
			case k == 11:
				if have := held(s); have > 0 {
					put(s, -(1 + r.Int64N(min(have, 900))), "waste", "")
				}
			case k < 15:
				put(s, 1+r.Int64N(40_000), "receive", "")
				id := lastMove(t, h)
				deliveries = append(deliveries, id)
				if r.IntN(8) > 0 {
					must(t, h.SetStockCost(ctx, id, r.Int64N(2_000_000_00), "bill", false, owner))
				}
			case k < 17 && len(deliveries) > 0: // an old delivery is put right
				id := deliveries[r.IntN(len(deliveries))]
				if h.SetStockCost(ctx, id, 0, "wrong", true, owner) == nil && r.IntN(4) == 0 {
					continue
				}
				must(t, h.SetStockCost(ctx, id, r.Int64N(2_000_000_00), "bill", false, owner))
			case k == 17 && r.IntN(4) == 0:
				count()
			case k == 18 && r.IntN(6) == 0:
				var id int64
				h.db.QueryRow(`SELECT id FROM stock_openings WHERE status = 'approved' ORDER BY random() LIMIT 1`).Scan(&id)
				h.EndStockOpening(ctx, id, "counted wrong", owner)
			default:
				c.advance(time.Duration(r.IntN(60)) * time.Hour)
			}
			span := daysBetween(begin, h.Today()) + 1
			from := addDays(begin, r.IntN(span))
			to := addDays(from, 1+r.IntN(daysBetween(from, h.Today())+1))
			sameWithoutNotes(t, h, from, to)
			if _, err := h.StockValued(ctx, from, to); err != nil { // keeps notes
				t.Fatal(err)
			}
			if v, _ := h.stockValues(h.db, from, to); v.marked {
				used++
			}
			sameWithoutNotes(t, h, from, to)
			var n, views int
			must(t, h.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(from_utc != ''), 0) FROM stock_marks`).Scan(&n, &views))
			if n > stockMarksKept+stockViewsKept || views > stockViewsKept {
				t.Fatal("too many notes:", n, views)
			}
			kept = max(kept, n)
		}
	}
	if used < 300 || kept < stockMarksKept {
		t.Errorf("the notes were used %d times and %d kept: the test shows little", used, kept)
	}
}

// A note that is damaged, or wrong, is no harm; a change while a report is
// being made keeps its notes out.
func TestStockNotesGoneBad(t *testing.T) {
	ctx := context.Background()
	h, _, it := stockHotel(t, "Star")
	star := it[0].ID
	_, err := h.MoveStock(ctx, star, "receive", 100, "", owner)
	must(t, err)
	sign(t, h, StockOpeningLine{Item: star, Units: 100_000, Kobo: 1_000_00})
	for range 30 {
		must(t, h.write(ctx, func(tx *sql.Tx) error { return h.departmentMove(tx, h.now(), 1, star, -1, "sale", "x", "ORD-1", owner) }))
	}
	today, next := h.Today(), addDays(h.Today(), 1)
	want := value(t, h, today, next).Total
	notes := func() (n int) {
		must(t, h.db.QueryRow(`SELECT COUNT(*) FROM stock_marks`).Scan(&n))
		return n
	}
	if notes() == 0 {
		t.Fatal("no notes")
	}
	wrong := stockStateOf(map[int64]*stockPool{star: {StockAmount: StockAmount{5, 5}}})
	for name, state := range map[string][]byte{"empty": {}, "garbage": []byte("garbage"), "cut short": wrong[:len(wrong)/2], "another store's": wrong} {
		_, err := h.db.Exec(`UPDATE stock_marks SET state = ?`, state)
		must(t, err)
		if got := value(t, h, today, next).Total; got != want {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
	}
	// Somebody corrects a cost between the reading and the keeping.
	h.db.Exec(`DELETE FROM stock_marks`)
	v, err := h.stockValues(h.db, today, next)
	must(t, err)
	if len(v.marks) == 0 {
		t.Fatal("nothing to keep")
	}
	_, err = h.MoveStock(ctx, star, "receive", 1, "", owner)
	must(t, err)
	must(t, h.SetStockCost(ctx, lastMove(t, h), 7, "bill", false, owner))
	h.saveStockMarks(ctx, v)
	if notes() != 0 {
		t.Error("kept a note of what was true before the correction")
	}
	// The order of the bytes and back.
	p := map[int64]*stockPool{3: {StockAmount: StockAmount{1, 2}, flow: StockFlow{Restated: -9, Used: StockAmount{-4, 5}}, why: "x", move: 8, since: "2026", guess: 3,
		sold: []stockSold{{"ORD-É", 1, 2, 3, 4, 5}}, byDept: map[int64]int64{1: -7}, byOut: map[int64]int64{}}}
	b, err := stockPoolsOf(stockStateOf(p))
	if err != nil || !reflect.DeepEqual(b, p) {
		t.Errorf("%v %+v", err, b[3])
	}
	whole := stockStateOf(p)
	for i := range whole {
		if b, err := stockPoolsOf(whole[:i]); err == nil {
			t.Errorf("cut at %d of %d: %+v", i, len(whole), b)
		}
		if b, err := stockPoolsOf(append(bytes.Clone(whole[:i]), whole[i]^0x55)); err == nil && i < len(whole)-1 {
			t.Errorf("damaged at %d: %+v", i, b)
		}
	}
}
