package auth

import (
	"sync"
	"time"
)

// Throttle counts failed logins per key (an IP address, a username or an
// email) and blocks the key once it has failed Max times within Window.
// Successful logins never reset an IP's count, so an attacker can't clear it
// by logging into an account of their own between guesses.
//
// It lives in memory: a restart clears it. Staff usernames also have the
// lockout stored in each hotel's database (T06), which survives restarts.
type Throttle struct {
	Max    int
	Window time.Duration
	now    func() time.Time

	mu   sync.Mutex
	keys map[string]*fails

	swept time.Time
}

// Above tidyAt keys, old ones are forgotten now and then; above mostKeys one
// goes for each new one, so a flood can't use up the memory.
const (
	tidyAt   = 20_000
	mostKeys = 100_000
)

type fails struct {
	start time.Time
	n     int
}

// NewThrottle blocks a key after max failures within window.
func NewThrottle(max int, window time.Duration) *Throttle {
	return &Throttle{Max: max, Window: window, now: time.Now, keys: map[string]*fails{}}
}

// SetClock replaces the clock, for tests.
func (t *Throttle) SetClock(now func() time.Time) { t.mu.Lock(); t.now = now; t.mu.Unlock() }

// Wait is how long the key must wait before trying again; 0 means go ahead.
func (t *Throttle) Wait(key string) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	f := t.keys[key]
	if f == nil {
		return 0
	}
	left := f.start.Add(t.Window).Sub(t.now())
	if left <= 0 {
		delete(t.keys, key)
		return 0
	}
	if f.n >= t.Max {
		return left
	}
	return 0
}

// Fail records a failed attempt for the key.
func (t *Throttle) Fail(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	if len(t.keys) > tidyAt && now.Sub(t.swept) > t.Window/10 {
		t.swept = now
		for k, f := range t.keys {
			if now.Sub(f.start) > t.Window {
				delete(t.keys, k)
			}
		}
	}
	f := t.keys[key]
	if f == nil || now.Sub(f.start) > t.Window {
		if f == nil && len(t.keys) >= mostKeys {
			for k := range t.keys {
				delete(t.keys, k)
				break
			}
		}
		t.keys[key] = &fails{start: now, n: 1}
		return
	}
	f.n++
}

// Clear forgets a key, after a successful login for a username or email.
func (t *Throttle) Clear(key string) {
	t.mu.Lock()
	delete(t.keys, key)
	t.mu.Unlock()
}
