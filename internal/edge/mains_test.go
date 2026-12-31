package edge

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"hms/internal/hotel"
)

type simulatedMeter struct {
	reading mainsSample
	err     error
}

func (p *simulatedMeter) readMains(ctx context.Context) (mainsSample, error) {
	if _, ok := ctx.Deadline(); !ok {
		panic("unbounded probe")
	}
	return p.reading, p.err
}

func TestMainsEvidenceOffline(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "edge.db")
	meter := &simulatedMeter{}
	open := func() *mainsMonitor {
		h, err := hotel.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return &mainsMonitor{h: h, probe: meter, now: func() time.Time { return now }}
	}
	m := open()
	observe := func(state, want mainsState) {
		t.Helper()
		now = now.Add(15 * time.Second)
		meter.reading = mainsSample{state, now, true}
		if got, err := m.sample(ctx); err != nil || got != want {
			t.Fatal(got, want, err)
		}
	}
	confirm := func(state mainsState) {
		t.Helper()
		observe(state, mainsUnknown)
		observe(state, mainsUnknown)
		observe(state, state)
	}
	confirm(mainsPresent)
	observe(mainsLost, mainsUnknown)
	for _, bad := range []mainsSample{{mainsLost, now, false}, {mainsLost, now.Add(-time.Minute), true}, {mainsLost, now.Add(time.Minute), true}, {mainsLost, now, true}, {}} {
		meter.reading = bad
		if got, err := m.sample(ctx); err != nil || got != mainsUnknown {
			t.Fatal(got, err)
		}
	}
	meter.err = errors.New("private probe details")
	if got, err := m.sample(ctx); got != mainsUnknown || err == nil || err.Error() != "meter unavailable" {
		t.Fatal(got, err)
	}
	meter.err = nil
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := m.sample(cancelled); got != mainsUnknown || !errors.Is(err, context.Canceled) {
		t.Fatal(got, err)
	}
	if e, err := m.pending(ctx); e.Sequence != 0 || err != nil {
		t.Fatal(e, err)
	}
	start := now
	confirm(mainsLost)
	loss, err := m.pending(ctx)
	if err != nil || loss.State != mainsLost || loss.Incident != 1 || loss.Sequence != 1 || loss.Samples != 3 || loss.Observed.Sub(start) != 45*time.Second {
		t.Fatal(loss, err)
	}
	m.h.Close()
	m = open()
	defer m.h.Close()
	confirm(mainsLost)
	confirm(mainsPresent)
	if m.acknowledge(ctx, 2) == nil {
		t.Fatal("acknowledged out of order")
	}
	if e, err := m.pending(ctx); err != nil || e != loss {
		t.Fatal(e, err)
	}
	if err := m.acknowledge(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if e, err := m.pending(ctx); err != nil || e.State != mainsPresent || e.Incident != 1 || e.Sequence != 2 {
		t.Fatal(e, err)
	}
	if err := m.acknowledge(ctx, 2); err != nil {
		t.Fatal(err)
	}
	confirm(mainsLost)
	if e, err := m.pending(ctx); err != nil || e.Incident != 2 || e.Sequence != 3 {
		t.Fatal(e, err)
	}
	for i := 1; i < mainsCapacity; i++ {
		if i%2 == 1 {
			confirm(mainsPresent)
		} else {
			confirm(mainsLost)
		}
	}
	observe(mainsLost, mainsUnknown)
	observe(mainsLost, mainsUnknown)
	now = now.Add(15 * time.Second)
	meter.reading.at = now
	if got, err := m.sample(ctx); got != mainsUnknown || err == nil {
		t.Fatal("missing backpressure")
	}
	if err := m.acknowledge(ctx, 3); err != nil {
		t.Fatal(err)
	}
	observe(mainsLost, mainsLost)
	if j, err := m.journal(ctx); err != nil || len(j.Pending) != mainsCapacity || j.Last.Sequence != 3+mainsCapacity {
		t.Fatal("retry", err)
	}
}
