package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"hms/internal/guide"
)

// Placing a hotel's pin without knowing how to work a map (T120): from the
// address the owner typed, from a search, or from any Google Maps link,
// short ones included. Every position found is a starting point: the pin can
// still be dragged, and the page says how exact it is.

// ---- links and numbers ----

var (
	// !3d…!4d…: the place itself in a Google "place" link; @ is only where the map was looking.
	placePair = regexp.MustCompile(`!3d(-?\d+(?:\.\d+)?)!4d(-?\d+(?:\.\d+)?)`)
	// "6.4598, 7.5380" or "6.4598 7.5380" typed or pasted alone
	plainPair = regexp.MustCompile(`^\s*\(?(-?\d{1,2}\.\d{3,})\s*[,; ]\s*(-?\d{1,3}\.\d{3,})\)?\s*$`)
	// 6°27'35.4"N 7°32'16.8"E, as Google Maps shows a dropped pin
	dmsPair = regexp.MustCompile(`(\d{1,2})\s*°\s*(\d{1,2})\s*['′’]\s*(\d{1,2}(?:\.\d+)?)\s*(?:["″”]|'')?\s*([NS])[\s,+]*(\d{1,3})\s*°\s*(\d{1,2})\s*['′’]\s*(\d{1,2}(?:\.\d+)?)\s*(?:["″”]|'')?\s*([EW])`)
)

// pairIn finds a position in a link or in text. It tries, in order: the
// place in a Google place link, degrees-minutes-seconds, the @ or ll= of a
// link, and two numbers alone.
func pairIn(link string) (string, string, bool) {
	u, err := url.QueryUnescape(strings.ReplaceAll(link, "+", " "))
	if err != nil {
		u = link
	}
	if m := placePair.FindStringSubmatch(u); m != nil {
		return m[1], m[2], true
	}
	if m := dmsPair.FindStringSubmatch(u); m != nil {
		deg := func(d, mi, s, side string) string {
			a, _ := strconv.ParseFloat(d, 64)
			b, _ := strconv.ParseFloat(mi, 64)
			c, _ := strconv.ParseFloat(s, 64)
			v := a + b/60 + c/3600
			if side == "S" || side == "W" {
				v = -v
			}
			return strconv.FormatFloat(v, 'f', 6, 64)
		}
		return deg(m[1], m[2], m[3], m[4]), deg(m[5], m[6], m[7], m[8]), true
	}
	if m := mapPair.FindStringSubmatch(u); m != nil {
		return m[1], m[2], true
	}
	if m := plainPair.FindStringSubmatch(u); m != nil {
		return m[1], m[2], true
	}
	return "", "", false
}

// shortMapHosts are Google's short links, which hold no position until opened.
var shortMapHosts = map[string]bool{"maps.app.goo.gl": true, "goo.gl": true, "g.co": true}

// mapLinkClient opens a short link without following it, to read where it
// goes. Tests replace it.
var mapLinkClient = &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// longMapLink turns a Google short link into the full one, following at most
// four redirects and only between Google's own addresses.
func longMapLink(ctx context.Context, link string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || !shortMapHosts[strings.ToLower(u.Hostname())] || u.Scheme != "https" {
		return link, nil
	}
	for range 4 {
		req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; ghms.ng sign-up)")
		res, err := mapLinkClient.Do(req)
		if err != nil {
			return "", err
		}
		res.Body.Close()
		next, err := u.Parse(res.Header.Get("Location"))
		if res.StatusCode < 300 || res.StatusCode > 399 || err != nil || next.Host == "" {
			return "", errors.New("the short link didn't lead to a map")
		}
		if _, _, ok := pairIn(next.String()); ok {
			return next.String(), nil
		}
		h := strings.ToLower(next.Hostname())
		if !shortMapHosts[h] && h != "google.com" && !strings.HasSuffix(h, ".google.com") {
			return "", errors.New("the short link went somewhere else")
		}
		u = next
	}
	return "", errors.New("the short link didn't lead to a map")
}

// ---- finding a place from an address ----

