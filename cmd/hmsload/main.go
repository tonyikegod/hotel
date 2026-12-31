// Command hmsload is the load test of BACKLOG T02: can one small VPS carry
// about 200 hotels?
//
// It runs N real hotel servers (internal/edge, the same code as a hotel PC)
// inside this one process, pointed at a running `hms cloud`, and plays guests
// at the same time:
//
//   - every hotel keeps its long poll open, answers hold and confirm calls,
//     and pushes its changes like a real hotel PC;
//   - every hotel's front desk makes a booking and takes a payment about once
//     a minute (jittered), so each hotel pushes a small batch every minute;
//   - guests open hotel pages (some with dates, which shows availability)
//     and book rooms (pay at hotel: a hold and a confirm through the hotel's
//     server), each from a different address.
//
// It samples the VPS process (CPU, memory, open files, threads) from /proc
// and times every guest request.
//
//	HMS_TERMII_URL=http://127.0.0.1:18091 HMS_TERMII_SENDER=fake HMS_TERMII_KEY=fake HMS_OTP_DAILY_CAP=500 hms cloud -data /tmp/lt/cloud -listen 127.0.0.1:8090 -public-url http://127.0.0.1:8090 -trust-proxy &
//	hmsload -fake-sms -cloud http://127.0.0.1:8090 -data /tmp/lt/hotels -hotels 200 -duration 5m -pid $!
//
// The cloud must run with -trust-proxy: guests come from many addresses
// (X-Forwarded-For), as they do behind Caddy, so the per-visitor limits on
// sign-up and booking don't stop the test. Hotels already set up in -data are
// reused, so a second run with more hotels only signs up the new ones.
// docs/load-test.md has the results and how they were measured.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"hms/internal/auth"
	"hms/internal/edge"
	"hms/internal/hotel"
)

var (
	fakeSMS   = flag.Bool("fake-sms", false, "receive test codes on localhost:18091 (isolated test cloud only)")
	cloudURL  = flag.String("cloud", "http://127.0.0.1:8090", "the hms cloud to test")
	dataDir   = flag.String("data", "", "folder for the simulated hotels' databases (kept between runs)")
	hotels    = flag.Int("hotels", 200, "how many hotels")
	rooms     = flag.Int("rooms", 10, "rooms per hotel")
	duration  = flag.Duration("duration", 5*time.Minute, "how long to measure, after every hotel is online")
	views     = flag.Float64("views", 20, "guest page views per second, over all hotels")
	bookings  = flag.Float64("bookings", 1, "guest booking attempts per second, over all hotels")
	activity  = flag.Duration("activity", time.Minute, "each hotel's front desk makes a booking and takes a payment this often")
	pid       = flag.Int("pid", 0, "process id of hms cloud, to sample its CPU, memory and open files")
	verbose   = flag.Bool("v", false, "show the simulated hotels' logs")
	light     = flag.Int("light", 0, "of these hotels, how many to play with a light stand-in for the hotel PC (light.go), for sizes one machine can't run for real")
	idleOnly  = flag.Int("idle", 0, "more hotels that only sign up: registered, never connected, their pages still looked at")
	signups   = flag.Int("signups", 4, "sign-ups at a time")
	searches  = flag.Float64("searches", 0, "platform pages per second (home, a state's hotels, search suggestions)")
	setupOnly = flag.Bool("setup-only", false, "sign up and seed the hotels, then stop")
)

