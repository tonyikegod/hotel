package cloud

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func zipped(b []byte) []byte {
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	z.Write(b)
	z.Close()
	return out.Bytes()
}

func packDir(list []mapEntry) []byte {
	b := binary.AppendUvarint(nil, uint64(len(list)))
	last := uint64(0)
	for _, e := range list {
		b = binary.AppendUvarint(b, e.id-last)
		last = e.id
	}
	for _, e := range list {
		b = binary.AppendUvarint(b, uint64(e.run))
	}
	for _, e := range list {
		b = binary.AppendUvarint(b, uint64(e.length))
	}
	for i, e := range list {
		if i > 0 && e.offset == list[i-1].offset+uint64(list[i-1].length) {
			b = binary.AppendUvarint(b, 0)
		} else {
			b = binary.AppendUvarint(b, e.offset+1)
		}
	}
	return zipped(b)
}

// writeMap makes a map of Nigeria's bounds holding every square of zooms 0 to
// 5, each saying its own z/x/y, with the higher half behind a second
// directory as in a real file. Square 5/0/0 is left out.
func writeMap(t *testing.T, path string) {
	t.Helper()
	var entries []mapEntry
	texts := map[uint64]string{}
	for z := 0; z <= 5; z++ {
		for x := 0; x < 1<<z; x++ {
			for y := 0; y < 1<<z; y++ {
				if z != 5 || x != 0 || y != 0 {
					id := tileID(z, x, y)
					if texts[id] != "" {
						t.Fatalf("%d/%d/%d shares number %d with %s", z, x, y, id, texts[id])
					}
					texts[id] = fmt.Sprintf("%d/%d/%d", z, x, y)
					entries = append(entries, mapEntry{id: id, run: 1})
				}
			}
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].id < entries[j].id })
	var data []byte
	for i := range entries {
		b := zipped([]byte(texts[entries[i].id]))
		entries[i].offset, entries[i].length = uint64(len(data)), uint32(len(b))
		data = append(data, b...)
	}
	half := len(entries) / 2
	leaf := packDir(entries[half:])
	root := packDir(append(append([]mapEntry{}, entries[:half]...), mapEntry{id: entries[half].id, length: uint32(len(leaf))}))
	h := make([]byte, mapHeader)
	copy(h, "PMTiles\x03")
	at := uint64(mapHeader)
	for i, part := range [][]byte{root, nil, leaf, data} {
		binary.LittleEndian.PutUint64(h[8+16*i:], at)
		binary.LittleEndian.PutUint64(h[16+16*i:], uint64(len(part)))
		at += uint64(len(part))
	}
	h[97], h[98], h[99], h[101] = 2, 2, 1, 5
	for i, d := range []float64{2.6, 4.2, 14.7, 13.9} {
		binary.LittleEndian.PutUint32(h[102+4*i:], uint32(int32(d*1e7)))
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(append(append(h, root...), leaf...), data...), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTileNumbersFollowTheFormat(t *testing.T) {
	// From the PMTiles specification.
	for _, c := range []struct {
		z, x, y int
		id      uint64
	}{{0, 0, 0, 0}, {1, 0, 0, 1}, {1, 0, 1, 2}, {1, 1, 1, 3}, {1, 1, 0, 4}, {2, 0, 0, 5}, {12, 3423, 1763, 19078479}} {
		if got := tileID(c.z, c.x, c.y); got != c.id {
			t.Errorf("%d/%d/%d is %d, want %d", c.z, c.x, c.y, got, c.id)
		}
	}
}

func TestOurMapIsServedAndKept(t *testing.T) {
	s := landingServer(t, 2)
	path := filepath.Join(s.cfg.DataDir, "map", "nigeria.pmtiles")
	if b := get(s, "/find").Body.String(); strings.Contains(b, "data-own") || !strings.Contains(b, `data-tiles="https://tile.openstreetmap.org/`) {
		t.Fatal("without a map file the page must use the outside map")
	}
	if w := get(s, "/map/x/0/0/0"); w.Code != 404 {
		t.Fatalf("no map: %d", w.Code)
	}
	writeMap(t, path)
	m := s.ourMap()
	if m == nil {
		t.Fatal("a good map isn't used")
	}
	for _, page := range []string{"/", "/find"} {
		b := get(s, page).Body.String()
		for _, want := range []string{`data-own="/map/` + m.Version + `/"`, `data-bounds="2.6000,4.2000,14.7000,13.9000"`, `data-zoom="5"`, "data-tiles="} {
			if !strings.Contains(b, want) {
				t.Errorf("%s lacks %s", page, want)
			}
		}
	}
	for z := 0; z <= 5; z++ { // every square, through both directories
		for x := 0; x < 1<<z; x++ {
			for y := 0; y < 1<<z; y++ {
				name := fmt.Sprintf("%d/%d/%d", z, x, y)
				w := get(s, "/map/"+m.Version+"/"+name)
				if name == "5/0/0" {
					if w.Code != http.StatusNoContent {
						t.Errorf("an empty square: %d", w.Code)
					}
				} else if w.Code != 200 || w.Body.String() != name {
					t.Fatalf("%s gave %d %q", name, w.Code, w.Body)
				}
			}
		}
	}
	w := get(s, "/map/"+m.Version+"/3/4/3", "Accept-Encoding", "gzip, br")
	z, err := gzip.NewReader(w.Body)
	if err != nil || w.Header().Get("Content-Encoding") != "gzip" || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("want a kept gzip square: %v %v", err, w.Header())
	}
	if b, _ := io.ReadAll(z); string(b) != "3/4/3" {
		t.Errorf("got %q", b)
	}
	for _, bad := range []string{"6/0/0", "3/8/0", "3/-1/0"} {
		if w := get(s, "/map/"+m.Version+"/"+bad); w.Code != http.StatusNoContent {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	if w := get(s, "/map/"+m.Version+"/a/0/0"); w.Code != 404 {
		t.Errorf("a/0/0: %d", w.Code)
	}

	// A new file is picked up with no restart, and a page opened before it
	// still gets its squares, but doesn't keep them.
	old := m.Version
	os.Chtimes(path, time.Now(), time.Now().Add(time.Hour))
	if n := s.ourMap(); n == nil || n.Version == old {
		t.Fatal("the new map isn't used")
	}
	if w := get(s, "/map/"+old+"/3/4/3"); w.Body.String() != "3/4/3" || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("old page: %q %v", w.Body, w.Header())
	}
	t.Setenv("HMS_MAP_FILE", "off")
	if strings.Contains(get(s, "/find").Body.String(), "data-own") {
		t.Error("HMS_MAP_FILE=off must turn our map off")
	}
}

func TestDamagedMapFallsBack(t *testing.T) {
	s := landingServer(t, 1)
	path := filepath.Join(s.cfg.DataDir, "map", "nigeria.pmtiles")
	writeMap(t, path)
	good, _ := os.ReadFile(path)
	wrong := append([]byte{}, good...)
	wrong[99] = 2 // pictures, not vector squares
	noDir := append([]byte{}, good...)
	noDir[mapHeader] ^= 0xff
	for i, b := range [][]byte{nil, []byte("hello"), good[:len(good)-10], wrong, noDir} {
		os.WriteFile(path, b, 0o644)
		os.Chtimes(path, time.Now(), time.Now().Add(time.Duration(i+1)*time.Minute))
		w := get(s, "/find")
		if w.Code != 200 || strings.Contains(w.Body.String(), "data-own") || !strings.Contains(w.Body.String(), "data-tiles=") {
			t.Errorf("case %d: a damaged map must give the outside map (%d)", i, w.Code)
		}
	}
	os.WriteFile(path, good, 0o644)
	os.Chtimes(path, time.Now(), time.Now().Add(time.Hour))
	if s.ourMap() == nil {
		t.Error("the repaired map isn't used")
	}
}
