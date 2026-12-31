package hotel

import (
	"context"
	"database/sql"
	"math"
	"testing"
	"time"
)

func TestDepartmentPayrollReconciles(t *testing.T) {
	ctx := context.Background()
	h, _, _ := creditHotel(t)
	from, to := "2026-12-01", "2027-01-01"
	rule := ShareRule{FromDate: from, Spread: "income", Note: "Shared hotel expenses",
		Lines: []ShareLine{{"exp:diesel", centreRooms, 10000}}}
	_, err := h.SaveShareRule(ctx, rule, true, true, owner)
	must(t, err)
	p, err := h.WritePayroll(ctx, "2026-12", []PayrollLine{
		{Centre: centreShared, People: 1, GrossKobo: 12345, EmployerKobo: 123},
	}, false, true, owner)
	must(t, err)
	r, err := h.ProfitByCentre(ctx, from, to)
	must(t, err)
	if r.NoRule || len(r.Rules) != 1 || r.Total.CostKobo != 12468 {
		t.Fatalf("payroll-only month: %+v", r)
	}
	prev, err := payrollShares(h.db, "2026-11-01", from)
	must(t, err)
	if len(prev) != 0 {
		t.Fatal("read December payroll for November")
	}
	// Simulate a damaged copy. Never silently replace the posted expense.
	for _, delta := range []int{1, -2} {
		must(t, h.write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec("UPDATE payroll_lines SET gross_kobo = gross_kobo + ? WHERE journal_id = ?", delta, p.Journal.ID)
			return err
		}))
		if _, err := h.ProfitByCentre(ctx, from, to); err == nil {
			t.Fatal("reported a payroll that differs from the journal by one kobo")
		}
	}
}

func TestDepartmentNightsMatchDailyReport(t *testing.T) {
	ctx := context.Background()
	h := newTestHotel(t, &clock{time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)})
	seed(t, h, "101", "102")
	must(t, h.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT INTO guests (id, name, phone, updated_at) VALUES (999, 'Guest', '', '')"); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO bookings (ref, room_id, guest_id, check_in, check_out, status, source, total_kobo, created_at, updated_at)
			VALUES ('B1', 1, 999, '2026-11-30', '2026-12-03', 'checked_out', 'desk', 1001, '2026-11-30T09:00:00Z', '2026-12-03T09:00:00Z'),
			       ('B2', 2, 999, '2026-12-01', '2026-12-03', 'cancelled', 'desk', 2000, '2026-11-30T09:00:00Z', '2026-11-30T09:00:00Z')`)
		return err
	}))
	for _, x := range []struct {
		from, to string
		sold     int
		kobo     int64
	}{
		{"2026-11-30", "2026-12-01", 1, 333},
		{"2026-12-01", "2026-12-02", 1, 333},
		{"2026-12-02", "2026-12-03", 1, 335},
		{"2026-12-03", "2026-12-04", 0, 0},
		{"2026-11-29", "2026-12-04", 3, 1001},
	} {
		s, err := h.Report(ctx, x.from, x.to)
		must(t, err)
		r, err := h.ProfitByCentre(ctx, x.from, x.to)
		must(t, err)
		if s.RevenueKobo != x.kobo || s.SoldRoomNights != x.sold || r.RoomsSold != x.sold || r.RoomsAvail != 2*len(s.Daily) {
			t.Fatalf("%s: daily %+v, department sold %d available %d", x.from, s.Daily, r.RoomsSold, r.RoomsAvail)
		}
	}
}

func TestDepartmentPerRoomRounding(t *testing.T) {
	for _, x := range []struct {
		k    int64
		n    int
		want int64
	}{
		{math.MaxInt64, 2, 1 << 62},
		{math.MinInt64, 2, -1 << 62},
		{5, 2, 3},
		{-5, 2, -3},
		{-4, 3, -1},
		{5, 0, 0},
	} {
		if got := perRoom(x.k, x.n); got != x.want {
			t.Errorf("%d across %d rooms: got %d want %d", x.k, x.n, got, x.want)
		}
	}
}
