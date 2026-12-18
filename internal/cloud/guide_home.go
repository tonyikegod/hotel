package cloud

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"

	"hms/internal/guide"
)

// The home page and search when the guide is on (T77). Most hotels we list
// don't use the system, so both show the guide too, with hotels that take
// bookings always marked and first in a list.

func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// addGuide gives a page the guide's part of what was asked for. If the guide
// can't answer, the page still shows the hotels that take bookings.
func (s *Server) addGuide(r *http.Request, asked, q url.Values, find bool, d map[string]any) {
	ctx := r.Context()
	if !find {
		count, err := s.guide.Count(ctx)
		if err != nil {
			s.log.Error("guide on the home page", "err", err)
			return
		}
		total := 0
		filled := 0
		rows := []stateRow{}
		for _, n := range guide.States {
			if count[n] > 0 {
				filled++
			}
			total += count[n]
			rows = append(rows, stateRow{place(n), "/directory/" + url.PathEscape(n), count[n]})
		}
		d["GuideTotal"], d["GuideStates"] = total, filled
		p, _ := paginate("/directory", url.Values{}, 1, statesPerPage, len(rows))
		d["StateRows"], d["StatePages"] = rows[:p.To], p // the rest are on /directory
		facts, err := s.guide.Facts(ctx)
		if err != nil {
			s.log.Error("guide on the home page", "err", err)
		}
		d["Claims"] = claimsOn() && canClaim(facts)
		if top := tiles(popular(facts, 24), 4); len(top) == 4 {
			d["Tiles"] = top
		}
		d["GuideList"] = s.guide.Best(ctx)
		if total > 0 && r.URL.Path == "/" {
			d["Desc"] = "Find a hotel near you in Nigeria: " + hotelsN(total) + " in " + strconv.Itoa(filled) + " states. See addresses and facilities, get directions, or book directly."
		}
		return
	}
	// Prices, "open now" and "verified" are only known for hotels that joined.
	if asked.Get("max") != "" || asked.Get("open") != "" || asked.Get("verified") != "" || asked.Get("page") != "" {
		return
	}
	if q.Has("lat") && q.Get("centre") == "" {
		lat, _ := strconv.ParseFloat(q.Get("lat"), 64)
		lng, _ := strconv.ParseFloat(q.Get("lng"), 64)
		list, err := s.guide.Near(ctx, lat, lng, 20)
		if err != nil {
			s.log.Error("guide near", "err", err)
			return
		}
		d["GuideList"], d["GuideMore"], d["GuideCalls"] = list, "/directory", anyPhone(list)
		return
	}
	f := guide.Find{State: guide.State(q.Get("state")), City: clip(q.Get("city"), 80), Q: clip(q.Get("q"), 100), Limit: pageHotels}
	if st := guide.State(f.Q); st != "" && f.State == "" { // "Lagos", "Abuja"
		f.State, f.Q = st, ""
	}
	p, err := s.guide.Numbered(ctx, f, 1, pageHotels)
	if err == nil && len(p.Hotels) == 0 && f.City != "" && f.Q == "" && f.State != "" {
		f.City = "" // the sources often name an area, not the city: show the state
		p, err = s.guide.Numbered(ctx, f, 1, pageHotels)
	}
	if err != nil {
		s.log.Error("guide search", "err", err)
		return
	}
	more := "/directory"
	if f.State != "" {
		more += "/" + url.PathEscape(f.State)
	}
	v := url.Values{}
	if f.Q != "" {
		v.Set("q", f.Q)
	}
	if p.Total > pageHotels {
		v.Set("page", "2")
	}
	if f.City != "" && f.State != "" {
		more = townURL(f.State, f.City)
	}
	if len(v) > 0 {
		more += "?" + v.Encode()
	}
	d["GuideList"], d["GuideMore"], d["GuideNext"], d["GuideCalls"] = p.Hotels, more, p.Total > pageHotels, anyPhone(p.Hotels)
	if d["Meant"] == nil { // the hotels that take bookings may have been found by another spelling
		d["Meant"] = p.Meant
	}
	d["Close"] = p.Close
}

// nearAnswer is the closest hotel and a few more. Guide says the closest one
// is in the directory only.
type nearAnswer struct {
	listing
	Guide bool       `json:"guide,omitempty"`
	ID    int64      `json:"id,omitempty"` // the guide record
	Where string     `json:"where,omitempty"`
	More  []nearMore `json:"more"`
	Area  *area      `json:"in,omitempty"` // the state they are in, for its whole list
}

type nearMore struct {
	guide.Card
	Where string `json:"where"`
	Book  bool   `json:"book,omitempty"`
}

