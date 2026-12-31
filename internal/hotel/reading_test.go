package hotel

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// A long report must not keep the front desk from saving (T237).
func TestAReportDoesNotHoldUpTheDesk(t *testing.T) {
	h := newTestHotel(t, &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)})
	rt := seed(t, h, "101")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tx, err := h.reading(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	rooms := func() (n int) {
		if err := tx.QueryRow(`SELECT COUNT(*) FROM rooms`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := rooms()
	start := time.Now()
	if _, err := h.SaveRoom(ctx, Room{Number: "102", RoomTypeID: rt.ID, Active: true}); err != nil {
		t.Fatal("a save while a report is open:", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatal("the save waited", took, "for the report")
	}
	if rooms() != before {
		t.Fatal("the report saw a change made after it began, so its parts may not agree")
	}
}

// Only what writes may take the hotel's one place to write.
func TestWhatOnlyReadsOpensToRead(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	fn := regexp.MustCompile(`(?ms)^func .*?^}`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, body := range fn.FindAllString(string(src), -1) {
			if strings.Contains(body, ".BeginTx(ctx, nil)") && !strings.Contains(body, "Commit()") {
				t.Errorf("%s: this never saves anything, so it must use h.reading:\n%s", f, strings.SplitN(body, "\n", 2)[0])
			}
		}
	}
}

// One day's sales are found by their day, however many years came before.
func TestSalesAreFoundByDay(t *testing.T) {
	h := newTestHotel(t, &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)})
	for q, want := range map[string]string{
		`SELECT outlet_id, SUM(total_kobo), SUM(charged_kobo) FROM orders WHERE status IN ('paid','charged') AND closed_at >= '2026' AND closed_at < '2027' GROUP BY 1`: "COVERING INDEX orders_sold (status=? AND closed_at>? AND closed_at<?)",
		`SELECT method, SUM(amount_kobo) FROM order_payments WHERE created_at >= '2026' AND created_at < '2027' GROUP BY 1`:                                             "COVERING INDEX order_payments_taken",
		`SELECT method, SUM(amount_kobo) FROM order_payments WHERE order_id = 1 GROUP BY 1`:                                                                             "COVERING INDEX order_payments_of",
		`SELECT department_id, item_id, SUM(units) FROM stock_journal GROUP BY 1, 2`:                                                                                    "stock_journal_held",
		`SELECT id FROM orders WHERE status = 'open' AND outlet_id = 1`:                                                                                                 "INDEX orders_status",
	} {
		if plan := planOf(t, h.db, q); !strings.Contains(plan, want) {
			t.Errorf("%s\nis read with %s\nwant %s", q, plan, want)
		}
	}
}

func planOf(t *testing.T, db *sql.DB, q string) string {
	t.Helper()
	rows, err := db.Query("EXPLAIN QUERY PLAN " + q)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id, parent, unused int
		var s string
		if err := rows.Scan(&id, &parent, &unused, &s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return strings.Join(out, "; ")
}

func TestTaxReportOnePageKeepsTheTotals(t *testing.T) {
	r := TaxReport{TotalKobo: 45}
	for i := range 45 {
		r.Bills = append(r.Bills, TaxBill{TotalKobo: int64(i)})
	}
	all := r.Bills
	for _, x := range [][4]int{{1, 20, 0, 20}, {3, 20, 40, 5}, {9, 20, 40, 5}} { // page, size, first, how many
		p := r
		p.OnePage(x[0], x[1])
		if len(p.Bills) != x[3] || p.Bills[0].TotalKobo != all[x[2]].TotalKobo || p.BillCount != 45 || p.TotalKobo != 45 {
			t.Errorf("page %d: %d bills of %d, first %d", x[0], len(p.Bills), p.BillCount, p.Bills[0].TotalKobo)
		}
	}
	none := TaxReport{Bills: []TaxBill{}}
	if none.OnePage(1, 20); len(none.Bills) != 0 || none.BillCount != 0 {
		t.Error(none)
	}
}
