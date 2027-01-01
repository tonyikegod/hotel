package cloud

import (
	"math"
	"math/rand"
	"strings"
	"testing"
)

func TestOfflineBoundaryContainment(t *testing.T) {
	const fixture = `{"properties":{"name":"Enugu State","boundary":"administrative","admin_level":"4"},"geometry":{"type":"Polygon","coordinates":[[[7,6],[8,6],[8,7],[7,7],[7,6]]]}}
{"properties":{"name":"Enugu East","boundary":"administrative","admin_level":"6"},"geometry":{"type":"Polygon","coordinates":[[[7.3,6.2],[7.7,6.2],[7.7,6.8],[7.3,6.8],[7.3,6.2]]]}}
{"properties":{"name":"Enugu","place":"city"},"geometry":{"type":"Polygon","coordinates":[[[7.4,6.3],[7.6,6.3],[7.6,6.6],[7.4,6.6],[7.4,6.3]]]}}
{"properties":{"name":"Trans Ekulu","place":"suburb"},"geometry":{"type":"Polygon","coordinates":[[[7.45,6.45],[7.50,6.45],[7.50,6.50],[7.45,6.50],[7.45,6.45]],[[7.46,6.46],[7.47,6.46],[7.47,6.47],[7.46,6.47],[7.46,6.46]]]}}
{"properties":{"name":"New Haven","place":"suburb"},"geometry":{"type":"MultiPolygon","coordinates":[[[[7.50,6.45],[7.55,6.45],[7.55,6.50],[7.50,6.50],[7.50,6.45]]]]}}
`
	ix, err := readBoundaries(strings.NewReader("\x1e" + fixture))
	if err != nil || len(ix) != 5 {
		t.Fatalf("read: %d, %v", len(ix), err)
	}
	for _, tc := range []struct {
		name               string
		lat, lng, accuracy float64
		want               string
	}{
		{"inside trans ekulu", 6.48, 7.48, 20, "Trans Ekulu"},
		{"inside new haven", 6.48, 7.52, 20, "New Haven"},
		{"near shared edge", 6.48, 7.4999, 50, ""},
		{"inside hole", 6.465, 7.465, 20, ""},
		{"outside neighbourhoods", 6.40, 7.48, 20, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loc := ix.locate(tc.lat, tc.lng, tc.accuracy)
			if loc == nil || loc.State != "Enugu State" || loc.LGA != "Enugu East" || loc.Town != "Enugu" || loc.Neighbourhood != tc.want {
				t.Fatalf("unexpected location: %+v", loc)
			}
		})
	}
	for _, accuracy := range []float64{0, 501, 10000} {
		if got := ix.locate(6.48, 7.48, accuracy); got != nil {
			t.Fatalf("rough location claimed: %+v", got)
		}
	}
	if ix.locate(6.0, 7.5, 50) != nil {
		t.Fatal("uncertain state boundary claimed")
	}
	if mappedState("Enugu State") != "Enugu" {
		t.Fatal("state name not normalized")
	}
}

func TestOfflineBoundaryOverlapsAndCorruptInput(t *testing.T) {
	const state = `{"properties":{"name":"Enugu","boundary":"administrative","admin_level":"4"},"geometry":{"type":"Polygon","coordinates":[[[7,6],[8,6],[8,7],[7,7],[7,6]]]}}`
	const one = `{"properties":{"name":"One","place":"suburb"},"geometry":{"type":"Polygon","coordinates":[[[7.4,6.4],[7.6,6.4],[7.6,6.6],[7.4,6.6],[7.4,6.4]]]}}`
	two := strings.Replace(one, "One", "Two", 1)
	ix, err := readBoundaries(strings.NewReader(state + "\n" + one + "\n" + two))
	if err != nil {
		t.Fatal(err)
	}
	if loc := ix.locate(6.5, 7.5, 20); loc == nil || loc.Neighbourhood != "" {
		t.Fatalf("overlap claimed: %+v", loc)
	}
	if _, err := readBoundaries(strings.NewReader(state + "\n{")); err == nil {
		t.Fatal("accepted broken export")
	}
}

