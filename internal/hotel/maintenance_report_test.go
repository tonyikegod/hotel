package hotel

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

// A busy hotel's monthly totals must include requests beyond the ordinary
// 500-row detail cap. The preview is deliberately still bounded.
func TestMaintenanceReportFullInterval(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	start, _ := h.dayBoundsUTC("2026-12-12")
	end, _ := h.dayBoundsUTC("2026-12-13")
	first, err := time.Parse(time.RFC3339, start)
	if err != nil {
		t.Fatal(err)
	}
	// Seed history in one transaction rather than creating hundreds of
	// notifications and change records unrelated to this read-only test.
	err = h.write(ctx, func(tx *sql.Tx) error {
		add := func(area, priority, status, created, done string, cost int64) error {
			_, err := tx.Exec(`INSERT INTO maintenance_requests
				(area,title,priority,status,reported_by,created_at,updated_at,done_at,cost_kobo)
				VALUES (?, 'Fixture', ?, ?, 'test', ?, ?, ?, ?)`,
				area, priority, status, created, created, done, cost)
			return err
		}
		for i := 0; i < maintenanceDetailLimit; i++ {
			if err := add("Kitchen", "normal", "open", start, "", 0); err != nil {
				return err
			}
		}
		if err := add("Laundry", "urgent", "done", start, ts(first.Add(4*time.Hour)), 250000); err != nil {
			return err
		}
		if err := add("Kitchen", "high", "done", start, ts(first.Add(6*time.Hour)), 750000); err != nil {
			return err
		}
		if err := add("Laundry", "low", "cancelled", start, ts(first.Add(time.Hour)), 0); err != nil {
			return err
		}
		// The range is half-open, in hotel civil days.
		if err := add("Excluded", "urgent", "open", ts(first.Add(-time.Second)), "", 0); err != nil {
			return err
		}
		return add("Excluded", "urgent", "open", end, "", 0)
	})
	if err != nil {
		t.Fatal(err)
	}
	rep, err := h.MaintenanceReport(ctx, "2026-12-12", "2026-12-13")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Reported != 503 || rep.Done != 2 || rep.Cancelled != 1 || rep.StillOpen != 500 ||
		rep.CostKobo != 1000000 || rep.AvgHoursToFix != 5 {
		t.Fatalf("wrong full-interval totals: reported=%d done=%d cancelled=%d open=%d cost=%d avg=%v",
			rep.Reported, rep.Done, rep.Cancelled, rep.StillOpen, rep.CostKobo, rep.AvgHoursToFix)
	}
	if !rep.RequestsTruncated || len(rep.Requests) != maintenanceDetailLimit {
		t.Fatalf("preview: count=%d truncated=%v", len(rep.Requests), rep.RequestsTruncated)
	}
	if rep.ByPriority["normal"] != 500 || rep.ByPriority["high"] != 1 ||
		rep.ByPriority["urgent"] != 1 || rep.ByPriority["low"] != 1 {
		t.Fatalf("priority totals: %+v", rep.ByPriority)
	}
	if len(rep.ByPlace) != 2 || rep.ByPlace[0] != (MaintenancePlace{"Kitchen", 501, 750000}) ||
		rep.ByPlace[1] != (MaintenancePlace{"Laundry", 2, 250000}) {
		t.Fatalf("place totals: %+v", rep.ByPlace)
	}
	next, err := h.MaintenanceReport(ctx, "2026-12-13", "2026-12-14")
	if err != nil || next.Reported != 1 || next.RequestsTruncated || len(next.Requests) != 1 {
		t.Fatalf("next interval: %+v; %v", next, err)
	}
	empty, err := h.MaintenanceReport(ctx, "2026-12-14", "2026-12-15")
	if err != nil || empty.Reported != 0 || empty.RequestsTruncated || empty.Requests == nil {
		t.Fatalf("empty interval: %+v; %v", empty, err)
	}
}
