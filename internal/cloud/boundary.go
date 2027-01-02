package cloud

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"strings"
	"sync"
	"unicode"
)

// The exported OSM polygons are separate from the hotel database and need no
// external geocoder. Coordinates in a GeoJSON position are longitude, latitude.
type boundaryPoint [2]float64
type boundaryPolygon [][]boundaryPoint

type boundaryFeature struct {
	name                     string
	rank                     int
	polygons                 []boundaryPolygon
	west, south, east, north float64
}

type boundaryIndex []boundaryFeature

type mappedLocation struct {
	State         string   `json:"state,omitempty"`
	LGA           string   `json:"lga,omitempty"`
	LocalAdmin    string   `json:"local_admin,omitempty"`
	Town          string   `json:"town,omitempty"`
	Neighbourhood string   `json:"neighbourhood,omitempty"`
	Estimated     string   `json:"estimated,omitempty"`
	Sources       []string `json:"sources,omitempty"`
}

const boundaryFile = "/var/lib/hms/geodata/nigeria-boundaries.geojsonseq"

var localBoundaryOnce sync.Once
var localBoundaries boundaryIndex

func offlineBoundaries() boundaryIndex {
	localBoundaryOnce.Do(func() {
		path := os.Getenv("HMS_BOUNDARY_FILE")
		if path == "" {
			path = boundaryFile
		}
		f, err := os.Open(path)
		if err != nil {
			return // optional file: no false boundary claims without it
		}
		defer f.Close()
		if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || st.Size() > 64<<20 {
			return
		}
		localBoundaries, _ = readBoundaries(f)
	})
	return localBoundaries
}

func readBoundaries(r io.Reader) (boundaryIndex, error) {
	var out boundaryIndex
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		var item struct {
			Properties map[string]json.RawMessage `json:"properties"`
			Geometry   struct {
				Type        string          `json:"type"`
				Coordinates json.RawMessage `json:"coordinates"`
			} `json:"geometry"`
		}
		line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\x1e"))
		if line == "" {
			continue
		}
		if err := json.Unmarshal([]byte(line), &item); err != nil {
			return nil, err // incomplete or corrupted export: fail closed
		}
		tag := func(k string) string {
			var s string
			if json.Unmarshal(item.Properties[k], &s) == nil {
				return strings.TrimSpace(s)
			}
			return ""
		}
		name := tag("name")
		if name == "" {
			name = tag("name:en")
		}
		if name == "" || len(name) > 256 || tag("disputed") == "yes" {
			continue
		}
		rank := 0
		if tag("boundary") == "administrative" {
			switch tag("admin_level") {
			case "4":
				rank = 1
			case "6":
				rank = 2
			case "8":
				rank = 5
			}
		}
		if rank == 0 {
			switch tag("place") {
			case "city", "town", "village", "hamlet":
				rank = 3
			case "suburb", "neighbourhood", "quarter":
				rank = 4
			}
		}
		if rank == 0 {
			continue
		}
		b := boundaryFeature{name: name, rank: rank, west: 180, south: 90, east: -180, north: -90}
		switch item.Geometry.Type {
		case "Polygon":
			var p boundaryPolygon
			if json.Unmarshal(item.Geometry.Coordinates, &p) != nil {
				continue
			}
			b.polygons = []boundaryPolygon{p}
		case "MultiPolygon":
			if json.Unmarshal(item.Geometry.Coordinates, &b.polygons) != nil {
				continue
			}
		default:
			continue
		}
		valid := len(b.polygons) > 0
		for _, p := range b.polygons {
			if len(p) == 0 {
				valid = false
			}
			for _, ring := range p {
				if len(ring) < 4 || ring[0] != ring[len(ring)-1] {
					valid = false
					continue
				}
				area := 0.0
				for i, v := range ring {
					if math.IsNaN(v[0]) || math.IsNaN(v[1]) || math.Abs(v[0]) > 180 || math.Abs(v[1]) > 90 {
						valid = false
					}
					b.west, b.east = min(b.west, v[0]), max(b.east, v[0])
					b.south, b.north = min(b.south, v[1]), max(b.north, v[1])
					if i > 0 {
						a := ring[i-1]
						area += a[0]*v[1] - v[0]*a[1]
					}
				}
				if math.Abs(area) < 1e-14 {
					valid = false
				}
			}
		}
		if valid {
			out = append(out, b)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errors.New("no named mapped polygons")
	}
	return out, nil
}

