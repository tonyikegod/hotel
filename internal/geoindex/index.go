package geoindex

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
)

// Index is an index file, open for reading. It is safe for many goroutines.
type Index struct {
	db   *sql.DB
	Meta map[string]string

	mu    sync.Mutex
	other map[string][]Feature // streets by the keys of their other names; read once, on first use
}

// Feature is one row of the index.
type Feature struct {
	OSM, Kind, Type, Name, Alt, Key string
	Street, StreetKey, Number       string
	City, Website                   string
	Lat, Lng                        float64
}

// URL is the element on openstreetmap.org, for a person to look at.
func (f Feature) URL() string {
	if len(f.OSM) < 2 {
		return ""
	}
	kind := map[byte]string{'n': "node", 'w': "way", 'r': "relation"}[f.OSM[0]]
	return "https://www.openstreetmap.org/" + kind + "/" + f.OSM[1:]
}

// Names are its name and other names.
func (f Feature) Names() []string {
	out := []string{f.Name}
	for _, a := range strings.Split(f.Alt, "; ") {
		if a != "" {
			out = append(out, a)
		}
	}
	return out
}

// Open opens an index file made by Build.
func Open(path string) (*Index, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path+"?_pragma=query_only(1)&_pragma=busy_timeout(5000)&_pragma=cache_size(-8000)")
	if err != nil {
		return nil, err
	}
	x := &Index{db: db, Meta: map[string]string{}}
	rows, err := db.Query(`SELECT k,v FROM meta`)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("%s is not a map index: %w", path, err)
	}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			rows.Close()
			db.Close()
			return nil, err
		}
		x.Meta[k] = v
	}
	rows.Close()
	if x.Meta["version"] != Version {
		db.Close()
		return nil, errors.New("the map index was made by another version of hms: build it again")
	}
	return x, nil
}

// Close closes the file.
func (x *Index) Close() error { return x.db.Close() }

// Label says which file the index is from, for the history.
func (x *Index) Label() string {
	sum := x.Meta["source_sha256"]
	if len(sum) > 12 {
		sum = sum[:12]
	}
	day := x.Meta["built_at"]
	if len(day) > 10 {
		day = day[:10]
	}
	return x.Meta["source"] + " (" + sum + "), indexed " + day
}

// Box limits a search to a part of the map. The zero Box is everywhere.
type Box struct{ South, West, North, East float64 }

func (b Box) where() (string, []any) {
	if b == (Box{}) {
		return "", nil
	}
	return " AND f.lat_e6 BETWEEN ? AND ? AND f.lng_e6 BETWEEN ? AND ?",
		[]any{int64(b.South * 1e6), int64(b.North * 1e6), int64(b.West * 1e6), int64(b.East * 1e6)}
}

// Around is a box of km in each direction from a point.
func Around(lat, lng, km float64) Box {
	up := km / 111.2
	side := up / max(0.2, cos(lat))
	return Box{lat - up, lng - side, lat + up, lng + side}
}

const cols = `f.osm,f.kind,f.type,f.name,f.alt,f.key,f.street,f.street_key,f.number,f.city,f.website,f.lat_e6,f.lng_e6`

func scan(rows *sql.Rows) ([]Feature, error) {
	defer rows.Close()
	var out []Feature
	for rows.Next() {
		var f Feature
		var la, lo int64
		if err := rows.Scan(&f.OSM, &f.Kind, &f.Type, &f.Name, &f.Alt, &f.Key, &f.Street, &f.StreetKey, &f.Number, &f.City, &f.Website, &la, &lo); err != nil {
			return nil, err
		}
		f.Lat, f.Lng = float64(la)/1e6, float64(lo)/1e6
		out = append(out, f)
	}
	return out, rows.Err()
}

