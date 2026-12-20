// Package osmpbf reads OpenStreetMap .osm.pbf files with the standard library
// only (T110). It reads what an extract such as Geofabrik's Nigeria file
// holds: zlib or uncompressed blocks, dense nodes, ways and relations.
//
// Blocks are unpacked by several goroutines; the results come back to one
// goroutine, so the caller needs no locks.
package osmpbf

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"runtime"
	"sync"
)

// Tag is one key and value.
type Tag struct{ K, V string }

// Get is the value of key k, or "".
func Get(tags []Tag, k string) string {
	for _, t := range tags {
		if t.K == k {
			return t.V
		}
	}
	return ""
}

// Node is a point. Lat and Lng are degrees, WGS84.
type Node struct {
	ID       int64
	Lat, Lng float64
	Tags     []Tag
}

// Way is a line or an outline: the IDs of its nodes, in order.
type Way struct {
	ID   int64
	Refs []int64
	Tags []Tag
}

// Member is one part of a relation. Type is "node", "way" or "relation".
type Member struct {
	Type, Role string
	ID         int64
}

// Relation groups other elements, such as a boundary.
type Relation struct {
	ID      int64
	Members []Member
	Tags    []Tag
}

// Block is what one part of the file holds, after the filters of Options.
type Block struct {
	Nodes     []Node
	Ways      []Way
	Relations []Relation
}

// Options say what to keep. Filters run on the unpacking goroutines, so they
// must only read shared data.
type Options struct {
	Workers int // 0: one for each CPU
	// KeepNode says whether to keep a node. Nil keeps the nodes with tags.
	KeepNode func(id int64, tagged bool) bool
	// KeepWay and KeepRelation run on the tags; nil keeps none.
	KeepWay      func(tags []Tag) bool
	KeepRelation func(tags []Tag) bool
	// NodesOnly stops reading at the first block of ways: in a sorted file
	// every node comes first.
	NodesOnly bool
}

const (
	maxHeader = 64 << 10
	maxBlob   = 32 << 20 // the format's own limit
)

var errFormat = errors.New("osmpbf: not a valid .osm.pbf file")

