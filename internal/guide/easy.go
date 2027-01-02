package guide

import (
	"context"
	"math"
	"slices"
	"strings"
)

// Help for somebody who types the way people talk (T224): the big town they
// probably meant, and hotels near a place they know.

// Maybe is a much bigger town one slip away from a word that hardly finds
// anything: "Ikaja" is written in one address in Kogi, and Ikeja has 200
// hotels. It is only offered. What was typed is still what is shown.
const (
	maybeHotels = 10 // a town must have so many…
	maybeTimes  = 8  // …and so many times what was found
	maybeFew    = 5  // and more than this found is an answer
)

func (f *finder) maybe(fd Find, p Plan, found int) (out PlaceChoice, ok bool) {
	w := p.either
	if len(p.Words) > 0 {
		if p.Said != "" {
			return out, false
		}
		w = append(append([]string{}, p.Words...), p.Kinds...)
	}
	k := strings.Join(w, " ")
	if found > maybeFew || len(k) < 5 || len(w) > 3 || fd.State != "" || fd.City != "" || p.Meant != "" || p.Clash != "" || f.states[k] > 0 {
		return out, false
	}
	slips := 1
	if len(k) > 7 {
		slips = 2
	}
	best := slips + 1
	try := func(x, state, town string, n int) {
		if x == k || x[0] != k[0] || n < maybeHotels || n < maybeTimes*found || len(x)-len(k) > slips || len(k)-len(x) > slips {
			return
		}
		if d := slip(k, x, slips); d > 0 && (d < best || d == best && (n > out.N || n == out.N && x < out.Name)) {
			best, out = d, PlaceChoice{Name: town, State: state, Town: town, N: n}
		}
	}
	for x, towns := range f.byTown {
		t := f.towns[towns[0]] // the biggest of that name
		try(x, States[t.state-1], t.name, t.n)
	}
	for x, s := range f.states {
		n := 0
		if len(x) >= len(k)-slips && len(x) <= len(k)+slips {
			for i := range f.list {
				if f.list[i].state == s {
					n++
				}
			}
		}
		try(x, States[s-1], "", n)
	}
	return out, best <= slips
}

// Known is a place on our own map that somebody asked to be near.
type Known struct {
	Name     string
	Lat, Lng float64
	Middle   bool // of a town or a part of one
}

// besideWords come before a place people give directions by.
var besideWords = words2("near around beside opposite behind by close nearest closest")

// plainKinds are words of many landmarks' names: alone they name none.
var plainKinds = words2("airport university college hospital stadium market mall shopping park station railway bus motor hall museum zoo beach golf course embassy court theatre cinema centre center plaza general teaching federal state national international polytechnic school road street estate")

// SpotAsked is the landmark a question asks to be near: "near lagos airport",
// "hotels close to Ikeja City Mall". It answers only when our map has one such
// place, or one that is plainly the airport of the town. Otherwise it says no,
// and never picks one of several.
func (g *Store) SpotAsked(ctx context.Context, q string, p Plan) (Known, bool) {
	w := plain(q)
	at := -1
	for i, x := range w {
		if besideWords[x] {
			at = i
		}
	}
	airport := strings.Contains(" "+strings.Join(w, " ")+" ", " airport ")
	if at < 0 || p.Near {
		return Known{}, false
	}
	var words []string
	real := false
	for _, x := range w[at+1:] {
		if quiet[x] || x == "close" || len(x) < 2 {
			continue
		}
		words = append(words, x)
		real = real || !plainKinds[x]
	}
	if len(words) == 0 || !real {
		return Known{}, false
	}
	placed := map[string]bool{}
	for _, x := range p.either {
		placed[x] = true
	}
	like := "" // the longest word that isn't the town, so few rows are read
	for _, x := range words {
		if !placed[x] && len(x) > len(like) {
			like = x
		}
	}
	if like == "" { // "near Ikeja": a town, not a landmark
		return Known{}, false
	}
	list, err := g.rows(ctx, `SELECT name,name_key k,kind,hotel,lat_e6,lng_e6 FROM map_places WHERE hotel IN (0,3) AND CASE WHEN ?1 THEN kind='aerodrome' ELSE instr(name_key,?2)>0 END LIMIT 2000`, airport, like)
	if err != nil {
		return Known{}, false
	}
	var found, whole, stop []Known // whole has every word in its own name
	said := strings.TrimSuffix(" "+strings.Join(slices.DeleteFunc(slices.Clone(words), func(x string) bool { return placed[x] }), " "), " bus stop") + " "
	for _, x := range list {
		k := " " + strings.Join(plain(x["k"].(string)), " ") + " "
		s := Known{Name: x["name"].(string), Lat: float64(x["lat_e6"].(int64)) / 1e6, Lng: float64(x["lng_e6"].(int64)) / 1e6}
		if p.State != "" && nearestState(s.Lat, s.Lng) != p.State {
			continue
		}
		if x["hotel"].(int64) == 3 { // hundreds of stops have a town or a street in their name: only its own name will do
			if strings.TrimSuffix(strings.TrimSuffix(k, " "), " bus stop")+" " == said {
				stop = append(stop, s)
			}
			continue
		}
		all, own := true, true
		for _, y := range words { // the town may be said without being in the name
			in := strings.Contains(k, " "+y+" ")
			own, all = own && in, all && (in || placed[y])
		}
		if airport {
			all = x["kind"] == "aerodrome" && strings.Contains(k, " airport ") && all
		}
		if all {
			found = append(found, s)
			if own {
				whole = append(whole, s)
			}
		}
	}
	if len(whole) > 0 {
		found = whole
	}
	if airport && len(found) > 1 { // a town's big airport before its small ones
		var big []Known
		for _, s := range found {
			if strings.Contains(Key(s.Name), "international") {
				big = append(big, s)
			}
		}
		if len(big) > 0 {
			found = big
		}
	}
	if len(found) == 0 {
		found = stop
	}
	if len(found) == 0 {
		return Known{}, false
	}
	for _, s := range found[1:] { // two gates of one place are one place
		if Km(found[0].Lat, found[0].Lng, s.Lat, s.Lng) > 2 {
			return Known{}, false
		}
	}
	return found[0], true
}

