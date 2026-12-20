package hotel

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

// Closing idle connections while a transaction runs leaves it alone (T104).
func TestRestLeavesRunningWork(t *testing.T) {
	ctx := context.Background()
	h := newTestHotel(t, &clock{t: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)})
	h.KeepIdle(1)
	started, carryOn, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- h.write(ctx, func(tx *sql.Tx) error {
			if _, err := tx.Exec(`INSERT INTO meta (key, value) VALUES ('half', '1')`); err != nil {
				return err
			}
			close(started)
			<-carryOn
			_, err := tx.Exec(`INSERT INTO meta (key, value) VALUES ('other half', '1')`)
			return err
		})
	}()
	<-started
	h.Rest()
	if h.Conns() != 1 {
		t.Fatalf("%d connections while a transaction runs, want its own", h.Conns())
	}
	close(carryOn)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	h.Rest()
	if h.Conns() != 0 {
		t.Fatalf("%d connections left open", h.Conns())
	}
	if v, err := h.Meta(ctx, "other half"); v != "1" || err != nil {
		t.Fatalf("the transaction was lost: %v", err)
	}
}

// The once-a-minute check for the automatic close opens nothing until there
// is something to do, and still notices a change of setting at once.
func TestAutoCloseLeavesDatabaseAlone(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 20, 0, 30, 0, 0, time.UTC)} // 01:30 in Lagos
	h := newTestHotel(t, c)
	quiet := func(when string) {
		t.Helper()
		h.Rest()
		if out, err := h.AutoClose(ctx); err != nil || len(out) != 0 || h.Conns() != 0 {
			t.Fatalf("%s: closed %d, %d connections, %v", when, len(out), h.Conns(), err)
		}
	}
	h.AutoClose(ctx)
	quiet("switched off")
	if _, err := h.SetDayCloseSettings(ctx, DayCloseSettings{Auto: true, Time: "02:00"}); err != nil {
		t.Fatal(err)
	}
	if out, err := h.AutoClose(ctx); err != nil || len(out) != 0 {
		t.Fatalf("before its time: %v %v", out, err)
	}
	quiet("before 02:00")
	c.advance(31 * time.Minute)
	out, err := h.AutoClose(ctx)
	if err != nil || len(out) == 0 {
		t.Fatalf("at 02:01: %v %v", out, err)
	}
	h.AutoClose(ctx)
	quiet("all closed")
	c.advance(24 * time.Hour)
	if out, err = h.AutoClose(ctx); err != nil || len(out) != 1 {
		t.Fatalf("the next night: %v %v", out, err)
	}
}
