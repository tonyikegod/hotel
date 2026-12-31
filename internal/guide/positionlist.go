package guide

// Every hotel of the directory with what we know of its place and where that
// came from (T220), and the checked positions somebody should look at
// again. Both only read.

import (
	"context"
	"database/sql"
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
)

// PinDoubt is a public hotel whose checked position has something against it.
type PinDoubt struct {
	Hotel int64  `json:"hotel_id"`
	Name  string `json:"name"`
	Where string `json:"where"`
	Why   string `json:"why"`
	Kind  string `json:"kind"` // address, spot, place, disputed, reported, rough
}

const (
	middleSpot = 12.0 // metres from the point our map gives an area: that is no hotel's gate
	sharedSpot = 3    // so many records at one very same point: a source's idea of a town
)

// tooRound is a position given to three decimals or fewer, about 100 metres.
func tooRound(lat, lng int64) bool { return lat%1000 == 0 && lng%1000 == 0 }

// metres to a point in ten-thousandths of a degree.
func metres(lat, lng int64, k [2]int64) float64 {
	return Km(float64(lat)/1e6, float64(lng)/1e6, float64(k[0])/1e4, float64(k[1])/1e4) * 1000
}

// notBuilding says why a position can't be a building, or "": it is rounded,
// it is the point our map gives a town or part of one, or a source gave the
// very same point to several hotels.
func notBuilding(tx *sql.Tx, hotel, lat, lng int64) string {
	if tooRound(lat, lng) {
		return "this position is rounded to about 100 metres, so it can't be the building"
	}
	var name string
	tx.QueryRow(`SELECT name FROM map_places WHERE hotel=2 AND lat_e6 BETWEEN ?1-100 AND ?1+100 AND lng_e6 BETWEEN ?2-100 AND ?2+100 LIMIT 1`, lat, lng).Scan(&name)
	if name != "" {
		return "this is the middle of " + name + " on our map, not a building"
	}
	var others int
	tx.QueryRow(`SELECT count(DISTINCT hotel_id) FROM pins WHERE lat_e6=? AND lng_e6=? AND hotel_id!=? AND status!='rejected'`, lat, lng, hotel).Scan(&others)
	if others >= sharedSpot-1 {
		return fmt.Sprintf("%d other hotels were given the very same position, so it can't be this one's building", others)
	}
	return ""
}

const sameSpot = 15.0 // metres: two hotels closer than this share a building or a mistake

// PinDoubts finds what speaks against checked positions: the address changed
// since, two hotels at one spot, a place that doesn't fit the state, a second
// person who disagrees, a guest who says it is wrong, or "the building" at a
// rounded point or the middle of an area. It changes nothing.
func (g *Store) PinDoubts(ctx context.Context) ([]PinDoubt, error) {
	return keep(ctx, g, "doubts", g.pinDoubts)
}

