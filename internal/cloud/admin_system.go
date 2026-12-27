package cloud

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"hms/internal/disk"
)

// What the server itself is doing, for System health (T88): how long answers
// take, how many fail, processor, memory and connected hotel PCs.

// Upper edges of the groups answers are counted in, in milliseconds.
var timeEdges = [...]float64{5, 10, 25, 50, 100, 200, 300, 500, 1000, 2500, 5000, 10000}

const timeSlots = 12 // of five minutes: the last hour

type timeSlot struct {
	began  int64 // which five minutes, 0 is empty
	groups [len(timeEdges) + 1]int
	all    int
	failed int // 5xx
}

type requestTimes struct {
	mu    sync.Mutex
	slots [timeSlots]timeSlot
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Flush keeps answers that are sent piece by piece working.
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// start times one answer. Hotel PCs hold their question open on purpose, so
// they are left out.
func (t *requestTimes) start(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, func()) {
	if strings.HasPrefix(r.URL.Path, "/edge/") {
		return w, func() {}
	}
	sw, began := &statusWriter{ResponseWriter: w}, time.Now()
	return sw, func() { t.add(time.Since(began), sw.status >= 500, time.Now()) }
}

func (t *requestTimes) add(took time.Duration, failed bool, now time.Time) {
	n := now.Unix() / 300
	t.mu.Lock()
	defer t.mu.Unlock()
	s := &t.slots[n%timeSlots]
	if s.began != n {
		*s = timeSlot{began: n}
	}
	s.all++
	if failed {
		s.failed++
	}
	s.groups[sort.SearchFloat64s(timeEdges[:], float64(took.Microseconds())/1000)]++
}

type timesNow struct {
	Answers   int     `json:"answers"`
	Failed    int     `json:"failed"`
	P50       float64 `json:"p50"` // "no more than", in milliseconds
	P95       float64 `json:"p95"`
	P99       float64 `json:"p99"`
	PerMinute int     `json:"per_minute"`
}

func (t *requestTimes) lastHour(now time.Time) (out timesNow) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var g [len(timeEdges) + 1]int
	first := now.Unix()/300 - timeSlots + 1
	used := 0
	for _, s := range t.slots {
		if s.began < first || s.all == 0 {
			continue
		}
		used++
		out.Answers += s.all
		out.Failed += s.failed
		for i, n := range s.groups {
			g[i] += n
		}
	}
	if out.Answers == 0 {
		return
	}
	at := func(part float64) float64 {
		need, sum := int(part*float64(out.Answers)+0.999), 0
		for i, n := range g {
			if sum += n; sum >= need && i < len(timeEdges) {
				return timeEdges[i]
			}
		}
		return timeEdges[len(timeEdges)-1]
	}
	out.P50, out.P95, out.P99 = at(.5), at(.95), at(.99)
	out.PerMinute = (out.Answers + used*5 - 1) / (used * 5)
	return
}

// procNumbers reads "Name: 123 kB" lines from /proc. Not on Windows.
func procNumbers(path string, names ...string) map[string]int64 {
	out := map[string]int64{}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		for _, n := range names {
			if k == n {
				x, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
				out[k] = x << 10
			}
		}
	}
	return out
}

func processorTimes() (busy, all int64) {
	b, _ := os.ReadFile("/proc/stat")
	line, _, _ := strings.Cut(string(b), "\n")
	for i, f := range strings.Fields(line) {
		n, _ := strconv.ParseInt(f, 10, 64)
		if i == 0 || i > 8 {
			continue
		}
		all += n
		if i != 4 && i != 5 { // idle, waiting for the disk
			busy += n
		}
	}
	return
}

// lastTimes is the processor's times when the health screen last asked.
var lastTimes struct {
	sync.Mutex
	at        time.Time
	busy, all int64
}

