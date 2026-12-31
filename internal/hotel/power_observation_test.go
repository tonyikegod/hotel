package hotel

import (
	"context"
	"testing"
	"time"
)

func TestObservePowerHeartbeatAndRecovery(t *testing.T) {
	ctx := context.Background()
	h, c, d, _ := powerSetup(t)
	observe := func(state, message string) {
		t.Helper()
		snapshot, err := h.PowerDeviceWithKey(ctx, d.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := h.ObservePower(ctx, snapshot, state, message); err != nil {
			t.Fatal(err)
		}
	}
	observe("on", "")
	wakes := 0
	h.OnChange = func() { wakes++ }
	c.advance(15 * time.Second)
	observe("on", "")
	if wakes != 0 {
		t.Fatal("unchanged healthy check woke replication")
	}
	c.advance(45 * time.Second)
	observe("on", "")
	if wakes != 1 {
		t.Fatal("heartbeat did not persist")
	}
	for range 3 {
		observe("", "timeout")
	}
	if len(openIncidents(t, h, "unreachable")) != 1 || countEvents(t, h, EventDeviceUnreachable) != 1 {
		t.Fatal("three failures must open exactly one incident")
	}
	observe("", "timeout")
	observe("off", "")
	observe("off", "")
	if len(openIncidents(t, h, "unreachable")) != 0 {
		t.Fatal("recovery did not resolve incident")
	}
	var notes int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM notifications WHERE kind = ? AND title LIKE 'Power device responding again:%'`, NotePower).Scan(&notes); err != nil || notes != 1 {
		t.Fatalf("recovery notifications: %d, error: %v", notes, err)
	}
}

func TestObservePowerRejectsOlderResult(t *testing.T) {
	ctx := context.Background()
	h, _, d, _ := powerSetup(t)
	old, err := h.PowerDeviceWithKey(ctx, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.RecordPower(ctx, d.ID, "on", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.ObservePower(ctx, old, "", "timeout"); err != nil {
		t.Fatal(err)
	}
	current, err := h.PowerDeviceWithKey(ctx, d.ID)
	if err != nil || current.State != "on" || current.FailCount != 0 {
		t.Fatalf("stale probe overwrote newer state: %s, %v", current.State, err)
	}
}
