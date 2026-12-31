package guide

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"sort"
	"strings"
)

// Hotels near a point (T109). Only approved positions are ever measured. A
// hotel without one is found by its address instead, and no distance is given.

// Rings are how far "near me" looks, in km: one after the other, until there
// are enough hotels. What is in one ring is closer than all that is outside it.
var Rings = []float64{1, 3, 5, 10, 25, 50, 100, 400, 2500}

// Measured is a public hotel with an approved position, and how far it is in a
// straight line.
type Measured struct {
	ID int64
	Km float64
}

// Spots is every public hotel within km of a point, closest first. It reads
// only the index on positions, so a busy city costs little.
func (g *Store) Spots(ctx context.Context, lat, lng, km float64) ([]Measured, error) {
	up := km / 111.2
	side := up / math.Max(.2, math.Cos(lat*math.Pi/180))
	rows, err := g.DB.QueryContext(ctx, `SELECT id,lat_e6,lng_e6 FROM hotels WHERE `+live+` AND lat_e6 IS NOT NULL AND lat_e6 BETWEEN ? AND ? AND lng_e6 BETWEEN ? AND ?`,
		int64((lat-up)*1e6), int64((lat+up)*1e6), int64((lng-side)*1e6), int64((lng+side)*1e6))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Measured{}
	for rows.Next() {
		var s Measured
		var a, b int64
		if err := rows.Scan(&s.ID, &a, &b); err != nil {
			return nil, err
		}
		if s.Km = Km(lat, lng, float64(a)/1e6, float64(b)/1e6); s.Km <= km {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Km < out[j].Km || out[i].Km == out[j].Km && out[i].ID < out[j].ID })
	return out, rows.Err()
}

// CardsAt is the card of each spot, in the same order, with its exact distance.
func (g *Store) CardsAt(ctx context.Context, spots []Measured) ([]Card, error) {
	out := make([]Card, 0, len(spots))
	if len(spots) == 0 {
		return out, nil
	}
	stmt, err := g.DB.PrepareContext(ctx, `SELECT `+cardCols+` FROM hotels WHERE id=? AND lat_e6 IS NOT NULL AND `+live)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	for _, s := range spots {
		c, err := scanCard(stmt.QueryRowContext(ctx, s.ID))
		if err == sql.ErrNoRows { // taken off the list a moment ago
			continue
		}
		if err != nil {
			return nil, err
		}
		c.Km = s.Km
		out = append(out, c)
	}
	return out, nil
}

// Near is the published hotels closest to a point, in a straight line.
func (g *Store) Near(ctx context.Context, lat, lng float64, limit int) ([]Card, error) {
	limit = clampLimit(limit)
	for _, km := range Rings {
		spots, err := g.Spots(ctx, lat, lng, km)
		if err != nil {
			return nil, err
		}
		if len(spots) < limit && km != Rings[len(Rings)-1] {
			continue
		}
		out, err := g.CardsAt(ctx, spots[:min(limit, len(spots))])
		for i := range out {
			out[i].Km = math.Round(out[i].Km*10) / 10
		}
		return out, err
	}
	return nil, nil
}

// At is a public hotel's approved position, exact to the building. Nothing
// else may be routed to: a street's middle is not the hotel's gate.
func (g *Store) At(ctx context.Context, id int64) (lat, lng float64, err error) {
	var a, b int64
	err = g.DB.QueryRowContext(ctx, `SELECT lat_e6,lng_e6 FROM hotels WHERE id=? AND lat_e6 IS NOT NULL AND lng_e6 IS NOT NULL AND pin_precision='building' AND pin_stale=0 AND `+live, id).Scan(&a, &b)
	if err == sql.ErrNoRows {
		err = ErrNotFound
	}
	return float64(a) / 1e6, float64(b) / 1e6, err
}

// Around is the hotels whose address names the neighbourhood or town a point
// is in, and whose position nobody has checked. Nobody can say how far they are.
type Around struct {
	Name, State string
	Words       string // what to search for to see them all
	Total       int
	Hotels      []Card
}

// areaKinds are the map's kinds of place people name in an address, and how
// far from its middle we still call it "here", in km.
var areaKinds = map[string]float64{"neighbourhood": 3, "village": 5, "town": 12, "city": 25}

// anywhere are neighbourhood names that many towns have.
var anywhere = map[string]bool{"gra": true, "g r a": true, "new gra": true, "old gra": true, "new layout": true, "government reserved area": true, "housing estate": true, "low cost": true, "barracks": true, "new town": true, "old town": true, "sabon gari": true, "market": true, "estate": true}