func nearestState(lat, lng float64) string {
	best, in := math.Inf(1), ""
	for _, p := range Places {
		if d := Km(lat, lng, p.Lat, p.Lng); d < best {
			best, in = d, p.State
		}
	}
	return in
}

// spotKm is how far "near" a landmark reaches.
const spotKm = 10

// NearSpot is the hotels within 10 km of a landmark whose place on the map a
// person has checked, the closest first, and how many there are.
func (g *Store) NearSpot(ctx context.Context, s Known, fd Find, limit int) ([]Card, int, error) {
	return g.nearWithin(ctx, s.Lat, s.Lng, spotKm, fd.Has, limit)
}

// NearWithin returns only published, pinned properties in the chosen radius,
// with all requested facilities. It never expands the radius.
func (g *Store) NearWithin(ctx context.Context, lat, lng, km float64, has, limit int) ([]Card, error) {
	cards, _, err := g.nearWithin(ctx, lat, lng, km, has, clampLimit(limit))
	return cards, err
}

func (g *Store) nearWithin(ctx context.Context, lat, lng, km float64, has, limit int) ([]Card, int, error) {
	spots, err := g.SpotsWith(ctx, lat, lng, km, has)
	if err != nil {
		return nil, 0, err
	}
	list, err := g.CardsAt(ctx, spots[:min(limit, len(spots))])
	for i := range list {
		list[i].Km = math.Round(list[i].Km*10) / 10
	}
	return list, len(spots), err
}

// SpotsWith is Spots with every facility asked for. What nobody told us about
// a hotel isn't taken for a yes.
func (g *Store) SpotsWith(ctx context.Context, lat, lng, km float64, has int) ([]Measured, error) {
	spots, err := g.Spots(ctx, lat, lng, km)
	if err != nil || has == 0 || len(spots) == 0 {
		return spots, err
	}
	all, err := g.facilities(ctx)
	if err != nil {
		return nil, err
	}
	kept := spots[:0]
	for _, x := range spots {
		if int(all[x.ID])&has == has {
			kept = append(kept, x)
		}
	}
	return kept, nil
}

// facilities is what each measured hotel is said to have, by its number.
func (g *Store) facilities(ctx context.Context) (map[int64]uint16, error) {
	return keep(ctx, g, "spot facilities", func(ctx context.Context) (map[int64]uint16, error) {
		rows, err := g.DB.QueryContext(ctx, `SELECT id,facilities FROM hotels WHERE `+live+` AND lat_e6 IS NOT NULL AND facilities!=0`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		m := map[int64]uint16{}
		for rows.Next() {
			var id int64
			var has uint16
			if err := rows.Scan(&id, &has); err != nil {
				return nil, err
			}
			m[id] = has
		}
		return m, rows.Err()
	})
}
