package guide

import (
	"context"
	"database/sql"
	"encoding/csv"
	"fmt"
	"io"
	"strings"
)

// Visits are counted in memory and added here once a minute, so a busy site
// writes as little as a quiet one.

// VisitKey is one thing counted on one day.
type VisitKey struct{ Day, Kind, Name string }

// HotelKey is one thing done with one listed hotel on one day. What is found,
// opened, called, directions or asked.
type HotelKey struct {
	Day, What string
	Hotel     int64
}

const keepVisits = 400 // days

// AddVisits adds counts and drops those older than keepVisits days.
func (g *Store) AddVisits(ctx context.Context, all map[VisitKey]int, hotels map[HotelKey]int, oldest string) error {
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		for k, n := range all {
			if _, err := tx.Exec(`INSERT INTO visits(day,kind,name,n) VALUES(?,?,?,?) ON CONFLICT(kind,day,name) DO UPDATE SET n=n+excluded.n`, k.Day, k.Kind, k.Name, n); err != nil {
				return err
			}
		}
		for k, n := range hotels {
			if k.What != "found" && k.What != "opened" && k.What != "called" && k.What != "directions" && k.What != "asked" {
				continue
			}
			if _, err := tx.Exec(`INSERT INTO hotel_visits(hotel_id,day,`+k.What+`) VALUES(?,?,?) ON CONFLICT(day,hotel_id) DO UPDATE SET `+k.What+`=`+k.What+`+excluded.`+k.What, k.Hotel, k.Day, n); err != nil {
				return err
			}
		}
		for _, t := range []string{"visits", "hotel_visits"} {
			if _, err := tx.Exec(`DELETE FROM `+t+` WHERE day<?`, oldest); err != nil {
				return err
			}
		}
		return nil
	})
}

// Visits sums up the days from..to, both included.
func (g *Store) Visits(ctx context.Context, from, to string) (Row, error) {
	out := Row{}
	var err error
	if out["days"], err = g.rows(ctx, `SELECT day,sum(CASE kind WHEN 'visitor' THEN n ELSE 0 END) visitors,sum(CASE kind WHEN 'page' THEN n ELSE 0 END) pages FROM visits WHERE kind IN ('visitor','page') AND day BETWEEN ? AND ? GROUP BY day ORDER BY day`, from, to); err != nil {
		return nil, err
	}
	for kind, limit := range map[string]int{"page": 20, "action": 20, "search": 50, "missed": 50, "state": 37, "hour": 24, "device": 5, "source": 12} {
		if out[kind], err = g.rows(ctx, `SELECT name,sum(n) n FROM visits WHERE kind=? AND day BETWEEN ? AND ? GROUP BY name ORDER BY n DESC,name LIMIT ?`, kind, from, to, limit); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// VisitTotals is each kind's total, for comparing one period with another.
func (g *Store) VisitTotals(ctx context.Context, from, to string) (map[string]int64, error) {
	list, err := g.rows(ctx, `SELECT CASE kind WHEN 'action' THEN name ELSE kind END k,sum(n) n FROM visits WHERE kind IN ('visitor','page','search','missed','action') AND day BETWEEN ? AND ? GROUP BY 1`, from, to)
	out := map[string]int64{}
	for _, r := range list {
		out[fmt.Sprint(r["k"])], _ = r["n"].(int64)
	}
	return out, err
}

// HotelVisits ranks listed hotels by what people did with them.
func (g *Store) HotelVisits(ctx context.Context, from, to, sort, state string, skip, limit int) ([]Row, error) {
	if sort != "found" && sort != "called" && sort != "directions" && sort != "asked" {
		sort = "opened"
	}
	return g.rows(ctx, `SELECT h.id,h.name,h.city,h.state,h.claim_state,v.found,v.opened,v.called,v.directions,v.asked FROM
	 (SELECT hotel_id,sum(found) found,sum(opened) opened,sum(called) called,sum(directions) directions,sum(asked) asked FROM hotel_visits WHERE day BETWEEN ? AND ? GROUP BY hotel_id) v
	 JOIN hotels h ON h.id=v.hotel_id WHERE (?='' OR h.state=?) ORDER BY v.`+sort+` DESC,v.opened DESC,h.name_key,h.id LIMIT ? OFFSET ?`, from, to, state, state, limit, skip)
}

// VisitsCSV writes the ranking for a spreadsheet.
func (g *Store) VisitsCSV(ctx context.Context, w io.Writer, from, to, sort, state string) error {
	list, err := g.HotelVisits(ctx, from, to, sort, state, 0, 5000)
	if err != nil {
		return err
	}
	c := csv.NewWriter(w)
	c.Write([]string{"Hotel", "Town", "State", "Found in searches", "Page opened", "Call tapped", "Directions tapped", "Asked for a room", "Claim"})
	for _, r := range list {
		line := []string{}
		for _, k := range []string{"name", "city", "state", "found", "opened", "called", "directions", "asked", "claim_state"} {
			v := fmt.Sprint(r[k])
			if strings.ContainsAny(v[:min(1, len(v))], "=+-@\t") { // a spreadsheet would run it
				v = "'" + v
			}
			line = append(line, v)
		}
		c.Write(line)
	}
	c.Flush()
	return c.Error()
}