func (g *Store) pinDoubts(ctx context.Context) ([]PinDoubt, error) {
	// The few with a dispute or a report are found once, not asked for again
	// for each position.
	few, err := g.rows(ctx, `SELECT p.hotel_id id,1 disputed FROM pins p JOIN pin_checks c ON c.pin_id=p.id AND c.created_at>=p.decided_at WHERE p.status='approved'
	  GROUP BY p.id HAVING sum(c.verdict='dispute')>0 AND sum(c.verdict='dispute')>=sum(c.verdict='agree')
	 UNION ALL SELECT DISTINCT hotel_id,0 FROM reports WHERE status='open' AND why='place'`)
	if err != nil {
		return nil, err
	}
	isDisputed, isReported := map[int64]bool{}, map[int64]bool{}
	for _, r := range few {
		if r["disputed"] == int64(1) {
			isDisputed[r["id"].(int64)] = true
		} else {
			isReported[r["id"].(int64)] = true
		}
	}
	areas, err := g.namedAreas(ctx)
	if err != nil {
		return nil, err
	}
	middle := map[[2]int64]string{} // by squares of about 11 m
	for _, a := range areas {
		middle[[2]int64{int64(math.Round(a.lat * 1e4)), int64(math.Round(a.lng * 1e4))}] = a.name
	}
	rows, err := g.DB.QueryContext(ctx, `SELECT id,name,address,city,state,lat_e6,lng_e6,pin_stale,pin_precision='building' FROM hotels WHERE `+live+` AND lat_e6 IS NOT NULL ORDER BY lat_e6,lng_e6,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type spot struct {
		id          int64
		name, where string
		lat, lng    float64
		beside      *spot // another hotel at the same spot
		all         int   // how many others are there
	}
	var out []PinDoubt
	var beside []*spot // those with another, each once however many there are
	var close []*spot  // those within reach of this one, by latitude
	for rows.Next() {
		s := &spot{}
		var address, city, state string
		var lat, lng int64
		var stale, building bool
		if err := rows.Scan(&s.id, &s.name, &address, &city, &state, &lat, &lng, &stale, &building); err != nil {
			return nil, err
		}
		s.lat, s.lng = float64(lat)/1e6, float64(lng)/1e6
		s.where = address + "\x00" + city + "\x00" + state // made readable only for those listed
		say := func(kind, why string) { out = append(out, PinDoubt{s.id, s.name, s.where, why, kind}) }
		if stale {
			say("address", "The address changed after the position was checked")
		}
		if w := CheckPin(state, s.lat, s.lng); w != "" {
			say("place", "The position looks wrong: "+w)
		}
		if building && tooRound(lat, lng) {
			say("rough", "Called the building, but the position is rounded to about 100 metres")
		} else if building {
			a, b := lat/100, lng/100
			for _, k := range [][2]int64{{a, b}, {a + 1, b}, {a, b + 1}, {a + 1, b + 1}} {
				if name := middle[k]; name != "" && metres(lat, lng, k) <= middleSpot {
					say("rough", "Called the building, but it is the middle of "+name+" on our map")
					break
				}
			}
		}
		if isDisputed[s.id] {
			say("disputed", "A second person says it is not right")
		}
		if isReported[s.id] {
			say("reported", "A guest says the address or map is wrong")
		}
		keep := close[:0]
		for _, o := range close {
			if (s.lat-o.lat)*111_200 <= sameSpot {
				keep = append(keep, o)
				if Km(s.lat, s.lng, o.lat, o.lng)*1000 <= sameSpot {
					for _, x := range [][2]*spot{{s, o}, {o, s}} {
						if x[0].all++; x[0].beside == nil {
							x[0].beside = x[1]
							beside = append(beside, x[0])
						}
					}
				}
			}
		}
		close = append(keep, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, s := range beside {
		why := "At the same spot as " + guestName(s.beside.name)
		if s.all > 1 {
			why += fmt.Sprintf(" and %d more", s.all-1)
		}
		out = append(out, PinDoubt{s.id, s.name, s.where, why, "spot"})
	}
	order := map[string]int{"place": 0, "disputed": 1, "reported": 2, "rough": 3, "address": 4, "spot": 5}
	sort.SliceStable(out, func(i, j int) bool { return order[out[i].Kind] < order[out[j].Kind] })
	for i := range out {
		at := strings.Split(out[i].Where, "\x00")
		out[i].Name, out[i].Where = guestName(out[i].Name), Card{Address: at[0], City: at[1], State: at[2]}.Where()
	}
	return out, nil
}

// PositionColumns are the columns of the inventory file.
var PositionColumns = []string{"hotel_id", "name", "state", "lga", "city", "address", "public", "grade", "lat", "lng", "position_source", "source_run", "map_version", "checked_on", "second_check", "look_again", "proposals", "sources_proposing", "best_proposal", "possible_duplicates", "listing_source"}

// WritePositions writes a line for every hotel of the directory that isn't
// put away or registered: its grade in the location contract, and for a
// checked position its source, the run and map it came from, and when. A
// position that isn't checked is never in it. No phone, no reviewer.
func (g *Store) WritePositions(ctx context.Context, w io.Writer) (n int, err error) {
	doubts, err := g.PinDoubts(ctx)
	if err != nil {
		return 0, err
	}
	again := map[int64]string{}
	for _, d := range doubts {
		if again[d.Hotel] == "" {
			again[d.Hotel] = d.Kind
		}
	}
	c := csv.NewWriter(w)
	c.Write(PositionColumns)
	for after := int64(0); ; {
		// 500 hotels at a time, so a big directory needs no more memory than a small one.
		rows, err := g.rows(ctx, `SELECT h.id,h.name,h.state,h.lga,h.city,h.address,h.source,
		 coalesce((SELECT p.source FROM pins p WHERE p.hotel_id=h.id AND p.status='approved' ORDER BY p.decided_at DESC LIMIT 1),'') from_,
		 coalesce((SELECT p.run_id FROM pins p WHERE p.hotel_id=h.id AND p.status='approved' ORDER BY p.decided_at DESC LIMIT 1),0) run,
		 coalesce((SELECT r.map FROM pins p JOIN locate_runs r ON r.id=p.run_id WHERE p.hotel_id=h.id AND p.status='approved' ORDER BY p.decided_at DESC LIMIT 1),'') map,
		 (SELECT count(*) FROM pins p WHERE p.hotel_id=h.id AND p.status='candidate') waiting,
		 coalesce((SELECT group_concat(DISTINCT p.source) FROM pins p WHERE p.hotel_id=h.id AND p.status='candidate'),'') proposers,
		 coalesce((SELECT p.class FROM pins p WHERE p.hotel_id=h.id AND p.status='candidate' ORDER BY p.score DESC,p.id LIMIT 1),'') best,
		 (SELECT count(*) FROM duplicates d WHERE d.status='open' AND (d.a=h.id OR d.b=h.id)) doubles
		 FROM hotels h WHERE h.id>? AND h.lifecycle!='archived' AND h.tenant_id IS NULL ORDER BY h.id LIMIT ?`, after, MaxLocationRecords)
		if err != nil {
			return n, err
		}
		if len(rows) == 0 {
			break
		}
		ids := make([]int64, len(rows))
		for i, r := range rows {
			ids[i] = r["id"].(int64)
		}
		recs, err := g.LocationRecords(ctx, ids)
		if err != nil {
			return n, err
		}
		for _, r := range rows {
			id := r["id"].(int64)
			rec, public, lat, lng, run := recs[id], "no", "", "", ""
			if rec.Public {
				public = "yes"
			}
			if rec.Exact {
				lat, lng = strconv.FormatFloat(*rec.Lat, 'f', 6, 64), strconv.FormatFloat(*rec.Lng, 'f', 6, 64)
			} else if rec.ApproxLat != nil {
				lat, lng = strconv.FormatFloat(*rec.ApproxLat, 'f', 3, 64), strconv.FormatFloat(*rec.ApproxLng, 'f', 3, 64)
			}
			if x := r["run"].(int64); x != 0 {
				run = strconv.FormatInt(x, 10)
			}
			c.Write([]string{strconv.FormatInt(id, 10), sheetText(r["name"].(string)), r["state"].(string), sheetText(r["lga"].(string)), sheetText(r["city"].(string)), sheetText(r["address"].(string)), public, rec.Grade, lat, lng,
				r["from_"].(string), run, r["map"].(string), letterDay(rec.VerifiedAt), rec.SecondCheck, again[id], strconv.FormatInt(r["waiting"].(int64), 10), r["proposers"].(string), r["best"].(string), strconv.FormatInt(r["doubles"].(int64), 10), r["source"].(string)})
			after, n = id, n+1
		}
	}
	c.Flush()
	return n, c.Error()
}