// ringAt tests the ray in coordinate space and measures only edges whose
// bounding boxes meet the uncertainty circle. No square roots or projection
// are needed for the vast majority of edges of a large state polygon.
func ringAt(r []boundaryPoint, lat, lng, scaleX, radius float64) (inside, near bool) {
	rx, ry := radius/scaleX, radius/110000
	limit := radius * radius
	for i := 1; i < len(r); i++ {
		a, b := r[i-1], r[i]
		if (a[1] > lat) != (b[1] > lat) && a[0]+(b[0]-a[0])*(lat-a[1])/(b[1]-a[1]) > lng {
			inside = !inside
		}
		if near || (a[0] < lng-rx && b[0] < lng-rx) || (a[0] > lng+rx && b[0] > lng+rx) ||
			(a[1] < lat-ry && b[1] < lat-ry) || (a[1] > lat+ry && b[1] > lat+ry) {
			continue
		}
		ax, ay := (a[0]-lng)*scaleX, (a[1]-lat)*110000
		bx, by := (b[0]-lng)*scaleX, (b[1]-lat)*110000
		dx, dy := bx-ax, by-ay
		t := 0.0
		if d := dx*dx + dy*dy; d > 0 {
			t = max(0, min(1, -(ax*dx+ay*dy)/d))
		}
		x, y := ax+t*dx, ay+t*dy
		near = x*x+y*y <= limit
	}
	return
}

func (b boundaryFeature) at(lat, lng, radius, scaleX float64) (certain, possible bool) {
	if lng+radius/scaleX < b.west || lng-radius/scaleX > b.east ||
		lat+radius/110000 < b.south || lat-radius/110000 > b.north {
		return false, false
	}
	for _, p := range b.polygons {
		inside, near := ringAt(p[0], lat, lng, scaleX, radius)
		for _, hole := range p[1:] {
			inHole, close := ringAt(hole, lat, lng, scaleX, radius)
			inside = inside && !inHole
			near = near || close
		}
		certain = certain || inside && !near
		possible = possible || inside || near
	}
	return
}

// lngMetres is how long a degree of longitude is at a latitude.
func lngMetres(lat float64) float64 { return 110000 * math.Cos(lat*math.Pi/180) }

// Normalise punctuation (for example Trans-Ekulu and Trans Ekulu) without
// treating unrelated names as aliases.
func boundaryName(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	}), " ")
}

type boundaryMatch struct {
	label   string
	certain bool
}

// Multiple copies of one named polygon are one candidate. For named places,
// if a mapped parent itself contains the entire accuracy circle and all
// competing names include that parent's full name, keep the parent label.
// An unrelated overlap is ambiguous. Administrative levels never use this
// name-based parent rule.
func chooseBoundary(matches map[string]boundaryMatch, related bool) string {
	chosen := ""
	for key, m := range matches {
		if key == "" || !m.certain {
			continue
		}
		ok := true
		for other := range matches {
			if other != key && (!related || !strings.Contains(" "+other+" ", " "+key+" ")) {
				ok = false
				break
			}
		}
		if ok {
			if chosen != "" {
				return ""
			}
			chosen = m.label
		}
	}
	return chosen
}

// Location labels are independent of hotel stock. Administrative boundaries
// and named settlements are separate layers: an uncertain smaller district
// must not erase a separately confirmed neighbourhood.
func (ix boundaryIndex) locate(lat, lng, accuracy float64) *mappedLocation {
	if math.IsNaN(lat) || math.IsNaN(lng) || math.IsNaN(accuracy) || math.Abs(lat) > 85 ||
		math.Abs(lng) > 180 || accuracy <= 0 || accuracy > 500 {
		return nil
	}
	radius := accuracy + 3 // includes rounding and a small projection margin
	scaleX := 110000 * math.Cos(lat*math.Pi/180)
	var matches [6]map[string]boundaryMatch
	for _, b := range ix {
		certain, maybe := b.at(lat, lng, radius, scaleX)
		if !maybe {
			continue
		}
		r := b.rank
		key := boundaryName(b.name)
		if matches[r] == nil {
			matches[r] = make(map[string]boundaryMatch)
		}
		m := matches[r][key]
		if m.label == "" || certain && !m.certain {
			m.label = b.name
		}
		m.certain = m.certain || certain
		matches[r][key] = m
	}
	state := chooseBoundary(matches[1], false)
	if state == "" {
		return nil // do not make a local claim without state containment
	}
	return &mappedLocation{
		State:         state,
		LGA:           chooseBoundary(matches[2], false),
		Town:          chooseBoundary(matches[3], true),
		Neighbourhood: chooseBoundary(matches[4], true),
		LocalAdmin:    chooseBoundary(matches[5], false),
	}
}
