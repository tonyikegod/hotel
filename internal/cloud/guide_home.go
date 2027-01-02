package cloud

import (
	"cmp"
	"context"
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
		if top := destinations(facts, 4); len(top) == 4 {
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
	if asked.Get("lat") == "" {
		s.nearSpot(ctx, d, q.Get("q"), f, &p)
	}
	if need := f.Has | p.Plan.Has; need != 0 && (p.Total == 0 || p.Close) && len(p.Plan.Words) > 0 {
		// Right place, but none there says it has the pool: say so, and show
		// neither hotels without it nor hotels somewhere else.
		loose := f
		loose.Has = 0
		if x, err := s.guide.Numbered(ctx, loose, 1, 1); err == nil && x.Total > 0 && !x.Close && x.Plan.Has == 0 {
			p = guide.Listing{Plan: p.Plan, Unsaid: x.Total}
		}
	}
	var on *guide.Ground
	if d["Total"] == 0 && d["SpotNear"] == nil && asked.Get("lat") == "" && p.Unsaid == 0 {
		if on = s.ground(ctx, q.Get("q"), p); on != nil {
			s.sayGround(ctx, d, r.URL.Path, asked, f, on, &p)
			if x, ok := d["GroundMore"].(string); ok {
				more = x
			}
		}
	}
	if on == nil && d["Total"] == 0 && d["Spot"] == nil && asked.Get("lat") == "" && p.Unsaid == 0 && p.Plan.Vague == "" && (p.Close || p.Total == 0) && guide.BesidePlace(q.Get("q"), p.Plan) {
		// Nobody knows this place. Hotels that only share the word "junction"
		// with it are no answer; those of the town said with it are.
		town := s.townHotels(ctx, p.Plan, f.Has)
		town.Plan, d["Lost"] = p.Plan, true
		if p = town; p.Total > 0 {
			d["LostTown"] = townSaid(cmp.Or(p.Plan.Town, stateSaid(p.Plan.State)), p.Plan.State)
		}
	}
	s.findMap(ctx, d, f, p)
	d["GuideList"], d["GuideMore"], d["GuideNext"], d["GuideCalls"] = p.Hotels, more, p.Total > pageHotels, anyPhone(p.Hotels)
	if p.Total > 0 && !p.Close && d["SpotNear"] == nil { // some of them are shown above
		d["GuideCount"] = hotelsN(p.Total)
	}
	if on == nil && d["Meant"] == nil && d["Total"] == 0 || p.Meant != "" { // the hotels that take bookings may have been found by another spelling
		d["Meant"] = p.Meant
	}
	d["Close"] = p.Close
	if on == nil && s.sayAirports(ctx, d, asked, r.URL.Path, p.Plan) {
		d["GuideList"], d["GuideCount"], d["Close"] = nil, nil, false // hotels with "airport" somewhere in their address answer nothing
	}
	s.sayPlan(d, r.URL.Path, asked, p)
}

// townHotels is the hotels of the town or state a question names, without its
// other words.
func (s *Server) townHotels(ctx context.Context, x guide.Plan, has int) guide.Listing {
	if x.State == "" {
		return guide.Listing{}
	}
	l, err := s.guide.Numbered(ctx, guide.Find{State: x.State, City: x.Town, Has: has | x.Has, Limit: pageHotels}, 1, pageHotels)
	if err != nil || l.Close {
		return guide.Listing{}
	}
	return l
}

// nearSpot puts the hotels closest to a landmark somebody named first, with
// how far each is. Only positions a person checked are measured (T224).
func (s *Server) nearSpot(ctx context.Context, d map[string]any, typed string, f guide.Find, p *guide.Listing) {
	at, ok := s.guide.SpotAsked(ctx, clip(typed, 100), p.Plan)
	if !ok {
		return
	}
	f.Has |= p.Plan.Has
	list, n, err := s.guide.NearSpot(ctx, at, f, pageHotels)
	if err != nil {
		s.log.Error("guide near a landmark", "err", err)
		return
	}
	d["Spot"] = at
	if n == 0 {
		// "near Warri Airport": hotels that only share the word "airport" with
		// it, in another state, are no help. Those of the town said are.
		if x := p.Plan; p.Close && x.State != "" {
			if town := s.townHotels(ctx, x, f.Has); town.Total > 0 {
				p.Hotels, p.Total, p.Close, p.Unsaid = town.Hotels, town.Total, false, 0
				p.Plan.Words = nil
				d["SpotTown"] = townSaid(cmp.Or(x.Town, stateSaid(x.State)), x.State)
			}
		}
		return
	}
	d["SpotNear"], d["SpotCount"] = list, hotelsN(n)
	if p.Close { // only some of the words: the measured ones are the answer
		p.Hotels, p.Total, p.Close = nil, 0, false
		return
	}
	shown := map[int64]bool{}
	for _, c := range list {
		shown[c.ID] = true
	}
	rest := []guide.Card{}
	for _, c := range p.Hotels {
		if !shown[c.ID] {
			rest = append(rest, c)
		}
	}
	p.Hotels = rest
}

// findMap offers the directory's map on the search page when a place was asked
// for, or nothing at all. The map shows every hotel there, and says so when
// the list is shorter.
func (s *Server) findMap(ctx context.Context, d map[string]any, f guide.Find, p guide.Listing) {
	state, town := f.State, f.City
	if state == "" {
		state, town = p.Plan.State, p.Plan.Town
	}
	if d["Total"] != 0 || p.Total == 0 || len(p.Choices) > 0 || state == "" && f.Q != "" {
		return // hotels that take bookings have a map of their own
	}
	if state == "" {
		d["CenterLat"], d["CenterLng"], d["MapZoom"] = nil, nil, 6
	}
	for _, c := range cities {
		if c.State == state && (d["CenterLat"] == nil || c.City == town) {
			d["CenterLat"], d["CenterLng"] = c.Lat, c.Lng
		}
	}
	if town != "" {
		x, _ := s.locateMap()
		if lat, lng, ok := s.guide.TownSpot(ctx, x, state, town); ok {
			d["CenterLat"], d["CenterLng"], d["MapZoom"] = lat, lng, 13
		}
	}
	if at, ok := d["Spot"].(guide.Known); ok {
		d["CenterLat"], d["CenterLng"], d["MapZoom"] = at.Lat, at.Lng, 13
	}
	d["GMap"], d["MapState"], d["MapAll"] = true, state, len(p.Plan.Words) > 0 || f.Has|p.Plan.Has != 0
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

// destinations are the places on the home page. Lagos and Abuja come first,
// as whole places: most people look for them, and as their hotels are spread
// over many areas neither would ever show by the size of one town (T224).
func destinations(facts map[string]guide.Facts, n int) []town {
	var out, rest []town
	for _, st := range []string{"Lagos", "FCT"} {
		if f := facts[st]; f.N >= guide.TownPage && landmarkOf(st) != nil {
			out = append(out, town{map[string]string{"Lagos": "Lagos", "FCT": "Abuja"}[st], st, "/directory/" + url.PathEscape(st), f.N})
		}
	}
	for _, t := range popular(facts, 24) {
		if len(out) == 0 || t.State != out[0].State && t.State != out[len(out)-1].State {
			rest = append(rest, t)
		}
	}
	return append(out, tiles(rest, n-len(out))...)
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
