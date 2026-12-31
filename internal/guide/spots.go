package guide

import (
	"context"
	"math"
	"slices"
	"sort"
)

// Every public hotel with a checked position, in memory by squares of the
// earth (T232). "Near me" and the map then look only at the squares they
// need, and read from the database just the few hotels they show. It holds a
// number and a position for each: about 24 bytes a hotel.

const (
	spotCell  = 20_000      // of a square: 0.02 degrees, about 2.2 km
	spotShift = 180_000_000 // so that no square has a negative number
)

type spotAt struct {
	id       int64
	lat, lng int32
	street   bool // right to the street, not the building
}

type spotIndex struct {
	list  []spotAt            // by square, then by hotel
	cells map[uint64][2]int32 // a square's part of list
}

func cellOf(lat, lng int64) (a, b uint64) {
	return uint64((lat + spotShift) / spotCell), uint64((lng + spotShift) / spotCell)
}

// spots is the index as the directory is now.
func (g *Store) spots(ctx context.Context) (*spotIndex, error) {
	return keep(ctx, g, "spots", func(ctx context.Context) (*spotIndex, error) {
		rows, err := g.DB.QueryContext(ctx, `SELECT id,lat_e6,lng_e6,pin_precision!='building' OR pin_stale=1 FROM hotels WHERE `+live+` AND lat_e6 IS NOT NULL AND lng_e6 IS NOT NULL`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		x := &spotIndex{cells: map[uint64][2]int32{}}
		for rows.Next() {
			var s spotAt
			var lat, lng int64
			if err := rows.Scan(&s.id, &lat, &lng, &s.street); err != nil {
				return nil, err
			}
			if lat < -90e6 || lat > 90e6 || lng < -180e6 || lng > 180e6 {
				continue
			}
			s.lat, s.lng = int32(lat), int32(lng)
			x.list = append(x.list, s)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		key := func(s spotAt) uint64 { a, b := cellOf(int64(s.lat), int64(s.lng)); return a<<32 | b }
		sort.Slice(x.list, func(i, j int) bool {
			if a, b := key(x.list[i]), key(x.list[j]); a != b {
				return a < b
			}
			return x.list[i].id < x.list[j].id
		})
		for i := 0; i < len(x.list); {
			k, from := key(x.list[i]), i
			for i < len(x.list) && key(x.list[i]) == k {
				i++
			}
			x.cells[k] = [2]int32{int32(from), int32(i)}
		}
		return x, nil
	})
}

// each gives every hotel inside a box, which is in millionths of a degree.
func (x *spotIndex) each(south, north, west, east int64, use func(spotAt)) {
	south, north = max(south, -90e6), min(north, 90e6)
	west, east = max(west, -180e6), min(east, 180e6)
	if south > north || west > east {
		return
	}
	in := func(list []spotAt) {
		for _, s := range list {
			if a, b := int64(s.lat), int64(s.lng); a >= south && a <= north && b >= west && b <= east {
				use(s)
			}
		}
	}
	a0, b0 := cellOf(south, west)
	a1, b1 := cellOf(north, east)
	if (a1-a0+1)*(b1-b0+1) > uint64(len(x.cells)) { // more squares than there are: go through them all
		in(x.list)
		return
	}
	for a := a0; a <= a1; a++ {
		for b := b0; b <= b1; b++ {
			if at, ok := x.cells[a<<32|b]; ok {
				in(x.list[at[0]:at[1]])
			}
		}
	}
}

// Spots is every public hotel within km of a point, closest first.
func (g *Store) Spots(ctx context.Context, lat, lng, km float64) ([]Measured, error) {
	x, err := g.spots(ctx)
	if err != nil {
		return nil, err
	}
	up := km / 111.2
	side := up / math.Max(.2, math.Cos(lat*math.Pi/180))
	out := []Measured{}
	x.each(int64((lat-up)*1e6), int64((lat+up)*1e6), int64((lng-side)*1e6), int64((lng+side)*1e6), func(s spotAt) {
		if d := Km(lat, lng, float64(s.lat)/1e6, float64(s.lng)/1e6); d <= km {
			out = append(out, Measured{s.id, d})
		}
	})
	slices.SortFunc(out, func(a, b Measured) int {
		switch {
		case a.Km < b.Km:
			return -1
		case a.Km > b.Km:
			return 1
		}
		return int(a.ID - b.ID)
	})
	return out, nil
}

// Pin is one mark of the map: a hotel, or how many are there.
type Pin struct {
	N       int     `json:"n"`
	Lat     float64 `json:"lat"`
	Lng     float64 `json:"lng"`
	ID      int64   `json:"id,omitempty"`
	Name    string  `json:"name,omitempty"`
	Address string  `json:"address,omitempty"`
	Phone   string  `json:"phone,omitempty"`
	URL     string  `json:"url,omitempty"`
	Roughly bool    `json:"roughly,omitempty"` // the position is right to the street, not the building
}

const mostPins = 300

// Pins is what a map view shows: at most 300 marks whatever the zoom.
func (g *Store) Pins(ctx context.Context, west, south, east, north float64, zoom int) ([]Pin, error) {
	if !(west < east && south < north) || zoom < 1 || zoom > 20 {
		return nil, problem("that isn't a map view")
	}
	// About a thumb's width on screen, and the same squares for every view of
	// one zoom, so that groups stay as they are while the map is moved.
	cell := int64(90e6 / math.Pow(2, float64(zoom)))
	if zoom >= 16 {
		cell = 1
	}
	if wide := int64(math.Max(east-west, north-south) * 1e6 / 14); cell > 1 && cell < wide {
		cell = wide
	}
	x, err := g.spots(ctx)
	if err != nil {
		return nil, err
	}
	type group struct {
		n        int
		lat, lng int64
		one      spotAt
	}
	at := map[[2]int64]int{}
	var list []group
	x.each(int64(south*1e6), int64(north*1e6), int64(west*1e6), int64(east*1e6), func(s spotAt) {
		k := [2]int64{int64(s.lat) / cell, int64(s.lng) / cell}
		i, ok := at[k]
		if !ok {
			i = len(list)
			at[k] = i
			list = append(list, group{one: s})
		}
		p := &list[i]
		p.n, p.lat, p.lng = p.n+1, p.lat+int64(s.lat), p.lng+int64(s.lng)
	})
	slices.SortFunc(list, func(a, b group) int { // the same marks for the same view, every time
		if a.n != b.n {
			return b.n - a.n
		}
		return int(a.one.id - b.one.id)
	})
	list = list[:min(len(list), mostPins)]
	var ones []Measured
	for _, p := range list {
		if p.n == 1 {
			ones = append(ones, Measured{ID: p.one.id})
		}
	}
	cards, err := g.CardsAt(ctx, ones) // read as public now: one taken down since has no mark
	if err != nil {
		return nil, err
	}
	known := make(map[int64]*Card, len(cards))
	for i := range cards {
		known[cards[i].ID] = &cards[i]
	}
	out := make([]Pin, 0, len(list))
	for _, p := range list {
		if p.n > 1 {
			out = append(out, Pin{N: p.n, Lat: math.Round(float64(p.lat)/float64(p.n)) / 1e6, Lng: math.Round(float64(p.lng)/float64(p.n)) / 1e6})
			continue
		}
		if c := known[p.one.id]; c != nil {
			out = append(out, Pin{N: 1, Lat: c.Lat, Lng: c.Lng, ID: c.ID, Name: c.Name, Address: c.Address, Phone: c.Phone, URL: c.URL, Roughly: p.one.street})
		}
	}
	return out, nil
}
