package cloud

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Our own map (T75). The VPS keeps one file with the whole map of Nigeria
// (PMTiles, cut from the free Protomaps build of OpenStreetMap) and hands out
// small squares of it, so no outside map service is asked and no visitor's
// position leaves the platform. Without a good file, pages use the picture
// map at HMS_MAP_TILE_URL as before.
//
// The file format is https://github.com/protomaps/PMTiles/blob/main/spec/v3/spec.md

const (
	mapHeader     = 127
	mapMaxDir     = 32 << 20 // an unpacked directory; a real one is about 1 MB
	mapMaxTile    = 8 << 20
	mapLeavesKept = 8        // directories kept unpacked in memory, about 1 MB each
	mapTilesKept  = 24 << 20 // bytes of ready squares kept in memory: the busy areas
)

type mapEntry struct {
	id, offset uint64
	length     uint32
	run        uint32 // 0: this entry points at another directory
}

// ownMap is one open map file.
type ownMap struct {
	f                      *os.File
	Version                string
	size                   int64
	mod                    time.Time
	leafAt, dataAt         uint64
	MaxZoom                int
	West, South, East, Nth float64
	root                   []mapEntry

	mu     sync.Mutex
	leaves map[uint64][]mapEntry
	ready  map[uint64][]byte // squares as sent (slimtile.go)
	held   int
}

// mapFile is where the map is: <data>/map/nigeria.pmtiles, or HMS_MAP_FILE.
// "off" turns our own map off.
func (s *Server) mapFile() string {
	if p := strings.TrimSpace(os.Getenv("HMS_MAP_FILE")); p != "" {
		if p == "off" {
			return ""
		}
		return p
	}
	return filepath.Join(s.cfg.DataDir, "map", "nigeria.pmtiles")
}

// ourMap is the map file as it is now, or nil without a good one. It looks at
// the file's date each time, so a new map shows with no restart.
func (s *Server) ourMap() *ownMap {
	path := s.mapFile()
	if path == "" {
		return nil
	}
	st, err := os.Stat(path)
	s.mapMu.Lock()
	defer s.mapMu.Unlock()
	if err != nil {
		s.mapNow, s.mapBad = nil, time.Time{}
		return nil
	}
	if m := s.mapNow; m != nil && m.size == st.Size() && m.mod.Equal(st.ModTime()) {
		return m
	}
	if s.mapBad.Equal(st.ModTime()) { // already found to be damaged
		return nil
	}
	m, err := openMap(path)
	if err != nil {
		s.mapNow, s.mapBad = nil, st.ModTime()
		s.log.Error("our own map can't be used; showing the outside map", "file", path, "err", err)
		return nil
	}
	// The replaced file closes itself once no request is reading it.
	s.mapNow, s.mapBad = m, time.Time{}
	return m
}

func openMap(path string) (*ownMap, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	m, err := readMap(f)
	if err != nil {
		f.Close()
		return nil, err
	}
	return m, nil
}

func readMap(f *os.File) (*ownMap, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	h := make([]byte, mapHeader)
	if _, err := f.ReadAt(h, 0); err != nil {
		return nil, errors.New("not a map file: too short")
	}
	if string(h[:7]) != "PMTiles" || h[7] != 3 {
		return nil, errors.New("not a PMTiles version 3 file")
	}
	// 2 is gzip, for directories and tiles; tile type 1 is vector.
	if h[97] != 2 || h[98] != 2 || h[99] != 1 {
		return nil, errors.New("the map must hold gzipped vector tiles")
	}
	u := func(at int) uint64 { return binary.LittleEndian.Uint64(h[at:]) }
	deg := func(at int) float64 { return float64(int32(binary.LittleEndian.Uint32(h[at:]))) / 1e7 }
	size := uint64(st.Size())
	for _, at := range []int{8, 40, 56} { // root directory, other directories, tiles
		if u(at) > size || u(at+8) > size-u(at) {
			return nil, errors.New("the map file is cut short")
		}
	}
	m := &ownMap{f: f, size: st.Size(), mod: st.ModTime(), Version: fmt.Sprintf("%x-%x-2", st.ModTime().Unix(), st.Size()),
		leafAt: u(40), dataAt: u(56), MaxZoom: int(h[101]), West: deg(102), South: deg(106), East: deg(110), Nth: deg(114),
		leaves: map[uint64][]mapEntry{}, ready: map[uint64][]byte{}}
	if m.MaxZoom < 1 || m.MaxZoom > 20 {
		return nil, errors.New("the map has no usable zoom levels")
	}
	if m.root, err = m.directory(u(8), u(16)); err != nil {
		return nil, err
	}
	if len(m.root) == 0 {
		return nil, errors.New("the map is empty")
	}
	return m, nil
}