// placeHit is one place the owner can put the pin at.
type placeHit struct {
	Lat   float64 `json:"lat"`
	Lng   float64 `json:"lng"`
	Label string  `json:"label"`
	What  string  `json:"what"` // what it is, in plain words: "Your hotel", "Your street"…
	Zoom  int     `json:"zoom"` // how close to look
	Pin   bool    `json:"pin"`  // false: only shows the area, the owner taps the hotel
	From  string  `json:"from"` // "our map" or "OpenStreetMap search"
}

// geocoder is the address search used when our own map index doesn't know
// the place: OpenStreetMap's Nominatim by default, one search a second at
// most, as its usage policy asks. HMS_GEOCODER_URL points to another
// Nominatim (your own), or "off".
type geocoder struct {
	mu    sync.Mutex
	last  time.Time
	cache map[string]geoAnswer
}

type geoAnswer struct {
	at   time.Time
	hits []placeHit
}

var geo = &geocoder{cache: map[string]geoAnswer{}}

func geocoderURL() string {
	switch u := strings.TrimSpace(os.Getenv("HMS_GEOCODER_URL")); u {
	case "":
		return "https://nominatim.openstreetmap.org"
	case "off":
		return ""
	default:
		return strings.TrimRight(u, "/")
	}
}

var geoClient = &http.Client{Timeout: 8 * time.Second}

