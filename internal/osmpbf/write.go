package osmpbf

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"io"
	"math"
)

// Writer makes small .osm.pbf files: for tests, and for cutting a pilot area
// out of a big file. Nodes must all come before ways, and ways before
// relations, as in every sorted extract.
type Writer struct {
	w         io.Writer
	err       error
	nodes     []Node
	ways      []Way
	relations []Relation
	header    bool
}

// NewWriter starts a file.
func NewWriter(w io.Writer) *Writer { return &Writer{w: w} }

const perBlock = 8000

// Node adds a node.
func (w *Writer) Node(n Node) {
	w.nodes = append(w.nodes, n)
	if len(w.nodes) == perBlock {
		w.flush()
	}
}

// Way adds a way.
func (w *Writer) Way(x Way) {
	if len(w.nodes) > 0 {
		w.flush()
	}
	w.ways = append(w.ways, x)
	if len(w.ways) == perBlock {
		w.flush()
	}
}

// Relation adds a relation.
func (w *Writer) Relation(r Relation) {
	if len(w.nodes)+len(w.ways) > 0 {
		w.flush()
	}
	w.relations = append(w.relations, r)
	if len(w.relations) == perBlock {
		w.flush()
	}
}

// Close writes what is left. It doesn't close the underlying writer.
func (w *Writer) Close() error {
	w.flush()
	if !w.header {
		w.writeHeader()
	}
	return w.err
}

func (w *Writer) writeHeader() {
	var h pb
	h.str(4, "OsmSchema-V0.6")
	h.str(4, "DenseNodes")
	h.str(16, "hms")
	w.blob("OSMHeader", h.b)
	w.header = true
}

func (w *Writer) flush() {
	if w.err != nil || len(w.nodes)+len(w.ways)+len(w.relations) == 0 {
		return
	}
	if !w.header {
		w.writeHeader()
	}
	strs := []string{""}
	at := map[string]uint64{"": 0}
	s := func(v string) uint64 {
		if i, ok := at[v]; ok {
			return i
		}
		at[v] = uint64(len(strs))
		strs = append(strs, v)
		return at[v]
	}
	var group pb
	if len(w.nodes) > 0 {
		var ids, lats, lons, kv []uint64
		var id, lat, lon int64
		for _, n := range w.nodes {
			la, lo := int64(math.Round(n.Lat*1e7)), int64(math.Round(n.Lng*1e7))
			ids, lats, lons = append(ids, unzig(n.ID-id)), append(lats, unzig(la-lat)), append(lons, unzig(lo-lon))
			id, lat, lon = n.ID, la, lo
			for _, t := range n.Tags {
				kv = append(kv, s(t.K), s(t.V))
			}
			kv = append(kv, 0)
		}
		var d pb
		d.packed(1, ids)
		d.packed(8, lats)
		d.packed(9, lons)
		d.packed(10, kv)
		group.msg(2, d.b)
	}
	for _, x := range w.ways {
		var m pb
		m.num(1, uint64(x.ID))
		keys, vals := tagIDs(x.Tags, s)
		m.packed(2, keys)
		m.packed(3, vals)
		var refs []uint64
		var prev int64
		for _, r := range x.Refs {
			refs = append(refs, unzig(r-prev))
			prev = r
		}
		m.packed(8, refs)
		group.msg(3, m.b)
	}
	for _, r := range w.relations {
		var m pb
		m.num(1, uint64(r.ID))
		keys, vals := tagIDs(r.Tags, s)
		m.packed(2, keys)
		m.packed(3, vals)
		var roles, ids, types []uint64
		var prev int64
		for _, x := range r.Members {
			roles, ids = append(roles, s(x.Role)), append(ids, unzig(x.ID-prev))
			prev = x.ID
			types = append(types, map[string]uint64{"node": 0, "way": 1, "relation": 2}[x.Type])
		}
		m.packed(8, roles)
		m.packed(9, ids)
		m.packed(10, types)
		group.msg(4, m.b)
	}
	var table pb
	for _, v := range strs {
		table.str(1, v)
	}
	var block pb
	block.msg(1, table.b)
	block.msg(2, group.b)
	block.num(17, 100)
	w.blob("OSMData", block.b)
	w.nodes, w.ways, w.relations = nil, nil, nil
}

func tagIDs(tags []Tag, s func(string) uint64) (keys, vals []uint64) {
	for _, t := range tags {
		keys, vals = append(keys, s(t.K)), append(vals, s(t.V))
	}
	return keys, vals
}

func (w *Writer) blob(kind string, data []byte) {
	if w.err != nil {
		return
	}
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write(data)
	zw.Close()
	var blob pb
	blob.num(2, uint64(len(data)))
	blob.msg(3, z.Bytes())
	var head pb
	head.str(1, kind)
	head.num(3, uint64(len(blob.b)))
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(head.b)))
	for _, part := range [][]byte{n[:], head.b, blob.b} {
		if _, err := w.w.Write(part); err != nil {
			w.err = err
			return
		}
	}
}

type pb struct{ b []byte }

func (p *pb) key(num, kind int) { p.b = binary.AppendUvarint(p.b, uint64(num<<3|kind)) }
func (p *pb) num(num int, v uint64) {
	p.key(num, 0)
	p.b = binary.AppendUvarint(p.b, v)
}
func (p *pb) msg(num int, b []byte) {
	p.key(num, 2)
	p.b = binary.AppendUvarint(p.b, uint64(len(b)))
	p.b = append(p.b, b...)
}
func (p *pb) str(num int, s string) { p.msg(num, []byte(s)) }
func (p *pb) packed(num int, v []uint64) {
	if len(v) == 0 {
		return
	}
	var b []byte
	for _, x := range v {
		b = binary.AppendUvarint(b, x)
	}
	p.msg(num, b)
}

func unzig(v int64) uint64 { return uint64(v<<1) ^ uint64(v>>63) }
