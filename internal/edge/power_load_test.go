//go:build linux

package edge

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"hms/internal/hotel"
)

// TestPowerLoad measures room power with many PRETEND switches on this
// computer. It says nothing about real switches or a real Wi-Fi. It runs only
// when asked:
//
//	HMS_POWER_LOAD=100,300,500 go test -count=1 -run TestPowerLoad -v -timeout 60m ./internal/edge
//
// Each pretend switch takes 15 ms over each of its answers. A dead one hangs until it is given up on.
func TestPowerLoad(t *testing.T) {
	sizes := os.Getenv("HMS_POWER_LOAD")
	if sizes == "" {
		t.Skip("set HMS_POWER_LOAD to measure")
	}
	for _, size := range strings.Split(sizes, ",") {
		n, err := strconv.Atoi(size)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			name string
			dead int // of 100
		}{{"healthy", 0}, {"degraded", 10}, {"unreachable", 100}} {
			t.Run(fmt.Sprintf("%d-%s", n, c.name), func(t *testing.T) { loadRound(t, n, n*c.dead/100) })
		}
	}
}

func loadRound(t *testing.T, n, dead int) {
	ctx := context.Background()
	s := newSite(t, n)
	for i, f := range s.plugs {
		f.Slow(15 * time.Millisecond)
		f.Deaf(dead > 0 && i%max(1, n/max(dead, 1)) == 0 && i/max(1, n/max(dead, 1)) < dead)
	}
	deaf := func(i int) bool { return dead > 0 && i%max(1, n/max(dead, 1)) == 0 && i/max(1, n/max(dead, 1)) < dead }
	before, cpu := dbSize(s.db), cpuTime()
	round := func(limit time.Duration) (time.Duration, bool) {
		c, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		at := time.Now()
		s.p.healthSweep(c)
		return time.Since(at), c.Err() == nil
	}
	first, whole := round(3 * time.Minute)
	t.Logf("first round of %d: %v, finished: %v", n, first.Round(time.Millisecond), whole)

	// While rounds go on all the time: a person switches, guests check in and
	// pay, as on a busy evening.
	stop := make(chan struct{})
	c, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				s.p.healthSweep(c)
				time.Sleep(100 * time.Millisecond)
			}
		}
	}()
	var commands, checkins, payments []time.Duration
	failed, k := 0, 0
	for i := 0; i < n && k < 30; i++ {
		if deaf(i) && dead < n {
			continue
		}
		k++
		at := time.Now()
		b := s.checkIn(t, i)
		checkins = append(checkins, time.Since(at))
		at = time.Now()
		if _, err := s.h.AddFolioLine(ctx, b.Ref, hotel.FolioLine{Kind: "payment", Method: "cash", AmountKobo: 1_000_000, Description: "cash"}, hotel.Actor{Name: "desk"}); err != nil {
			t.Fatal(err)
		}
		payments = append(payments, time.Since(at))
		at = time.Now()
		if err := switchByHand(s.p, s.devs[i].ID); err != nil {
			failed++
		}
		commands = append(commands, time.Since(at))
		if k >= 8 && dead == n {
			break
		}
	}
	close(stop)
	cancel()
	wg.Wait()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	t.Logf("switching by hand: %s, %d of %d not confirmed", spread(commands), failed, len(commands))
	t.Logf("check-in: %s; payment: %s", spread(checkins), spread(payments))
	t.Logf("CPU (pretend switches included): %v, memory of the whole test: %d MB, database grew %d KB", (cpuTime() - cpu).Round(10*time.Millisecond), rss()>>20, (dbSize(s.db)-before)>>10)
	if dead == 0 {
		return
	}
	// The trouble is over: how long until each is known to answer again.
	for _, f := range s.plugs {
		f.Deaf(false)
	}
	at := time.Now()
	for time.Since(at) < 5*time.Minute {
		round(time.Minute)
		list, err := s.h.ListPowerDevices(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(list, func(d hotel.PowerDevice) bool { return d.LastError != "" || d.State == "unknown" }) {
			t.Logf("all known again %v after they came back", time.Since(at).Round(100*time.Millisecond))
			return
		}
		time.Sleep(time.Second)
	}
	t.Error("not all known again after 5 minutes")
}

func spread(d []time.Duration) string {
	slices.Sort(d)
	at := func(p int) time.Duration { return d[min(len(d)-1, len(d)*p/100)].Round(100 * time.Microsecond) }
	return fmt.Sprintf("p50 %v, p95 %v, p99 %v", at(50), at(95), at(99))
}

func cpuTime() time.Duration {
	var u syscall.Rusage
	syscall.Getrusage(syscall.RUSAGE_SELF, &u)
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

func rss() int {
	b, _ := os.ReadFile("/proc/self/statm")
	f := strings.Fields(string(b))
	if len(f) < 2 {
		return 0
	}
	pages, _ := strconv.Atoi(f[1])
	return pages * os.Getpagesize()
}

func dbSize(path string) (n int64) {
	files, _ := filepath.Glob(path + "*")
	for _, f := range files {
		if i, err := os.Stat(f); err == nil {
			n += i.Size()
		}
	}
	return
}

func switchByHand(p *power, id int64) error {
	return p.Switch(context.Background(), id, true, hotel.Actor{Name: "Load test"}, "load test", 0)
}