func TestOfflineBoundaryRelatedNames(t *testing.T) {
	const state = `{"properties":{"name":"Enugu","boundary":"administrative","admin_level":"4"},"geometry":{"type":"Polygon","coordinates":[[[7,6],[8,6],[8,7],[7,7],[7,6]]]}}`
	const suburb = `{"properties":{"name":"Trans-Ekulu","place":"suburb"},"geometry":{"type":"Polygon","coordinates":[[[7.4,6.4],[7.6,6.4],[7.6,6.6],[7.4,6.6],[7.4,6.4]]]}}`
	duplicate := strings.Replace(suburb, "Trans-Ekulu", "Trans Ekulu", 1)
	layout := strings.Replace(suburb, "Trans-Ekulu", "Ngwu-Agu Layout Trans-Ekulu", 1)
	const local = `{"properties":{"name":"Example Admin","boundary":"administrative","admin_level":"8"},"geometry":{"type":"Polygon","coordinates":[[[7.4,6.4],[7.6,6.4],[7.6,6.6],[7.4,6.6],[7.4,6.4]]]}}`
	ix, err := readBoundaries(strings.NewReader(strings.Join([]string{state, suburb, duplicate, layout, local}, "\n")))
	if err != nil {
		t.Fatal(err)
	}
	got := ix.locate(6.5, 7.5, 20)
	if got == nil || got.Neighbourhood != "Trans-Ekulu" || got.LocalAdmin != "Example Admin" {
		t.Fatalf("expected confirmed shared place name: %+v", got)
	}
}

func denseBoundaryRing(n int) []boundaryPoint {
	r := make([]boundaryPoint, n+1)
	for i := 0; i < n; i++ {
		a := 2 * math.Pi * float64(i) / float64(n)
		r[i] = boundaryPoint{7.5 + .1*math.Cos(a), 6.5 + .1*math.Sin(a)}
	}
	r[n] = r[0]
	return r
}

// Compare the fast box-rejection path to the previous full-distance
// calculation. These intentionally include positions close to the edge.
func TestFastRingMatchesReference(t *testing.T) {
	r := denseBoundaryRing(1000)
	random := rand.New(rand.NewSource(42))
	for i := 0; i < 1000; i++ {
		lat, lng := 6.5+(random.Float64()-.5)*.24, 7.5+(random.Float64()-.5)*.24
		scaleX := 110000 * math.Cos(lat*math.Pi/180)
		radius := 3 + random.Float64()*500
		inside, nearest := false, math.Inf(1)
		for j := 1; j < len(r); j++ {
			ax, ay := (r[j-1][0]-lng)*scaleX, (r[j-1][1]-lat)*110000
			bx, by := (r[j][0]-lng)*scaleX, (r[j][1]-lat)*110000
			if (ay > 0) != (by > 0) && ax+(bx-ax)*(-ay)/(by-ay) > 0 {
				inside = !inside
			}
			dx, dy := bx-ax, by-ay
			u := 0.0
			if d := dx*dx + dy*dy; d > 0 {
				u = max(0, min(1, -(ax*dx+ay*dy)/d))
			}
			nearest = min(nearest, math.Hypot(ax+u*dx, ay+u*dy))
		}
		gotInside, gotNear := ringAt(r, lat, lng, scaleX, radius)
		if gotInside != inside || gotNear != (nearest <= radius) {
			t.Fatalf("fast polygon result disagrees at sample %d", i)
		}
	}
}

func BenchmarkLargePolygonLookup(b *testing.B) {
	r := denseBoundaryRing(50000)
	scaleX := 110000 * math.Cos(6.5*math.Pi/180)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		inside, near := ringAt(r, 6.5, 7.5, scaleX, 20)
		if !inside || near {
			b.Fatal("unexpected polygon result")
		}
	}
}
