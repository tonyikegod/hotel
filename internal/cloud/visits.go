package cloud

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"hms/internal/guide"
)

// What visitors do on the public pages (T77), for the admin console. Only
// totals are kept. To count a person once a day, this holds a scrambled mark
// of their address and browser in memory, with a key that changes every day
// and is never written anywhere; nobody can turn it back into an address.
type visitCounts struct {
	mu     sync.Mutex
	day    string
	key    [32]byte
	seen   map[[16]byte]time.Time // last seen today
	all    map[guide.VisitKey]int
	hotels map[guide.HotelKey]int
}

const (
	visitorsHeld = 200_000
	countsHeld   = 20_000 // different things waiting to be written
)

var botWords = []string{"bot", "crawl", "spider", "slurp", "preview", "facebookexternalhit", "whatsapp/", "curl", "wget", "python", "go-http", "monitor", "headless", "lighthouse"}

func isBot(r *http.Request) bool {
	ua := strings.ToLower(r.UserAgent())
	if ua == "" || strings.Contains(r.Header.Get("Sec-Purpose")+r.Header.Get("Purpose"), "prefetch") {
		return true
	}
	for _, w := range botWords {
		if strings.Contains(ua, w) {
			return true
		}
	}
	return false
}

// source is where a visitor came from, in a word; never the full address.
func (s *Server) source(r *http.Request) string {
	u, err := url.Parse(r.Referer())
	if err != nil || u.Host == "" {
		return "Typed, saved or an app"
	}
	host := strings.ToLower(u.Hostname())
	if host == s.cfg.BaseDomain || strings.HasSuffix(host, "."+s.cfg.BaseDomain) {
		return "A page on " + Brand()
	}
	for _, x := range [][2]string{{"google.", "Google"}, {"bing.", "Bing"}, {"duckduckgo.", "DuckDuckGo"}, {"facebook.", "Facebook"}, {"fb.", "Facebook"}, {"instagram.", "Instagram"}, {"whatsapp.", "WhatsApp"}, {"t.me", "Telegram"}, {"telegram.", "Telegram"}, {"t.co", "X (Twitter)"}, {"x.com", "X (Twitter)"}, {"twitter.", "X (Twitter)"}, {"tiktok.", "TikTok"}, {"linkedin.", "LinkedIn"}, {"nairaland.", "Nairaland"}} {
		if strings.HasPrefix(host, x[0]) || strings.Contains(host, "."+x[0]) {
			return x[1]
		}
	}
	return "Another website"
}

func device(r *http.Request) string {
	if r.Header.Get("Sec-CH-UA-Mobile") == "?1" || strings.Contains(r.UserAgent(), "Mobi") || strings.Contains(r.UserAgent(), "Android") {
		return "Phone or tablet"
	}
	return "Computer"
}

// today starts a new day's marks when the date changes. Call with mu held.
func (v *visitCounts) today(now time.Time) string {
	if d := lagosDate(now); d != v.day || v.seen == nil {
		v.day, v.seen = d, map[[16]byte]time.Time{}
		rand.Read(v.key[:])
	}
	if v.all == nil {
		v.all, v.hotels = map[guide.VisitKey]int{}, map[guide.HotelKey]int{}
	}
	return v.day
}

func (v *visitCounts) add(day, kind, name string) {
	k := guide.VisitKey{Day: day, Kind: kind, Name: name}
	if _, ok := v.all[k]; ok || len(v.all) < countsHeld {
		v.all[k]++
	}
}

func (v *visitCounts) hotel(day, what string, id int64) {
	k := guide.HotelKey{Day: day, What: what, Hotel: id}
	if _, ok := v.hotels[k]; ok || len(v.hotels) < countsHeld {
		v.hotels[k]++
	}
}

// visited counts one public page shown to a person.
func (s *Server) visited(r *http.Request, page string) {
	if r.Method != http.MethodGet || isBot(r) || r.Header.Get("Purpose") == "prefetch" { // sw.js keeping a copy
		return
	}
	v, now := &s.visits, s.now()
	v.mu.Lock()
	defer v.mu.Unlock()
	day := v.today(now)
	sum := sha256.Sum256([]byte(string(v.key[:]) + s.clientIP(r) + "|" + r.UserAgent()))
	mark := [16]byte(sum[:16])
	if _, ok := v.seen[mark]; !ok {
		v.add(day, "visitor", "")
		v.add(day, "device", device(r))
		v.add(day, "source", s.source(r))
	}
	if _, ok := v.seen[mark]; ok || len(v.seen) < visitorsHeld {
		v.seen[mark] = now
	}
	v.add(day, "page", page)
	v.add(day, "hour", now.In(lagos()).Format("15"))
}

// did counts something a person did; hotel may be 0.
func (s *Server) did(r *http.Request, action string, what string, hotel int64) {
	if isBot(r) {
		return
	}
	v := &s.visits
	v.mu.Lock()
	defer v.mu.Unlock()
	day := v.today(s.now())
	v.add(day, "action", action)
	if hotel > 0 {
		v.hotel(day, what, hotel)
	}
}

