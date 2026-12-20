package hotel

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"
)

// fill writes n rows of a table the quick way, and the odd helper row.
func fill(t *testing.T, h *Hotel, query string, n int, args func(i int) []any) {
	t.Helper()
	tx, err := h.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	st, err := tx.Prepare(query)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= n; i++ {
		if _, err := st.Exec(args(i)...); err != nil {
			t.Fatalf("row %d: %v", i, err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// walk reads every page and checks nothing is missed or shown twice; it
// returns the last row: the oldest.
func walk[T any](t *testing.T, name string, want int, key func(T) any, get func(page, size int) (Paged[T], error)) T {
	t.Helper()
	seen := map[any]bool{}
	var last T
	for p := 1; ; p++ {
		pg, err := get(p, 100)
		if err != nil {
			t.Fatalf("%s page %d: %v", name, p, err)
		}
		if pg.Total != want || pg.Page != p || len(pg.Items) > 100 {
			t.Fatalf("%s page %d: total %d (want %d), page %d, %d rows", name, p, pg.Total, want, pg.Page, len(pg.Items))
		}
		for _, it := range pg.Items {
			if seen[key(it)] {
				t.Fatalf("%s: %v shown twice", name, key(it))
			}
			seen[key(it)], last = true, it
		}
		if p*100 >= want {
			break
		}
	}
	if len(seen) != want {
		t.Fatalf("%s: reached %d of %d", name, len(seen), want)
	}
	return last
}

// T105: every list that used to stop at 50 to 2,000 rows reaches its oldest.
func TestEveryListReachesTheOldestRow(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101")
	const n = 2150 // more than the highest old cap
	now := ts(c.now())
	day := func(i int) string {
		return time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i).Format(dateLayout)
	}

	fill(t, h, `INSERT INTO guests (id, name, phone, updated_at) VALUES (?, ?, '0803', ?)`, n,
		func(i int) []any { return []any{i, fmt.Sprintf("Guest %04d", i), now} })
	fill(t, h, `INSERT INTO booking_groups (id, ref, name, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`, 450,
		func(i int) []any { return []any{i, fmt.Sprint("GR-", i), fmt.Sprint("Group ", i), now, now} })
	// Guest 1 stays every day; the others once, guest n on the first day.
	fill(t, h, `INSERT INTO bookings (id, ref, room_id, guest_id, check_in, check_out, status, source, total_kobo, created_at, updated_at)
		VALUES (?, ?, 1, ?, ?, ?, 'checked_out', 'desk', 100, ?, ?)`, 2*n, func(i int) []any {
		g := 1
		if i > n {
			g = max(i-n, 2)
		}
		return []any{i, fmt.Sprint("BK-", i), g, day(i % n), day(i%n + 1), now, now}
	})
	fill(t, h, `INSERT INTO invoices (id, number, year, seq, booking_id, bill_to, snapshot, total_kobo, balance_kobo, status, staff_name, created_at, updated_at)
		VALUES (?, ?, 2026, ?, 1, '', '{}', 100, 0, ?, '', ?, ?)`, 730, func(i int) []any {
		return []any{i, fmt.Sprint("INV-", i), i, []string{"paid", "unpaid", "void"}[i%3], now, now}
	})
	fill(t, h, `INSERT INTO expenses (id, date, category, description, amount_kobo, method, staff_id, staff_name, created_at, updated_at)
		VALUES (?, '2026-12-05', 'Fuel', ?, 100, 'cash', 1, '', ?, ?)`, n, func(i int) []any { return []any{i, fmt.Sprint(i), now, now} })
	fill(t, h, `INSERT INTO shifts (id, staff_id, staff_name, opened_at, closed_at, updated_at) VALUES (?, ?, 'x', ?, ?, ?)`, 730,
		func(i int) []any { return []any{i, i%2 + 1, day(i) + "T08:00:00Z", day(i) + "T16:00:00Z", now} })
	fill(t, h, `INSERT INTO stock_items (id, name, unit, updated_at) VALUES (?, 'Rice', 'kg', ?)`, 1, func(i int) []any { return []any{i, now} })
	fill(t, h, `INSERT INTO stock_moves (id, stock_item_id, kind, qty, on_hand_after, note, ref, staff_name, created_at) VALUES (?, 1, 'receive', 1, ?, '', '', '', ?)`, 730,
		func(i int) []any { return []any{i, i, now} })
	fill(t, h, `INSERT INTO maintenance_requests (id, area, title, status, done_at, created_at, updated_at) VALUES (?, 'Pool', ?, 'done', ?, ?, ?)`, 730,
		func(i int) []any { return []any{i, fmt.Sprint(i), day(i) + "T08:00:00Z", now, now} })

	if g := walk(t, "guests", n, func(g GuestSummary) any { return g.ID }, func(p, s int) (Paged[GuestSummary], error) { return h.GuestsPage(ctx, "", p, s) }); g.ID != n {
		t.Errorf("the last guest is %d, want the one who came longest ago", g.ID)
	}
	if pg, err := h.GuestsPage(ctx, "Guest 0002", 1, 10); err != nil || pg.Total != 1 || pg.Items[0].Stays != 2 {
		t.Errorf("guest search: %+v %v", pg, err)
	}
	if b := walk(t, "a guest's stays", n, func(b Booking) any { return b.ID }, func(p, s int) (Paged[Booking], error) { return h.GuestStays(ctx, 1, p, s) }); b.CheckIn != day(0) {
		t.Errorf("the oldest stay is %s", b.CheckIn)
	}
	walk(t, "groups", 450, func(g GroupSummary) any { return g.ID }, func(p, s int) (Paged[GroupSummary], error) { return h.GroupsPage(ctx, false, p, s) })
	if pg, err := h.GroupsPage(ctx, true, 1, 10); err != nil || pg.Total != 0 {
		t.Errorf("groups staying or due: %d %v", pg.Total, err)
	}
	walk(t, "invoices", 730, func(i Invoice) any { return i.Number }, func(p, s int) (Paged[Invoice], error) {
		pg, err := h.InvoicesPage(ctx, "", "", "", "", p, s)
		if pg.Made != 487 || pg.PaidKobo != 243_00 || pg.UnpaidKobo != 244_00 {
			t.Errorf("invoice totals on page %d: %d %d %d", p, pg.Made, pg.PaidKobo, pg.UnpaidKobo)
		}
		return pg.Paged, err
	})
	walk(t, "expenses", n, func(e Expense) any { return e.ID }, func(p, s int) (Paged[Expense], error) {
		return h.ExpensesPage(ctx, "2026-12-01", "2027-01-01", 0, p, s)
	})
	if list, err := h.ListExpenses(ctx, "2026-12-01", "2027-01-01", 0); err != nil || len(list) != n {
		t.Errorf("the accountant's download has %d of %d expenses (%v)", len(list), n, err)
	}
	walk(t, "shifts", 730, func(s Shift) any { return s.ID }, func(p, s int) (Paged[Shift], error) { return h.ShiftsPage(ctx, 0, p, s) })
	walk(t, "one person's shifts", 365, func(s Shift) any { return s.ID }, func(p, s int) (Paged[Shift], error) { return h.ShiftsPage(ctx, 1, p, s) })
	walk(t, "stock movements", 730, func(m StockMove) any { return m.ID }, func(p, s int) (Paged[StockMove], error) { return h.StockMovesPage(ctx, 1, p, s) })
	walk(t, "repairs", 730, func(m Maintenance) any { return m.ID }, func(p, s int) (Paged[Maintenance], error) { return h.FaultsPage(ctx, "closed", 0, p, s) })
}

// Orders, requests, closed days, cars and power incidents: the same, through
// smaller tables.
func TestEveryListReachesTheOldestRowMore(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101")
	now := ts(c.now())
	fill(t, h, `INSERT INTO outlets (id, name, updated_at) VALUES (?, 'Bar', ?)`, 1, func(i int) []any { return []any{i, now} })
	fill(t, h, `INSERT INTO orders (id, ref, outlet_id, status, total_kobo, staff_name, created_at, closed_at, updated_at) VALUES (?, ?, 1, ?, 100, '', ?, ?, ?)`, 730,
		func(i int) []any {
			return []any{i, fmt.Sprint("O", i), []string{"paid", "charged", "void"}[i%3], now, now, now}
		})
	walk(t, "closed orders", 730, func(o Order) any { return o.Ref }, func(p, s int) (Paged[Order], error) {
		pg, err := h.ClosedOrdersPage(ctx, "2026-12-20", 0, p, s)
		if pg.Sold != 487 || pg.SoldTotal != 487_00 {
			t.Errorf("orders sold: %d, %d", pg.Sold, pg.SoldTotal)
		}
		return pg.Paged, err
	})
	if pg, err := h.ClosedOrdersPage(ctx, "2026-12-19", 0, 1, 10); err != nil || pg.Total != 0 {
		t.Errorf("another day: %d %v", pg.Total, err)
	}
	fill(t, h, `INSERT INTO day_closes (id, date, closed_by, automatic, totals, no_shows, not_arrived, overstays, created_at)
		VALUES (?, ?, 'x', 0, '{}', '[]', '[]', '[]', ?)`, 430, func(i int) []any {
		return []any{i, time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i).Format(dateLayout), now}
	})
	if d := walk(t, "closed days", 430, func(d DayClose) any { return d.Date }, func(p, s int) (Paged[DayClose], error) { return h.DayClosesPage(ctx, p, s) }); d.Date != "2025-01-02" {
		t.Errorf("oldest closed day %s", d.Date)
	}
	fill(t, h, `INSERT INTO parking (id, plate, vehicle, visitor, logged_by, created_at) VALUES (?, ?, 'Car', 'V', '', ?)`, 250,
		func(i int) []any { return []any{i, fmt.Sprintf("ABC%03d", i), now} })
	fill(t, h, `INSERT INTO parking_exits (parking_id, logged_by, created_at) VALUES (?, '', ?)`, 240, func(i int) []any { return []any{i, now} })
	walk(t, "cars", 250, func(v Parking) any { return v.ID }, func(p, s int) (Paged[Parking], error) { return h.ParkingPage(ctx, "", true, p, s) })
	if pg, err := h.ParkingPage(ctx, "", false, 1, 100); err != nil || pg.Total != 10 {
		t.Errorf("cars here now: %d %v", pg.Total, err)
	}
	if pg, err := h.ParkingPage(ctx, "abc001", false, 1, 100); err != nil || pg.Total != 1 {
		t.Errorf("a car that left: %d %v", pg.Total, err)
	}
	fill(t, h, `INSERT INTO power_devices (id, name, device_id, local_key, ip, version, switch_dp, updated_at) VALUES (?, 'AC', 'd', 'k', '', '3.3', '1', ?)`, 1,
		func(i int) []any { return []any{i, now} })
	fill(t, h, `INSERT INTO power_incidents (id, kind, device_id, details, opened_at, resolved_at, updated_at) VALUES (?, 'tamper', 1, '', ?, ?, ?)`, 230,
		func(i int) []any { return []any{i, now, now, now} })
	walk(t, "power incidents", 230, func(i PowerIncident) any { return i.ID }, func(p, s int) (Paged[PowerIncident], error) { return h.PastIncidentsPage(ctx, p, s) })
	fill(t, h, `INSERT INTO stock_items (id, name, unit, updated_at) VALUES (?, 'Rice', 'kg', ?)`, 1, func(i int) []any { return []any{i, now} })
	fill(t, h, `INSERT INTO stock_requests (id, item_id, department_id, units, status, requested_by, handled_by, created_at, updated_at)
		VALUES (?, 1, 2, 1500, ?, 'x', '', ?, ?)`, 430, func(i int) []any {
		return []any{i, map[bool]string{true: "requested", false: "issued"}[i == 5], now, now}
	})
	if pg, _ := h.StockRequestsPage(ctx, 1, 10); len(pg.Items) == 0 || pg.Items[0].ID != 5 || pg.Items[0].Qty != 1.5 {
		t.Errorf("a request still waiting must come first: %+v", pg.Items)
	}
	walk(t, "stock requests", 430, func(r Requisition) any { return r.ID }, func(p, s int) (Paged[Requisition], error) { return h.StockRequestsPage(ctx, p, s) })
}

// How long a page takes in a hotel that has been open for many years. Only
// for looking at (HMS_BIG=1 go test -v -run BigLists).
func TestBigLists(t *testing.T) {
	if os.Getenv("HMS_BIG") == "" {
		t.Skip("set HMS_BIG=1")
	}
	ctx := context.Background()
	h := newTestHotel(t, &clock{t: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)})
	seed(t, h, "101")
	const n = 100_000
	fill(t, h, `INSERT INTO guests (id, name, phone, updated_at) VALUES (?, 'Guest '||?, '0803', 'x')`, n, func(i int) []any { return []any{i, i} })
	fill(t, h, `INSERT INTO bookings (id, ref, room_id, guest_id, check_in, check_out, status, source, total_kobo, created_at, updated_at)
		VALUES (?, 'B'||?, 1, ?, ?, ?, 'checked_out', 'desk', 100, 'x', 'x')`, n, func(i int) []any {
		d := time.Date(2016, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i%3900)
		return []any{i, i, i, d.Format(dateLayout), d.AddDate(0, 0, 1).Format(dateLayout)}
	})
	fill(t, h, `INSERT INTO folio_lines (booking_id, kind, amount_kobo, method, description, created_at, updated_at) VALUES (?, 'payment', 100, 'cash', '', 'x', 'x')`, n, func(i int) []any { return []any{i} })
	timed := func(name string, f func() error) {
		st := time.Now()
		if err := f(); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %v", name, time.Since(st).Round(100*time.Microsecond))
	}
	timed("old list of guests", func() error { _, err := h.SearchGuests(ctx, "", 50); return err })
	timed("first page of guests", func() error { _, err := h.GuestsPage(ctx, "", 1, 25); return err })
	timed("last page of guests", func() error { _, err := h.GuestsPage(ctx, "", 4000, 25); return err })
	timed("search", func() error { _, err := h.GuestsPage(ctx, "99", 1, 25); return err })
}
