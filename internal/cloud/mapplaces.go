package cloud

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"io"
	"math"
	"slices"
	"time"

	"hms/internal/guide"
)

// Reading the hotels and landmarks out of our own map file (T90). The closest
// squares hold them in the layer "pois"; our pages never get that layer.
// Since T109 also towns and neighbourhoods, and the roads beside each hotel.

// tileAt is where a square is: tileID backwards.
func tileAt(z int, id uint64) (x, y int) {
	d := id - (uint64(1)<<(2*z)-1)/3
	for s := 1; s < 1<<z; s <<= 1 {
		rx := int(d/2) & 1
		ry := int(d^uint64(rx)) & 1
		if ry == 0 {
			if rx == 1 {
				x, y = s-1-x, s-1-y
			}
			x, y = y, x
		}
		x, y = x+s*rx, y+s*ry
		d /= 4
	}
	return x, y
}

// numbers reads packed numbers.
func numbers(b []byte) ([]uint64, error) {
	var out []uint64
	for len(b) > 0 {
		v, n := binary.Uvarint(b)
		if n <= 0 {
			return nil, errTile
		}
		out = append(out, v)
		b = b[n:]
	}
	return out, nil
}

// mapLayer is one layer of a square, its features still packed.
type mapLayer struct {
	extent       uint64
	features     [][]byte
	keys, values []string
}

// layersOf opens the layers we read: points of interest, towns and
// neighbourhoods, and roads.
func layersOf(packed []byte) (map[string]mapLayer, error) {
	zr, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, errTile
	}
	tile, err := io.ReadAll(io.LimitReader(zr, 4*mapMaxTile))
	if err != nil {
		return nil, errTile
	}
	out := map[string]mapLayer{}
	for len(tile) > 0 {
		num, _, layer, rest, err := field(tile)
		if err != nil {
			return nil, err
		}
		tile = rest
		if num != 3 {
			continue
		}
		name, l := "", mapLayer{extent: 4096}
		for len(layer) > 0 {
			num, raw, body, rest, err := field(layer)
			if err != nil {
				return nil, err
			}
			layer = rest
			switch num {
			case 1:
				name = string(body)
			case 2:
				l.features = append(l.features, body)
			case 3:
				l.keys = append(l.keys, string(body))
			case 4:
				v := ""
				for len(body) > 0 {
					n, _, text, rest, err := field(body)
					if err != nil {
						return nil, err
					}
					if n == 1 {
						v = string(text)
					}
					body = rest
				}
				l.values = append(l.values, v)
			case 5:
				if _, n := binary.Uvarint(raw); n > 0 {
					l.extent, _ = binary.Uvarint(raw[n:])
				}
			}
		}
		if l.extent > 0 && (name == "pois" || name == "places" || name == "roads") {
			out[name] = l
		}
	}
	return out, nil
}

// feature reads one thing of a layer: what it is called, what it is, and its
// shape as the format packs it.
func (l mapLayer) feature(f []byte) (name, kind string, shape []uint64, err error) {
	var tags []uint64
	for len(f) > 0 {
		num, _, body, rest, err := field(f)
		if err != nil {
			return "", "", nil, err
		}
		f = rest
		if num == 2 {
			tags, err = numbers(body)
		} else if num == 4 {
			shape, err = numbers(body)
		}
		if err != nil {
			return "", "", nil, err
		}
	}
	english, detail := "", ""
	for i := 0; i+1 < len(tags); i += 2 {
		if tags[i] >= uint64(len(l.keys)) || tags[i+1] >= uint64(len(l.values)) {
			return "", "", nil, errTile
		}
		switch v := l.values[tags[i+1]]; l.keys[tags[i]] {
		case "name":
			name = v
		case "name:en":
			english = v
		case "kind":
			kind = v
		case "kind_detail":
			detail = v
		}
	}
	if name == "" {
		name = english
	}
	if kind == "locality" { // a city, a town or a village: the detail says which
		kind = detail
	}
	return name, kind, shape, nil
}

func unzig(v uint64) float64 { return float64(int64(v>>1) ^ -int64(v&1)) }

// lines gives the corners of each line of a road, as parts of the square.
func (l mapLayer) lines(shape []uint64) [][][2]float64 {
	var out [][][2]float64
	x, y := 0., 0.
	for i := 0; i < len(shape); {
		what, n := shape[i]&7, int(shape[i]>>3)
		i++
		if what != 1 && what != 2 || n < 1 || n > (len(shape)-i)/2 {
			break
		}
		for ; n > 0; n-- {
			x, y = x+unzig(shape[i]), y+unzig(shape[i+1])
			i += 2
			p := [2]float64{x / float64(l.extent), y / float64(l.extent)}
			if what == 1 {
				out = append(out, [][2]float64{p})
			} else if len(out) > 0 {
				out[len(out)-1] = append(out[len(out)-1], p)
			}
		}
	}
	return out
}