func list(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

// Named finds features of the kinds that have any of the words in a name.
func (x *Index) Named(ctx context.Context, kinds, words []string, in Box, limit int) ([]Feature, error) {
	if len(words) == 0 || len(kinds) == 0 {
		return nil, nil
	}
	args := []any{}
	for _, w := range words {
		args = append(args, w)
	}
	for _, k := range kinds {
		args = append(args, k)
	}
	box, more := in.where()
	args = append(append(args, more...), limit)
	rows, err := x.db.QueryContext(ctx, `SELECT `+cols+` FROM features f WHERE f.id IN (SELECT feature FROM words WHERE word IN (`+list(len(words))+`)) AND f.kind IN (`+list(len(kinds))+`)`+box+` LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	return scan(rows)
}

// Keyed finds features of the kinds by their whole name now (NameKey). It
// uses the index on names, so it is quick also for names of common words.
func (x *Index) Keyed(ctx context.Context, kinds []string, key string, in Box, limit int) ([]Feature, error) {
	if key == "" || len(kinds) == 0 {
		return nil, nil
	}
	args := []any{}
	for _, k := range kinds {
		args = append(args, k)
	}
	box, more := in.where()
	rows, err := x.db.QueryContext(ctx, `SELECT `+cols+` FROM features f WHERE f.kind IN (`+list(len(kinds))+`) AND f.key=?`+box+` LIMIT ?`, append(append(append(args, key), more...), limit)...)
	if err != nil {
		return nil, err
	}
	return scan(rows)
}

// Street finds the pieces of streets with this StreetKey.
func (x *Index) Street(ctx context.Context, key string, in Box, limit int) ([]Feature, error) {
	if key == "" {
		return nil, nil
	}
	box, more := in.where()
	rows, err := x.db.QueryContext(ctx, `SELECT `+cols+` FROM features f WHERE f.kind='street' AND f.key=?`+box+` LIMIT ?`, append(append([]any{key}, more...), limit)...)
	if err != nil {
		return nil, err
	}
	return scan(rows)
}

// OtherStreet finds the pieces of streets that have, or once had, another
// name with this StreetKey: the map says "Ken Saro-Wiwa Road", an address may
// still say the old name.
func (x *Index) OtherStreet(ctx context.Context, key string, in Box) ([]Feature, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.other == nil {
		rows, err := x.db.QueryContext(ctx, `SELECT `+cols+` FROM features f WHERE f.kind='street' AND f.alt!='' ORDER BY f.id`)
		if err != nil {
			return nil, err
		}
		all, err := scan(rows)
		if err != nil {
			return nil, err
		}
		other := map[string][]Feature{}
		for _, f := range all {
			seen := map[string]bool{f.Key: true}
			for _, n := range f.Names()[1:] {
				if k := StreetKey(n); k != "" && !seen[k] {
					seen[k] = true
					other[k] = append(other[k], f)
				}
			}
		}
		x.other = other
	}
	var out []Feature
	for _, f := range x.other[key] {
		if in == (Box{}) || f.Lat >= in.South && f.Lat <= in.North && f.Lng >= in.West && f.Lng <= in.East {
			out = append(out, f)
		}
	}
	return out, nil
}

// Addresses finds the addresses on a street, with a house number or any.
func (x *Index) Addresses(ctx context.Context, streetKey, number string, in Box, limit int) ([]Feature, error) {
	if streetKey == "" {
		return nil, nil
	}
	q, args := `SELECT `+cols+` FROM features f WHERE f.street_key=?`, []any{streetKey}
	if number != "" {
		q, args = q+` AND f.number=?`, append(args, number)
	}
	box, more := in.where()
	rows, err := x.db.QueryContext(ctx, q+box+` LIMIT ?`, append(append(args, more...), limit)...)
	if err != nil {
		return nil, err
	}
	return scan(rows)
}

// Near finds features of the kinds within a box.
func (x *Index) Near(ctx context.Context, kinds []string, in Box, limit int) ([]Feature, error) {
	args := []any{}
	for _, k := range kinds {
		args = append(args, k)
	}
	box, more := in.where()
	rows, err := x.db.QueryContext(ctx, `SELECT `+cols+` FROM features f WHERE f.kind IN (`+list(len(kinds))+`)`+box+` LIMIT ?`, append(append(args, more...), limit)...)
	if err != nil {
		return nil, err
	}
	return scan(rows)
}

// Count is how many features of a kind the index holds.
func (x *Index) Count(ctx context.Context, kind string) (n int64, err error) {
	err = x.db.QueryRowContext(ctx, `SELECT count(*) FROM features WHERE kind=?`, kind).Scan(&n)
	return n, err
}
