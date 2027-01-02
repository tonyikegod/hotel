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

// CardsAt is the card of each spot, in the same order, with its exact distance.
func (g *Store) CardsAt(ctx context.Context, spots []Measured) ([]Card, error) {
	return g.guestCards(ctx, spots, true)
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
	named, err := g.namedAreas(ctx)
	if err != nil {
		return nil, err
	}
	up := 25 / 111.2
	side := up / math.Max(.2, math.Cos(lat*math.Pi/180))
	for i := sort.Search(len(named), func(i int) bool { return named[i].lat >= lat-up }); i < len(named) && named[i].lat <= lat+up; i++ {
		p := named[i]
		if math.Abs(p.lng-lng) > side {
			continue
		}
		if km := Km(lat, lng, p.lat, p.lng); km <= areaKinds[p.kind] {
			list = append(list, area{p.name, p.key, p.kind == "neighbourhood", km})
		}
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
			out, err := g.addressed(ctx, state, match, 0, clampLimit(limit))
			if err != nil {
				return nil, err
			}
			if out.Total == 0 || out.Total < 3 && (x.small || i+1 < len(tries)) { // too few to help: look wider
				continue
			}
			out.Name, out.State, out.Words = x.name, state, words
			return &out, nil
		}
	}
	return nil, nil
}

// AroundTown is the conservative fallback when the map only has centre pins.
// It selects a geographically unambiguous town before checking hotel stock;
// the result is an approximate search suggestion, never a boundary claim.
func (g *Store) AroundTown(ctx context.Context, lat, lng float64, state string, accuracy float64, has, limit int) (*Around, error) {
	if state == "" || accuracy <= 0 || accuracy > 12000 || math.IsNaN(accuracy) || math.IsInf(accuracy, 0) {
		return nil, nil
	}
	type candidate struct {
		name, key, state string
		km               float64
	}
	var first, second candidate
	first.km, second.km = math.Inf(1), math.Inf(1)
	for _, p := range Places {
		next := candidate{p.City, Key(p.City), p.State, Km(lat, lng, p.Lat, p.Lng)}
		if next.key == first.key && next.state == first.state {
			continue
		}
		if next.km < first.km {
			second, first = first, next
		} else if next.km < second.km {
			second = next
		}
	}
	// A different candidate could be nearer within the reported uncertainty.
	// The conservative 25 km limit is not a town boundary.
	if first.state != state || first.km+accuracy/1000 > 25 || second.km-first.km <= 2*accuracy/1000 || len(first.key) < 3 {
		return nil, nil
	}
	out, err := g.addressed(ctx, first.state, "\""+first.key+"\"", has, clampLimit(limit))
	if err != nil || out.Total == 0 {
		return nil, err
	}
	out.Name, out.State, out.Words = first.name, first.state, first.key
	return &out, nil
}

// AroundMapped searches only the locality identified by polygon containment.
// A lack of matching hotels is not evidence for a different locality.
func (g *Store) AroundMapped(ctx context.Context, name, town, state string, has, limit int) (*Around, error) {
	key, townKey := Key(name), Key(town)
	if state == "" || len(key) < 3 || (anywhere[key] && (townKey == "" || townKey == key)) {
		return nil, nil
	}
	match, words := `"`+key+`"`, key
	if anywhere[key] {
		match += ` AND "` + townKey + `"`
		words += " " + townKey
	}
	requiredTown := ""
	if anywhere[key] {
		requiredTown = townKey
	}
	out, err := g.addressedMapped(ctx, state, match, key, requiredTown, has, clampLimit(limit))
	if err != nil || out.Total == 0 {
		return nil, err
	}
	out.Name, out.State, out.Words = name, state, words
	return &out, nil
}

// A hotel name containing a neighbourhood is not address evidence. Use
// FTS only as a candidate generator, then confirm the phrase in the city
// or address fields. Keep the exact count and rank complete cards first.
func (g *Store) addressedMapped(ctx context.Context, state, match, locality, town string, has, limit int) (Around, error) {
	return keep(ctx, g, fmt.Sprintf("mapped|%s|%s|%s|%d|%d", state, locality, town, has, limit), func(ctx context.Context) (Around, error) {
		var out Around
		query := `SELECT ` + cardCols + ` FROM hotels WHERE ` + live + ` AND state=? AND lat_e6 IS NULL AND lng_e6 IS NULL AND facilities&?=?
			AND id IN (SELECT rowid FROM hotels_words WHERE hotels_words MATCH ?) ORDER BY thin,name_key,id`
		rows, err := g.DB.QueryContext(ctx, query, state, has, has, match)
		if err != nil {
			return out, err
		}
		defer rows.Close()
		for rows.Next() {
			c, err := scanCard(rows)
			if err != nil {
				return out, err
			}
			city, address := " "+Key(c.City)+" ", " "+Key(c.Address)+" "
			has := func(k string) bool {
				return strings.Contains(city, " "+k+" ") || strings.Contains(address, " "+k+" ")
			}
			if !has(locality) || town != "" && !has(town) {
				continue
			}
			out.Total++
			if len(out.Hotels) < limit {
				out.Hotels = append(out.Hotels, c)
			}
		}
		return out, rows.Err()
	})
}