// Around looks for the closest named neighbourhood with hotels, then the town.
func (g *Store) Around(ctx context.Context, lat, lng float64, state string, limit int) (*Around, error) {
	if state == "" {
		return nil, nil
	}
	type area struct {
		name, key string
		small     bool
		km        float64
	}
	var list []area
	up := 25 / 111.2
	side := up / math.Max(.2, math.Cos(lat*math.Pi/180))
	rows, err := g.DB.QueryContext(ctx, `SELECT name,name_key,kind,lat_e6,lng_e6 FROM map_places WHERE hotel=2 AND lat_e6 BETWEEN ? AND ? AND lng_e6 BETWEEN ? AND ?`,
		int64((lat-up)*1e6), int64((lat+up)*1e6), int64((lng-side)*1e6), int64((lng+side)*1e6))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var x area
		var kind string
		var a, b int64
		if err := rows.Scan(&x.name, &x.key, &kind, &a, &b); err != nil {
			return nil, err
		}
		if x.km = Km(lat, lng, float64(a)/1e6, float64(b)/1e6); x.km <= areaKinds[kind] {
			x.small = kind == "neighbourhood"
			list = append(list, x)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, p := range Places {
		if km := Km(lat, lng, p.Lat, p.Lng); km <= 25 && p.State == state {
			list = append(list, area{p.City, Key(p.City), false, km})
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].small != list[j].small {
			return list[i].small
		}
		return list[i].km < list[j].km
	})
	town := ""
	for _, x := range list {
		if !x.small {
			town = x.key
			break
		}
	}
	small := 0
	for _, x := range list {
		if x.small {
			if small++; small > 5 || len(x.key) < 3 {
				continue
			}
		}
		tries := []string{x.key}
		if x.small && town != "" && town != x.key {
			if tries = []string{x.key + " " + town}; !anywhere[x.key] { // "GRA" is in most towns: only with the town's name
				tries = append(tries, x.key)
			}
		} else if anywhere[x.key] {
			continue
		}
		for i, words := range tries {
			match := `"` + x.key + `"`
			if len(tries) > 0 && words != x.key {
				match += ` AND "` + town + `"`
			}
			const where = ` FROM hotels WHERE ` + live + ` AND state=? AND lat_e6 IS NULL AND id IN (SELECT rowid FROM hotels_words WHERE hotels_words MATCH ?)`
			out := Around{Name: x.name, State: state, Words: words}
			if err := g.DB.QueryRowContext(ctx, `SELECT count(*)`+where, state, match).Scan(&out.Total); err != nil {
				return nil, err
			}
			if out.Total == 0 || out.Total < 3 && (x.small || i+1 < len(tries)) { // too few to help: look wider
				continue
			}
			rows, err := g.DB.QueryContext(ctx, `SELECT `+cardCols+where+` ORDER BY thin,name_key,id LIMIT ?`, state, match, clampLimit(limit))
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			for rows.Next() {
				c, err := scanCard(rows)
				if err != nil {
					return nil, err
				}
				out.Hotels = append(out.Hotels, c)
			}
			return &out, rows.Err()
		}
	}
	return nil, nil
}

// ---- what we know of positions, for the console ----