func main() {
	flag.Parse()
	if err := validateLoad(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if *dataDir == "" {
		fmt.Fprintln(os.Stderr, "hmsload: -data is required")
		os.Exit(2)
	}
	// The simulated hotels' own staff passwords: hashing them 600,000 times
	// each would only slow this tool down. The VPS is not affected.
	auth.Iterations = 1000
	if !*verbose {
		slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if *fakeSMS {
		ln, e := net.Listen("tcp", "127.0.0.1:18091")
		if e != nil {
			panic(e)
		}
		defer ln.Close()
		go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var m struct{ SMS, To string }
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&m) == nil {
				if match := regexp.MustCompile(`code: ([0-9]{6})`).FindStringSubmatch(m.SMS); match != nil {
					codes.Store(m.To, match[1])
				}
			}
			io.WriteString(w, `{"message_id":"fake"}`)
		}))
	}
	start := time.Now()
	hs, err := setUp(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "hmsload:", err)
		os.Exit(1)
	}
	fmt.Printf("%d hotels running after %s\n", len(hs), time.Since(start).Round(time.Second))
	if *setupOnly {
		return
	}
	var real, everyone []*simHotel
	for _, h := range hs {
		if h.srv != nil {
			real = append(real, h)
		}
	}
	for i := range *hotels + *idleOnly {
		everyone = append(everyone, &simHotel{slug: slugOf(i)})
	}
	if err := waitOnline(ctx, hs); err != nil {
		fmt.Fprintln(os.Stderr, "hmsload:", err)
		os.Exit(1)
	}

	fmt.Printf("Ready pages: %d real edge, %d stand-ins, %d registration only.\n", len(real), len(hs)-len(real), *idleOnly)
	st := newStats()
	var proc *sampler
	if *pid > 0 {
		proc = newSampler(*pid)
		go proc.run(ctx, 5*time.Second)
	}
	runCtx, stop := context.WithTimeout(ctx, *duration)
	defer stop()
	var wg sync.WaitGroup
	for _, h := range hs {
		wg.Add(1)
		go func() { defer wg.Done(); h.frontDesk(runCtx, st) }()
	}
	wg.Add(3)
	go func() { defer wg.Done(); guests(runCtx, everyone, *views, st, pageView) }()
	go func() { defer wg.Done(); guests(runCtx, real, *bookings, st, book) }() // only a real hotel server can take a booking
	go func() { defer wg.Done(); guests(runCtx, hs, *searches, st, search) }()
	fmt.Printf("measuring for %s: %.0f page views/s, %.1f bookings/s, a desk booking per hotel every %s\n",
		*duration, *views, *bookings, *activity)
	wg.Wait()
	time.Sleep(10 * time.Second) // let the last pushes land
	report(st, proc, len(hs))
	if st.failed() {
		fmt.Fprintln(os.Stderr, "measurement contains errors; inspect the table")
		os.Exit(1)
	}
}

// ---- the hotels ----

type simHotel struct {
	slug   string
	srv    *edge.Server // nil for a light one
	light  *lightPC
	typeID int64
	rooms  []int64
	rng    *rand.Rand
}

func setUp(ctx context.Context) ([]*simHotel, error) {
	if err := os.MkdirAll(*dataDir, 0o755); err != nil {
		return nil, err
	}
	n := *hotels + *idleOnly
	hs := make([]*simHotel, n)
	errs := make(chan error, n)
	first, err := firstSync(ctx)
	if err != nil {
		return nil, err
	}
	sem := make(chan struct{}, max(*signups, 1)) // sign-ups hash a password on the VPS: a few at a time
	var wg sync.WaitGroup
	var done atomic.Int32
	for i := range hs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			var h *simHotel
			var err error
			switch {
			case i >= *hotels:
				h, err = registerOnly(ctx, i)
			case i >= *hotels-*light:
				h, err = startLight(ctx, i, first)
			default:
				h, err = startHotel(ctx, i)
			}
			if err != nil {
				errs <- fmt.Errorf("hotel %d: %w", i+1, err)
				return
			}
			hs[i] = h
			if n := done.Add(1); n%250 == 0 {
				fmt.Printf("  %d hotels ready\n", n)
			}
		}()
	}
	wg.Wait()
	close(errs)
	if err := <-errs; err != nil {
		return nil, err
	}
	return hs[:*hotels], nil
}

func slugOf(i int) string { return fmt.Sprintf("lt%04d", i+1) }

