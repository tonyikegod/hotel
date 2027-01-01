package edge

import (
	"context"
	"sync"
	"time"

	"hms/internal/hotel"
)

// Whose turn it is (#272). A switch takes one conversation at a time, so each
// has a lock of its own. Different switches don't wait for each other: one
// that is dead used to hold up a guest's check-in in another room. A few are
// spoken to at once, never all, to go easy on the hotel's Wi-Fi.

const (
	sweepAtOnce  = 6 // routine checks
	switchAtOnce = 6 // one person's request for several switches
	// A switch that has stopped answering is asked less and less often, so
	// that a hundred dead ones don't use up the time of those that work.
	silentFirst = 30 * time.Second
	silentMost  = 2 * time.Minute
)

type turns struct {
	mu     sync.Mutex
	locks  map[int64]*sync.Mutex
	silent map[int64]silence
}

type silence struct {
	wait  time.Duration
	until time.Time
}

// take waits for a device's turn and returns what ends it.
func (t *turns) take(id int64) func() {
	t.mu.Lock()
	if t.locks == nil {
		t.locks = map[int64]*sync.Mutex{}
	}
	l := t.locks[id]
	if l == nil {
		l = &sync.Mutex{}
		t.locks[id] = l
	}
	t.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// heard notes whether a device answered. Only one already known to be silent
// is left alone for longer: a single missed answer is asked again at once.
func (t *turns) heard(d hotel.PowerDevice, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if ok || d.Health != "unreachable" {
		delete(t.silent, d.ID)
		return
	}
	if t.silent == nil {
		t.silent = map[int64]silence{}
	}
	s := t.silent[d.ID]
	s.wait = min(max(2*s.wait, silentFirst), silentMost)
	s.until = time.Now().Add(s.wait)
	t.silent[d.ID] = s
}

// forget lets a device be asked again at once, because something says it is
// back: it was heard on the network, or its settings changed.
func (t *turns) forget(id int64) {
	t.mu.Lock()
	delete(t.silent, id)
	t.mu.Unlock()
}

func (t *turns) resting(id int64) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return time.Now().Before(t.silent[id].until)
}

// each does f for every device, a few at once, and returns when all are done.
// It stops handing out work when ctx ends.
func each(ctx context.Context, list []hotel.PowerDevice, atOnce int, f func(i int, d hotel.PowerDevice)) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, atOnce)
	for i, d := range list {
		select {
		case <-ctx.Done():
			wg.Wait()
			return
		case slots <- struct{}{}:
		}
		if ctx.Err() != nil {
			<-slots
			break
		}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			f(i, d)
		}()
	}
	wg.Wait()
}
