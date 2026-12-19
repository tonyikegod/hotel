package guide

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strings"
)

// Landmarks near a hotel, and hotels that are on the map already (T90). Both
// come from the map file on the server: no outside service is asked.

// MapPlace is a named point of the map.
type MapPlace struct {
	Name, Kind string
	Lat, Lng   float64
}

var stays = map[string]bool{"hotel": true, "guest_house": true, "motel": true, "hostel": true, "apartment": true, "resort": true, "chalet": true}

// Landmarks are the kinds of place people give directions by.
var Landmarks = map[string]string{"aerodrome": "Airport", "university": "University", "college": "College", "hospital": "Hospital", "stadium": "Stadium", "marketplace": "Market", "mall": "Shopping mall",
	"bus_station": "Motor park", "station": "Railway station", "townhall": "Town hall", "museum": "Museum", "attraction": "Attraction", "park": "Park", "zoo": "Zoo", "beach": "Beach", "golf_course": "Golf course",
	"embassy": "Embassy", "courthouse": "Court", "theatre": "Theatre", "cinema": "Cinema"}

// Wanted says whether we keep a place of the map.
func (p MapPlace) Wanted() bool {
	return Key(p.Name) != "" && (stays[p.Kind] || Landmarks[p.Kind] != "") && InNigeria(p.Lat, p.Lng)
}

// MapRead is which map file the places are from.
func (g *Store) MapRead(ctx context.Context) (version string, places int, at string) {
	g.DB.QueryRowContext(ctx, `SELECT version,places,at FROM map_read`).Scan(&version, &places, &at)
	return
}