func startHotel(ctx context.Context, i int) (*simHotel, error) {
	slug := slugOf(i)
	dir := filepath.Join(*dataDir, slug)
	// Each hotel PC calls from its own address, as real ones do (the VPS
	// limits pairing attempts per address).
	ip := fmt.Sprintf("10.200.%d.%d", i/250, i%250+1)
	cfg := edge.Config{DataDir: dir, AdminPassword: "load-test-password", PowerSweepEvery: time.Hour, CloseEvery: time.Hour,
		Client: &http.Client{Timeout: 60 * time.Second, CheckRedirect: sameOrigin, Transport: fromAddress{ip, client.Transport}}}
	fresh := false
	if _, err := os.Stat(filepath.Join(dir, "hotel.db")); errors.Is(err, os.ErrNotExist) {
		code, err := signUp(ctx, slug, i)
		if err != nil {
			return nil, err
		}
		cfg.CloudURL, cfg.PairCode, fresh = *cloudURL, code, true
	}
	srv, err := edge.New(ctx, cfg)
	if err != nil {
		return nil, err
	}
	srv.Start(ctx)
	h := &simHotel{slug: slug, srv: srv, rng: rand.New(rand.NewPCG(uint64(i), uint64(time.Now().UnixNano())))} // new dates each run
	if fresh {
		rt, err := srv.Hotel.SaveRoomType(ctx, hotel.RoomType{Name: "Standard", RateKobo: 25_000_00, Capacity: 2, SellOnline: true})
		if err != nil {
			return nil, err
		}
		for n := 1; n <= *rooms; n++ {
			if _, err := srv.Hotel.SaveRoom(ctx, hotel.Room{Number: strconv.Itoa(100 + n), RoomTypeID: rt.ID, Active: true}); err != nil {
				return nil, err
			}
		}
	}
	list, err := srv.Hotel.ListRooms(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range list {
		h.rooms = append(h.rooms, r.ID)
		h.typeID = r.RoomTypeID
	}
	return h, nil
}

// fromAddress sends every request as if from ip (X-Forwarded-For, which the
// VPS trusts behind Caddy and with -trust-proxy).
type fromAddress struct {
	ip   string
	base http.RoundTripper
}

func (f fromAddress) RoundTrip(r *http.Request) (*http.Response, error) {
	if !allowed(r) {
		return nil, errors.New("load edge origin refused")
	}
	r = r.Clone(r.Context())
	r.Header.Set("X-Forwarded-For", f.ip)
	return f.base.RoundTrip(r)
}

var pairCode = regexp.MustCompile(`class="code">([A-Z0-9-]+)<`)

var alertText = regexp.MustCompile(`role="alert"[^>]*>([^<]{1,200})`)

var codes sync.Map

func signUp(ctx context.Context, slug string, i int) (string, error) {
	if !*fakeSMS {
		return "", errors.New("use an isolated cloud with fake Termii and -fake-sms")
	}
	phone := fmt.Sprintf("23480%08d", i)
	var cookie *http.Cookie
	for _, form := range []url.Values{
		{"step": {"phone"}, "phone": {phone}, "consent": {"yes"}},
		{"step": {"code"}},
		// The sign-up in small steps (T70, signupSteps in internal/cloud):
		// hotel, owner, plan, address, map pin, photos (none), review.
		{"step": {"hotel"}, "name": {"Load Test " + slug}, "slug": {slug}},
		{"step": {"owner"}, "owner": {"Test Owner"}, "email": {slug + "@loadtest.example"}, "password": {"load-test-owner-password"}},
		{"step": {"plan"}, "mode": {"edge"}},
		{"step": {"address"}, "state": {"Lagos"}, "city": {"Lagos"}, "area": {"Ikeja"}, "address": {"3 Test Road"}},
		{"step": {"location"}, "lat": {"6.6"}, "lng": {"3.4"}},
		{"step": {"photo"}},
		{"step": {"review"}, "confirm": {"yes"}}} {
		if form.Get("step") == "code" {
			v, ok := codes.LoadAndDelete(phone)
			if !ok {
				return "", errors.New("no fake SMS received")
			}
			form.Set("code", v.(string))
		}
		req, e := http.NewRequestWithContext(ctx, "POST", *cloudURL+"/signup/step", strings.NewReader(form.Encode()))
		if e != nil {
			return "", e
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Forwarded-For", fmt.Sprintf("10.200.%d.%d", i/250, i%250+1))
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res, e := client.Do(req)
		if e != nil {
			return "", e
		}
		if len(res.Cookies()) > 0 {
			cookie = res.Cookies()[0]
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if m := pairCode.FindSubmatch(body); res.StatusCode == 201 && m != nil {
			return string(m[1]), nil
		}
		if res.StatusCode != 200 {
			return "", fmt.Errorf("signup %s: %d", form.Get("step"), res.StatusCode)
		}
		// A step that didn't take shows its problem in an alert: say which,
		// instead of walking on to "signup incomplete".
		if m := alertText.FindSubmatch(body); m != nil {
			return "", fmt.Errorf("signup %s: %s", form.Get("step"), strings.TrimSpace(string(m[1])))
		}
	}
	return "", errors.New("signup incomplete")
}

// waitOnline waits until every hotel's page offers booking: each hotel has
// polled the VPS.
func waitOnline(ctx context.Context, hs []*simHotel) error {
	deadline := time.Now().Add(2*time.Minute + time.Duration(len(hs))*20*time.Millisecond)
	for {
		offline := 0
		for _, h := range hs {
			body, status, err := get(ctx, "/h/"+h.slug+"/", "10.1.0.1")
			if err != nil || !readyPage(status, body) {
				offline++
			}
		}
		if offline == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%d hotels still offline", offline)
		}
		fmt.Printf("  waiting for %d hotels to come online\n", offline)
		time.Sleep(5 * time.Second)
	}
}

// frontDesk makes a desk booking and takes a payment about once per
// -activity, like a quiet hotel: a few changes for the hotel PC to push.
func (h *simHotel) frontDesk(ctx context.Context, st *stats) {
	if h.light != nil {
		h.light.desk(ctx, st)
		return
	}
	sleepCtx(ctx, time.Duration(h.rng.Int64N(int64(*activity)))) // spread the hotels out
	for ctx.Err() == nil {
		in := time.Now().AddDate(0, 0, 1+h.rng.IntN(90))
		b, err := h.srv.Hotel.CreateDeskBooking(ctx, hotel.DeskBooking{
			RoomID: h.rooms[h.rng.IntN(len(h.rooms))], CheckIn: in.Format("2006-01-02"),
			CheckOut: in.AddDate(0, 0, 1+h.rng.IntN(3)).Format("2006-01-02"),
			Guest:    hotel.Guest{Name: "Desk Guest", Phone: "+2348022222222"}, By: hotel.Actor{Name: "load test"}})
		switch {
		case err == nil:
			_, payErr := h.srv.Hotel.AddFolioLine(ctx, b.Ref, hotel.FolioLine{Kind: "payment", Method: "cash", AmountKobo: 10_000_00}, hotel.Actor{Name: "load test"})
			st.count("desk booking")
			if payErr != nil {
				st.count("desk payment: error")
			} else {
				st.count("desk payment")
			}
		case hotel.CodeOf(err) == "conflict":
			st.count("desk booking: room taken")
		default:
			if ctx.Err() != nil {
				st.count("desk outcome unknown at cutoff")
			} else {
				st.count("desk booking: error")
			}
		}
		sleepCtx(ctx, *activity/2+time.Duration(h.rng.Int64N(int64(*activity))))
	}
}

// ---- the guests ----

var visitor atomic.Int64

// guests calls fn about rate times a second, each time for a random hotel
// and from a new address.
func guests(ctx context.Context, hs []*simHotel, rate float64, st *stats, fn func(context.Context, *simHotel, string, *stats)) {
	if rate <= 0 || len(hs) == 0 {
		return
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	slots := make(chan struct{}, 128)
	rng := rand.New(rand.NewPCG(uint64(rate*1000), 7))
	for ctx.Err() == nil {
		n := visitor.Add(1)
		ip := fmt.Sprintf("10.%d.%d.%d", 10+n/62500%200, n/250%250, n%250+1)
		h := hs[rng.IntN(len(hs))]
		select {
		case slots <- struct{}{}:
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { <-slots }()
				fn(ctx, h, ip, st)
			}()
		default:
			st.count("load generator saturated")
		}
		sleepCtx(ctx, time.Duration(rng.ExpFloat64()/rate*float64(time.Second))) // Poisson arrivals
	}
}

func pageView(ctx context.Context, h *simHotel, ip string, st *stats) {
	path, kind := "/h/"+h.slug+"/", "page"
	if rand.IntN(3) == 0 { // a third look at their own dates
		in := time.Now().AddDate(0, 0, 1+rand.IntN(60))
		path += "?check_in=" + in.Format("2006-01-02") + "&check_out=" + in.AddDate(0, 0, 2).Format("2006-01-02")
		kind = "page with dates"
	}
	t0 := time.Now()
	body, status, err := get(ctx, path, ip)
	if ctx.Err() != nil && err != nil {
		st.count("page interrupted at cutoff")
		return
	}
	st.record(kind, time.Since(t0), status, err)
	if strings.Contains(body, "system is offline") || strings.Contains(body, "Booking is paused") {
		st.count("page showed the hotel offline")
	}
}

// search is someone looking for a hotel on the platform's own pages.
func search(ctx context.Context, _ *simHotel, ip string, st *stats) {
	// T166: half the searches carry dates, so the free-room summaries of
	// T162 are read under load too, some for a party in two rooms.
	in := time.Now().AddDate(0, 0, 1+rand.IntN(60))
	dates := "check_in=" + in.Format("2006-01-02") + "&check_out=" + in.AddDate(0, 0, 1+rand.IntN(3)).Format("2006-01-02")
	p := [][2]string{{"/", "home page"}, {"/hotels/Lagos", "a state's hotels"}, {"/api/suggest?q=ik", "search suggestions"},
		{"/find?" + dates + "&adults=2", "search by dates"}, {"/find?" + dates + "&adults=2", "search by dates"},
		{"/find?" + dates + "&adults=4&rooms=2", "search by dates, two rooms"}}[rand.IntN(6)]
	t0 := time.Now()
	_, status, err := get(ctx, p[0], ip)
	if ctx.Err() != nil && err != nil {
		st.count("search interrupted at cutoff")
		return
	}
	st.record(p[1], time.Since(t0), status, err)
}

func book(ctx context.Context, h *simHotel, ip string, st *stats) {
	in := time.Now().AddDate(0, 0, 1+rand.IntN(90))
	form := url.Values{"request_id": {auth.RandomToken(12)}, "room_type_id": {strconv.FormatInt(h.typeID, 10)},
		"check_in": {in.Format("2006-01-02")}, "check_out": {in.AddDate(0, 0, 1+rand.IntN(3)).Format("2006-01-02")},
		"name": {"Online Guest"}, "phone": {"+2348033333333"}, "pay": {"hotel"}}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, *cloudURL+"/h/"+h.slug+"/book", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Forwarded-For", ip)
	t0 := time.Now()
	res, err := client.Do(req)
	var body []byte
	status := 0
	if err == nil {
		body, err = io.ReadAll(res.Body)
		res.Body.Close()
		status = res.StatusCode
	}
	d := time.Since(t0)
	switch {
	case err == nil && status == http.StatusOK && strings.Contains(string(body), "BK-"):
		st.record("booking (hold + confirm at the hotel)", d, status, nil)
	case err == nil && status == http.StatusConflict:
		st.record("booking: no room free", d, status, nil)
	case ctx.Err() != nil:
		st.count("booking: outcome unknown at cutoff")
	default:
		st.record("booking: failed", d, status, err)
	}
}

var client = &http.Client{CheckRedirect: sameOrigin, Timeout: 60 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 200}}

func get(ctx context.Context, path, ip string) (string, int, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, *cloudURL+path, nil)
	req.Header.Set("X-Forwarded-For", ip)
	res, err := client.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	return string(body), res.StatusCode, err
}

