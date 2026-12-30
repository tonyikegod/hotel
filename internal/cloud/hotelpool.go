package cloud

// The hotels' databases on the VPS (T104).
//
// Each hotel has its own SQLite file. An open one costs about a megabyte and
// three files, so the VPS keeps open only those in use:
//
//   - a hotel's file opens when something first asks for it, once, however
//     many ask at the same moment;
//   - one that was only read, such as a guest looking at a page, is closed
//     after 20 seconds without use. That costs nothing: no disk is written;
//   - one that was written to stays open for 5 minutes. A connected hotel
//     syncs about once a minute, and closing a file with new data in it waits
//     for the disk. Measured with the shipped driver: closing busy hotels
//     after 20 seconds took the slowest 5% of bookings from 12 to 548 ms;
//   - above a limit (Config.OpenHotels, by default set by the memory) the ones
//     unused longest are closed sooner, those only read first, but never one
//     used in the last few seconds. A busy server goes over the limit for a
//     moment instead of closing and opening the same files over and over.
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
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"hms/internal/hotel"
)

const (
	defaultHotelIdle = 5 * time.Minute  // written to, then unused this long
	hotelReadIdle    = 20 * time.Second // only read
	hotelBusyFor     = 5 * time.Second  // never closed this soon after use

	minOpenHotels = 16    // fewer would open and close files all day
	maxOpenHotels = 20000 // about three files each
)

// openHotelsFor is how many hotels to keep open on a computer with this much
// memory: about a megabyte each, in at most half of it.
func openHotelsFor(memory int64) int {
	if memory <= 0 {
		return 400
	}
	return int(min(max(memory/(2<<20), 200), 4000))
}

// typedOpenHotels is the operator's own number (HMS_OPEN_HOTELS) within what
// can work: a typing mistake must not stop or sink the server. 0 is none.
func typedOpenHotels(n int) int {
	if n <= 0 {
		return 0
	}
	return min(max(n, minOpenHotels), maxOpenHotels)
}

// memoryFor is the memory this program may use: the machine's, or less when
// a container or a service limit says so. Under Docker or a systemd
// MemoryMax, /proc/meminfo still shows the whole machine, and the VPS would
// keep open as many hotels as a big host could (T177). root is "" except in
// tests.
//
// Limits nest: a service without one may sit in a slice that has one, so
// every group from this program's own up to the top counts, and the smallest
// wins. Anything missing, unreadable or not a number is no limit.
func memoryFor(root string) int64 {
	m := procNumbers(root+"/proc/meminfo", "MemTotal")["MemTotal"]
	files := []string{"/sys/fs/cgroup/memory.max", "/sys/fs/cgroup/memory/memory.limit_in_bytes"}
	if b, err := os.ReadFile(root + "/proc/self/cgroup"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			part := strings.SplitN(strings.TrimSpace(line), ":", 3) // number:controllers:group
			if len(part) != 3 || !strings.HasPrefix(part[2], "/") {
				continue
			}
			base, file := "", ""
			if part[0] == "0" && part[1] == "" { // cgroup v2
				base, file = "/sys/fs/cgroup", "/memory.max"
			} else if slices.Contains(strings.Split(part[1], ","), "memory") { // v1
				base, file = "/sys/fs/cgroup/memory", "/memory.limit_in_bytes"
			} else {
				continue
			}
			for g := path.Clean(part[2]); g != "/"; g = path.Dir(g) {
				files = append(files, base+g+file)
			}
		}
	}
	for _, f := range files {
		b, err := os.ReadFile(root + f)
		if err != nil {
			continue
		}
		v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64) // "max" means no limit
		if err == nil && v > 0 && (m <= 0 || v < m) {
			m = v
		}
	}
	return m
}

type openHotel struct {
	id   int64
	mu   sync.Mutex // held while the file is first opened
	h    *hotel.Hotel
	used atomic.Int64 // unix nanoseconds of the last request for it
}

type hotelPool struct {
	dir     string
	limit   int           // open hotels to aim for
	idle    time.Duration // closed after this long without use
	read    time.Duration // the same for one that was only read
	busy    time.Duration
	onEvent func(tenantID int64)
	// onChange, if set, hears of every hotel whose data changed (T162).
	onChange func(tenantID int64)

	mu     sync.Mutex
	all    map[int64]*openHotel
	closed bool

	sweeping      atomic.Bool
	opened, rests atomic.Int64 // since the server started
	most          atomic.Int64 // most open at once, as seen by a sweep
}

func newHotelPool(dir string, limit int, idle time.Duration, onEvent func(int64)) *hotelPool {
	if limit <= 0 {
		limit = openHotelsFor(memoryFor(""))
	}
	if idle <= 0 {
		idle = defaultHotelIdle
	}
	return &hotelPool{dir: dir, limit: limit, idle: idle, read: min(idle, hotelReadIdle), busy: hotelBusyFor, onEvent: onEvent, all: map[int64]*openHotel{}}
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
		e = &openHotel{id: id}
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
	h, err := hotel.OpenSmall(p.file(id))
	if err != nil {
		return nil, err // the next request tries again
	}
	h.OnEvent = func() { p.onEvent(id) } // cloud-only hotels record events here
	if p.onChange != nil {
		h.OnChange = func() { p.onChange(id) }
	}
	e.h = h
	if n := p.opened.Add(1); n%64 == 0 && !p.sweeping.Load() { // many opening at once: don't wait for the next round
		go p.sweep(time.Now())
	}
	return h, nil
}

func (p *hotelPool) file(id int64) string { return filepath.Join(p.dir, fmt.Sprintf("%d.db", id)) }

// written says whether the hotel has changes not yet moved into its main
// file, which closing it would have to do.
func (p *hotelPool) written(id int64) bool {
	st, err := os.Stat(p.file(id) + "-wal")
	return err == nil && st.Size() > 0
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
		h       *hotel.Hotel
		since   time.Duration
		written bool
	}
	var open []item
	for _, e := range p.entries() {
		if h := e.hotel(); h != nil && h.Conns() > 0 {
			open = append(open, item{h, now.Sub(time.Unix(0, e.used.Load())), p.written(e.id)})
		}
	}
	p.most.Store(max(p.most.Load(), int64(len(open))))
	// Those only read first, and the ones unused longest first.
	sort.Slice(open, func(i, j int) bool {
		if open[i].written != open[j].written {
			return !open[i].written
		}
		return open[i].since > open[j].since
	})
	left := len(open)
	for _, o := range open {
		idle := p.read
		if o.written {
			idle = p.idle
		}
		if o.since < p.busy || (o.since < idle && left <= p.limit) {
			continue
		}
		o.h.Rest()
		p.rests.Add(1)
		left--
	}
}

func (p *hotelPool) loop(ctx context.Context) {
	t := time.NewTicker(max(min(p.read/2, 10*time.Second), time.Millisecond))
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