// KeepPlaces replaces what we knew of the map, all at once.
func (g *Store) KeepPlaces(ctx context.Context, version string, list []MapPlace) error {
	return g.tx(ctx, true, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM map_places`); err != nil {
			return err
		}
		add, err := tx.Prepare(`INSERT INTO map_places(name,name_key,kind,hotel,lat_e6,lng_e6) VALUES(?,?,?,?,?,?)`)
		if err != nil {
			return err
		}
		defer add.Close()
		seen := map[string]bool{}
		n := 0
		for _, p := range list {
			k := fmt.Sprintf("%s|%s|%.4f|%.4f", Key(p.Name), p.Kind, p.Lat, p.Lng) // the same place on the edge of two squares
			if !p.Wanted() || seen[k] {
				continue
			}
			seen[k] = true
			if _, err := add.Exec(clean(p.Name, 120), Key(p.Name), p.Kind, stays[p.Kind], int64(math.Round(p.Lat*1e6)), int64(math.Round(p.Lng*1e6))); err != nil {
				return err
			}
			n++
		}
		if _, err := tx.Exec(`INSERT INTO map_read(one,version,places,at) VALUES(1,?,?,?) ON CONFLICT(one) DO UPDATE SET version=excluded.version,places=excluded.places,at=excluded.at`, version, n, g.ts()); err != nil {
			return err
		}
		return g.log(tx, "system", "map_read", 0, fmt.Sprintf("%d hotels and landmarks", n))
	})
}

// Landmark is a known place near a point. Metres are in a straight line; the
// road is longer.
type Landmark struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Metres int    `json:"metres"`
}

// Far is the distance as a guest reads it.
func (l Landmark) Far() string {
	if l.Metres < 1000 {
		return fmt.Sprintf("%d m", max(10, (l.Metres+5)/10*10))
	}
	return fmt.Sprintf("%.1f km", float64(l.Metres)/1000)
}

// LandmarksNear is up to six landmarks within 5 km, nearest first, at most two of a kind.
func (g *Store) LandmarksNear(ctx context.Context, lat, lng float64) ([]Landmark, error) {
	out := []Landmark{}
	for _, km := range []float64{1, 5} { // most towns have enough within 1 km
		out = out[:0]
		dy := km / 111
		dx := dy / math.Cos(lat*math.Pi/180)
		rows, err := g.DB.QueryContext(ctx, `SELECT name,kind,lat_e6,lng_e6 FROM map_places WHERE hotel=0 AND lat_e6 BETWEEN ? AND ? AND lng_e6 BETWEEN ? AND ?`, int64((lat-dy)*1e6), int64((lat+dy)*1e6), int64((lng-dx)*1e6), int64((lng+dx)*1e6))
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var l Landmark
			var a, b int64
			if err := rows.Scan(&l.Name, &l.Kind, &a, &b); err != nil {
				rows.Close()
				return nil, err
			}
			if d := Km(lat, lng, float64(a)/1e6, float64(b)/1e6); d <= km {
				l.Metres = int(math.Round(d * 1000))
				out = append(out, l)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		sortBy(out, func(a, b Landmark) bool { return a.Metres < b.Metres || a.Metres == b.Metres && a.Name < b.Name })
		kinds, names, kept := map[string]int{}, map[string]bool{}, out[:0]
		for _, l := range out {
			if kinds[l.Kind] < 2 && !names[Key(l.Name)] && len(kept) < 6 {
				kinds[l.Kind]++
				names[Key(l.Name)] = true
				l.Kind = Landmarks[l.Kind]
				kept = append(kept, l)
			}
		}
		if out = kept; len(out) >= 3 {
			break
		}
	}
	return out, nil
}

// NearPins gives the landmarks of each position proposed for a hotel, so a
// person can compare them with the address before approving one.
func (g *Store) NearPins(ctx context.Context, hotel int64) ([]Row, error) {
	list, err := g.rows(ctx, `SELECT id,lat_e6,lng_e6 FROM pins WHERE hotel_id=? AND status!='rejected' ORDER BY id LIMIT 20`, hotel)
	if err != nil {
		return nil, err
	}
	for _, x := range list {
		if x["near"], err = g.LandmarksNear(ctx, float64(x["lat_e6"].(int64))/1e6, float64(x["lng_e6"].(int64))/1e6); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// inPlace says whether a point can be in the state and town of a record, going
// by the towns we know.
func inPlace(state, city string, lat, lng float64) bool {
	best, in := math.Inf(1), ""
	for _, p := range Places {
		d := Km(lat, lng, p.Lat, p.Lng)
		if d < best {
			best, in = d, p.State
		}
		if p.State == state && Key(p.City) == Key(city) && d > 30 {
			return false
		}
	}
	return in == state && CheckPin(state, lat, lng) == ""
}

// PinsFromMap proposes a position for each hotel without one whose name is on
// the map exactly once in its state. Nothing is approved: a person looks at each.
func (g *Store) PinsFromMap(ctx context.Context, who string) (n int, err error) {
	spots, err := g.rows(ctx, `SELECT name,lat_e6,lng_e6 FROM map_places WHERE hotel=1`)
	if err != nil {
		return 0, err
	}
	if len(spots) == 0 {
		return 0, problem("the map has not been read yet")
	}
	at := map[string][]Row{}
	for _, s := range spots {
		if k := loose(s["name"].(string)); len(k) >= 5 {
			at[k] = append(at[k], s)
		}
	}
	hotels, err := g.rows(ctx, `SELECT id,name,state,city FROM hotels WHERE lifecycle!='archived' AND state!='' ORDER BY id`)
	if err != nil {
		return 0, err
	}
	same := map[string]int{} // two records of one name in a state: which one is it?
	for _, h := range hotels {
		same[loose(h["name"].(string))+"|"+h["state"].(string)]++
	}
	pinned := map[int64]bool{}
	have, err := g.rows(ctx, `SELECT DISTINCT hotel_id FROM pins WHERE status='approved' OR source='OpenStreetMap' UNION SELECT id FROM hotels WHERE lat_e6 IS NOT NULL`)
	if err != nil {
		return 0, err
	}
	for _, x := range have {
		pinned[x["hotel_id"].(int64)] = true
	}
	err = g.tx(ctx, false, func(tx *sql.Tx) error {
		for _, h := range hotels {
			id, name, state, city := h["id"].(int64), h["name"].(string), h["state"].(string), h["city"].(string)
			k := loose(name)
			if pinned[id] || len(at[k]) == 0 || same[k+"|"+state] != 1 {
				continue
			}
			var fit []Row
			for _, s := range at[k] {
				if inPlace(state, city, float64(s["lat_e6"].(int64))/1e6, float64(s["lng_e6"].(int64))/1e6) {
					fit = append(fit, s)
				}
			}
			if len(fit) != 1 {
				continue
			}
			if err := g.addPin(tx, id, state, float64(fit[0]["lat_e6"].(int64))/1e6, float64(fit[0]["lng_e6"].(int64))/1e6, "OpenStreetMap", "The map has “"+strings.TrimSpace(fit[0]["name"].(string))+"” here. Compare the street before you approve", "unknown"); err != nil {
				return err
			}
			n++
		}
		return g.log(tx, who, "pins_from_map", 0, fmt.Sprintf("%d positions proposed, none approved", n))
	})
	return n, err
}
