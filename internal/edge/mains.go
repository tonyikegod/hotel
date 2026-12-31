package edge

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"hms/internal/hotel"
)

// Disabled until an independently powered meter, LAN and edge are approved.
// There is no production constructor, network sender or switch operation.
// Use one monitor per DB. Never infer mains loss from Tuya or cloud silence.
type mainsProbe interface {
	// Implementations must respect the deadline and timestamp at the meter.
	readMains(context.Context) (mainsSample, error)
}

type mainsState string

const (
	mainsUnknown mainsState = ""
	mainsPresent mainsState = "present"
	mainsLost    mainsState = "lost"
)

const mainsKey = "edge_mains_evidence_v1"
const mainsCapacity = 64

type mainsSample struct {
	state       mainsState
	at          time.Time
	independent bool
}

// The incident pairs loss and restoration. Sequence identifies one
// transition for a future idempotent consumer, including after a restart.
type mainsEvent struct {
	Sequence, Incident uint64
	State              mainsState
	Observed           time.Time
	Samples            int
}

type mainsJournal struct {
	Last    mainsEvent
	Pending []mainsEvent
}

type mainsMonitor struct {
	mu        sync.Mutex
	h         *hotel.Hotel
	probe     mainsProbe
	now       func() time.Time
	candidate mainsState
	previous  time.Time
	samples   int
}

func (m *mainsMonitor) journal(ctx context.Context) (j mainsJournal, err error) {
	raw, err := m.h.Meta(ctx, mainsKey)
	if err != nil || raw == "" {
		return j, err
	}
	if json.Unmarshal([]byte(raw), &j) != nil || j.Last.Sequence == 0 || len(j.Pending) > mainsCapacity || (j.Last.State != mainsLost && j.Last.State != mainsPresent) {
		return mainsJournal{}, errors.New("invalid local mains journal")
	}
	return j, nil
}

func (m *mainsMonitor) save(ctx context.Context, j mainsJournal) error {
	raw, err := json.Marshal(j)
	if err != nil {
		return err
	}
	return m.h.SetMeta(ctx, mainsKey, string(raw))
}

// Simulated 15s cadence. An uncertain reading breaks the streak.
// Persist only confirmed transitions, never every poll.
func (m *mainsMonitor) sample(parent context.Context) (mainsState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()
	if m.probe == nil {
		m.samples = 0
		return mainsUnknown, nil
	}
	s, err := m.probe.readMains(ctx)
	if ctx.Err() != nil {
		m.samples = 0
		return mainsUnknown, ctx.Err()
	}
	if err != nil {
		m.samples = 0
		return mainsUnknown, errors.New("meter unavailable")
	}
	age := m.now().Sub(s.at)
	if !s.independent || (s.state != mainsLost && s.state != mainsPresent) || age < 0 || age > 15*time.Second || !s.at.After(m.previous) {
		m.samples = 0
		return mainsUnknown, nil
	}
	j, err := m.journal(ctx)
	if err != nil || !s.at.After(j.Last.Observed) {
		m.samples = 0
		return mainsUnknown, err
	}
	gap := s.at.Sub(m.previous)
	if s.state != m.candidate || gap < 10*time.Second || gap > 20*time.Second {
		m.samples = 0
	}
	m.previous, m.candidate = s.at, s.state
	m.samples = min(m.samples+1, 3)
	if m.samples < 3 {
		return mainsUnknown, nil
	}
	if j.Last.State == s.state || (j.Last.Sequence == 0 && s.state == mainsPresent) {
		return s.state, nil
	}
	if len(j.Pending) >= mainsCapacity {
		return mainsUnknown, errors.New("local mains evidence full")
	}
	event := mainsEvent{Sequence: j.Last.Sequence + 1, Incident: j.Last.Incident, State: s.state, Observed: s.at.UTC(), Samples: m.samples}
	if s.state == mainsLost {
		event.Incident++
	}
	j.Last = event
	j.Pending = append(j.Pending, event)
	if err := m.save(ctx, j); err != nil {
		return mainsUnknown, err
	}
	return s.state, nil
}

func (m *mainsMonitor) pending(ctx context.Context) (mainsEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, err := m.journal(ctx)
	if err != nil || len(j.Pending) == 0 {
		return mainsEvent{}, err
	}
	return j.Pending[0], nil
}

// Acknowledge only after durable acceptance. A timeout leaves the head intact.
func (m *mainsMonitor) acknowledge(ctx context.Context, seq uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, err := m.journal(ctx)
	if err != nil {
		return err
	}
	if len(j.Pending) == 0 || j.Pending[0].Sequence != seq {
		return errors.New("unexpected mains acknowledgement")
	}
	j.Pending = j.Pending[1:]
	return m.save(ctx, j)
}
