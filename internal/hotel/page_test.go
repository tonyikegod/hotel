package hotel

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"hms/internal/store"
)

// T95: the activity log reaches its oldest entry a page at a time, with the
// right total, and filters by words and dates.
func TestAuditPagesReachTheOldestEntry(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	for i := range 730 { // more than the old 300 cap, over two days
		if i == 400 {
			c.advance(24 * time.Hour)
		}
		if err := h.Audit(ctx, Actor{Name: []string{"chika", "bisi"}[i%2]}, "folio_payment", fmt.Sprintf("BK-%04d", i), "cash"); err != nil {
			t.Fatal(err)
		}
	}
	all, err := h.AuditPage(ctx, "", "", "", 1, 0)
	if err != nil || all.Total != 730 || all.Size != DefaultPageSize || len(all.Items) != DefaultPageSize || all.Items[0].Subject != "BK-0729" {
		t.Fatalf("first page: total %d size %d rows %d first %v (%v)", all.Total, all.Size, len(all.Items), all.Items[0].Subject, err)
	}
	seen, last := map[int64]bool{}, int64(1<<62)
	for p := 1; p <= 8; p++ { // 100 a page: 8 pages, the last with 30
		pg, err := h.AuditPage(ctx, "", "", "", p, 100)
		if err != nil {
			t.Fatal(err)
		}
		if want := min(100, 730-(p-1)*100); len(pg.Items) != want || pg.Page != p {
			t.Fatalf("page %d: %d rows, want %d", p, len(pg.Items), want)
		}
		for _, e := range pg.Items {
			if seen[e.ID] || e.ID >= last {
				t.Fatalf("page %d: entry %d repeated or out of order", p, e.ID)
			}
			seen[e.ID], last = true, e.ID
		}
	}
	if len(seen) != 730 {
		t.Fatalf("reached %d of 730 entries", len(seen))
	}
	if pg, _ := h.AuditPage(ctx, "", "", "", 99, 100); pg.Page != 8 || pg.Items[len(pg.Items)-1].Subject != "BK-0000" {
		t.Errorf("past the end: page %d", pg.Page)
	}
	if pg, _ := h.AuditPage(ctx, "chika", "", "", 1, 10); pg.Total != 365 {
		t.Errorf("by person: %d, want 365", pg.Total)
	}
	if pg, _ := h.AuditPage(ctx, "", "2026-12-01", "2026-12-02", 1, 10); pg.Total != 400 {
		t.Errorf("first day only: %d, want 400", pg.Total)
	}
	// In the words staff see, and by the stored code.
	if pg, _ := h.AuditPage(ctx, "payment taken", "", "", 1, 10); pg.Total != 730 {
		t.Errorf("plain words: %d, want 730", pg.Total)
	}
	if pg, _ := h.AuditPage(ctx, "folio_payment", "", "", 1, 10); pg.Total != 730 {
		t.Errorf("stored code: %d, want 730", pg.Total)
	}
	if pg, _ := h.AuditPage(ctx, "nobody%", "", "", 1, 10); pg.Total != 0 || pg.Items == nil || pg.Page != 1 {
		t.Errorf("no match: %+v", pg)
	}
}

// T95: every booking in a month can be reached (the old list stopped at
// 1,000), the total is exact, and search narrows it.
func TestBookingsPagesHaveNoCap(t *testing.T) {
	ctx := context.Background()
	h := newTestHotel(t, &clock{t: time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)})
	var rooms []string
	for i := range 40 {
		rooms = append(rooms, fmt.Sprint(101+i))
	}
	seed(t, h, rooms...)
	ids := map[string]int64{}
	if err := h.db.QueryRow(`SELECT id FROM rooms WHERE number = '101'`).Scan(new(int64)); err != nil {
		t.Fatal(err)
	}
	rows, _ := h.db.Query(`SELECT number, id FROM rooms`)
	for rows.Next() {
		var n string
		var id int64
		rows.Scan(&n, &id)
		ids[n] = id
	}
	rows.Close()
	made := 0
	for day := 1; day <= 30; day++ { // one night in every room, every night of December
		in := fmt.Sprintf("2026-12-%02d", day)
		out := time.Date(2026, 12, day+1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
		for _, n := range rooms {
			if _, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: ids[n], CheckIn: in, CheckOut: out,
				Guest: Guest{Name: "Guest " + n + "-" + in, Phone: "+23480" + n + fmt.Sprintf("%05d", day)}}); err != nil {
				t.Fatal(err)
			}
			made++
		}
	}
	old, err := h.ListBookings(ctx, "2026-12-01", "2027-01-01", "")
	if err != nil || len(old) != 1000 {
		t.Fatalf("the old list: %d (%v)", len(old), err)
	}
	seen := map[string]bool{}
	for p := 1; ; p++ {
		pg, err := h.BookingsPage(ctx, "2026-12-01", "2027-01-01", "", "", p, 100)
		if err != nil {
			t.Fatal(err)
		}
		if pg.Total != made {
			t.Fatalf("total %d, made %d", pg.Total, made)
		}
		for _, b := range pg.Items {
			seen[b.Ref] = true
		}
		if p*100 >= pg.Total {
			break
		}
	}
	if len(seen) != made {
		t.Fatalf("reached %d of %d bookings", len(seen), made)
	}
	if pg, _ := h.BookingsPage(ctx, "2026-12-01", "2027-01-01", "", "Guest 105-2026-12-07", 1, 10); pg.Total != 1 {
		t.Errorf("search: %d", pg.Total)
	}
	if pg, _ := h.BookingsPage(ctx, "2026-12-01", "2027-01-01", "", "", 1, 25); pg.Items[0].CheckIn != "2026-12-30" {
		t.Errorf("newest first: %s", pg.Items[0].CheckIn)
	}
	if _, err := h.BookingsPage(ctx, "2026-12-09", "2026-12-01", "", "", 1, 25); CodeOf(err) != "invalid" {
		t.Errorf("dates the wrong way round: %v", err)
	}
}

