package staffapi

// The same press saved once (T106).
//
// A phone on weak Wi-Fi can lose the answer after the hotel PC has saved, and
// the person presses Save again. Payments already had their own number to
// catch that; goods received, expenses, repairs and the rest did not, and
// were saved twice. Now the app numbers every change it sends
// (X-Request-Id), and repeats the number when it doesn't know whether the
// first try arrived. The server answers a number it has seen with the answer
// it gave the first time, and does nothing.
//
// Answers are kept for a few minutes in memory. Payments keep their own
// number in the database too, so a restart in between changes nothing there.

import (
	"bytes"
	"net/http"
	"sync"
	"time"

	"hms/internal/hotel"
)

const (
	onceFor  = 10 * time.Minute
	onceMost = 200       // answers kept per hotel
	onceBody = 128 << 10 // a longer answer isn't kept; no change gives one
)

type onceKey struct {
	staff    int64
	path, id string
}

type onceAnswer struct {
	done   chan struct{} // closed when the first request has its answer
	at     time.Time
	status int // 0: the first request failed, so this one may try
	body   []byte
}

type onceList struct {
	mu  sync.Mutex
	all map[onceKey]*onceAnswer
}

// first returns the entry for this number and whether the caller is the one
// to do the work.
func (l *onceList) first(k onceKey, now time.Time) (*onceAnswer, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if a := l.all[k]; a != nil && now.Sub(a.at) < onceFor {
		return a, false
	}
	if l.all == nil {
		l.all = map[onceKey]*onceAnswer{}
	}
	if len(l.all) >= onceMost {
		l.prune(now)
	}
	a := &onceAnswer{done: make(chan struct{}), at: now}
	l.all[k] = a
	return a, true
}

// prune drops what has expired, or else the oldest finished answer.
func (l *onceList) prune(now time.Time) {
	var oldest onceKey
	var at time.Time
	for k, a := range l.all {
		if now.Sub(a.at) >= onceFor {
			delete(l.all, k)
			continue
		}
		select {
		case <-a.done:
			if at.IsZero() || a.at.Before(at) {
				oldest, at = k, a.at
			}
		default: // still running
		}
	}
	if len(l.all) >= onceMost && !at.IsZero() {
		delete(l.all, oldest)
	}
}

// finish keeps the answer, or forgets the number when the work failed.
func (l *onceList) finish(k onceKey, a *onceAnswer, status int, body []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if status >= 500 || status == 0 || len(body) > onceBody {
		delete(l.all, k)
	} else {
		a.status, a.body = status, body
	}
	close(a.done)
}

// keptAnswer passes an answer on and keeps a copy.
type keptAnswer struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (k *keptAnswer) WriteHeader(status int) {
	if k.status == 0 {
		k.status = status
	}
	k.ResponseWriter.WriteHeader(status)
}

func (k *keptAnswer) Write(b []byte) (int, error) {
	if k.status == 0 {
		k.status = http.StatusOK
	}
	if k.body.Len() <= onceBody {
		k.body.Write(b)
	}
	return k.ResponseWriter.Write(b)
}

// once runs next, unless this person has already sent this number to this
// address: then it waits for that answer and repeats it.
func (a *API) once(w http.ResponseWriter, r *http.Request, st hotel.Staff, next handler) {
	id := r.Header.Get("X-Request-Id")
	if r.Method == http.MethodGet || id == "" || len(id) > 64 {
		next(w, r, st)
		return
	}
	k := onceKey{st.ID, r.Method + " " + r.URL.Path, id}
	for {
		e, mine := a.seen.first(k, time.Now())
		if mine {
			kept := &keptAnswer{ResponseWriter: w}
			ok := false
			defer func() { // also when next panics
				if !ok {
					kept.status = 0
				}
				a.seen.finish(k, e, kept.status, kept.body.Bytes())
			}()
			next(kept, r, st)
			ok = true
			return
		}
		select {
		case <-e.done:
		case <-r.Context().Done():
			return
		}
		if e.status != 0 {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Repeated", "1")
			w.WriteHeader(e.status)
			w.Write(e.body)
			return
		}
		// The first try failed: this one does the work, under the same number.
	}
}