// beside is how far a point is from a piece of road.
func beside(p, a, b [2]float64) float64 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	t := 0.
	if d := dx*dx + dy*dy; d > 0 {
		t = max(0, min(1, ((p[0]-a[0])*dx+(p[1]-a[1])*dy)/d))
	}
	return math.Hypot(p[0]-a[0]-t*dx, p[1]-a[1]-t*dy)
}

// byRoad is how near, in metres, a road must be to a hotel on the map to
// count as one it stands on.
const byRoad = 300

// poisOf gives the named places of one square. A hotel comes with the names
// of the roads beside it.
func poisOf(z, x, y int, packed []byte) ([]guide.MapPlace, error) {
	layers, err := layersOf(packed)
	if err != nil {
		return nil, err
	}
	var out []guide.MapPlace
	var at [][2]float64
	stay := false
	side := float64(uint64(1) << z)
	for _, which := range []string{"pois", "places"} {
		l := layers[which]
		for _, f := range l.features {
			var p guide.MapPlace
			var shape []uint64
			if p.Name, p.Kind, shape, err = l.feature(f); err != nil {
				return nil, err
			}
			if len(shape) < 3 || shape[0]&7 != 1 || p.Name == "" {
				continue
			}
			a, b := unzig(shape[1])/float64(l.extent), unzig(shape[2])/float64(l.extent)
			if a < 0 || a >= 1 || b < 0 || b >= 1 {
				continue // it belongs to the square next to this one
			}
			p.Lng = (float64(x)+a)/side*360 - 180
			p.Lat = math.Atan(math.Sinh(math.Pi*(1-2*(float64(y)+b)/side))) * 180 / math.Pi
			stay = stay || p.Stay()
			out, at = append(out, p), append(at, [2]float64{a, b})
		}
	}
	if !stay { // roads matter only beside a hotel
		return out, nil
	}
	l := layers["roads"]
	near := byRoad / (40075016 / side * math.Cos(out[0].Lat*math.Pi/180)) // as a part of the square
	for _, f := range l.features {
		name, _, shape, err := l.feature(f)
		if err != nil {
			return nil, err
		}
		if name == "" {
			continue
		}
		lines := l.lines(shape)
		for i := range out {
			if !out[i].Stay() || len(out[i].Streets) >= 12 || slices.Contains(out[i].Streets, name) {
				continue
			}
		road:
			for _, c := range lines {
				for j := 1; j < len(c); j++ {
					if beside(at[i], c[j-1], c[j]) <= near {
						out[i].Streets = append(out[i].Streets, name)
						break road
					}
				}
			}
		}
	}
	return out, nil
}

// Places reads every closest square once. It rests as long as it works, so
// the rest of the server has the processor too.
func (m *ownMap) Places(ctx context.Context) ([]guide.MapPlace, error) {
	z := m.MaxZoom
	first, last := (uint64(1)<<(2*z)-1)/3, (uint64(1)<<(2*(z+1))-1)/3
	var out []guide.MapPlace
	worked := time.Now()
	n := 0
	var walk func([]mapEntry, int) error
	walk = func(list []mapEntry, depth int) error {
		for i, e := range list {
			if e.id >= last || e.run > 0 && e.id < first || e.run == 0 && i+1 < len(list) && list[i+1].id <= first {
				continue
			}
			if e.run == 0 {
				if depth > 3 {
					return errTile
				}
				leaf, err := m.directory(m.leafAt+e.offset, uint64(e.length))
				if err != nil {
					return err
				}
				if err := walk(leaf, depth+1); err != nil {
					return err
				}
				continue
			}
			if e.run > 1 || e.length > mapMaxTile { // the same empty square many times: sea, or forest
				continue
			}
			b := make([]byte, e.length)
			if _, err := m.f.ReadAt(b, int64(m.dataAt+e.offset)); err != nil {
				return err
			}
			x, y := tileAt(z, e.id)
			list, err := poisOf(z, x, y, b)
			if err != nil {
				continue // one damaged square doesn't lose the others
			}
			for _, p := range list {
				if p.Wanted() {
					out = append(out, p)
				}
			}
			if n++; n%200 == 0 {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(time.Since(worked)):
				}
				worked = time.Now()
			}
		}
		return nil
	}
	return out, walk(m.root, 0)
}