// directory reads one gzipped list of entries.
func (m *ownMap) directory(offset, length uint64) ([]mapEntry, error) {
	if length > mapMaxDir {
		return nil, errors.New("map directory too large")
	}
	z, err := gzip.NewReader(io.NewSectionReader(m.f, int64(offset), int64(length)))
	if err != nil {
		return nil, fmt.Errorf("map directory: %w", err)
	}
	r := bufio.NewReader(io.LimitReader(z, mapMaxDir))
	var bad error
	next := func() uint64 {
		v, e := binary.ReadUvarint(r)
		if e != nil && bad == nil {
			bad = fmt.Errorf("map directory: %w", e)
		}
		return v
	}
	n := next()
	if bad != nil || n > mapMaxDir/4 { // every entry takes at least four bytes
		return nil, errors.New("map directory is damaged")
	}
	list := make([]mapEntry, n)
	var id uint64
	for i := range list {
		id += next()
		list[i].id = id
	}
	for i := range list {
		list[i].run = uint32(next())
	}
	for i := range list {
		list[i].length = uint32(next())
	}
	for i := range list {
		if v := next(); v > 0 {
			list[i].offset = v - 1
		} else if i > 0 { // straight after the one before
			list[i].offset = list[i-1].offset + uint64(list[i-1].length)
		}
	}
	return list, bad
}

func (m *ownMap) leaf(offset, length uint64) ([]mapEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if l, ok := m.leaves[offset]; ok {
		return l, nil
	}
	l, err := m.directory(m.leafAt+offset, length)
	if err != nil {
		return nil, err
	}
	if len(m.leaves) >= mapLeavesKept {
		for k := range m.leaves { // any one: they are quick to read again
			delete(m.leaves, k)
			break
		}
	}
	m.leaves[offset] = l
	return l, nil
}

// square is one gzipped square without the parts we don't draw.
func (m *ownMap) square(z, x, y int) ([]byte, error) {
	if z < 0 || z > m.MaxZoom || x < 0 || y < 0 || x >= 1<<z || y >= 1<<z {
		return nil, nil
	}
	id := tileID(z, x, y)
	m.mu.Lock()
	b, ok := m.ready[id]
	m.mu.Unlock()
	if ok {
		return b, nil
	}
	b, err := m.tile(z, x, y)
	if err != nil || len(b) == 0 {
		return nil, err
	}
	if small, e := slimTile(z, b); e == nil { // else the whole square still draws
		b = small
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.ready[id]; !ok {
		for k, old := range m.ready { // any will do
			if m.held+len(b) <= mapTilesKept {
				break
			}
			m.held -= len(old)
			delete(m.ready, k)
		}
		m.ready[id] = b
		m.held += len(b)
	}
	return b, nil
}

// tile is one gzipped square, or nil where the map has nothing.
func (m *ownMap) tile(z, x, y int) ([]byte, error) {
	if z < 0 || z > m.MaxZoom || x < 0 || y < 0 || x >= 1<<z || y >= 1<<z {
		return nil, nil
	}
	id, list := tileID(z, x, y), m.root
	for depth := 0; depth < 4; depth++ {
		i := sort.Search(len(list), func(i int) bool { return list[i].id > id }) - 1
		if i < 0 {
			return nil, nil
		}
		e := list[i]
		if e.run > 0 {
			if id-e.id >= uint64(e.run) {
				return nil, nil
			}
			if e.length > mapMaxTile {
				return nil, errors.New("map tile too large")
			}
			b := make([]byte, e.length)
			_, err := m.f.ReadAt(b, int64(m.dataAt+e.offset))
			return b, err
		}
		var err error
		if list, err = m.leaf(e.offset, uint64(e.length)); err != nil {
			return nil, err
		}
	}
	return nil, errors.New("map directories too deep")
}

// tileID numbers the squares: all of the lower zoom levels first, then along
// a Hilbert curve, as the format asks.
func tileID(z, x, y int) uint64 {
	id := (uint64(1)<<(2*z) - 1) / 3
	for s := 1 << z >> 1; s > 0; s >>= 1 {
		rx, ry := 0, 0
		if x&s > 0 {
			rx = 1
		}
		if y&s > 0 {
			ry = 1
		}
		id += uint64(s) * uint64(s) * uint64((3*rx)^ry)
		if ry == 0 {
			if rx == 1 {
				x, y = s-1-x, s-1-y
			}
			x, y = y, x
		}
		x, y = x&(s-1), y&(s-1)
	}
	return id
}

// Bounds is "west,south,east,north", for the page's script.
func (m *ownMap) Bounds() string {
	return fmt.Sprintf("%.4f,%.4f,%.4f,%.4f", m.West, m.South, m.East, m.Nth)
}

// mapTile serves GET /map/{version}/{z}/{x}/{y}. The version is in the
// address, so a browser keeps each square and never asks for it twice.
func (s *Server) mapTile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	m := s.ourMap()
	z, e1 := strconv.Atoi(r.PathValue("z"))
	x, e2 := strconv.Atoi(r.PathValue("x"))
	y, e3 := strconv.Atoi(r.PathValue("y"))
	if m == nil || e1 != nil || e2 != nil || e3 != nil {
		http.NotFound(w, r)
		return
	}
	b, err := m.square(z, x, y)
	if err != nil {
		s.log.Error("map tile", "z", z, "err", err) // not x and y: they say where someone is looking
		http.Error(w, "map", http.StatusInternalServerError)
		return
	}
	if r.PathValue("version") == m.Version {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} // else a page from before a new map: right for now, but not to be kept
	w.Header().Set("Vary", "Accept-Encoding")
	if len(b) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.mapbox-vector-tile")
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		w.Write(b)
		return
	}
	if g, err := gzip.NewReader(bytes.NewReader(b)); err == nil {
		io.Copy(w, g)
	}
}
