package geoindex

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"hms/internal/osmpbf"
	_ "hms/internal/sqlitedriver"
)

// Version is the shape of the index file. A file of another shape is refused.
const Version = "1"

const schema = `
CREATE TABLE meta (k TEXT PRIMARY KEY, v TEXT NOT NULL);
CREATE TABLE features (
  id INTEGER PRIMARY KEY,
  osm TEXT NOT NULL UNIQUE,        -- n123, w45 or r6: the element on openstreetmap.org
  kind TEXT NOT NULL,              -- stay, street, address, area, town, lga, landmark
  type TEXT NOT NULL DEFAULT '',   -- the map's own word: hotel, guest_house, suburb, bank…
  name TEXT NOT NULL DEFAULT '',
  key TEXT NOT NULL DEFAULT '',    -- NameKey, or StreetKey for a street
  alt TEXT NOT NULL DEFAULT '',    -- other names, "; " between them
  street TEXT NOT NULL DEFAULT '', -- addr:street as written
  street_key TEXT NOT NULL DEFAULT '',
  number TEXT NOT NULL DEFAULT '', -- addr:housenumber
  city TEXT NOT NULL DEFAULT '',   -- addr:city
  website TEXT NOT NULL DEFAULT '',
  lat_e6 INTEGER NOT NULL, lng_e6 INTEGER NOT NULL
);
CREATE TABLE words (word TEXT NOT NULL, feature INTEGER NOT NULL, PRIMARY KEY (word, feature)) WITHOUT ROWID;
`

const indexes = `
CREATE INDEX features_key ON features (kind, key);
CREATE INDEX features_street ON features (street_key, number) WHERE street_key != '';
CREATE INDEX features_at ON features (lat_e6, lng_e6);
`

// Progress is told how far a build has come.
type Progress func(stage string, done int64)

// Stats are what a build found.
type Stats struct {
	Stays, Streets, Addresses, Areas, Towns, LGAs, Landmarks int64
	Seconds                                                  float64
}

func (s Stats) String() string {
	return fmt.Sprintf("%d places to stay, %d street pieces, %d addresses, %d areas, %d towns, %d LGAs, %d landmarks in %.0fs",
		s.Stays, s.Streets, s.Addresses, s.Areas, s.Towns, s.LGAs, s.Landmarks, s.Seconds)
}

var roads = map[string]bool{"motorway": true, "trunk": true, "primary": true, "secondary": true, "tertiary": true,
	"unclassified": true, "residential": true, "living_street": true, "service": true, "pedestrian": true, "road": true,
	"motorway_link": true, "trunk_link": true, "primary_link": true, "secondary_link": true, "tertiary_link": true, "track": true}

var stays = map[string]bool{"hotel": true, "guest_house": true, "motel": true, "hostel": true, "apartment": true, "resort": true, "chalet": true}

var landmarks = map[string]bool{"bank": true, "fuel": true, "place_of_worship": true, "school": true, "university": true,
	"college": true, "hospital": true, "clinic": true, "marketplace": true, "police": true, "post_office": true,
	"bus_station": true, "townhall": true, "courthouse": true, "restaurant": true, "fast_food": true, "pharmacy": true,
	"mall": true, "supermarket": true, "stadium": true, "park": true, "aerodrome": true, "station": true, "attraction": true}

// classify says which kind of feature an element is, if any.
func classify(tags []osmpbf.Tag) (kind, typ string) {
	get := func(k string) string { return osmpbf.Get(tags, k) }
	name := get("name")
	switch {
	case name != "" && stays[get("tourism")]:
		return "stay", get("tourism")
	case name != "" && (get("building") == "hotel" || get("leisure") == "resort"):
		return "stay", "hotel"
	case name != "" && (get("place") == "city" || get("place") == "town"):
		return "town", get("place")
	case name != "" && strings.Contains(" suburb neighbourhood quarter village hamlet locality ", " "+get("place")+" "):
		return "area", get("place")
	case name != "" && roads[get("highway")]:
		return "street", get("highway")
	case get("boundary") == "administrative" && get("admin_level") == "6" && name != "":
		return "lga", "lga"
	}
	if name != "" {
		for _, k := range []string{"amenity", "shop", "leisure", "aeroway", "railway", "tourism"} {
			if v := get(k); landmarks[v] {
				return "landmark", v
			}
		}
		if b := get("building"); b != "" && b != "yes" && b != "house" && b != "residential" {
			return "landmark", "building"
		}
	}
	if get("addr:street") != "" && get("addr:housenumber") != "" {
		return "address", "address"
	}
	return "", ""
}

type feature struct {
	osm, kind, typ string
	tags           []osmpbf.Tag
	lat, lng       float64
}

