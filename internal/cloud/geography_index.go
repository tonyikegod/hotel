package cloud

import (
	"container/list"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const indexedGeoFile = "/var/lib/hms/geodata/nigeria-geography.db"

// A bounded geometry cache keeps frequently visited regions warm without
// loading the entire national dataset. The R-tree returns only local boxes.
type indexedGeography struct {
	db    *sql.DB
	fast  bool
	names bool // has a table of its points' names
	mu    sync.Mutex
	cache map[int64]*list.Element
	lru   list.List
	bytes int
}

const geometryCacheBudget = 64 << 20

type cachedGeometry struct {
	id       int64
	polygons []boundaryPolygon
	cost     int
}

var indexedGeoOnce sync.Once
var indexedGeo *indexedGeography

func openIndexedGeography(path string) (*indexedGeography, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("geographic index is not a regular file")
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=ro&immutable=1&_pragma=query_only(1)&_pragma=cache_size(-8000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(2)
	var version string
	if err := db.QueryRow("SELECT v FROM meta WHERE k='version'").Scan(&version); err != nil || version != "1" {
		db.Close()
		return nil, errors.New("unsupported geographic index")
	}
	var fastVersion string
	fast := db.QueryRow("SELECT v FROM meta WHERE k='fast_geometry_version'").Scan(&fastVersion) == nil && fastVersion == "1"
	var namesVersion string
	names := db.QueryRow("SELECT v FROM meta WHERE k='names_version'").Scan(&namesVersion) == nil && namesVersion == "1"
	return &indexedGeography{db: db, fast: fast, names: names, cache: make(map[int64]*list.Element)}, nil
}

func indexedGeographyAt() *indexedGeography {
	indexedGeoOnce.Do(func() {
		path := os.Getenv("HMS_GEOGRAPHY_DB")
		if path == "" {
			path = indexedGeoFile
		}
		indexedGeo, _ = openIndexedGeography(path)
	})
	return indexedGeo
}

// decodeFastGeometry uses lossless IEEE-754 coordinate pairs. The format
// stores counts before each nested array, with no coordinate quantization.
func decodeFastGeometry(raw []byte) ([]boundaryPolygon, error) {
	bad := errors.New("invalid binary geography")
	if len(raw) > 16<<20 {
		return nil, bad
	}
	u32 := func() (int, bool) {
		if len(raw) < 4 {
			return 0, false
		}
		n := binary.LittleEndian.Uint32(raw)
		raw = raw[4:]
		if uint64(n) > uint64(len(raw)) {
			return 0, false
		}
		return int(n), true
	}
	n, ok := u32()
	if !ok || n == 0 || n > len(raw)/72 {
		return nil, bad
	}
	parts := make([]boundaryPolygon, n)
	for i := range parts {
		nr, ok := u32()
		if !ok || nr == 0 || nr > len(raw)/68 {
			return nil, bad
		}
		parts[i] = make(boundaryPolygon, nr)
		for j := range parts[i] {
			np, ok := u32()
			if !ok || np < 4 || np > len(raw)/16 {
				return nil, bad
			}
			ring := make([]boundaryPoint, np)
			for k := range ring {
				lng := math.Float64frombits(binary.LittleEndian.Uint64(raw))
				lat := math.Float64frombits(binary.LittleEndian.Uint64(raw[8:]))
				raw = raw[16:]
				if math.IsNaN(lng) || math.IsNaN(lat) || math.Abs(lng) > 180 || math.Abs(lat) > 90 {
					return nil, bad
				}
				ring[k] = boundaryPoint{lng, lat}
			}
			if ring[0] != ring[len(ring)-1] {
				return nil, bad
			}
			parts[i][j] = ring
		}
	}
	if len(raw) != 0 {
		return nil, bad
	}
	return parts, nil
}

func (x *indexedGeography) geometry(ctx context.Context, id int64, rank int) ([]boundaryPolygon, error) {
	x.mu.Lock()
	if e := x.cache[id]; e != nil {
		x.lru.MoveToFront(e)
		p := e.Value.(cachedGeometry).polygons
		x.mu.Unlock()
		return p, nil
	}
	x.mu.Unlock()
	var p []boundaryPolygon
	if x.fast && rank != 6 {
		var raw []byte
		if err := x.db.QueryRowContext(ctx, "SELECT geometry FROM geo_fast_geometry WHERE id=?", id).Scan(&raw); err != nil {
			return nil, err
		}
		var err error
		p, err = decodeFastGeometry(raw)
		if err != nil {
			return nil, err
		}
	} else {
		var raw string
		if err := x.db.QueryRowContext(ctx, "SELECT geometry FROM regions WHERE id=?", id).Scan(&raw); err != nil {
			return nil, err
		}
		if len(raw) > 16<<20 {
			return nil, errors.New("geometry is too large")
		}
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			return nil, err
		}
	}
	cost := 256 + cap(p)*24
	for _, poly := range p {
		if len(poly) == 0 {
			return nil, errors.New("empty polygon")
		}
		cost += cap(poly) * 24
		for _, ring := range poly {
			if len(ring) < 4 || ring[0] != ring[len(ring)-1] {
				return nil, errors.New("invalid polygon ring")
			}
			cost += cap(ring) * 16
		}
	}
	if cost <= geometryCacheBudget {
		x.mu.Lock()
		if e := x.cache[id]; e == nil {
			for x.bytes+cost > geometryCacheBudget {
				old := x.lru.Back()
				entry := old.Value.(cachedGeometry)
				delete(x.cache, entry.id)
				x.bytes -= entry.cost
				x.lru.Remove(old)
			}
			x.cache[id] = x.lru.PushFront(cachedGeometry{id: id, polygons: p, cost: cost})
			x.bytes += cost
		} else {
			x.lru.MoveToFront(e)
		}
		x.mu.Unlock()
	}
	return p, nil
}

type indexedRegion struct {
	id     int64
	source string
	boundaryFeature
}

func (x *indexedGeography) regions(ctx context.Context, lat, lng, radius float64, extents bool) ([]indexedRegion, error) {
	dy := radius / 110000
	dx := dy / math.Cos(lat*math.Pi/180)
	box := "region_boxes"
	if x.fast && !extents {
		box = "named_region_boxes"
	}
	filter := "r.rank<>6"
	if extents {
		filter = "r.rank=6"
	}
	rows, err := x.db.QueryContext(ctx, `SELECT r.id,r.rank,r.name,r.source,b.west,b.south,b.east,b.north
		FROM `+box+` b JOIN regions r ON r.id=b.id
		WHERE b.west<=? AND b.east>=? AND b.south<=? AND b.north>=? AND `+filter+` LIMIT 257`,
		lng+dx, lng-dx, lat+dy, lat-dy)
	if err != nil {
		return nil, err
	}
	var result []indexedRegion
	for rows.Next() {
		var v indexedRegion
		if err := rows.Scan(&v.id, &v.rank, &v.name, &v.source, &v.west, &v.south, &v.east, &v.north); err != nil {
			rows.Close()
			return nil, err
		}
		if v.rank < 1 || v.rank > 6 {
			rows.Close()
			return nil, errors.New("invalid region rank")
		}
		result = append(result, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if len(result) > 256 {
		return nil, errors.New("too many overlapping geographic regions")
	}
	for i := range result {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		result[i].polygons, err = x.geometry(ctx, result[i].id, result[i].rank)
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}

// Named points are estimates, never geographic boundaries. Only use a point
// if it is close, unique within the reported uncertainty, and shares a mapped
// settlement extent with the visitor.
func (x *indexedGeography) nearbyPoint(ctx context.Context, lat, lng, accuracy float64, extents []indexedRegion) (string, string, error) {
	if accuracy > 100 || len(extents) == 0 {
		return "", "", nil
	}
	const maxDistance = 500.0
	scaleX := 110000 * math.Cos(lat*math.Pi/180)
	dy, dx := maxDistance/110000, maxDistance/scaleX
	rows, err := x.db.QueryContext(ctx, `SELECT p.name,p.source,p.lat,p.lng
		FROM point_boxes b JOIN points p ON p.id=b.id
		WHERE b.west<=? AND b.east>=? AND b.south<=? AND b.north>=? LIMIT 257`,
		lng+dx, lng-dx, lat+dy, lat-dy)
	if err != nil {
		return "", "", err
	}
	defer rows.Close()
	type candidate struct {
		name, source string
		distance     float64
	}
	byName := make(map[string]candidate)
	n := 0
	for rows.Next() {
		var p candidate
		var a, b float64
		if err := rows.Scan(&p.name, &p.source, &a, &b); err != nil {
			return "", "", err
		}
		n++
		if n > 256 {
			return "", "", nil
		}
		p.distance = math.Hypot((a-lat)*110000, (b-lng)*scaleX)
		if p.distance > maxDistance {
			continue
		}
		inside := false
		for _, e := range extents {
			if certain, _ := e.at(a, b, 0, scaleX); certain {
				inside = true
				break
			}
		}
		// Nearby unrelated names must still count as competitors even when
		// their points are in an adjacent extent.
		key := boundaryName(p.name)
		if !inside {
			p.source = ""
		}
		if old, ok := byName[key]; !ok || p.distance < old.distance {
			byName[key] = p
		}
	}
	if err := rows.Err(); err != nil {
		return "", "", err
	}
	first, second := candidate{distance: math.Inf(1)}, math.Inf(1)
	for _, p := range byName {
		if p.distance < first.distance {
			second, first = first.distance, p
		} else if p.distance < second {
			second = p.distance
		}
	}
	if first.source == "" || first.distance+accuracy > maxDistance || second-first.distance <= 2*accuracy+25 {
		return "", "", nil
	}
	return first.name, first.source, nil
}

func (x *indexedGeography) locate(ctx context.Context, lat, lng, accuracy float64) (*mappedLocation, error) {
	if accuracy <= 0 || accuracy > 500 || math.IsNaN(accuracy) || math.Abs(lat) > 85 {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	rs, err := x.regions(ctx, lat, lng, accuracy+3, false)
	if err != nil {
		return nil, err
	}
	var named boundaryIndex
	sources := make(map[string]bool)
	for _, r := range rs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if r.rank == 1 {
			if name := mappedState(r.name); name != "" {
				r.name = name
			}
		}
		named = append(named, r.boundaryFeature)
		sources[r.source] = true
	}
	loc := named.locate(lat, lng, accuracy)
	if loc == nil {
		return nil, nil
	}
	// The large settlement-extent layer is read only when no named
	// place polygon resolved the request and the reading is accurate.
	if loc.Neighbourhood == "" && loc.Town == "" && accuracy <= 100 && ctx.Err() == nil {
		blocks, err := x.regions(ctx, lat, lng, accuracy+3, true)
		if err == nil {
			var extents []indexedRegion
			scaleX := 110000 * math.Cos(lat*math.Pi/180)
			for _, r := range blocks {
				if certain, _ := r.at(lat, lng, accuracy+3, scaleX); certain {
					extents = append(extents, r)
					sources[r.source] = true
				}
			}
			name, source, err := x.nearbyPoint(ctx, lat, lng, accuracy, extents)
			if err == nil && name != "" {
				loc.Estimated = name
				sources[source] = true
			}
		}
	}
	for source := range sources {
		loc.Sources = append(loc.Sources, source)
	}
	sort.Strings(loc.Sources)
	return loc, nil
}