// namedArea is a town or neighbourhood of our map.
type namedArea struct {
	name, key, kind string
	lat, lng        float64
}

// namedAreas are all of them, from south to north.
func (g *Store) namedAreas(ctx context.Context) ([]namedArea, error) {
	return keep(ctx, g, "named areas", func(ctx context.Context) ([]namedArea, error) {
		rows, err := g.DB.QueryContext(ctx, `SELECT name,name_key,kind,lat_e6,lng_e6 FROM map_places WHERE hotel=2 ORDER BY lat_e6,lng_e6,name_key`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []namedArea
		for rows.Next() {
			var x namedArea
			var a, b int64
			if err := rows.Scan(&x.name, &x.key, &x.kind, &a, &b); err != nil {
				return nil, err
			}
			x.lat, x.lng = float64(a)/1e6, float64(b)/1e6
			out = append(out, x)
		}
		return out, rows.Err()
	})
}

// addressed is the public hotels without a position whose record has some
// words. What is kept is named by the words, never by where anybody is.
func (g *Store) addressed(ctx context.Context, state, match string, has, limit int) (Around, error) {
	return keep(ctx, g, fmt.Sprintf("addressed|%s|%s|%d|%d", state, match, has, limit), func(ctx context.Context) (Around, error) {
		var out Around
		const where = ` FROM hotels WHERE ` + live + ` AND state=? AND facilities&?=? AND lat_e6 IS NULL AND id IN (SELECT rowid FROM hotels_words WHERE hotels_words MATCH ?)`
		if err := g.DB.QueryRowContext(ctx, `SELECT count(*)`+where, state, has, has, match).Scan(&out.Total); err != nil || out.Total == 0 {
			return out, err
		}
		rows, err := g.DB.QueryContext(ctx, `SELECT `+cardCols+where+` ORDER BY thin,name_key,id LIMIT ?`, state, has, has, match, limit)
		if err != nil {
			return out, err
		}
		defer rows.Close()
		for rows.Next() {
			c, err := scanCard(rows)
			if err != nil {
				return out, err
			}
			out.Hotels = append(out.Hotels, c)
		}
		return out, rows.Err()
	})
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
	return keep(ctx, g, "positions", func(ctx context.Context) (map[string]any, error) {
		states, err := g.rows(ctx, `SELECT CASE state WHEN '' THEN 'Not known' ELSE state END state,`+sums+` GROUP BY 1 ORDER BY 1`)
		if err != nil {
			return nil, err
		}
		return map[string]any{"all": sumRows(states, "records", "verified", "candidate", "strong", "address", "neither", "eligible", "public"), "states": states}, nil
	})
}

// sumRows adds up some columns of a list of states.
func sumRows(list []Row, columns ...string) Row {
	all := Row{}
	for _, k := range columns {
		var n int64
		for _, r := range list {
			n += r[k].(int64)
		}
		all[k] = n
	}
	return all
}

const ready = ` FROM pins p JOIN hotels h ON h.id=p.hotel_id WHERE p.status='candidate' AND p.street_ok=1 AND p.warning='' AND h.lat_e6 IS NULL AND h.address_ok=1 AND h.lifecycle!='archived'`

// PinsReady is the proposed positions where the hotel's name and its street
// both agree with the map: the quickest for a person to check.
func (g *Store) PinsReady(ctx context.Context, state string, page, size int) (map[string]any, error) {
	if size < 1 || size > 50 {
		size = 20
	}
	page = max(page, 1)
	return keep(ctx, g, fmt.Sprintf("ready|%q|%d|%d", state, page, size), func(ctx context.Context) (map[string]any, error) {
		return g.pinsReady(ctx, state, page, size)
	})
}

func (g *Store) pinsReady(ctx context.Context, state string, page, size int) (map[string]any, error) {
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
