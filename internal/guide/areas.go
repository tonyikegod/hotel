package guide

import (
	"context"
	"math"
	"sort"
	"strings"

	"hms/internal/geoindex"
)

// The areas of the public map (T142): every hotel is counted, also the many
// whose place nobody has checked. Those are never given a pin of their own.
// They are a number on their state, or closer in on their town or part of
// town, and the page says that is what the number means.

// AreaName is one town or part of town behind a number on the map.
type AreaName struct {
	State string `json:"state"`
	Name  string `json:"name,omitempty"` // "" for a whole state
	N     int    `json:"n"`
}

// AreaMark is a number on the map.
type AreaMark struct {
	N     int        `json:"n"`
	Lat   float64    `json:"lat"`
	Lng   float64    `json:"lng"`
	Whole bool       `json:"whole,omitempty"` // a state with all its hotels
	Areas []AreaName `json:"areas"`           // the biggest first, at most eight
	More  int        `json:"more,omitempty"`  // how many areas are left out of Areas
}

// AreaView is what a map view shows besides the pins.
type AreaView struct {
	Marks    []AreaMark `json:"marks"`
	Unplaced int        `json:"unplaced,omitempty"` // hotels of the state asked for whose town the map doesn't have
}

// StatesTo is the closest zoom at which whole states are shown.
const StatesTo = 7

type areaSpot struct {
	lat, lng float64
	ok       bool
}

// Areas counts the hotels of a map view. Up to StatesTo each state is one
// number with all its hotels. Closer in, each town has a number with those
// that have no pin. x may be nil: then only the towns we know are placed.
func (g *Store) Areas(ctx context.Context, x *geoindex.Index, state string, west, south, east, north float64, zoom int) (AreaView, error) {
	out := AreaView{Marks: []AreaMark{}}
	if !(west < east && south < north) || zoom < 1 || zoom > 20 {
		return out, problem("that isn't a map view")
	}
	facts, err := g.Facts(ctx)
	if err != nil {
		return out, err
	}
	in := func(s areaSpot) bool {
		return s.ok && s.lat >= south && s.lat <= north && s.lng >= west && s.lng <= east
	}
	type spot struct {
		areaSpot
		AreaName
	}
	var list []spot
	for _, st := range States {
		f, ok := facts[st]
		if !ok || f.N == 0 {
			continue
		}
		var la, lo float64
		placed, left := 0, f.N-f.Pins
		for _, t := range f.Towns {
			at, err := g.townSpot(ctx, x, st, t.Name)
			if err != nil {
				return out, err
			}
			if !at.ok {
				continue
			}
			la, lo, placed = la+at.lat*float64(t.N), lo+at.lng*float64(t.N), placed+t.N
			n := t.N - t.Pins
			left -= n
			if zoom > StatesTo && n > 0 && in(at) {
				list = append(list, spot{at, AreaName{st, t.Name, n}})
			}
		}
		if st == state {
			out.Unplaced = max(left, 0)
		}
		if zoom > StatesTo {
			continue
		}
		var at areaSpot
		if placed > 0 { // where most of its hotels are
			at = areaSpot{la / float64(placed), lo / float64(placed), true}
		} else {
			for _, p := range Places {
				if p.State == st {
					at = areaSpot{p.Lat, p.Lng, true}
					break
				}
			}
		}
		if in(at) {
			out.Marks = append(out.Marks, AreaMark{N: f.N, Lat: at.lat, Lng: at.lng, Whole: true, Areas: []AreaName{{State: st, N: f.N}}})
		}
	}
	if zoom <= StatesTo {
		return out, nil
	}
	// Numbers that would lie on each other become one.
	cell := 45 / math.Pow(2, float64(zoom))
	if wide := math.Max(east-west, north-south) / 14; cell < wide && zoom < 16 {
		cell = wide
	}
	at := map[[2]int]int{}
	names := map[int][]AreaName{}
	for _, s := range list {
		k := [2]int{int(math.Floor(s.lat / cell)), int(math.Floor(s.lng / cell))}
		i, ok := at[k]
		if !ok {
			i = len(out.Marks)
			at[k] = i
			out.Marks = append(out.Marks, AreaMark{})
		}
		m := &out.Marks[i]
		n, more := float64(m.N), float64(s.N)
		m.Lat, m.Lng, m.N = (m.Lat*n+s.lat*more)/(n+more), (m.Lng*n+s.lng*more)/(n+more), m.N+s.N
		names[i] = append(names[i], s.AreaName)
	}
	for i := range out.Marks {
		a := names[i]
		sort.Slice(a, func(j, k int) bool { return a[j].N > a[k].N || a[j].N == a[k].N && a[j].Name < a[k].Name })
		m := &out.Marks[i]
		if len(a) > 8 {
			a, m.More = a[:8], len(a)-8
		}
		m.Areas = a
	}
	sort.SliceStable(out.Marks, func(i, j int) bool { return out.Marks[i].N > out.Marks[j].N })
	return out, nil
}

// TownSpot is where a town or part of town is on the map, to open the map
// there. It is the middle of the place, never the place of a hotel.
func (g *Store) TownSpot(ctx context.Context, x *geoindex.Index, state, town string) (lat, lng float64, ok bool) {
	at, err := g.townSpot(ctx, x, state, town)
	return at.lat, at.lng, err == nil && at.ok
}

// townSpot finds a town on our map once and remembers it until the map index
// changes.
func (g *Store) townSpot(ctx context.Context, x *geoindex.Index, state, town string) (areaSpot, error) {
	label := ""
	if x != nil {
		label = x.Label()
	}
	key := state + "|" + strings.ToLower(town)
	g.areaMu.Lock()
	defer g.areaMu.Unlock()
	if g.areaAt == nil || g.areaMap != label {
		g.areaAt, g.areaMap = map[string]areaSpot{}, label
	}
	if at, ok := g.areaAt[key]; ok {
		return at, nil
	}
	at, err := findTown(ctx, x, state, town)
	if err == nil {
		g.areaAt[key] = at
	}
	return at, err
}

func findTown(ctx context.Context, x *geoindex.Index, state, town string) (areaSpot, error) {
	name := geoindex.NameKey(town)
	for _, p := range Places {
		if p.State == state && (geoindex.NameKey(p.City) == name || State(town) == state && State(p.City) == state) {
			return areaSpot{p.Lat, p.Lng, true}, nil
		}
	}
	if x == nil || State(town) != "" { // "Lagos" as the town of a hotel in Ogun says nothing
		return areaSpot{}, nil
	}
	box, ok := scope(state, town)
	if !ok {
		return areaSpot{}, nil
	}
	// By the name it has now only: Suleja was once called Abuja.
	all, err := x.Keyed(ctx, []string{"area", "town"}, name, box, 400)
	if err != nil {
		return areaSpot{}, err
	}
	var here, towns []geoindex.Feature
	for _, f := range all {
		if CheckPin(state, f.Lat, f.Lng) != "" {
			continue
		}
		if inPlace(state, town, f.Lat, f.Lng) {
			here = append(here, f)
		}
		if f.Kind == "town" {
			towns = append(towns, f)
		}
	}
	if len(here) == 0 { // near a border: the only real town of the name around
		here = towns
	}
	if gs := clusters(here, 1); len(gs) == 1 {
		f := gs[0].nearest()
		return areaSpot{f.Lat, f.Lng, true}, nil
	}
	return areaSpot{}, nil
}
