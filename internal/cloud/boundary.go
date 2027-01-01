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
	State         string `json:"state,omitempty"`
	LGA           string `json:"lga,omitempty"`
	Town          string `json:"town,omitempty"`
	Neighbourhood string `json:"neighbourhood,omitempty"`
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

// ringAt returns containment and minimum edge distance in a conservative
// local metre projection. An accuracy circle touching an edge is uncertain.
func ringAt(r []boundaryPoint, lat, lng, scaleX float64) (bool, float64) {
	inside, nearest := false, math.Inf(1)
	for i := 1; i < len(r); i++ {
		ax, ay := (r[i-1][0]-lng)*scaleX, (r[i-1][1]-lat)*110000
		bx, by := (r[i][0]-lng)*scaleX, (r[i][1]-lat)*110000
		if (ay > 0) != (by > 0) && ax+(bx-ax)*(-ay)/(by-ay) > 0 {
			inside = !inside
		}
		dx, dy := bx-ax, by-ay
		t := 0.0
		if d := dx*dx + dy*dy; d > 0 {
			t = max(0, min(1, -(ax*dx+ay*dy)/d))
		}
		nearest = min(nearest, math.Hypot(ax+t*dx, ay+t*dy))
	}
	return inside, nearest
}

func (b boundaryFeature) at(lat, lng, radius, scaleX float64) (certain, possible bool) {
	if lng+radius/scaleX < b.west || lng-radius/scaleX > b.east ||
		lat+radius/110000 < b.south || lat-radius/110000 > b.north {
		return false, false
	}
	for _, p := range b.polygons {
		inside, edge := ringAt(p[0], lat, lng, scaleX)
		for _, hole := range p[1:] {
			inHole, d := ringAt(hole, lat, lng, scaleX)
			inside = inside && !inHole
			edge = min(edge, d)
		}
		certain = certain || inside && edge > radius
		possible = possible || inside || edge <= radius
	}
	return
}

// Location labels are independent of hotel stock. Competing polygons at the
// same detail level cause a fallback, not an arbitrary choice.
func (ix boundaryIndex) locate(lat, lng, accuracy float64) *mappedLocation {
	if math.IsNaN(lat) || math.IsNaN(lng) || math.IsNaN(accuracy) || math.Abs(lat) > 85 ||
		math.Abs(lng) > 180 || accuracy <= 0 || accuracy > 500 {
		return nil
	}
	radius := accuracy + 3 // includes rounding and a small projection margin
	scaleX := 110000 * math.Cos(lat*math.Pi/180)
	var names [5]string
	var possible [5]string
	var conflict [5]bool
	for _, b := range ix {
		certain, maybe := b.at(lat, lng, radius, scaleX)
		if !maybe {
			continue
		}
		r := b.rank
		if possible[r] != "" && !strings.EqualFold(possible[r], b.name) {
			conflict[r] = true
		}
		possible[r] = b.name
		if certain {
			names[r] = b.name
		}
	}
	for i := 1; i < len(names); i++ {
		if conflict[i] || (possible[i] != "" && names[i] == "") {
			for j := i; j < len(names); j++ {
				names[j] = ""
			}
			break
		}
	}
	if names[1] == "" {
		return nil // do not make a local claim without state containment
	}
	return &mappedLocation{State: names[1], LGA: names[2], Town: names[3], Neighbourhood: names[4]}
}