func sleepCtx(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// ---- measurements ----

type stats struct {
	mu     sync.Mutex
	times  map[string]*series
	counts map[string]int
	errs   map[string]int
}

func newStats() *stats {
	return &stats{times: map[string]*series{}, counts: map[string]int{}, errs: map[string]int{}}
}

func (s *stats) record(kind string, d time.Duration, status int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil || kind == "booking: failed" || status != 200 && !(kind == "booking: no room free" && status == 409) {
		s.errs[s.errorKey(kind, status, err)]++
		return
	}
	if s.times[kind] == nil {
		s.times[kind] = &series{}
	}
	s.times[kind].add(d)
}

func (s *stats) count(what string) {
	s.mu.Lock()
	s.counts[what]++
	s.mu.Unlock()
}

// sampler reads the VPS process's CPU, memory, open files and threads.
type sampler struct {
	pid                 int
	mu                  sync.Mutex
	cpu                 []float64 // percent of one core, per interval
	rssMB, fds, threads []int
	peakRSSMB           int
	lastTicks           int64
	lastAt              time.Time
}

func newSampler(pid int) *sampler { return &sampler{pid: pid} }

func (p *sampler) run(ctx context.Context, every time.Duration) {
	p.sample()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.sample()
		}
	}
}

func (p *sampler) sample() {
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", p.pid))
	if err != nil {
		return
	}
	// Fields after the command name (which may contain spaces): utime and
	// stime are the 12th and 13th.
	f := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+2:]))
	ut, _ := strconv.ParseInt(f[11], 10, 64)
	stt, _ := strconv.ParseInt(f[12], 10, 64)
	ticks, now := ut+stt, time.Now()
	status, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", p.pid))
	field := func(name string) int {
		if m := regexp.MustCompile(`(?m)^` + name + `:\s+(\d+)`).FindSubmatch(status); m != nil {
			n, _ := strconv.Atoi(string(m[1]))
			return n
		}
		return 0
	}
	fds, _ := os.ReadDir(fmt.Sprintf("/proc/%d/fd", p.pid))
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.lastAt.IsZero() {
		p.cpu = append(p.cpu, 100*float64(ticks-p.lastTicks)/100/now.Sub(p.lastAt).Seconds()) // 100 ticks a second
	}
	p.lastTicks, p.lastAt = ticks, now
	p.rssMB = append(p.rssMB, field("VmRSS")/1024)
	p.peakRSSMB = field("VmHWM") / 1024
	p.fds = append(p.fds, len(fds))
	p.threads = append(p.threads, field("Threads"))
}