// searched counts a search: its words, and the listed hotels it showed.
// Words that could be a phone number or an email are not kept.
func (s *Server) searched(r *http.Request, q, state string, shown []guide.Card, total int) {
	if isBot(r) {
		return
	}
	v := &s.visits
	v.mu.Lock()
	defer v.mu.Unlock()
	day := v.today(s.now())
	v.add(day, "action", "Searched")
	if state != "" {
		v.add(day, "state", state)
	}
	digits := 0
	for _, c := range q {
		if unicode.IsDigit(c) {
			digits++
		}
	}
	if term := clip(guide.Key(q), 60); term != "" && digits < 6 && !strings.Contains(q, "@") {
		kind := "search"
		if total == 0 {
			kind = "missed"
		}
		v.add(day, kind, term)
	}
	for _, h := range shown {
		v.hotel(day, "found", h.ID)
	}
}

func (s *Server) lookedAtState(r *http.Request, state string) {
	if isBot(r) || state == "" {
		return
	}
	s.visits.mu.Lock()
	defer s.visits.mu.Unlock()
	s.visits.add(s.visits.today(s.now()), "state", state)
}

// saveVisits writes the waiting counts; what can't be written waits.
func (s *Server) saveVisits(ctx context.Context) {
	v := &s.visits
	v.mu.Lock()
	all, hotels := v.all, v.hotels
	v.all, v.hotels = nil, nil
	v.mu.Unlock()
	if len(all) == 0 && len(hotels) == 0 {
		return
	}
	if err := s.guide.AddVisits(ctx, all, hotels, lagosDate(s.now().AddDate(0, 0, -400))); err != nil {
		s.log.Error("visit counts", "err", err)
		v.mu.Lock()
		defer v.mu.Unlock()
		v.today(s.now())
		for k, n := range all {
			v.all[k] += n
		}
		for k, n := range hotels {
			v.hotels[k] += n
		}
	}
}

func (s *Server) visitRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /api/directory/tap/{id}/{what}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		label := map[string]string{"called": "Tapped Call", "directions": "Tapped Directions", "asked": "Asked for a room"}[r.PathValue("what")]
		if !guideOn() || err != nil || id < 1 || label == "" {
			http.NotFound(w, r)
			return
		}
		if s.guideLimit.allow("tap|" + s.network(r)) {
			if _, err := s.guide.Get(r.Context(), id); err == nil {
				s.did(r, label, r.PathValue("what"), id)
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
	span := func(r *http.Request) (from, to, before, last string, days int) {
		days, _ = strconv.Atoi(r.URL.Query().Get("days"))
		if days != 1 && days != 7 && days != 90 && days != 365 {
			days = 30
		}
		now := s.now()
		day := func(ago int) string { return lagosDate(now.AddDate(0, 0, -ago)) }
		return day(days - 1), day(0), day(2*days - 1), day(days), days
	}
	fail := func(w http.ResponseWriter, err error) bool {
		if err != nil {
			s.guideErr(w, err)
		}
		return err != nil
	}
	m.HandleFunc("GET /admin/api/guide/visits", s.reviewerAuth(func(w http.ResponseWriter, r *http.Request, a Admin) {
		w.Header().Set("Cache-Control", "no-store")
		ctx := r.Context()
		s.saveVisits(ctx)
		from, to, before, last, days := span(r)
		out, err := s.guide.Visits(ctx, from, to)
		if fail(w, err) {
			return
		}
		if out["now"], err = s.guide.VisitTotals(ctx, from, to); fail(w, err) {
			return
		}
		if out["before"], err = s.guide.VisitTotals(ctx, before, last); fail(w, err) {
			return
		}
		s.visits.mu.Lock()
		active := 0
		for _, at := range s.visits.seen {
			if s.now().Sub(at) < 30*time.Minute {
				active++
			}
		}
		s.visits.mu.Unlock()
		out["active"], out["from"], out["to"], out["span"] = active, from, to, days
		// Hotels that joined are counted on their own (listing_stats).
		rows, err := s.control.db.QueryContext(ctx, `SELECT t.name,t.city,x.action,sum(x.total) FROM listing_stats x JOIN tenants t ON t.id=x.tenant_id WHERE x.day BETWEEN ? AND ? GROUP BY t.id,x.action ORDER BY 4 DESC LIMIT 60`, from, to)
		if fail(w, err) {
			return
		}
		defer rows.Close()
		joined := []map[string]any{}
		for rows.Next() {
			var name, city, what string
			var n int
			if rows.Scan(&name, &city, &what, &n) == nil {
				joined = append(joined, map[string]any{"name": name, "city": city, "what": what, "n": n})
			}
		}
		out["joined"] = joined
		writeJSON(w, http.StatusOK, out)
	}))
	m.HandleFunc("GET /admin/api/guide/visits/hotels", s.reviewerAuth(func(w http.ResponseWriter, r *http.Request, a Admin) {
		w.Header().Set("Cache-Control", "no-store")
		from, to, _, _, _ := span(r)
		skip, _ := strconv.Atoi(r.URL.Query().Get("skip"))
		list, err := s.guide.HotelVisits(r.Context(), from, to, r.URL.Query().Get("sort"), r.URL.Query().Get("state"), max(0, skip), 20)
		if !fail(w, err) {
			writeJSON(w, http.StatusOK, list)
		}
	}))
	m.HandleFunc("GET /admin/api/guide/visits.csv", s.reviewerAuth(func(w http.ResponseWriter, r *http.Request, a Admin) {
		from, to, _, _, _ := span(r)
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write([]byte("\ufeff"))
		if err := s.guide.VisitsCSV(r.Context(), w, from, to, r.URL.Query().Get("sort"), r.URL.Query().Get("state")); err != nil {
			s.log.Error("visits csv", "err", err)
		}
	}))
}