func (s *Server) nearestOfAll(w http.ResponseWriter, r *http.Request, lat, lng float64, joined listing, found bool) {
	if !s.guideLimit.allow(s.clientIP(r)) {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "Too many requests. Please wait a minute.", http.StatusTooManyRequests)
		return
	}
	list, err := s.guide.Near(r.Context(), lat, lng, 6)
	if err != nil {
		s.log.Error("guide near", "err", err)
		list = nil
	}
	out := nearAnswer{More: []nearMore{}, Area: s.areaOf(r.Context(), lat, lng)}
	if !found && len(list) == 0 {
		if out.Area == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// No position is checked yet, so nobody can say which is closest:
		// offer the hotels of the state they are in.
		writeJSON(w, http.StatusOK, map[string]any{"in": out.Area})
		return
	}
	if len(list) > 0 && (!found || guide.Km(lat, lng, list[0].Lat, list[0].Lng) < joined.Distance) {
		c := list[0]
		list = list[1:]
		out.Guide, out.ID, out.Where = true, c.ID, c.Where()
		out.Name, out.City, out.State, out.Phone, out.Link, out.Cover = c.Name, c.City, c.State, c.Phone, c.URL, c.Photo
		out.Lat, out.Lng, out.Distance = c.Lat, c.Lng, guide.Km(lat, lng, c.Lat, c.Lng)
		if found { // the closest that can be booked comes first in the list
			out.More = append(out.More, nearMore{Card: guide.Card{Name: joined.Name, Phone: joined.Phone, URL: joined.Link + "?from=directory", Km: math.Round(joined.Distance*10) / 10}, Where: joined.Area + ", " + joined.City, Book: true})
			s.countTap(joined.ID, "view")
		}
	} else {
		out.listing = joined
		s.countTap(joined.ID, "view")
	}
	out.Distance = math.Round(out.Distance*100) / 100
	for _, c := range list {
		if len(out.More) == 5 {
			break
		}
		out.More = append(out.More, nearMore{Card: c, Where: c.Where()})
	}
	writeJSON(w, http.StatusOK, out)
}

func anyPhone(list []guide.Card) bool {
	for _, c := range list {
		if c.Phone != "" {
			return true
		}
	}
	return false
}

// canClaim: a claim starts with a code to a number we have checked.
func canClaim(facts map[string]guide.Facts) bool {
	for _, f := range facts {
		if f.Phones > 0 {
			return true
		}
	}
	return false
}

// popular is the towns with the most hotels, at most two from a state, so the
// list shows the country and not only Lagos.
func popular(facts map[string]guide.Facts, n int) []town {
	var out []town
	for state, f := range facts {
		for _, t := range f.Towns[:min(n, len(f.Towns))] {
			if t.Own(state) {
				out = append(out, town{t.Name, state, townURL(state, t.Name), t.N})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].N > out[j].N || out[i].N == out[j].N && out[i].URL < out[j].URL })
	states, names, some := map[string]int{}, map[string]bool{}, out[:0]
	for _, t := range out {
		if states[t.State] < 2 && !names[t.Name] && len(some) < n {
			states[t.State]++
			names[t.Name] = true
			some = append(some, t)
		}
	}
	return some
}

type town struct {
	Name, State, URL string
	N                int
}

// area is the state around a point, judged by the closest big town.
type area struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	N    int    `json:"n"`
}

func (s *Server) areaOf(ctx context.Context, lat, lng float64) *area {
	best, state := 150.0, ""
	for _, c := range cities {
		if km := guide.Km(lat, lng, c.Lat, c.Lng); km < best {
			best, state = km, c.State
		}
	}
	count, err := s.guide.Count(ctx)
	if err != nil || count[state] == 0 {
		return nil
	}
	return &area{place(state), stateURL(state), count[state]}
}

// firstPlaces are the destinations on the home page until the directory has
// its own, by number of hotels.
var firstPlaces = []town{
	{Name: "Lagos", State: "Lagos", URL: "/hotels/Lagos"},
	{Name: "Abuja", State: "FCT", URL: "/hotels/FCT/Abuja"},
	{Name: "Warri", State: "Delta", URL: "/hotels/Delta/Warri"},
	{Name: "Lekki", State: "Lagos", URL: "/hotels/Lagos/Lekki"},
}

// scenes are our own drawings of the kinds of place Nigeria has (T86). They
// stand for a part of the country and never for a hotel.
var scenes = func() map[string]string {
	m := map[string]string{"Lagos": "lagos", "FCT": "abuja"}
	for scene, list := range map[string][]string{
		"river": {"Delta", "Rivers", "Bayelsa", "Cross River", "Akwa Ibom", "Anambra", "Kogi"},
		"hills": {"Oyo", "Ogun", "Osun", "Ondo", "Ekiti", "Edo", "Enugu", "Ebonyi", "Abia", "Imo", "Plateau", "Benue", "Nasarawa", "Kwara"},
		"gate":  {"Kano", "Kaduna", "Katsina", "Sokoto", "Kebbi", "Zamfara", "Jigawa", "Bauchi", "Gombe", "Borno", "Yobe", "Adamawa", "Taraba", "Niger"},
	} {
		for _, s := range list {
			m[s] = scene
		}
	}
	return m
}()

func sceneOf(state, town string) string {
	switch town {
	case "Lekki", "Ajah", "Victoria Island", "Eket", "Badagry":
		return "beach"
	}
	if s := scenes[state]; s != "" {
		return s
	}
	return "hills"
}

// stateName is a state in full: "Lagos State".
func stateName(s string) string {
	if s == "FCT" {
		return "Federal Capital Territory"
	}
	return s + " State"
}

func scene(state, town string) string { return asset("images/place-" + sceneOf(state, town) + ".svg") }

// tiles picks n destinations from the biggest, each from another part of the
// country where it can.
func tiles(all []town, n int) []town {
	var out, rest []town
	used := map[string]bool{}
	for _, t := range all {
		if s := sceneOf(t.State, t.Name); !used[s] && len(out) < n {
			used[s] = true
			out = append(out, t)
		} else {
			rest = append(rest, t)
		}
	}
	out = append(out, rest[:min(len(rest), n-len(out))]...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].N > out[j].N })
	return out
}
