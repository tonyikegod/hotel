package cloud

// The hotels' databases on the VPS (T104).
//
// Each hotel has its own SQLite file. Opening one costs a few hundred
// kilobytes and three files, so the VPS keeps open only those in use:
//
//   - a hotel's file opens when something first asks for it, once, however
//     many ask at the same moment;
//   - after 20 seconds without use its connections are closed (Hotel.Rest). The
//     next request opens them again, in about a millisecond;
//   - above a limit (Config.OpenHotels) the ones unused longest are closed
//     sooner, but never one used in the last few seconds, so a busy server
//     goes over the limit for a moment instead of closing and opening the
//     same files over and over.
//
// Only idle connections are ever closed. A request, transaction, sync or
// backup that is running keeps its connection until it has finished, so
// nothing committed can be lost and nothing has to wait. What stays per hotel
// is a small Go value that other parts of the program may go on holding.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"hms/internal/hotel"
)

const (
	defaultOpenHotels = 400
	defaultHotelIdle  = 20 * time.Second
	hotelBusyFor      = 5 * time.Second // never closed this soon after use
)

type openHotel struct {
	mu   sync.Mutex // held while the file is first opened
	h    *hotel.Hotel
	used atomic.Int64 // unix nanoseconds of the last request for it
}

type hotelPool struct {
	dir     string
	limit   int           // open hotels to aim for
	idle    time.Duration // closed after this long without use
	busy    time.Duration
	onEvent func(tenantID int64)

	mu     sync.Mutex
	all    map[int64]*openHotel
	closed bool

	sweeping      atomic.Bool
	opened, rests atomic.Int64 // since the server started
	most          atomic.Int64 // most open at once, as seen by a sweep
}

func newHotelPool(dir string, limit int, idle time.Duration, onEvent func(int64)) *hotelPool {
	if limit <= 0 {
		limit = defaultOpenHotels
	}
	if idle <= 0 {
		idle = defaultHotelIdle
	}
	return &hotelPool{dir: dir, limit: limit, idle: idle, busy: hotelBusyFor, onEvent: onEvent, all: map[int64]*openHotel{}}
}

var errPoolClosed = errors.New("the server is closing")

// get returns the hotel's database, opening it if this is the first request.
// Two hotels opening at once don't wait for each other.
func (p *hotelPool) get(id int64) (*hotel.Hotel, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, errPoolClosed
	}
	e := p.all[id]
	if e == nil {
		e = &openHotel{}
		p.all[id] = e
	}
	p.mu.Unlock()
	e.used.Store(time.Now().UnixNano())

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.h != nil {
		return e.h, nil
	}
	p.mu.Lock()
	closed := p.closed // closed while we waited: don't open a file nobody will close
	p.mu.Unlock()
	if closed {
		return nil, errPoolClosed
	}
	h, err := hotel.Open(filepath.Join(p.dir, fmt.Sprintf("%d.db", id)))
	if err != nil {
		return nil, err // the next request tries again
	}
	h.KeepIdle(1)
	h.OnEvent = func() { p.onEvent(id) } // cloud-only hotels record events here
	e.h = h
	if n := p.opened.Add(1); n%64 == 0 && !p.sweeping.Load() { // many opening at once: don't wait for the next round
		go p.sweep(time.Now())
	}
	return h, nil
}

type poolNow struct {
	Open, Conns, Known int
}

// entries are the hotels whose file has been opened at least once.
func (p *hotelPool) entries() []*openHotel {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]*openHotel, 0, len(p.all))
	for _, e := range p.all {
		out = append(out, e)
	}
	return out
}

// hotel is the open value, or nil while the file is being opened.
func (e *openHotel) hotel() *hotel.Hotel {
	if !e.mu.TryLock() {
		return nil
	}
	defer e.mu.Unlock()
	return e.h
}

func (p *hotelPool) now() (n poolNow) {
	for _, e := range p.entries() {
		h := e.hotel()
		if h == nil {
			continue
		}
		n.Known++
		if c := h.Conns(); c > 0 {
			n.Open++
			n.Conns += c
		}
	}
	return n
}

// sweep closes what isn't needed. One goroutine calls it for every hotel
// (rule 13); a hotel with nothing open costs a map entry.
func (p *hotelPool) sweep(now time.Time) {
	if !p.sweeping.CompareAndSwap(false, true) {
		return
	}
	defer p.sweeping.Store(false)
	type item struct {
		h    *hotel.Hotel
		used int64
	}
	var open []item
	for _, e := range p.entries() {
		if h := e.hotel(); h != nil && h.Conns() > 0 {
			open = append(open, item{h, e.used.Load()})
		}
	}
	p.most.Store(max(p.most.Load(), int64(len(open))))
	sort.Slice(open, func(i, j int) bool { return open[i].used < open[j].used })
	left := len(open)
	for _, o := range open {
		since := now.Sub(time.Unix(0, o.used))
		if since < p.busy || (since < p.idle && left <= p.limit) {
			break // the rest were used even later
		}
		o.h.Rest()
		p.rests.Add(1)
		left--
	}
}

func (p *hotelPool) loop(ctx context.Context) {
	t := time.NewTicker(min(p.idle/4, 15*time.Second))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.sweep(time.Now())
		}
	}
}

// close closes every file and refuses new requests. Each Close waits for
// what is running on that hotel.
func (p *hotelPool) close() {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	for _, e := range p.entries() {
		e.mu.Lock()
		if e.h != nil {
			e.h.Close()
		}
		e.mu.Unlock()
	}
}

// openFiles counts this program's open files and the most it may have, for
// the console. Zero where the system doesn't say (not Linux).
func openFiles() (open, limit int) {
	list, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return 0, 0
	}
	b, _ := os.ReadFile("/proc/self/limits")
	for _, l := range strings.Split(string(b), "\n") {
		if rest, ok := strings.CutPrefix(l, "Max open files"); ok {
			fmt.Sscan(rest, &limit)
		}
	}
	return len(list), limit
}