// Read reads the whole file and calls fn with each block. fn runs on one
// goroutine; returning an error stops the read. Blocks may come in any order.
func Read(ctx context.Context, r io.Reader, o Options, fn func(*Block) error) error {
	workers := o.Workers
	if workers <= 0 {
		workers = runtime.NumCPU()
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	raw := make(chan []byte, workers)
	done := make(chan *Block, workers)
	errs := make(chan error, workers+1)
	var wg sync.WaitGroup
	sawWays := make(chan struct{})
	var once sync.Once
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for blob := range raw {
				data, err := unpack(blob)
				if err == nil {
					var b *Block
					var ways bool
					b, ways, err = decode(data, o)
					if ways && o.NodesOnly {
						once.Do(func() { close(sawWays) })
					}
					if err == nil {
						select {
						case done <- b:
							continue
						case <-ctx.Done():
							return
						}
					}
				}
				errs <- err
				cancel()
				return
			}
		}()
	}
	go func() {
		defer close(raw)
		br := bufio.NewReaderSize(r, 1<<20)
		header := false
		for ctx.Err() == nil {
			select {
			case <-sawWays:
				return
			default:
			}
			kind, blob, err := next(br)
			if err == io.EOF {
				return
			}
			if err != nil {
				errs <- err
				cancel()
				return
			}
			switch kind {
			case "OSMHeader":
				data, err := unpack(blob)
				if err == nil {
					err = checkHeader(data)
				}
				if err != nil {
					errs <- err
					cancel()
					return
				}
				header = true
			case "OSMData":
				if !header {
					errs <- errFormat
					cancel()
					return
				}
				select {
				case raw <- blob:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	go func() { wg.Wait(); close(done) }()
	var first error
	for b := range done {
		if first == nil {
			if err := fn(b); err != nil {
				first = err
				cancel()
			}
		}
	}
	if first != nil {
		return first
	}
	select {
	case err := <-errs:
		return err
	default:
	}
	return context.Cause(ctx)
}

// next reads one BlobHeader and its Blob.
func next(r io.Reader) (string, []byte, error) {
	var n [4]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		if err == io.ErrUnexpectedEOF {
			return "", nil, errFormat
		}
		return "", nil, err
	}
	size := binary.BigEndian.Uint32(n[:])
	if size == 0 || size > maxHeader {
		return "", nil, errFormat
	}
	head := make([]byte, size)
	if _, err := io.ReadFull(r, head); err != nil {
		return "", nil, errFormat
	}
	var kind string
	var length uint64
	for len(head) > 0 {
		f, err := field(head)
		if err != nil {
			return "", nil, err
		}
		head = f.rest
		switch f.num {
		case 1:
			kind = string(f.bytes)
		case 3:
			length = f.v
		}
	}
	if length == 0 || length > maxBlob {
		return "", nil, errFormat
	}
	blob := make([]byte, length)
	if _, err := io.ReadFull(r, blob); err != nil {
		return "", nil, errFormat
	}
	return kind, blob, nil
}

// unpack gives a Blob's data.
func unpack(blob []byte) ([]byte, error) {
	var rawSize uint64
	var raw, z []byte
	for len(blob) > 0 {
		f, err := field(blob)
		if err != nil {
			return nil, err
		}
		blob = f.rest
		switch f.num {
		case 1:
			raw = f.bytes
		case 2:
			rawSize = f.v
		case 3:
			z = f.bytes
		case 4, 5, 6, 7:
			return nil, errors.New("osmpbf: the file uses a compression this reader doesn't know; use a zlib file such as Geofabrik's")
		}
	}
	if raw != nil {
		return raw, nil
	}
	if z == nil || rawSize > maxBlob {
		return nil, errFormat
	}
	zr, err := zlib.NewReader(bytes.NewReader(z))
	if err != nil {
		return nil, errFormat
	}
	out := make([]byte, 0, rawSize)
	buf := bytes.NewBuffer(out)
	if _, err := io.Copy(buf, io.LimitReader(zr, maxBlob+1)); err != nil {
		return nil, errFormat
	}
	if buf.Len() > maxBlob {
		return nil, errFormat
	}
	return buf.Bytes(), nil
}

// checkHeader refuses files that need something this reader can't do.
func checkHeader(data []byte) error {
	for len(data) > 0 {
		f, err := field(data)
		if err != nil {
			return err
		}
		data = f.rest
		if f.num == 4 {
			switch s := string(f.bytes); s {
			case "OsmSchema-V0.6", "DenseNodes":
			default:
				return fmt.Errorf("osmpbf: the file needs %q, which this reader can't do", s)
			}
		}
	}
	return nil
}

// decode reads a PrimitiveBlock. ways says whether it holds ways or relations.
func decode(data []byte, o Options) (b *Block, ways bool, err error) {
	var strs []string
	var groups [][]byte
	gran, latOff, lonOff := int64(100), int64(0), int64(0)
	for len(data) > 0 {
		f, err := field(data)
		if err != nil {
			return nil, false, err
		}
		data = f.rest
		switch f.num {
		case 1:
			st := f.bytes
			for len(st) > 0 {
				g, err := field(st)
				if err != nil {
					return nil, false, err
				}
				st = g.rest
				if g.num == 1 {
					strs = append(strs, string(g.bytes))
				}
			}
		case 2:
			groups = append(groups, f.bytes)
		case 17:
			gran = int64(f.v)
		case 19:
			latOff = int64(f.v)
		case 20:
			lonOff = int64(f.v)
		}
	}
	str := func(i uint64) (string, error) {
		if i >= uint64(len(strs)) {
			return "", errFormat
		}
		return strs[i], nil
	}
	tags := func(keys, vals []uint64) ([]Tag, error) {
		if len(keys) != len(vals) {
			return nil, errFormat
		}
		out := make([]Tag, 0, len(keys))
		for i := range keys {
			k, err := str(keys[i])
			if err != nil {
				return nil, err
			}
			v, err := str(vals[i])
			if err != nil {
				return nil, err
			}
			out = append(out, Tag{k, v})
		}
		return out, nil
	}
	deg := func(off, v int64) float64 { return float64(off+gran*v) * 1e-9 }
	keepNode := o.KeepNode
	if keepNode == nil {
		keepNode = func(_ int64, tagged bool) bool { return tagged }
	}
	b = &Block{}
	for _, g := range groups {
		for len(g) > 0 {
			f, err := field(g)
			if err != nil {
				return nil, false, err
			}
			g = f.rest
			switch f.num {
			case 1: // a plain node
				var n Node
				var keys, vals []uint64
				var lat, lon int64
				for m := f.bytes; len(m) > 0; {
					h, err := field(m)
					if err != nil {
						return nil, false, err
					}
					m = h.rest
					switch h.num {
					case 1:
						n.ID = zig(h.v)
					case 2:
						keys, err = packed(h.bytes)
					case 3:
						vals, err = packed(h.bytes)
					case 8:
						lat = zig(h.v)
					case 9:
						lon = zig(h.v)
					}
					if err != nil {
						return nil, false, err
					}
				}
				if keepNode(n.ID, len(keys) > 0) {
					if n.Tags, err = tags(keys, vals); err != nil {
						return nil, false, err
					}
					n.Lat, n.Lng = deg(latOff, lat), deg(lonOff, lon)
					b.Nodes = append(b.Nodes, n)
				}
			case 2:
				if err := dense(b, f.bytes, keepNode, str, func(lat, lon int64) (float64, float64) { return deg(latOff, lat), deg(lonOff, lon) }); err != nil {
					return nil, false, err
				}
			case 3:
				ways = true
				if o.KeepWay == nil {
					continue
				}
				var w Way
				var keys, vals []uint64
				for m := f.bytes; len(m) > 0; {
					h, err := field(m)
					if err != nil {
						return nil, false, err
					}
					m = h.rest
					switch h.num {
					case 1:
						w.ID = int64(h.v)
					case 2:
						keys, err = packed(h.bytes)
					case 3:
						vals, err = packed(h.bytes)
					case 8:
						var d []uint64
						if d, err = packed(h.bytes); err == nil {
							w.Refs = make([]int64, len(d))
							var at int64
							for i, x := range d {
								at += zig(x)
								w.Refs[i] = at
							}
						}
					}
					if err != nil {
						return nil, false, err
					}
				}
				if len(keys) == 0 {
					continue
				}
				if w.Tags, err = tags(keys, vals); err != nil {
					return nil, false, err
				}
				if o.KeepWay(w.Tags) {
					b.Ways = append(b.Ways, w)
				}
			case 4:
				ways = true
				if o.KeepRelation == nil {
					continue
				}
				var rel Relation
				var keys, vals, roles, ids, types []uint64
				for m := f.bytes; len(m) > 0; {
					h, err := field(m)
					if err != nil {
						return nil, false, err
					}
					m = h.rest
					switch h.num {
					case 1:
						rel.ID = int64(h.v)
					case 2:
						keys, err = packed(h.bytes)
					case 3:
						vals, err = packed(h.bytes)
					case 8:
						roles, err = packed(h.bytes)
					case 9:
						ids, err = packed(h.bytes)
					case 10:
						types, err = packed(h.bytes)
					}
					if err != nil {
						return nil, false, err
					}
				}
				if len(keys) == 0 {
					continue
				}
				if rel.Tags, err = tags(keys, vals); err != nil {
					return nil, false, err
				}
				if !o.KeepRelation(rel.Tags) {
					continue
				}
				if len(roles) != len(ids) || len(types) != len(ids) {
					return nil, false, errFormat
				}
				var at int64
				for i := range ids {
					at += zig(ids[i])
					role, err := str(roles[i])
					if err != nil {
						return nil, false, err
					}
					kind := [...]string{"node", "way", "relation"}
					if types[i] > 2 {
						return nil, false, errFormat
					}
					rel.Members = append(rel.Members, Member{Type: kind[types[i]], Role: role, ID: at})
				}
				b.Relations = append(b.Relations, rel)
			}
		}
	}
	return b, ways, nil
}

func dense(b *Block, data []byte, keep func(int64, bool) bool, str func(uint64) (string, error), deg func(lat, lon int64) (float64, float64)) error {
	var ids, lats, lons, kv []uint64
	for len(data) > 0 {
		f, err := field(data)
		if err != nil {
			return err
		}
		data = f.rest
		switch f.num {
		case 1:
			ids, err = packed(f.bytes)
		case 8:
			lats, err = packed(f.bytes)
		case 9:
			lons, err = packed(f.bytes)
		case 10:
			kv, err = packed(f.bytes)
		}
		if err != nil {
			return err
		}
	}
	if len(lats) != len(ids) || len(lons) != len(ids) {
		return errFormat
	}
	var id, lat, lon int64
	j := 0
	for i := range ids {
		id += zig(ids[i])
		lat += zig(lats[i])
		lon += zig(lons[i])
		start := j
		for j < len(kv) && kv[j] != 0 {
			j += 2
		}
		if j > len(kv) {
			return errFormat
		}
		end := j
		if j < len(kv) {
			j++ // the 0 after each node's tags
		}
		if !keep(id, end > start) {
			continue
		}
		n := Node{ID: id}
		n.Lat, n.Lng = deg(lat, lon)
		for k := start; k+1 < end; k += 2 {
			key, err := str(kv[k])
			if err != nil {
				return err
			}
			val, err := str(kv[k+1])
			if err != nil {
				return err
			}
			n.Tags = append(n.Tags, Tag{key, val})
		}
		b.Nodes = append(b.Nodes, n)
	}
	return nil
}

// ---- protocol buffers, the little this format needs ----

type pf struct {
	num   int
	v     uint64
	bytes []byte
	rest  []byte
}

func field(b []byte) (pf, error) {
	key, n := binary.Uvarint(b)
	if n <= 0 {
		return pf{}, errFormat
	}
	b = b[n:]
	f := pf{num: int(key >> 3)}
	switch key & 7 {
	case 0:
		v, n := binary.Uvarint(b)
		if n <= 0 {
			return pf{}, errFormat
		}
		f.v, f.rest = v, b[n:]
	case 1:
		if len(b) < 8 {
			return pf{}, errFormat
		}
		f.v, f.rest = binary.LittleEndian.Uint64(b), b[8:]
	case 2:
		l, n := binary.Uvarint(b)
		if n <= 0 || l > uint64(len(b)-n) {
			return pf{}, errFormat
		}
		f.bytes, f.rest = b[n:n+int(l)], b[n+int(l):]
	case 5:
		if len(b) < 4 {
			return pf{}, errFormat
		}
		f.v, f.rest = uint64(binary.LittleEndian.Uint32(b)), b[4:]
	default:
		return pf{}, errFormat
	}
	return f, nil
}

func packed(b []byte) ([]uint64, error) {
	out := make([]uint64, 0, len(b)/2)
	for len(b) > 0 {
		v, n := binary.Uvarint(b)
		if n <= 0 {
			return nil, errFormat
		}
		out = append(out, v)
		b = b[n:]
	}
	return out, nil
}

func zig(v uint64) int64 { return int64(v>>1) ^ -int64(v&1) }
