package cloud

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hms/internal/hotel"
)

func goIn(wg *sync.WaitGroup, f func()) {
	wg.Add(1)
	go func() {
		defer wg.Done()
		f()
	}()
}

func testPool(t *testing.T, limit int, idle time.Duration) *hotelPool {
	t.Helper()
	p := newHotelPool(t.TempDir(), limit, idle, func(int64) {})
	t.Cleanup(p.close)
	return p
}

func mustGet(t *testing.T, p *hotelPool, id int64) *hotel.Hotel {
	t.Helper()
	h, err := p.get(id)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// Fifty requests for a hotel nobody has opened yet open it once, and hotels
// never see each other's data.
func TestPoolOpensOnceAndKeepsHotelsApart(t *testing.T) {
	ctx := context.Background()
	p := testPool(t, 10, time.Minute)
	var wg sync.WaitGroup
	got := make([]*hotel.Hotel, 50)
	for i := range got {
		goIn(&wg, func() { got[i], _ = p.get(7) })
	}
	wg.Wait()
	for _, h := range got {
		if h == nil || h != got[0] {
			t.Fatal("the same hotel was opened twice")
		}
	}
	if p.opened.Load() != 1 {
		t.Fatalf("opened %d times", p.opened.Load())
	}
	for id := int64(1); id <= 5; id++ {
		if err := mustGet(t, p, id).SetMeta(ctx, "who", fmt.Sprint("hotel ", id)); err != nil {
			t.Fatal(err)
		}
	}
	for id := int64(1); id <= 5; id++ {
		mustGet(t, p, id).Rest()
		if v, _ := mustGet(t, p, id).Meta(ctx, "who"); v != fmt.Sprint("hotel ", id) {
			t.Fatalf("hotel %d reads %q", id, v)
		}
	}
}

func TestPoolClosesIdleAndOldestFirst(t *testing.T) {
	ctx := context.Background()
	p := testPool(t, 4, 5*time.Minute)
	openNow := func() string {
		s := ""
		for id := int64(1); id <= 6; id++ {
			if p.all[id].h.Conns() > 0 {
				s += fmt.Sprint(id)
			}
		}
		return s
	}
	// 1 to 3 were written to, 4 to 6 only read; a lower number is older.
	for id := int64(1); id <= 6; id++ {
		mustGet(t, p, id).Rest() // opening a new file writes to it
		if id <= 3 {
			mustGet(t, p, id).SetMeta(ctx, "x", "1")
		} else {
			mustGet(t, p, id).Meta(ctx, "x")
		}
		p.all[id].used.Store(time.Now().Add(-time.Duration(16-id) * time.Second).UnixNano())
	}
	if n := p.now(); n.Open != 6 || n.Conns < 6 {
		t.Fatalf("before: %+v", n)
	}
	p.sweep(time.Now())
	if s := openNow(); s != "1236" || p.rests.Load() != 2 {
		t.Fatalf("2 over the limit: still open %s, want 1236: those only read go first", s)
	}
	// Over the limit but just used: left alone, so nothing thrashes.
	for id := int64(1); id <= 6; id++ {
		mustGet(t, p, id).Meta(ctx, "x")
	}
	p.sweep(time.Now())
	if s := openNow(); s != "123456" {
		t.Fatalf("closed hotels in use: %s", s)
	}
	// Half a minute later those only read close; a hotel that syncs doesn't.
	p.limit = 100
	p.sweep(time.Now().Add(30 * time.Second))
	if s := openNow(); s != "123" {
		t.Fatalf("after 30 seconds: %s open, want 123", s)
	}
	p.sweep(time.Now().Add(6 * time.Minute))
	if n := p.now(); n.Open != 0 || n.Conns != 0 || n.Known != 6 {
		t.Fatalf("idle: %+v", n)
	}
	if _, err := os.Stat("/proc/self/fd"); err == nil {
		list, _ := os.ReadDir("/proc/self/fd")
		for _, f := range list {
			if to, _ := os.Readlink("/proc/self/fd/" + f.Name()); strings.HasPrefix(to, p.dir) {
				t.Errorf("still open: %s", to)
			}
		}
	}
	if v, err := mustGet(t, p, 1).Meta(ctx, "x"); v != "1" || err != nil {
		t.Fatalf("after reopening: %q %v", v, err)
	}
}

func TestOpenHotelsFollowMemory(t *testing.T) {
	for mb, want := range map[int64]int{0: 400, 256: 200, 2048: 1024, 64 << 10: 4000} {
		if got := openHotelsFor(mb << 20); got != want {
			t.Errorf("%d MB: %d hotels, want %d", mb, got, want)
		}
	}
}

// Requests for many hotels while the pool closes everything it can, all the
// time: no error, and every write that reported success is there, also after
// the server closes and starts again.
func TestPoolUnderLoadLosesNothing(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	p := newHotelPool(dir, 2, time.Nanosecond, func(int64) {})
	p.busy = 0
	const hotels, workers, rounds = 8, 4, 40
	stop := make(chan struct{})
	var sweeps sync.WaitGroup
	goIn(&sweeps, func() {
		for {
			select {
			case <-stop:
				return
			default:
				p.sweep(time.Now())
			}
		}
	})
	var wrote [hotels]atomic.Int64
	var wg sync.WaitGroup
	for w := range workers {
		for id := range hotels {
			goIn(&wg, func() {
				for r := range rounds {
					h, err := p.get(int64(id))
					if err == nil {
						err = h.Audit(ctx, hotel.Actor{Name: "test"}, "pool", fmt.Sprint(id), fmt.Sprint(w, "-", r))
					}
					if err == nil {
						_, err = h.Meta(ctx, "x")
					}
					if err != nil {
						t.Errorf("hotel %d: %v", id, err)
						return
					}
					wrote[id].Add(1)
				}
			})
		}
	}
	wg.Wait()
	close(stop)
	sweeps.Wait()
	if p.rests.Load() < 20 {
		t.Fatalf("only %d closings: the test tested little", p.rests.Load())
	}
	p.close()
	if _, err := p.get(1); !errors.Is(err, errPoolClosed) {
		t.Fatalf("opened after closing: %v", err)
	}
	if _, err := p.get(99); !errors.Is(err, errPoolClosed) {
		t.Fatalf("a new hotel opened after closing: %v", err)
	}
	again := newHotelPool(dir, 2, time.Minute, func(int64) {})
	defer again.close()
	for id := range hotels {
		pg, err := mustGet(t, again, int64(id)).AuditPage(ctx, "pool", "", "", 1, 1)
		if err != nil || int64(pg.Total) != wrote[id].Load() || pg.Total != workers*rounds {
			t.Fatalf("hotel %d: %d entries, wrote %d (%v)", id, pg.Total, wrote[id].Load(), err)
		}
	}
	t.Logf("%d closings during %d requests", p.rests.Load(), hotels*workers*rounds)
}

// What 600 hotels cost, all open as before T104 and with the pool. The
// numbers are for the log (go test -v); the limits are loose.
func TestPoolMemory(t *testing.T) {
	if testing.Short() || rssMB() == 0 {
		t.Skip("needs Linux")
	}
	ctx := context.Background()
	const n = 600
	base := filepath.Join(t.TempDir(), "base.db")
	h, err := hotel.Open(base)
	if err != nil {
		t.Fatal(err)
	}
	h.Close()
	file, _ := os.ReadFile(base)
	run := func(limit int) (mb float64, open, files int) {
		p := newHotelPool(t.TempDir(), limit, time.Hour, func(int64) {})
		p.busy = 0
		defer p.close()
		for id := range int64(n) {
			if err := os.WriteFile(filepath.Join(p.dir, fmt.Sprintf("%d.db", id)), file, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		settle()
		before := rssMB()
		for id := range int64(n) {
			h := mustGet(t, p, id)
			if _, err := h.TodayView(ctx); err != nil {
				t.Fatal(err)
			}
			h.SetMeta(ctx, "x", "1")
			if id%20 == 0 {
				p.sweep(time.Now())
			}
		}
		p.sweep(time.Now())
		settle()
		mb = rssMB() - before
		files, _ = openFiles()
		return mb, p.now().Open, files
	}
	bounded, open1, files1 := run(50) // first: memory the C library keeps would flatter the second
	all, open2, files2 := run(n)
	t.Logf("%d hotels touched. All kept open: %d open, %.0f MB more, %d files. Kept to 50: %d open, %.0f MB more, %d files.",
		n, open2, all, files2, open1, bounded, files1)
	if open1 > 50 || open2 != n || files1 > files2/3 {
		t.Fatalf("open %d and %d, files %d and %d", open1, open2, files1, files2)
	}
}

func settle() { runtime.GC(); debug.FreeOSMemory(); time.Sleep(50 * time.Millisecond) }

func rssMB() float64 {
	b, _ := os.ReadFile("/proc/self/status")
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "VmRSS:"); ok {
			var kb float64
			fmt.Sscan(v, &kb)
			return kb / 1024
		}
	}
	return 0
}
