package cloud

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"sync"
)

// Smaller map squares (T76). The map file holds shops, landmarks and names in
// dozens of languages that our pages never draw; on a phone they were about
// half of each download. slimTile leaves out what isn't drawn and touches
// nothing else: shapes are copied as they are.
//
// Layout: https://github.com/mapbox/vector-tile-spec/tree/master/2.1

// What protomaps-leaflet's built-in style reads.
var (
	drawnLayers = []string{"boundaries", "buildings", "earth", "landcover", "landuse", "places", "roads", "water"}
	drawnKeys   = []string{"kind", "kind_detail", "min_zoom", "name", "name:en", "population_rank"}
)

const buildingsFrom = 15 // only the closest squares keep the outlines of buildings

var errTile = errors.New("map tile is damaged")

// field reads one protobuf field: its number, its raw bytes (tag included)
// and, for a length-delimited one, its content.
func field(b []byte) (num uint64, raw, body, rest []byte, err error) {
	tag, n := binary.Uvarint(b)
	if n <= 0 {
		return 0, nil, nil, nil, errTile
	}
	end := n
	switch tag & 7 {
	case 0:
		_, k := binary.Uvarint(b[n:])
		if k <= 0 {
			return 0, nil, nil, nil, errTile
		}
		end += k
	case 1:
		end += 8
	case 5:
		end += 4
	case 2:
		size, k := binary.Uvarint(b[n:])
		if k <= 0 || size > uint64(len(b)-n-k) {
			return 0, nil, nil, nil, errTile
		}
		end += k + int(size)
		body = b[n+k : end]
	default:
		return 0, nil, nil, nil, errTile
	}
	if end > len(b) {
		return 0, nil, nil, nil, errTile
	}
	return tag >> 3, b[:end], body, b[end:], nil
}

func appendField(out []byte, num uint64, body []byte) []byte {
	out = binary.AppendUvarint(out, num<<3|2)
	out = binary.AppendUvarint(out, uint64(len(body)))
	return append(out, body...)
}

var squeezers = sync.Pool{New: func() any { w, _ := gzip.NewWriterLevel(io.Discard, 7); return w }}

// slimTile takes and gives a gzipped square.
func slimTile(z int, packed []byte) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, err
	}
	tile, err := io.ReadAll(io.LimitReader(r, 4*mapMaxTile))
	if err != nil {
		return nil, err
	}
	var out []byte
	for len(tile) > 0 {
		num, _, body, rest, err := field(tile)
		if err != nil {
			return nil, err
		}
		tile = rest
		if num != 3 {
			continue
		}
		layer, err := slimLayer(z, body)
		if err != nil {
			return nil, err
		}
		if layer != nil {
			out = appendField(out, 3, layer)
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	var small bytes.Buffer
	w := squeezers.Get().(*gzip.Writer) // each has most of a megabyte: not a new one for every square
	w.Reset(&small)
	w.Write(out)
	w.Close()
	squeezers.Put(w)
	return small.Bytes(), nil
}

// slimLayer gives nil for a layer that isn't drawn.
func slimLayer(z int, b []byte) ([]byte, error) {
	var name string
	var keys []string
	var values, features [][]byte
	var other []byte // the version and the size of the grid
	for len(b) > 0 {
		num, raw, body, rest, err := field(b)
		if err != nil {
			return nil, err
		}
		b = rest
		switch num {
		case 1:
			name = string(body)
		case 2:
			features = append(features, body)
		case 3:
			keys = append(keys, string(body))
		case 4:
			values = append(values, body)
		default:
			other = append(other, raw...)
		}
	}
	if !slices.Contains(drawnLayers, name) || name == "buildings" && z < buildingsFrom {
		return nil, nil
	}
	out := appendField(nil, 1, []byte(name))
	newKey, newValue := map[uint64]uint64{}, map[uint64]uint64{}
	var keptKeys, keptValues []uint64
	number := func(seen map[uint64]uint64, list *[]uint64, old uint64) uint64 {
		n, ok := seen[old]
		if !ok {
			n = uint64(len(*list))
			seen[old], *list = n, append(*list, old)
		}
		return n
	}
	var feature, tags []byte
	for _, f := range features {
		feature, tags = feature[:0], tags[:0]
		for len(f) > 0 {
			num, raw, body, rest, err := field(f)
			if err != nil {
				return nil, err
			}
			f = rest
			switch num {
			case 1: // the feature's number, which nothing uses
			case 2: // pairs: a key's place in the list, a value's place
				for len(body) > 0 {
					k, n := binary.Uvarint(body)
					if n <= 0 {
						return nil, errTile
					}
					v, m := binary.Uvarint(body[n:])
					if m <= 0 || k >= uint64(len(keys)) || v >= uint64(len(values)) {
						return nil, errTile
					}
					body = body[n+m:]
					if slices.Contains(drawnKeys, keys[k]) {
						tags = binary.AppendUvarint(tags, number(newKey, &keptKeys, k))
						tags = binary.AppendUvarint(tags, number(newValue, &keptValues, v))
					}
				}
			default: // the kind of shape, and the shape
				feature = append(feature, raw...)
			}
		}
		if len(tags) > 0 {
			feature = appendField(feature, 2, tags)
		}
		out = appendField(out, 2, feature)
	}
	for _, k := range keptKeys {
		out = appendField(out, 3, []byte(keys[k]))
	}
	for _, v := range keptValues {
		out = appendField(out, 4, values[v])
	}
	return append(out, other...), nil
}