// Build reads the extract at pbf and writes a new index at out. The file is
// written beside out first and only moved into place when complete, so a
// stopped build leaves the old index as it was.
func Build(ctx context.Context, pbf, out string, workers int, tell Progress) (Stats, error) {
	start := time.Now()
	var st Stats
	if tell == nil {
		tell = func(string, int64) {}
	}
	sum, size, err := fileSum(pbf)
	if err != nil {
		return st, err
	}
	tmp := out + ".building"
	os.Remove(tmp)
	db, err := sql.Open("sqlite", tmp+"?_pragma=journal_mode(OFF)&_pragma=synchronous(OFF)&_pragma=cache_size(-65536)")
	if err != nil {
		return st, err
	}
	db.SetMaxOpenConns(1)
	defer func() {
		db.Close()
		os.Remove(tmp)
	}()
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return st, err
	}
	w, err := newWriter(ctx, db)
	if err != nil {
		return st, err
	}
	count := func(kind string) {
		switch kind {
		case "stay":
			st.Stays++
		case "street":
			st.Streets++
		case "address":
			st.Addresses++
		case "area":
			st.Areas++
		case "town":
			st.Towns++
		case "lga":
			st.LGAs++
		case "landmark":
			st.Landmarks++
		}
	}

	// First pass: points with tags become features at once; the ways and
	// relations say which other points they need.
	type pending struct {
		f    feature
		refs []int64
	}
	var later []pending
	need := map[int64]struct{}{}
	var seen int64
	f, err := os.Open(pbf)
	if err != nil {
		return st, err
	}
	err = osmpbf.Read(ctx, f, osmpbf.Options{
		Workers:      workers,
		KeepWay:      func(tags []osmpbf.Tag) bool { k, _ := classify(tags); return k != "" && k != "lga" },
		KeepRelation: func(tags []osmpbf.Tag) bool { k, _ := classify(tags); return k == "lga" },
	}, func(b *osmpbf.Block) error {
		for _, n := range b.Nodes {
			if kind, typ := classify(n.Tags); kind != "" && kind != "lga" {
				if err := w.add(feature{"n" + strconv.FormatInt(n.ID, 10), kind, typ, n.Tags, n.Lat, n.Lng}); err != nil {
					return err
				}
				count(kind)
			}
		}
		for _, x := range b.Ways {
			kind, typ := classify(x.Tags)
			refs := pick(kind, x.Refs)
			for _, r := range refs {
				need[r] = struct{}{}
			}
			later = append(later, pending{feature{osm: "w" + strconv.FormatInt(x.ID, 10), kind: kind, typ: typ, tags: keep(x.Tags)}, refs})
		}
		for _, r := range b.Relations {
			kind, typ := classify(r.Tags)
			var refs []int64
			for _, m := range r.Members {
				// an LGA is placed by its label point, or else its seat
				if m.Type == "node" && (m.Role == "label" || m.Role == "admin_centre") {
					refs = []int64{m.ID}
					if m.Role == "label" {
						break
					}
				}
			}
			if len(refs) == 0 {
				continue
			}
			need[refs[0]] = struct{}{}
			later = append(later, pending{feature{osm: "r" + strconv.FormatInt(r.ID, 10), kind: kind, typ: typ, tags: keep(r.Tags)}, refs[:1]})
		}
		seen += int64(len(b.Nodes) + len(b.Ways) + len(b.Relations))
		tell("reading names", seen)
		return nil
	})
	f.Close()
	if err != nil {
		return st, err
	}

	// Second pass: the positions of the points the ways need, and nothing else.
	at := make(map[int64][2]int32, len(need))
	f, err = os.Open(pbf)
	if err != nil {
		return st, err
	}
	err = osmpbf.Read(ctx, f, osmpbf.Options{Workers: workers, NodesOnly: true, KeepNode: func(id int64, _ bool) bool { _, ok := need[id]; return ok }}, func(b *osmpbf.Block) error {
		for _, n := range b.Nodes {
			at[n.ID] = [2]int32{int32(math.Round(n.Lat * 1e6)), int32(math.Round(n.Lng * 1e6))}
		}
		tell("reading positions", int64(len(at)))
		return nil
	})
	f.Close()
	if err != nil {
		return st, err
	}
	need = nil
	for i, p := range later {
		var la, lo float64
		var n int
		for _, r := range p.refs {
			if c, ok := at[r]; ok {
				la, lo, n = la+float64(c[0]), lo+float64(c[1]), n+1
			}
		}
		if n == 0 {
			continue // the extract was cut at its border
		}
		p.f.lat, p.f.lng = la/float64(n)/1e6, lo/float64(n)/1e6
		if err := w.add(p.f); err != nil {
			return st, err
		}
		count(p.f.kind)
		if i%10000 == 0 {
			tell("placing ways", int64(i))
		}
	}
	later = nil
	if err := w.done(); err != nil {
		return st, err
	}
	tell("making the index", 0)
	if _, err := db.ExecContext(ctx, indexes); err != nil {
		return st, err
	}
	st.Seconds = time.Since(start).Seconds()
	for k, v := range map[string]string{
		"version": Version, "source": baseName(pbf), "source_sha256": sum, "source_bytes": strconv.FormatInt(size, 10),
		"built_at": time.Now().UTC().Format(time.RFC3339), "stats": st.String(),
		"licence": "© OpenStreetMap contributors, ODbL 1.0. https://www.openstreetmap.org/copyright",
	} {
		if _, err := db.ExecContext(ctx, `INSERT INTO meta(k,v) VALUES(?,?)`, k, v); err != nil {
			return st, err
		}
	}
	if _, err := db.ExecContext(ctx, `ANALYZE`); err != nil {
		return st, err
	}
	if err := db.Close(); err != nil {
		return st, err
	}
	return st, os.Rename(tmp, out)
}

