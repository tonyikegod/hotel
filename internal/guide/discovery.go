package guide

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const defaultDiscoveryFile = "/var/lib/hms/geodata/hotel-discovery.db"

type discoveryScope struct {
	state, lga, place string
}

type discoveryRecord struct {
	id                              int64
	name, address, city, state, lga string
}

type discoveryIndex map[discoveryScope][]discoveryRecord

func discoveryLGA(s string) string {
	s = Key(s)
	for _, end := range []string{" local government area", " local government", " lga"} {
		s = strings.TrimSuffix(s, end)
	}
	return s
}

// The optional index has no hotel or visitor coordinates. It is installed
// atomically and read once; current publication and identity are checked
// against guide.db on each use, so a stale snapshot never exposes a draft.
func readDiscovery(path string) (discoveryIndex, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > 32<<20 {
		return nil, errors.New("invalid discovery file")
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=ro&immutable=1&_pragma=query_only(1)"}
	d, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	defer d.Close()
	var version string
	if err := d.QueryRow("SELECT v FROM meta WHERE k='version'").Scan(&version); err != nil || version != "1" {
		return nil, errors.New("unsupported discovery index")
	}
	rows, err := d.Query("SELECT state_scope,lga_scope,place,hotel_id,name,address,city,state,lga FROM areas")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	index := make(discoveryIndex)
	n := 0
	for rows.Next() {
		var scope discoveryScope
		var r discoveryRecord
		if err := rows.Scan(&scope.state, &scope.lga, &scope.place, &r.id, &r.name, &r.address, &r.city, &r.state, &r.lga); err != nil {
			return nil, err
		}
		n++
		if n > 60000 || r.id <= 0 || State(scope.state) == "" || State(scope.state) != State(r.state) || discoveryLGA(scope.lga) == "" {
			return nil, errors.New("invalid discovery record")
		}
		scope.state, scope.lga, scope.place = State(scope.state), discoveryLGA(scope.lga), Key(scope.place)
		index[scope] = append(index[scope], r)
	}
	return index, rows.Err()
}

func (g *Store) discoveryAreas() discoveryIndex {
	g.discoveryOnce.Do(func() {
		path := os.Getenv("HMS_DISCOVERY_DB")
		if path == "" {
			path = defaultDiscoveryFile
		}
		g.discovery, _ = readDiscovery(path)
	})
	return g.discovery
}

// AroundEvidence lists only hotels with a consistent settlement reference,
// scoped to an already resolved LGA. It never measures a distance or
// manufactures a hotel position. An empty place means the wider LGA.
func (g *Store) AroundEvidence(ctx context.Context, state, lga, place string, has, limit int) (*Around, error) {
	scope := discoveryScope{State(state), discoveryLGA(lga), Key(place)}
	if scope.state == "" || scope.lga == "" {
		return nil, nil
	}
	return g.aroundDiscovery(ctx, g.discoveryAreas()[scope], scope.state, has, limit)
}

func (g *Store) aroundDiscovery(ctx context.Context, records []discoveryRecord, state string, has, limit int) (*Around, error) {
	if len(records) == 0 {
		return nil, nil
	}
	seen := make(map[int64]bool)
	var cards []Card
	for start := 0; start < len(records); start += 100 {
		batch := records[start:min(start+100, len(records))]
		args := make([]any, 0, len(batch)*6+2)
		values := make([]string, 0, len(batch))
		for _, r := range batch {
			values = append(values, "(?,?,?,?,?,?)")
			args = append(args, r.id, r.name, r.address, r.city, r.state, r.lga)
		}
		args = append(args, has, has)
		// Compare raw identity fields, not just an ID. Updates, claims, deleted
		// drafts and approved positions cannot leak through the snapshot.
		query := `WITH wanted(wid,wname,waddress,wcity,wstate,wlga) AS (VALUES ` + strings.Join(values, ",") + `)
			SELECT ` + cardCols + ` FROM hotels WHERE ` + live + ` AND lat_e6 IS NULL AND lng_e6 IS NULL AND facilities&?=?
			AND id IN (SELECT wid FROM wanted) AND EXISTS (SELECT 1 FROM wanted WHERE wid=hotels.id AND wname=hotels.name
			AND waddress=hotels.address AND wcity=hotels.city AND wstate=hotels.state AND wlga=hotels.lga)`
		rows, err := g.DB.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			c, err := scanCard(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			if !seen[c.ID] {
				seen[c.ID] = true
				cards = append(cards, c)
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	if len(cards) == 0 {
		return nil, nil
	}
	sort.Slice(cards, func(i, j int) bool {
		a, b := cards[i], cards[j]
		if a.thin != b.thin {
			return a.thin < b.thin
		}
		if a.key != b.key {
			return a.key < b.key
		}
		return a.ID < b.ID
	})
	return &Around{State: state, Total: len(cards), Hotels: cards[:min(clampLimit(limit), len(cards))]}, nil
}
