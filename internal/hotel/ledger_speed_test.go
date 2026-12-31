package hotel

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sort"
	"testing"
	"time"
)

// TestLedgerSpeed times the statements on a big, busy hotel: 60 rooms, three
// years, about 100,000 entries a year. It prints figures rather than failing
// on them, because a shared test machine's speed says little:
//
//	HMS_LEDGER_SPEED=1 go test -run TestLedgerSpeed -v ./internal/hotel
func TestLedgerSpeed(t *testing.T) {
	if os.Getenv("HMS_LEDGER_SPEED") == "" {
		t.Skip("set HMS_LEDGER_SPEED=1 to measure")
	}
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	var numbers []string
	for i := 0; i < 60; i++ {
		numbers = append(numbers, fmt.Sprint(100+i))
	}
	seed(t, h, numbers...)
	h.SaveTax(ctx, Tax{Name: "VAT", RateBP: 750, AppliesTo: "all", InBarPrices: true, Active: true})
	bar, _ := h.SaveOutlet(ctx, Outlet{Name: "Bar", Active: true})
	c.t = time.Date(2024, 1, 1, 9, 0, 0, 0, time.UTC)
	postJournal(t, h, "opening", "2024-01-01", "Old books", "transfer", 5_000_000_00, "std:capital", -5_000_000_00)
	c.t = time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	if err := h.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO guests (id, name, phone, updated_at) VALUES (999, 'Guest', '', '')`); err != nil {
			return err
		}
		n := 0
		for day := "2024-01-01"; day < "2026-12-20"; day = addDays(day, 1) {
			at := day + "T10:00:00Z"
			for i := 0; i < 30; i++ {
				n++
				res, err := tx.Exec(`INSERT INTO bookings (ref, room_id, guest_id, check_in, check_out, status, source, total_kobo, created_at, updated_at)
					VALUES (?, ?, 999, ?, ?, 'checked_out', 'desk', 5000000, ?, ?)`, fmt.Sprintf("B%d", n), 1+(n%60), day, addDays(day, 2), at, at)
				if err != nil {
					return err
				}
				id, _ := res.LastInsertId()
				for _, kind := range []string{"payment", "charge"} {
					if _, err := tx.Exec(`INSERT INTO folio_lines (booking_id, kind, description, amount_kobo, method, created_at, updated_at) VALUES (?, ?, 'x', 5375000, 'cash', ?, ?)`, id, kind, at, at); err != nil {
						return err
					}
				}
			}
			for i := 0; i < 180; i++ {
				n++
				res, err := tx.Exec(`INSERT INTO orders (ref, outlet_id, status, total_kobo, subtotal_kobo, method, created_at, closed_at, updated_at) VALUES (?, ?, 'paid', 350000, 350000, 'cash', ?, ?, ?)`,
					fmt.Sprintf("ORD-%d", n), bar.ID, at, at, at)
				if err != nil {
					return err
				}
				id, _ := res.LastInsertId()
				if _, err := tx.Exec(`INSERT INTO order_payments (order_id, method, amount_kobo, created_at) VALUES (?, 'cash', 350000, ?)`, id, at); err != nil {
					return err
				}
			}
			for i := 0; i < 6; i++ {
				if _, err := tx.Exec(`INSERT INTO expenses (date, category, description, amount_kobo, method, created_at, updated_at) VALUES (?, 'Diesel', 'x', 500000, 'cash', ?, ?)`, day, at, at); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	h.db.Exec("ANALYZE")
	year, _, err := h.journal(ctx, "2025-01-01", "2026-01-01")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d entries in a year", len(year))
	measure := func(name string, times int, f func() error) {
		var took []time.Duration
		for i := 0; i < times; i++ {
			a := time.Now()
			if err := f(); err != nil {
				t.Fatal(name, err)
			}
			took = append(took, time.Since(a))
		}
		sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
		t.Logf("%-44s middle %7.1f ms, slowest %7.1f ms", name, float64(took[len(took)/2].Microseconds())/1000, float64(took[len(took)-1].Microseconds())/1000)
	}
	stmt := func(from, to string) func() error {
		return func() error { _, err := h.Statements(ctx, from, to); return err }
	}
	page := func(key string) func() error {
		return func() error { _, err := h.Ledger(ctx, key, "2026-12-01", "2027-01-01", "", 1, 50); return err }
	}
	measure("a month's statements, nothing closed", 3, stmt("2026-12-01", "2027-01-01"))
	for {
		from, to, err := h.nextClose(h.db)
		if err != nil {
			t.Fatal(err)
		}
		if to == "" {
			break
		}
		if _, err := h.CloseMonth(ctx, from, to, "", owner); err != nil {
			t.Fatal(err)
		}
	}
	measure("closing screen, 35 months closed", 3, func() error { _, err := h.Closing(ctx); return err })
	measure("this month's statements, others closed", 9, stmt("2026-12-01", "2027-01-01"))
	measure("last month's statements", 9, stmt("2026-11-01", "2026-12-01"))
	measure("profit by department, this month", 9, func() error { _, err := h.ProfitByCentre(ctx, "2026-12-01", "2027-01-01"); return err })
	measure("a year's statements", 5, stmt("2025-01-01", "2026-01-01"))
	measure("cash page, this month", 9, page("cash"))
	measure("posting a journal", 50, func() error {
		j, err := h.SaveJournal(ctx, Journal{Kind: "general", Date: "2026-12-19", Memo: "x", Lines: []JournalLine{{Key: "exp:rent", Kobo: 1}, {Key: "cash", Kobo: -1}}}, true, accountant)
		if err == nil {
			_, err = h.PostJournal(ctx, j.ID, owner)
		}
		return err
	})
}

// TestStockSpeed times the value of the store after 100,000 movements and
// after 1,000,000, and the ageing report over 100,000 bills:
//
//	HMS_LEDGER_SPEED=1 go test -run TestStockSpeed -v -timeout 30m ./internal/hotel
func TestStockSpeed(t *testing.T) {
	if os.Getenv("HMS_LEDGER_SPEED") == "" {
		t.Skip("set HMS_LEDGER_SPEED=1 to measure")
	}
	ctx := context.Background()
	h, c, _ := stockHotel(t)
	const items = 200
	var lines []StockOpeningLine
	for i := range items {
		it, err := h.SaveStockItem(ctx, StockItem{Name: fmt.Sprint("Item ", i), Unit: "kg", Category: "Beer", Active: true})
		must(t, err)
		_, err = h.MoveStock(ctx, it.ID, "receive", 1000, "", owner)
		must(t, err)
		lines = append(lines, StockOpeningLine{Item: it.ID, Units: 1_000_000, Kobo: 700_000_01})
	}
	sign(t, h, lines...)
	depot := party(t, h, Party{Kind: "supplier", Name: "Depot"})
	measure := func(name string, times int, f func() error) {
		var took []float64
		for range times {
			a := time.Now()
			must(t, f())
			took = append(took, float64(time.Since(a).Microseconds())/1000)
		}
		sort.Float64s(took)
		at := func(p int) float64 { return took[(len(took)*p+99)/100-1] }
		t.Logf("%-46s p50 %7.1f ms, p95 %7.1f ms, p99 %7.1f ms", name, at(50), at(95), at(99))
	}
	n, day := 0, c.t
	grow := func(to int) {
		must(t, h.write(ctx, func(tx *sql.Tx) error {
			for ; n < to; n++ {
				at := ts(day.Add(time.Duration(n) * 75 * time.Second))
				item, units, kind := 1+n%items, -500, "sale"
				if (n/items)%5 == 4 {
					units, kind = 2000, "receive"
				}
				r, err := tx.Exec(`INSERT INTO stock_journal (department_id, item_id, units, kind, note, ref, staff_name, created_at) VALUES (1, ?, ?, ?, '', ?, '', ?)`, item, units, kind, fmt.Sprint("ORD-", n), at)
				if err != nil {
					return err
				}
				if kind == "receive" {
					id, _ := r.LastInsertId()
					if _, err := tx.Exec(`INSERT INTO stock_costs (journal_id, kobo, source, created_at, updated_at) VALUES (?, ?, 'typed', ?, ?)`, id, 140_000+n%977, at, at); err != nil {
						return err
					}
				}
			}
			return nil
		}))
		c.t = day.Add(time.Duration(n) * 75 * time.Second)
		h.db.Exec("ANALYZE")
	}
	for _, size := range []int{100_000, 1_000_000} {
		grow(size)
		from := h.Today()[:7] + "-01"
		if size > 100_000 && time.Duration(size)*75*time.Second > MaxReportDays*24*time.Hour {
			from = addDays(h.Today(), -30)
		}
		v := value(t, h, from, addDays(h.Today(), 1))
		if v.Moves == 0 {
			t.Fatalf("%+v", v)
		}
		measure(fmt.Sprintf("a month's stock value, %d movements since a count", v.Moves), 30, func() error {
			_, err := h.StockValued(ctx, from, addDays(h.Today(), 1))
			return err
		})
	}
	must(t, h.write(ctx, func(tx *sql.Tx) error {
		for i := range 100_000 {
			date := addDays("2026-12-01", i%300)
			if _, err := tx.Exec(`INSERT INTO party_docs (party_id, number, kind, date, due_date, kobo, account, status, created_at, updated_at) VALUES (?, ?, 'bill', ?, ?, 100, 'exp:diesel', 'approved', ?, ?)`,
				depot.ID, fmt.Sprint("X", i), date, date, date, date); err != nil {
				return err
			}
		}
		return nil
	}))
	h.db.Exec("ANALYZE")
	measure("what is owed and how late, 100000 bills", 50, func() error { _, err := h.PartyAges(ctx, "supplier", h.Today()); return err })
	measure("goods without a bill", 50, func() error { _, err := h.Unbilled(ctx, h.Today()); return err })
}
