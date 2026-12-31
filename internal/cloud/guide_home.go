package cloud

import (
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
	// "Open now" and "verified" are only known for hotels that joined. So are
	// prices, but hotels here can be called and asked: the page says so.
	d["NoPrices"] = asked.Get("min") != "" || asked.Get("max") != ""
	if asked.Get("rating") != "" || asked.Get("km") != "" || asked.Get("open") != "" || asked.Get("free") != "" || asked.Get("cancel") != "" || asked.Get("pay") != "" || asked.Get("verified") != "" || asked.Get("page") != "" {
		return
	}
	if q.Has("lat") && q.Get("centre") == "" && q.Get("q") == "" && q.Get("state") == "" && q.Get("city") == "" {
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
	var has string
	f.Has, has = guide.Wanted(q["has"])
	if st := guide.State(f.Q); st != "" && f.State == "" { // "Lagos", "Abuja"
		f.State, f.Q = st, ""
	}
	p, err := s.guide.Numbered(ctx, f, 1, pageHotels)
	if err == nil && len(p.Hotels) == 0 && f.City != "" && f.Q == "" && f.State != "" {
		d["BroaderState"] = place(f.State)
		f.City = "" // the sources often name an area, not the city: show the state
		p, err = s.guide.Numbered(ctx, f, 1, pageHotels)
	}
	if err != nil {
		s.log.Error("guide search", "err", err)
		d["GuideFailed"] = r.URL.RequestURI() // not the same as "no hotels"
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
	if has != "" {
		v.Set("has", has)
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
	if p.Total > 0 && !p.Close {
		d["GuideCount"] = hotelsN(p.Total)
	}
	if d["Meant"] == nil && d["Total"] == 0 || p.Meant != "" { // the hotels that take bookings may have been found by another spelling
		d["Meant"] = p.Meant
	}
	d["Close"] = p.Close
	s.sayPlan(d, r.URL.Path, asked, p)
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

// firstPlaces are the destinations on the home page until the directory has
// its own, by number of hotels.
var firstPlaces = []town{
	{Name: "Lagos", State: "Lagos", URL: "/hotels/Lagos"},
	{Name: "Abuja", State: "FCT", URL: "/hotels/FCT/Abuja"},
	{Name: "Warri", State: "Delta", URL: "/hotels/Delta/Warri"},
	{Name: "Ibadan", State: "Oyo", URL: "/hotels/Oyo/Ibadan"},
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

// scene is a tile's picture: the state's landmark, or our drawing (T161).
func scene(state, town string) string {
	if l := landmarkOf(state); l != nil {
		return asset("images/land-" + l.Pic + ".webp")
	}
	return asset("images/place-" + sceneOf(state, town) + ".svg")
}

// tiles picks n destinations from the biggest, no two with the same picture
// where it can, and places with a real photo before those with a drawing.
func tiles(all []town, n int) []town {
	var out, drawn, rest []town
	used := map[string]bool{}
	for _, t := range all {
		switch pic := scene(t.State, t.Name); {
		case used[pic]:
			rest = append(rest, t)
		case landmarkOf(t.State) == nil:
			used[pic] = true
			drawn = append(drawn, t)
		default:
			used[pic] = true
			out = append(out, t)
		}
	}
	out = append(out, append(drawn, rest...)...)
	out = out[:min(len(out), n)]
	sort.SliceStable(out, func(i, j int) bool { return out[i].N > out[j].N })
	return out
}