// processorUse is how busy the processor was since the screen last asked, so an
// open screen never waits for it. The first time it watches for a moment.
// -1 when it can't be read.
func processorUse(ctx context.Context) int {
	lastTimes.Lock()
	defer lastTimes.Unlock()
	b1, a1 := lastTimes.busy, lastTimes.all
	if age := time.Since(lastTimes.at); age < time.Second || age > time.Minute {
		b1, a1 = processorTimes()
		select {
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
		}
	}
	b2, a2 := processorTimes()
	lastTimes.at, lastTimes.busy, lastTimes.all = time.Now(), b2, a2
	if a2 <= a1 {
		return -1
	}
	return int((b2 - b1) * 100 / (a2 - a1))
}

// system is the server in numbers.
func (s *Server) system(ctx context.Context) map[string]any {
	out := map[string]any{"cpu": processorUse(ctx), "cores": runtime.NumCPU(), "answers": s.slow.lastHour(time.Now())}
	if m := procNumbers("/proc/meminfo", "MemTotal", "MemAvailable"); m["MemTotal"] > 0 {
		out["memory_total"], out["memory_used"] = m["MemTotal"], m["MemTotal"]-m["MemAvailable"]
	}
	if m := procNumbers("/proc/self/status", "VmRSS"); m["VmRSS"] > 0 {
		out["hms_memory"] = m["VmRSS"]
	}
	if free, ok := disk.Free(s.cfg.DataDir); ok {
		out["disk_free"] = free
	}
	var control, directory int64
	for _, end := range []string{"", "-wal"} {
		if st, err := os.Stat(s.cfg.DataDir + "/control.db" + end); err == nil {
			control += st.Size()
		}
		if st, err := os.Stat(s.cfg.DataDir + "/guide/guide.db" + end); err == nil {
			directory += st.Size()
		}
	}
	out["control_bytes"], out["directory_bytes"] = control, directory
	online, _ := s.hub.Seen()
	var pcs, late int
	s.control.db.QueryRowContext(ctx, `SELECT count(*) FROM tenants WHERE mode='edge'`).Scan(&pcs)
	s.control.db.QueryRowContext(ctx, `SELECT count(*) FROM payments WHERE status='paid'`).Scan(&late)
	out["pcs"], out["pcs_online"], out["payments_waiting"] = pcs, len(online), late
	n := s.hotels.now()
	out["open_files"], out["hotel_connections"], out["hotels_limit"] = n.Open, n.Conns, s.hotels.limit
	out["hotels_closed"], out["hotels_most"] = s.hotels.rests.Load(), max(s.hotels.most.Load(), int64(n.Open))
	out["files"], out["files_limit"] = openFiles()
	return out
}

// loadChecks are the health checks on the server itself.
func (s *Server) loadChecks() (list []check) {
	if t := s.slow.lastHour(time.Now()); t.Answers > 20 {
		c := check{Name: "Speed", State: "ok", Text: fmt.Sprintf("19 of 20 pages answered within %.0f ms in the last hour.", t.P95)}
		if t.P95 > 1000 {
			c.State, c.Text = "warn", c.Text+" That is slow. Look at processor and memory, and whether an import is running."
		}
		if t.Failed*100 > t.Answers && t.Failed > 5 {
			c.State, c.Text = "bad", fmt.Sprintf("%d of %d answers failed in the last hour. See Errors below.", t.Failed, t.Answers)
		}
		list = append(list, c)
	}
	if m := procNumbers("/proc/meminfo", "MemTotal", "MemAvailable"); m["MemTotal"] > 0 {
		free := m["MemAvailable"] * 100 / m["MemTotal"]
		c := check{Name: "Memory", State: "ok", Text: fmt.Sprintf("%s of %s free.", size(m["MemAvailable"]), size(m["MemTotal"]))}
		if free < 5 {
			c.State, c.Text = "bad", c.Text+" Almost none is left. Stop other programs on the server, or get a larger one."
		} else if free < 12 {
			c.State, c.Text = "warn", c.Text+" Getting low."
		}
		list = append(list, c)
	}
	return list
}