func report(st *stats, p *sampler, n int) {
	st.mu.Lock()
	defer st.mu.Unlock()
	fmt.Printf("\n## %d hotels, %s\n\n", n, *duration)
	fmt.Println("| Request | Count | Median | 95% | 99% | Slowest |")
	fmt.Println("|---|---:|---:|---:|---:|---:|")
	kinds := make([]string, 0, len(st.times))
	for k := range st.times {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, k := range kinds {
		ds := st.times[k].samples
		sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
		q := func(f float64) string { return ms(ds[min(len(ds)-1, int(f*float64(len(ds))))]) }
		fmt.Printf("| %s | %d | %s | %s | %s | %s |\n", k, st.times[k].n, q(0.5), q(0.95), q(0.99), ms(st.times[k].slowest))
	}
	fmt.Printf("\nPercentiles use at most %d random samples per kind. Counts and maxima are exact.\n", sampleLimit)
	if len(st.counts) > 0 {
		fmt.Println()
		for _, k := range sortedKeys(st.counts) {
			fmt.Printf("- %s: %d\n", k, st.counts[k])
		}
	}
	if len(st.errs) > 0 {
		fmt.Println("\nErrors:")
		for _, k := range sortedKeys(st.errs) {
			fmt.Printf("- %s ×%d\n", k, st.errs[k])
		}
	}
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.cpu) == 0 {
		return
	}
	avg, peak := 0.0, 0.0
	for _, c := range p.cpu {
		avg += c
		peak = max(peak, c)
	}
	avg /= float64(len(p.cpu))
	fmt.Printf("\nVPS process: CPU %.0f%% of one core on average, %.0f%% at the busiest 5 s; "+
		"memory %d MB at the start, %d MB at the end, %d MB at most; open files %d to %d; threads %d to %d\n",
		avg, peak, p.rssMB[0], p.rssMB[len(p.rssMB)-1], p.peakRSSMB, minOf(p.fds), maxOf(p.fds), minOf(p.threads), maxOf(p.threads))
}

func ms(d time.Duration) string {
	return strconv.FormatFloat(float64(d.Microseconds())/1000, 'f', 1, 64) + " ms"
}

func sortedKeys(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func minOf(s []int) int {
	m := s[0]
	for _, v := range s {
		m = min(m, v)
	}
	return m
}

func maxOf(s []int) int {
	m := s[0]
	for _, v := range s {
		m = max(m, v)
	}
	return m
}
