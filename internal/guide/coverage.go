package guide

import (
	"context"
	"strings"
)

// Where every hotel of the directory stands on its way to the map (T148).
// Each has exactly one outcome, so the numbers add up to the hotels, for the
// country and for each state. What the sources propose overlaps, and is
// counted apart.

// Outcomes, the first that fits.
//   - audit: the stored position and the approval or address don't agree, or
//     the address changed since the position was approved
//   - building, street: approved by a person, and how exact
//   - address: no street address, so no position can be approved
//   - review: a proposed position waits for a person
//   - none: a street address, and nothing proposed
var Outcomes = []string{"audit", "building", "street", "address", "review", "none"}

// BuildingGoal is how many public hotels the owner wants exact to the
// building (26 December 2026). It is never reached by asking for less proof.
const BuildingGoal = 4000

// NoState is what hotels without a state are listed under.
const NoState = "Not known"

// coverScopes are the hotels that can be counted: the public directory, and
// the records that are not public yet. Registered hotels are never in either.
var coverScopes = map[string]string{
	"public": live,
	"other":  `lifecycle NOT IN ('published','archived') AND tenant_id IS NULL`,
}

// outcomesSQL gives each hotel its outcome. It goes through the positions
// once and joins them (T146), and reads only what the index hotels_map holds
// (T232): names and addresses are for the few that are shown.
func outcomesSQL(scope string) string { return outcomesFor(coverScopes[scope]) }

// outcomesFor is outcomesSQL for the hotels a condition names.
func outcomesFor(where string) string {
	return `WITH scope AS (SELECT id,CASE state WHEN '' THEN '` + NoState + `' ELSE state END state,address_ok,lat_e6,lng_e6,pin_precision,pin_stale FROM hotels WHERE ` + where + `),
	 seen AS (SELECT p.hotel_id,sum(p.status='candidate') proposals,sum(p.status='approved') approvals,
	  max(p.status='approved' AND p.lat_e6=s.lat_e6 AND p.lng_e6=s.lng_e6 AND p.precision=s.pin_precision) agrees
	  FROM pins p JOIN scope s ON s.id=p.hotel_id WHERE p.status IN ('candidate','approved') GROUP BY p.hotel_id),
	 result AS (SELECT s.id,s.state,coalesce(e.proposals,0) proposals,CASE
	  WHEN s.lat_e6 IS NOT NULL OR s.lng_e6 IS NOT NULL OR coalesce(e.approvals,0)>0 THEN
	   CASE WHEN e.approvals=1 AND e.agrees=1 AND s.pin_stale=0 AND s.address_ok=1 AND s.pin_precision IN ('building','street') THEN s.pin_precision ELSE 'audit' END
	  WHEN s.address_ok!=1 THEN 'address'
	  WHEN coalesce(e.proposals,0)>0 THEN 'review'
	  ELSE 'none' END outcome
	  FROM scope s LEFT JOIN seen e ON e.hotel_id=s.id) `
}

func coverageSQL(scope string) string {
	q := outcomesSQL(scope) + `SELECT state,count(*) hotels`
	for _, o := range Outcomes {
		q += `,sum(outcome='` + o + `') ` + o
	}
	return q + `,sum(outcome='street' AND proposals>0) upgrade FROM result GROUP BY state ORDER BY state='` + NoState + `',state`
}

func coverScope(scope string) (string, error) {
	if scope == "" {
		scope = "public"
	}
	if coverScopes[scope] == "" {
		return "", problem("choose the public hotels or the others")
	}
	return scope, nil
}

// Coverage counts each hotel once, in all and by state. "upgrade" is part of
// "street": those with another position proposed, maybe the building.
func (g *Store) Coverage(ctx context.Context, scope string) (Row, error) {
	scope, err := coverScope(scope)
	if err != nil {
		return nil, err
	}
	return keep(ctx, g, "coverage|"+scope, func(ctx context.Context) (Row, error) { return g.coverage(ctx, scope) })
}

func (g *Store) coverage(ctx context.Context, scope string) (Row, error) {
	states, err := g.rows(ctx, coverageSQL(scope))
	if err != nil {
		return nil, err
	}
	all := Row{}
	for _, k := range append([]string{"hotels", "upgrade"}, Outcomes...) {
		var n int64
		for _, s := range states {
			n += s[k].(int64)
		}
		all[k] = n
	}
	// By source, for hotels without a position. One hotel can be in several.
	where := "h." + strings.ReplaceAll(coverScopes[scope], "AND tenant_id", "AND h.tenant_id")
	sources, err := g.rows(ctx, `SELECT p.source,p.class,p.run_id,count(DISTINCT p.hotel_id) hotels,count(*) proposals
	 FROM pins p JOIN hotels h ON h.id=p.hotel_id WHERE p.status='candidate' AND h.lat_e6 IS NULL AND `+where+` GROUP BY 1,2,3 ORDER BY 3 DESC,1,2 LIMIT 100`)
	if err != nil {
		return nil, err
	}
	return Row{"scope": scope, "all": all, "states": states, "sources": sources, "goal": int64(BuildingGoal), "to_goal": max(BuildingGoal-all["building"].(int64), 0)}, nil
}

// CoverageHotels lists the hotels behind one of the numbers.
func (g *Store) CoverageHotels(ctx context.Context, scope, outcome, state string, page, size int) (Row, error) {
	scope, err := coverScope(scope)
	if err != nil {
		return nil, err
	}
	known := false
	for _, o := range Outcomes {
		known = known || o == outcome
	}
	if !known {
		return nil, problem("choose one of the lists")
	}
	page, size = max(page, 1), min(max(size, 1), 50)
	// The whole list, in order, once: then every page of it is a few hotels.
	type line struct{ id, proposals int64 }
	list, err := keep(ctx, g, "coverage list|"+scope+"|"+outcome+"|"+state, func(ctx context.Context) ([]line, error) {
		rows, err := g.DB.QueryContext(ctx, outcomesSQL(scope)+`SELECT r.id,r.proposals FROM result r JOIN hotels h ON h.id=r.id WHERE r.outcome=?1 AND (?2='' OR r.state=?2) ORDER BY r.state,h.city,h.name,r.id`, outcome, state)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []line
		for rows.Next() {
			var x line
			if err := rows.Scan(&x.id, &x.proposals); err != nil {
				return nil, err
			}
			out = append(out, x)
		}
		return out, rows.Err()
	})
	if err != nil {
		return nil, err
	}
	total := int64(len(list))
	page = min(page, lastPage(total, size))
	rows := []Row{}
	for _, x := range list[min((page-1)*size, len(list)):min(page*size, len(list))] {
		h, err := g.rows(ctx, `SELECT id,name,address,city,CASE state WHEN '' THEN '`+NoState+`' ELSE state END state,? proposals FROM hotels WHERE id=?`, x.proposals, x.id)
		if err != nil {
			return nil, err
		}
		rows = append(rows, h...)
	}
	return Row{"rows": rows, "total": total, "page": page, "size": size}, nil
}