// search asks the geocoder, waiting its turn. Answers are kept for a day.
func (g *geocoder) search(ctx context.Context, q string) ([]placeHit, error) {
	base := geocoderURL()
	if base == "" {
		return nil, nil
	}
	key := strings.ToLower(strings.Join(strings.Fields(q), " "))
	g.mu.Lock()
	if a, ok := g.cache[key]; ok && time.Since(a.at) < 24*time.Hour {
		g.mu.Unlock()
		return a.hits, nil
	}
	wait := time.Until(g.last.Add(1100 * time.Millisecond))
	if wait > 0 {
		g.last = g.last.Add(1100 * time.Millisecond)
	} else {
		g.last = time.Now()
	}
	g.mu.Unlock()
	if wait > 5*time.Second {
		return nil, errors.New("busy")
	}
	if wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	v := url.Values{"q": {q}, "format": {"jsonv2"}, "countrycodes": {"ng"}, "limit": {"6"}, "accept-language": {"en"}}
	req, err := http.NewRequestWithContext(ctx, "GET", base+"/search?"+v.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", Brand()+" hotel sign-up (https://"+Brand()+"/contact)")
	res, err := geoClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("address search answered %d", res.StatusCode)
	}
	var raw []struct {
		Lat         string `json:"lat"`
		Lon         string `json:"lon"`
		DisplayName string `json:"display_name"`
		Category    string `json:"category"`
		PlaceRank   int    `json:"place_rank"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&raw); err != nil {
		return nil, err
	}
	var hits []placeHit
	for _, r := range raw {
		a, e1 := strconv.ParseFloat(r.Lat, 64)
		b, e2 := strconv.ParseFloat(r.Lon, 64)
		if e1 != nil || e2 != nil {
			continue
		}
		h := placeHit{Lat: a, Lng: b, Label: r.DisplayName, From: "OpenStreetMap search"}
		switch {
		case r.PlaceRank >= 28 || r.Category == "tourism" || r.Category == "amenity" || r.Category == "building" || r.Category == "shop":
			h.What, h.Zoom, h.Pin = "This place", 18, true
		case r.PlaceRank >= 26 || r.Category == "highway":
			h.What, h.Zoom, h.Pin = "This street, not the building", 17, true
		default: // a town, an area, a state: never a hotel's place
			h.What, h.Zoom = "This area: now tap your hotel on the map", 14
			if r.PlaceRank <= 12 {
				h.Zoom = 11
			}
		}
		hits = append(hits, h)
	}
	g.mu.Lock()
	if len(g.cache) > 500 {
		g.cache = map[string]geoAnswer{}
	}
	g.cache[key] = geoAnswer{time.Now(), hits}
	g.mu.Unlock()
	return hits, nil
}

// findPlaces looks for where a hotel is: first in our own map index, by the
// hotel's name and address, then in the address search.
func (s *Server) findPlaces(ctx context.Context, d draft, q string) []placeHit {
	var hits []placeHit
	add := func(h placeHit) {
		for _, x := range hits {
			if math.Abs(x.Lat-h.Lat) < 0.0003 && math.Abs(x.Lng-h.Lng) < 0.0003 {
				return
			}
		}
		if !guide.InNigeria(h.Lat, h.Lng) {
			return
		}
		if w := guide.CheckPin(d.State, h.Lat, h.Lng); w != "" && h.Pin {
			if !strings.HasPrefix(w, "this is the middle") {
				return // in another state, or the numbers swapped
			}
			// A town's middle is never a hotel's place: show the town, the owner taps.
			h.Pin, h.What, h.Zoom = false, "This town: now tap your hotel on the map", 15
		}
		hits = append(hits, h)
	}
	if x, _ := s.locateMap(); x != nil && d.State != "" {
		address := q
		if address == "" {
			address = d.Address + ", " + d.Area
		}
		f, err := guide.Locate(ctx, x, guide.Seeking{Name: d.Name, Address: address, City: d.City, State: d.State}, nil)
		if err == nil {
			switch f.Class {
			case guide.ClassHigh:
				add(placeHit{f.Lat, f.Lng, d.Name, "Your hotel, as it is on the map", 18, true, "our map"})
			case guide.ClassStreet:
				add(placeHit{f.Lat, f.Lng, firstSentence(f.Evidence), "Your street, not the building", 17, true, "our map"})
			case guide.ClassArea:
				add(placeHit{f.Lat, f.Lng, firstSentence(f.Evidence), "Your area: now tap your hotel on the map", 15, false, "our map"})
			case guide.ClassConflict:
				for _, o := range f.Others {
					add(placeHit{o.Lat, o.Lng, o.Label, "One of the places that fit", 17, true, "our map"})
				}
			}
		}
	}
	if q == "" {
		q = strings.Join(nonEmpty(d.Address, d.Area, d.City, d.State), ", ")
	}
	if g, err := geo.search(ctx, q); err == nil {
		for _, h := range g {
			add(h)
		}
	} else {
		s.log.Warn("address search", "why", err)
	}
	// Places to pin first, then areas to look at.
	out := hits[:0:0]
	for _, pin := range []bool{true, false} {
		for _, h := range hits {
			if h.Pin == pin {
				out = append(out, h)
			}
		}
	}
	if len(out) > 6 {
		out = out[:6]
	}
	return out
}

func firstSentence(s string) string {
	if i := strings.Index(s, ". "); i > 0 {
		return s[:i]
	}
	return s
}

func nonEmpty(xs ...string) []string {
	var out []string
	for _, x := range xs {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// searches counts each draft's address searches, so the page can't be used
// to search for anything else in bulk.
var searches = struct {
	sync.Mutex
	n map[string]int
}{n: map[string]int{}}

// signupPlace answers the pin step's "Find" (T120). Only a sign-up that has
// proved its phone or email may ask, 40 times at most.
func (s *Server) signupPlace(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie("ah_signup")
	var raw string
	if err == nil {
		err = s.control.db.QueryRowContext(r.Context(), `SELECT data FROM signups WHERE id=? AND purpose='signup' AND tenant_id IS NULL AND verified_at>?`, c.Value, stamp(s.now().Add(-24*time.Hour))).Scan(&raw)
	}
	if err != nil {
		s.writeErr(w, bad("Verify your phone or email first"))
		return
	}
	searches.Lock()
	if len(searches.n) > 10000 {
		searches.n = map[string]int{}
	}
	searches.n[c.Value]++
	n := searches.n[c.Value]
	searches.Unlock()
	if n > 40 {
		s.writeErr(w, bad("That's a lot of searches. Tap your hotel on the map instead."))
		return
	}
	var d draft
	json.Unmarshal([]byte(raw), &d)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > 200 {
		q = q[:200]
	}
	if q == strings.Join(nonEmpty(d.Address, d.Area, d.City, d.State), ", ") {
		q = "" // the address they typed: the map index can use its parts
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	hits := s.findPlaces(ctx, d, q)
	if hits == nil {
		hits = []placeHit{}
	}
	writeJSON(w, 200, map[string]any{"places": hits})
}
