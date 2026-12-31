package guide

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

// Finding a landmark or a part of town on our own map by its name (T232), so
// a guest can ask for hotels close to an airport, a university or a market.
// Nothing outside this server is asked.

// FoundPlace is one of them. Its number is good until the map file is read
// again.
type FoundPlace struct {
	ID    int64   `json:"id"`
	Name  string  `json:"name"`
	Kind  string  `json:"kind"`  // "Airport", "Neighbourhood"
	Where string  `json:"where"` // the closest big town: "near Ikeja, Lagos"
	Lat   float64 `json:"lat"`
	Lng   float64 `json:"lng"`
	state string
	rank  int
}

// areaSaid are the map's kinds of place that aren't landmarks.
var areaSaid = map[string]string{"neighbourhood": "Neighbourhood", "village": "Village", "town": "Town", "city": "City"}

// placeRank puts what people travel to before what is only a name.
var placeRank = map[string]int{"aerodrome": 0, "city": 1, "town": 1, "university": 1, "college": 2, "hospital": 2, "stadium": 2, "mall": 2, "bus_station": 2, "station": 2, "marketplace": 2, "beach": 2, "neighbourhood": 3, "embassy": 3, "courthouse": 3, "village": 4}

const mostPlaces = 8

// FindPlace is the places whose name has every word typed, or a beginning of
// it. Those of the state being looked at come first.
func (g *Store) FindPlace(ctx context.Context, q, state string) ([]FoundPlace, error) {
	words := strings.Fields(Key(clean(q, 60)))
	if len(words) == 0 || len(words) > 6 || len(words) == 1 && len(words[0]) < 2 {
		return []FoundPlace{}, nil
	}
	return keep(ctx, g, "place|"+strings.Join(words, " ")+"|"+State(state), func(ctx context.Context) ([]FoundPlace, error) {
		plain := make([][]string, len(words))
		for i, w := range words {
			plain[i] = []string{w}
		}
		out, err := g.placesWith(ctx, plain, state)
		if err != nil || len(out) > 0 {
			return out, err
		}
		near, err := g.placeWords(ctx, words) // "Muhammed", and the map writes "Mohammed"
		if err != nil || near == nil {
			return out, err
		}
		return g.placesWith(ctx, near, state)
	})
}

// placeWords is, for each word typed, itself and the words of the map one or
// two slips away, the most used first. Nothing when there are no others.
func (g *Store) placeWords(ctx context.Context, words []string) ([][]string, error) {
	known, err := keep(ctx, g, "place words", func(ctx context.Context) (map[string]int, error) {
		rows, err := g.DB.QueryContext(ctx, `SELECT name_key FROM map_places WHERE hotel IN (0,2)`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		m := map[string]int{}
		for rows.Next() {
			var k string
			if err := rows.Scan(&k); err != nil {
				return nil, err
			}
			for _, w := range strings.Fields(k) {
				m[w]++
			}
		}
		return m, rows.Err()
	})
	if err != nil {
		return nil, err
	}
	out, more := make([][]string, len(words)), false
	for i, w := range words {
		out[i] = []string{w}
		if len(w) < 5 {
			continue
		}
		slips := 1
		if len(w) > 7 {
			slips = 2
		}
		found := map[string]int{}
		for k, n := range known {
			if i == len(words)-1 && len(k) > len(w)+slips {
				k = k[:len(w)] // still being typed: the beginning of a longer word
			}
			if k != w && k[0] == w[0] && len(k) <= len(w)+slips && len(k)+slips >= len(w) && slip(w, k, slips) <= slips {
				found[k] += n
			}
		}
		var like []string
		for k := range found {
			like = append(like, k)
		}
		sort.Slice(like, func(a, b int) bool {
			return found[like[a]] > found[like[b]] || found[like[a]] == found[like[b]] && like[a] < like[b]
		})
		like = like[:min(len(like), 8)]
		out[i], more = append(out[i], like...), more || len(like) > 0
	}
	if !more {
		return nil, nil
	}
	return out, nil
}

// placesWith is the places whose name has, for each word, one of its spellings.
func (g *Store) placesWith(ctx context.Context, words [][]string, state string) ([]FoundPlace, error) {
	where, args := "", []any{}
	typed := ""
	for _, ways := range words {
		one := make([]string, len(ways))
		for i, w := range ways {
			one[i], args = `instr(' '||name_key,' '||?)>0`, append(args, w)
		}
		where += ` AND (` + strings.Join(one, ` OR `) + `)`
		typed = strings.TrimSpace(typed + " " + ways[0])
	}
	rows, err := g.DB.QueryContext(ctx, `SELECT rowid,name_key,kind,lat_e6,lng_e6 FROM map_places WHERE hotel IN (0,2)`+where+` LIMIT 2000`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []FoundPlace
	for rows.Next() {
		var p FoundPlace
		var key, kind string
		var a, b int64
		if err := rows.Scan(&p.ID, &key, &kind, &a, &b); err != nil {
			return nil, err
		}
		if plainKinds[key] { // the map has hundreds called just "Market"
			continue
		}
		p.Lat, p.Lng, p.Name = float64(a)/1e6, float64(b)/1e6, key
		if p.Kind = Landmarks[kind]; p.Kind == "" {
			p.Kind = areaSaid[kind]
		}
		if r, ok := placeRank[kind]; ok {
			p.rank = r
		} else {
			p.rank = 5
		}
		switch {
		case key == typed:
		case strings.HasPrefix(key, typed+" "):
			p.rank++
		default:
			p.rank += 2
		}
		best := 80.0 // km
		for _, c := range Places {
			if km := Km(p.Lat, p.Lng, c.Lat, c.Lng); km < best {
				best, p.state = km, c.State
				in := c.State
				if in == "FCT" {
					in = "Abuja"
				}
				p.Where = "near " + c.City
				if c.City != in {
					p.Where += ", " + in
				}
			}
		}
		if p.state == "" { // far from every town we know, or over the border
			p.rank += 50
		}
		if s := State(state); s != "" && p.state != s {
			p.rank += 100
		}
		list = append(list, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.rank != b.rank {
			return a.rank < b.rank
		}
		if len(a.Name) != len(b.Name) {
			return len(a.Name) < len(b.Name)
		}
		return a.Name < b.Name || a.Name == b.Name && a.ID < b.ID
	})
	out := []FoundPlace{}
next:
	for _, p := range list {
		if len(out) == mostPlaces {
			break
		}
		for _, o := range out { // one place drawn as several shapes
			if o.Name == p.Name && Km(o.Lat, o.Lng, p.Lat, p.Lng) < 1.5 {
				continue next
			}
		}
		out = append(out, p)
	}
	rows.Close()
	for i := range out {
		if err := g.DB.QueryRowContext(ctx, `SELECT name FROM map_places WHERE rowid=?`, out[i].ID).Scan(&out[i].Name); err != nil {
			return nil, fmt.Errorf("a place's name: %w", err)
		}
	}
	return out, nil
}

// PlaceAt is where one of them is.
func (g *Store) PlaceAt(ctx context.Context, id int64) (name string, lat, lng float64, err error) {
	var a, b int64
	err = g.DB.QueryRowContext(ctx, `SELECT name,lat_e6,lng_e6 FROM map_places WHERE rowid=? AND hotel IN (0,2)`, id).Scan(&name, &a, &b)
	if err == sql.ErrNoRows {
		err = ErrNotFound
	}
	return name, float64(a) / 1e6, float64(b) / 1e6, err
}