// keep drops the tags an index row doesn't use, so the ways waiting for
// their positions take less memory.
func keep(tags []osmpbf.Tag) []osmpbf.Tag {
	out := make([]osmpbf.Tag, 0, 4)
	for _, t := range tags {
		switch t.K {
		case "name", "name:en", "alt_name", "old_name", "official_name", "short_name", "loc_name", "brand",
			"addr:street", "addr:housenumber", "addr:city", "website", "contact:website":
			out = append(out, t)
		}
	}
	return out
}

// pick is which points of a way give its position: the middle one of a
// street (the position stays on the street), up to 32 of an outline.
func pick(kind string, refs []int64) []int64 {
	if len(refs) == 0 {
		return nil
	}
	if kind == "street" {
		return []int64{refs[len(refs)/2]}
	}
	if len(refs) > 1 && refs[0] == refs[len(refs)-1] {
		refs = refs[:len(refs)-1] // a closed outline repeats its first point
	}
	if len(refs) <= 32 {
		return refs
	}
	step := float64(len(refs)) / 32
	out := make([]int64, 0, 32)
	for i := 0; i < 32; i++ {
		out = append(out, refs[int(float64(i)*step)])
	}
	return out
}

type writer struct {
	ctx         context.Context
	db          *sql.DB
	tx          *sql.Tx
	feat, words *sql.Stmt
	n           int
}

func newWriter(ctx context.Context, db *sql.DB) (*writer, error) {
	w := &writer{ctx: ctx, db: db}
	return w, w.begin()
}

func (w *writer) begin() (err error) {
	if w.tx, err = w.db.BeginTx(w.ctx, nil); err != nil {
		return err
	}
	if w.feat, err = w.tx.Prepare(`INSERT OR IGNORE INTO features(osm,kind,type,name,key,alt,street,street_key,number,city,website,lat_e6,lng_e6) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`); err != nil {
		return err
	}
	w.words, err = w.tx.Prepare(`INSERT OR IGNORE INTO words(word,feature) VALUES(?,?)`)
	return err
}

func (w *writer) add(f feature) error {
	get := func(k string) string { return strings.TrimSpace(osmpbf.Get(f.tags, k)) }
	name := get("name")
	var alt []string
	for _, k := range []string{"name:en", "alt_name", "old_name", "official_name", "short_name", "loc_name", "brand"} {
		for _, v := range strings.Split(get(k), ";") {
			if v = strings.TrimSpace(v); v != "" && v != name {
				alt = append(alt, v)
			}
		}
	}
	key := NameKey(name)
	if f.kind == "street" {
		key = StreetKey(name)
	}
	website := get("website")
	if website == "" {
		website = get("contact:website")
	}
	street := get("addr:street")
	res, err := w.feat.Exec(f.osm, f.kind, f.typ, name, key, strings.Join(alt, "; "), street, StreetKey(street), get("addr:housenumber"), get("addr:city"), clip(website, 200),
		int64(math.Round(f.lat*1e6)), int64(math.Round(f.lng*1e6)))
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 1 && f.kind != "street" && f.kind != "address" {
		for _, s := range append([]string{name}, alt...) {
			for _, word := range Telling(s) {
				if _, err := w.words.Exec(word, id); err != nil {
					return err
				}
			}
		}
	}
	if w.n++; w.n%50000 == 0 {
		if err := w.tx.Commit(); err != nil {
			return err
		}
		return w.begin()
	}
	return nil
}

func (w *writer) done() error { return w.tx.Commit() }

func clip(s string, n int) string {
	if len(s) > n {
		return ""
	}
	return s
}

func baseName(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

func fileSum(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	if n == 0 {
		return "", 0, errors.New("the map file is empty")
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}