// Positions counts how many hotels can be measured, in all and by state. A
// "candidate" has a proposed position nobody approved; "address" has a street
// address and no position at all; "eligible" is public and measured.
func (g *Store) Positions(ctx context.Context) (map[string]any, error) {
	const sums = `count(*) records,coalesce(sum(lat_e6 IS NOT NULL),0) verified,
	 coalesce(sum(lat_e6 IS NULL AND cand),0) candidate,coalesce(sum(lat_e6 IS NULL AND strong),0) strong,
	 coalesce(sum(lat_e6 IS NULL AND NOT cand AND address_ok=1),0) address,
	 coalesce(sum(lat_e6 IS NULL AND NOT cand AND address_ok!=1),0) neither,
	 coalesce(sum(published AND lat_e6 IS NOT NULL),0) eligible,coalesce(sum(published),0) public
	 FROM (SELECT state,lat_e6,address_ok,` + live + ` published,
	  id IN (SELECT hotel_id FROM pins WHERE status='candidate') cand,
	  id IN (SELECT hotel_id FROM pins WHERE status='candidate' AND street_ok=1 AND warning='') strong
	  FROM hotels WHERE lifecycle!='archived')`
	all, err := g.rows(ctx, `SELECT `+sums)
	if err != nil {
		return nil, err
	}
	states, err := g.rows(ctx, `SELECT CASE state WHEN '' THEN 'Not known' ELSE state END state,`+sums+` GROUP BY 1 ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	return map[string]any{"all": all[0], "states": states}, nil
}

const ready = ` FROM pins p JOIN hotels h ON h.id=p.hotel_id WHERE p.status='candidate' AND p.street_ok=1 AND p.warning='' AND h.lat_e6 IS NULL AND h.address_ok=1 AND h.lifecycle!='archived'`

// PinsReady is the proposed positions where the hotel's name and its street
// both agree with the map: the quickest for a person to check.
func (g *Store) PinsReady(ctx context.Context, state string, page, size int) (map[string]any, error) {
	if size < 1 || size > 50 {
		size = 20
	}
	var total int
	if err := g.DB.QueryRowContext(ctx, `SELECT count(*)`+ready+` AND (?1='' OR h.state=?1)`, state).Scan(&total); err != nil {
		return nil, err
	}
	page = min(max(page, 1), lastPage(int64(total), size))
	list, err := g.rows(ctx, `SELECT p.id,p.hotel_id,p.lat_e6,p.lng_e6,p.evidence,h.name,h.address,h.city,h.state,`+versionSQL+ready+` AND (?1='' OR h.state=?1) ORDER BY h.state,h.name_key,p.id LIMIT ?2 OFFSET ?3`, state, size, (page-1)*size)
	return map[string]any{"rows": shortVersions(list), "total": total, "page": page, "size": size}, err
}

// ApprovePins approves the positions a person ticked in that list. Any other
// position has to be approved on the hotel's own record.
func (g *Store) ApprovePins(ctx context.Context, who string, list []PinChoice) (n int, err error) {
	if len(list) == 0 || len(list) > 50 {
		return 0, problem("tick between 1 and 50 positions")
	}
	hotels := map[int64]bool{}
	for _, c := range list {
		var hotel int64
		if err := g.DB.QueryRowContext(ctx, `SELECT p.hotel_id`+ready+` AND p.id=?`, c.ID).Scan(&hotel); err != nil {
			return n, problem("one of these is no longer waiting. Look at the list again")
		}
		if hotels[hotel] {
			return 0, problem("two of these are for the same hotel. Choose only one")
		}
		hotels[hotel] = true
	}
	for _, c := range list {
		// The road is certain and the building is not, so it is kept as "street".
		c.Exact = "street"
		if err := g.DecideSeen(ctx, who, c, true, "Looked at by a person in the list"); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// ---- does an address name this road? ----

var roadWords = map[string]string{"rd": "road", "st": "street", "str": "street", "ave": "avenue", "av": "avenue", "cres": "crescent", "cresc": "crescent", "cl": "close", "dr": "drive", "ln": "lane", "blvd": "boulevard", "exp": "expressway", "expy": "expressway", "expwy": "expressway", "hwy": "highway", "dft": "drift"}
var roadKinds = map[string]bool{"road": true, "street": true, "avenue": true, "crescent": true, "close": true, "drive": true, "lane": true, "boulevard": true, "expressway": true, "highway": true, "way": true, "bypass": true, "link": true, "drift": true}

// roadKey writes a road or an address one way: "Airport Rd." is "airport road".
func roadKey(s string) string {
	w := strings.Fields(Key(s))
	for i := range w {
		if i > 0 && roadWords[w[i]] != "" {
			w[i] = roadWords[w[i]]
		}
	}
	return strings.Join(w, " ")
}

// streetIn is the first of the roads that an address names in full. A name
// that says nothing ("Street", "1st Avenue", "Main Road") doesn't count.
func streetIn(address string, streets []string) string {
	where := " " + roadKey(address) + " "
	for _, s := range streets {
		k := roadKey(s)
		w := strings.Fields(k)
		own := 0
		for _, x := range w {
			if !roadKinds[x] && len(x) > 3 && x != "main" && x[0] > '9' {
				own++
			}
		}
		if own == 0 || len(w) < 2 || !roadKinds[w[len(w)-1]] {
			continue
		}
		if strings.Contains(where, " "+k+" ") {
			return s
		}
	}
	return ""
}

func proposal(name, street string) string {
	if street == "" {
		return "The map has “" + strings.TrimSpace(name) + "” here. Compare the street before you approve"
	}
	return fmt.Sprintf("The map has “%s” here, within 300 m of %s, which is in the address", strings.TrimSpace(name), street)
}
