package cloud

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"io"
	"math"
	"time"

	"hms/internal/guide"
)

// Reading the hotels and landmarks out of our own map file (T90). The closest
// squares hold them in the layer "pois"; our pages never get that layer.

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

// poisOf gives the named points of one square.
func poisOf(z, x, y int, packed []byte) ([]guide.MapPlace, error) {
	zr, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, errTile
	}
	tile, err := io.ReadAll(io.LimitReader(zr, 4*mapMaxTile))
	if err != nil {
		return nil, errTile
	}
	var out []guide.MapPlace
	for len(tile) > 0 {
		num, _, layer, rest, err := field(tile)
		if err != nil {
			return nil, err
		}
		tile = rest
		if num != 3 {
			continue
		}
		name, extent := "", uint64(4096)
		var features [][]byte
		var keys, values []string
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
				features = append(features, body)
			case 3:
				keys = append(keys, string(body))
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
				values = append(values, v)
			case 5:
				if _, n := binary.Uvarint(raw); n > 0 {
					extent, _ = binary.Uvarint(raw[n:])
				}
			}
		}
		if name != "pois" || extent == 0 {
			continue
		}
		for _, f := range features {
			var tags, shape []uint64
			for len(f) > 0 {
				num, _, body, rest, err := field(f)
				if err != nil {
					return nil, err
				}
				f = rest
				if num == 2 {
					tags, err = numbers(body)
				} else if num == 4 {
					shape, err = numbers(body)
				}
				if err != nil {
					return nil, err
				}
			}
			var p guide.MapPlace
			english := ""
			for i := 0; i+1 < len(tags); i += 2 {
				if tags[i] >= uint64(len(keys)) || tags[i+1] >= uint64(len(values)) {
					return nil, errTile
				}
				switch v := values[tags[i+1]]; keys[tags[i]] {
				case "name":
					p.Name = v
				case "name:en":
					english = v
				case "kind":
					p.Kind = v
				}
			}
			if p.Name == "" {
				p.Name = english
			}
			if len(shape) < 3 || shape[0]&7 != 1 || p.Name == "" {
				continue
			}
			turn := func(v uint64) float64 { return float64(int64(v>>1) ^ -int64(v&1)) }
			a, b := turn(shape[1])/float64(extent), turn(shape[2])/float64(extent)
			if a < 0 || a >= 1 || b < 0 || b >= 1 {
				continue // it belongs to the square next to this one
			}
			side := float64(uint64(1) << z)
			p.Lng = (float64(x)+a)/side*360 - 180
			p.Lat = math.Atan(math.Sinh(math.Pi*(1-2*(float64(y)+b)/side))) * 180 / math.Pi
			out = append(out, p)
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