// T95: a hotel database made before the new migration (with data in it)
// upgrades in place: nothing lost, the indexes exist.
func TestUpgradeFromBeforeBookingIndexes(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")
	sub, err := fs.Sub(migrationsFS, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	old := fstest.MapFS{}
	names, _ := fs.Glob(sub, "*.sql")
	for _, n := range names {
		if n < "0036" {
			b, _ := fs.ReadFile(sub, n)
			old[n] = &fstest.MapFile{Data: b}
		}
	}
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(db, old); err != nil {
		t.Fatal(err)
	}
	db.Close()

	// The database as it was before 0036 opens with this release.
	h, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	h.Now = (&clock{t: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}).now
	seed(t, h, "101")
	b := walkIn(t, h, "101", "Ada", "2026-12-03", 5_000_00)
	h.Close()

	// Put the database back to how it was before 0036, now with data in
	// it, and upgrade.
	db, _ = store.Open(path)
	db.Exec(`DELETE FROM schema_migrations WHERE name >= '0036'`)
	// 0050: remove the override columns when recreating the old schema.
	for _, q := range []string{`ALTER TABLE power_devices DROP COLUMN override_until`, `ALTER TABLE power_devices DROP COLUMN override_on`, `ALTER TABLE power_settings DROP COLUMN auto_correct`,
		`ALTER TABLE power_devices DROP COLUMN must_stay_on`, `ALTER TABLE power_settings DROP COLUMN off_after_min`, `ALTER TABLE power_settings DROP COLUMN cleaning_min`, // 0051
		`ALTER TABLE power_settings DROP COLUMN price_kobo`, `ALTER TABLE power_settings DROP COLUMN many_since`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("restore old power schema: %v", err)
		}
	}
	for _, n := range []string{"bookings_status", "bookings_check_out", "bookings_guest_stay", "bookings_checked_in_at", "bookings_checked_out_at",
		"order_lines_working", "orders_open_staff"} {
		db.Exec(`DROP INDEX IF EXISTS ` + n)
	}
	for _, q := range []string{`TRIGGER stock_marks_move_late`, `TRIGGER stock_marks_move`, `TABLE stock_marks`, `TABLE stock_marks_changed`} { // 0049
		db.Exec(`DROP ` + q)
	}
	for _, q := range []string{`DROP INDEX orders_sold`, `DROP INDEX order_payments_of`, `DROP INDEX order_payments_taken`, `DROP INDEX stock_journal_held`, // 0048
		`CREATE INDEX order_payments_order ON order_payments (order_id)`, `CREATE INDEX order_payments_created ON order_payments (created_at)`} {
		db.Exec(q)
	}
	for _, n := range []string{"stock_opening_lines", "stock_openings", "stock_costs", "stock_policies", "share_rule_lines", "share_rules", "payroll_lines"} { // 0047
		db.Exec(`DROP TABLE ` + n)
	}
	db.Exec(`ALTER TABLE stock_journal DROP COLUMN ref`)
	for _, n := range []string{"purchase_receipts", "purchase_lines", "purchase_orders", "ledger_asset_months", "ledger_assets", "ledger_budget_lines", "ledger_budgets"} { // 0046
		db.Exec(`DROP TABLE ` + n)
	}
	for _, n := range []string{"review", "review_note", "review_name", "review_at"} {
		db.Exec(`ALTER TABLE shifts DROP COLUMN ` + n)
	}
	db.Exec(`DROP TRIGGER party_docs_stay`) // 0045
	for _, n := range []string{"party_allocs", "party_docs", "ledger_parties"} {
		db.Exec(`DROP TABLE ` + n)
	}
	for _, n := range []string{"bank_matches", "bank_lines", "bank_statements"} { // 0044
		db.Exec(`DROP TABLE ` + n)
	}
	for _, q := range []string{`TRIGGER folio_lines_shift_kept`, `TRIGGER order_payments_shift_kept`, `INDEX folio_lines_shift`, `INDEX order_payments_shift`} { // 0043
		db.Exec(`DROP ` + q)
	}
	db.Exec(`ALTER TABLE folio_lines DROP COLUMN shift_id`)
	db.Exec(`ALTER TABLE folio_lines DROP COLUMN void_late`)
	db.Exec(`ALTER TABLE order_payments DROP COLUMN shift_id`)
	db.Exec(`ALTER TABLE shifts DROP COLUMN exact`)
	db.Exec(`DROP VIEW stay_rooms`) // 0042
	db.Exec(`DROP TABLE booking_rooms`)
	db.Exec(`ALTER TABLE stay_changes DROP COLUMN from_date`)
	db.Exec(`ALTER TABLE bookings DROP COLUMN arrived_at`) // 0037
	db.Exec(`DROP TABLE IF EXISTS register_prints`)        // 0038
	db.Exec(`DROP TABLE ledger_accounts`)                  // 0039
	db.Exec(`DROP TABLE accounting_exports`)
	for _, n := range []string{"journal_lines", "journals", "ledger_settings", "ledger_closes"} { // 0040
		db.Exec(`DROP TRIGGER IF EXISTS ` + n + `_stay`)
		db.Exec(`DROP TABLE ` + n)
	}
	db.Close()
	h, err = Open(path)
	if err != nil {
		t.Fatalf("upgrade with data: %v", err)
	}
	defer h.Close()
	if got, err := h.GetBooking(ctx, b.Ref); err != nil || got.TotalKobo != b.TotalKobo {
		t.Fatalf("booking after upgrade: %+v %v", got, err)
	}
	var autoCorrect bool
	if err := h.db.QueryRow(`SELECT auto_correct FROM power_settings WHERE id=1`).Scan(&autoCorrect); err != nil || !autoCorrect {
		t.Fatalf("power correction default after upgrade: %v, %v", autoCorrect, err)
	}
	var n int
	h.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name LIKE 'bookings_%' AND name IN ('bookings_status', 'bookings_check_out', 'bookings_guest_stay', 'bookings_checked_in_at', 'bookings_checked_out_at')`).Scan(&n)
	if n != 5 {
		t.Fatalf("%d of 5 indexes after upgrade", n)
	}
}

// T95: the busiest booking reads search an index instead of reading every
// booking the hotel ever had.
func TestBookingQueriesUseIndexes(t *testing.T) {
	h := newTestHotel(t, &clock{t: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)})
	for _, c := range []struct{ name, sql, want string }{
		{"guests in the hotel", `SELECT COUNT(*) FROM bookings WHERE status = 'checked_in'`, "(status=?)"},
		{"today's arrivals", `SELECT COUNT(*) FROM bookings WHERE status = 'confirmed' AND check_in <= '2026-12-01'`, "bookings_status (status=? AND check_in<?)"},
		{"checked in today", `SELECT COUNT(*) FROM bookings WHERE status IN ('checked_in', 'checked_out') AND checked_in_at >= '2026-11-30T23:00:00Z' AND checked_in_at < '2026-12-01T23:00:00Z'`, "checked_in_at>?"},
		{"left today", `SELECT COUNT(*) FROM bookings WHERE status = 'checked_out' AND checked_out_at >= '2026-11-30T23:00:00Z' AND checked_out_at < '2026-12-01T23:00:00Z'`, "checked_out_at>?"},
		{"what in-house guests owe", `SELECT b.id FROM bookings b JOIN rooms r ON r.id = b.room_id JOIN guests g ON g.id = b.guest_id
			LEFT JOIN folio_lines l ON l.booking_id = b.id AND l.voided = 0 WHERE b.status = 'checked_in' GROUP BY b.id`, "(status=?)"},
	} {
		rows, err := h.db.Query(`EXPLAIN QUERY PLAN ` + c.sql)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			rows.Scan(&id, &parent, &unused, &detail)
			plan = append(plan, detail)
		}
		rows.Close()
		if p := strings.Join(plan, " / "); !strings.Contains(p, c.want) || strings.Contains(p, "SCAN b") {
			t.Errorf("%s: plan %q: want an index search with %s", c.name, p, c.want)
		}
	}
}
