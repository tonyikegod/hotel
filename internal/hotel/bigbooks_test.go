package hotel

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"
)

// Two reports were too slow on very large books (T243). This measures them,
// with the driver the tests were built with:
//
//	HMS_BIG_BOOKS=1 go test -run TestBigBooks -v ./internal/hotel
func TestBigBooks(t *testing.T) {
	if os.Getenv("HMS_BIG_BOOKS") == "" {
		t.Skip("set HMS_BIG_BOOKS=1 to measure")
	}
	// most is the aim; 0 only reports.
	measure := func(t *testing.T, name string, times int, most time.Duration, do func()) {
		var took []time.Duration
		for range times {
			at := time.Now()
			do()
			took = append(took, time.Since(at))
		}
		first := took[0]
		slices.Sort(took)
		p50, p95 := took[len(took)/2], took[(len(took)*95+99)/100-1]
		t.Logf("%-52s first %8.1f ms   p50 %8.1f ms   p95 %8.1f ms   of %d", name, ms(first), ms(p50), ms(p95), times)
		if most > 0 && p95 > most {
			t.Errorf("%s: p95 %v, the aim is %v", name, p95, most)
		}
	}
	t.Run("stock", func(t *testing.T) {
		h, c := bigStore(t, 1_000_000, 60)
		today := h.Today()
		month := today[:8] + "01"
		look := func(from string) func() {
			return func() {
				if v, err := h.StockValued(context.Background(), from, addDays(today, 1)); err != nil || len(v.Items) != 60 || len(v.Unvalued) != 0 {
					t.Fatal(err, len(v.Items), v.Unvalued)
				}
			}
		}
		upTo := func(from, to string) {
			if v, err := h.StockValued(context.Background(), from, to); err != nil || len(v.Items) != 60 || len(v.Unvalued) != 0 {
				t.Fatal(err, len(v.Items), v.Unvalued)
			}
		}
		measure(t, "stock value, this month, 1,000,000 movements", 20, time.Second, look(month))
		measure(t, "stock value, 12 months", 20, time.Second, look(addDays(today, -364)))
		measure(t, "a page of old months, each once", 24, time.Second, func() func() {
			d := today
			return func() { d = addDays(d, -30); month := d; upTo(month, addDays(month, 30)) }
		}())
		var some int64
		must(t, h.db.QueryRow(`SELECT id FROM stock_journal WHERE kind = 'receive' AND id > 500000 ORDER BY id LIMIT 1`).Scan(&some))
		measure(t, "after an old cost is corrected", 3, 0, func() {
			must(t, h.SetStockCost(context.Background(), some, 0, "wrong bill", true, owner))
			must(t, h.SetStockCost(context.Background(), some, 4_000_00, "bill", false, owner))
			look(month)()
		})
		_ = c
	})
	t.Run("ageing", func(t *testing.T) {
		for _, settled := range []bool{false, true} {
			h := bigDebts(t, 100_000, settled)
			name := "who is late, 100,000 open bills"
			if settled {
				name = "who is late, 100,000 bills, each part paid"
			}
			measure(t, name, 40, 0, func() { // the aim is 100 ms
				r, err := h.PartyAges(context.Background(), "company", h.Today())
				if err != nil || len(r.Rows) != 200 {
					t.Fatal(err, len(r.Rows))
				}
			})
		}
	})
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// bigStore is a busy bar: n movements over four years since one signed count.
func bigStore(t *testing.T, n, items int) (*Hotel, *clock) {
	t.Helper()
	c := &clock{t: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	begin := c.t.AddDate(-4, 0, 0)
	must(t, h.write(context.Background(), func(tx *sql.Tx) error {
		held := make([]int64, items+1)
		ex := func(q string, a ...any) {
			if _, err := tx.Exec(q, a...); err != nil {
				panic(err)
			}
		}
		ex(`INSERT INTO stock_openings (id, date, after_id, status, total_kobo, created_at, updated_at) VALUES (1, ?, 0, 'approved', 0, ?, ?)`, begin.Format(dateLayout), ts(begin), ts(begin))
		for i := 1; i <= items; i++ {
			ex(`INSERT INTO stock_items (id, name, unit, on_hand, updated_at) VALUES (?, ?, 'bottle', 0, ?)`, i, fmt.Sprintf("Item %03d", i), ts(begin))
			ex(`INSERT INTO stock_opening_lines (opening_id, item_id, units, kobo) VALUES (1, ?, 100000, 5000000)`, i)
			held[i] = 100_000
		}
		move, err := tx.Prepare(`INSERT INTO stock_journal (id, item_id, department_id, units, kind, note, ref, staff_name, created_at) VALUES (?, ?, 1, ?, ?, '', ?, 'Ada', ?)`)
		if err != nil {
			return err
		}
		cost, err := tx.Prepare(`INSERT INTO stock_costs (journal_id, kobo, source, created_at, updated_at) VALUES (?, ?, 'typed', ?, ?)`)
		if err != nil {
			return err
		}
		step := c.t.Sub(begin) / time.Duration(n+1)
		for i := 1; i <= n; i++ {
			at := ts(begin.Add(step * time.Duration(i)))
			item := 1 + i%items
			units, kind, ref := -int64(500+(i*7919)%2500), "sale", fmt.Sprint("ORD-", i/3)
			switch {
			case held[item]+units <= 0 || i%40 == 0:
				units, kind, ref = 100_000, "receive", ""
			case i%97 == 0:
				kind, ref = "waste", ""
			}
			held[item] += units
			if _, err := move.Exec(i, item, units, kind, ref, at); err != nil {
				return err
			}
			if units > 0 {
				if _, err := cost.Exec(i, 4_000_000+int64(i*31%2_000_000), at, at); err != nil {
					return err
				}
			}
		}
		for i := 1; i <= items; i++ {
			ex(`UPDATE stock_items SET on_hand = ? WHERE id = ?`, float64(held[i])/1000, i)
		}
		return nil
	}))
	return h, c
}

// bigDebts is n bills on 200 companies; settled pays a part of each.
func bigDebts(t *testing.T, n int, settled bool) *Hotel {
	t.Helper()
	c := &clock{t: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	var ids []int64
	for i := range 200 {
		ids = append(ids, party(t, h, Party{Kind: "company", Name: fmt.Sprintf("Company %03d", i), LimitKobo: 1}).ID)
	}
	must(t, h.write(context.Background(), func(tx *sql.Tx) error {
		doc, err := tx.Prepare(`INSERT INTO party_docs (id, party_id, number, kind, status, date, due_date, kobo, memo, created_at, updated_at, account) VALUES (?, ?, ?, ?, 'approved', ?, ?, ?, 'x', ?, ?, ?)`)
		if err != nil {
			return err
		}
		now := ts(c.t)
		for i := 1; i <= n; i++ {
			date := addDays("2026-12-20", -(i/200*13+i)%600)
			if _, err := doc.Exec(i, ids[i%200], fmt.Sprint("C-", i), "charge", date, addDays(date, 30), 100_00+i, now, now, ""); err != nil {
				return err
			}
			if !settled {
				continue
			}
			if _, err := doc.Exec(n+i, ids[i%200], fmt.Sprint("R-", i), "receipt", addDays(date, 1), "", 50_00, now, now, "transfer"); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO party_allocs (from_doc, to_doc, kobo, created_at, updated_at) VALUES (?, ?, 5000, ?, ?)`, n+i, i, now, now); err != nil {
				return err
			}
		}
		return nil
	}))
	return h
}
