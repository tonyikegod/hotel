package cloud

import (
	"context"
	"database/sql"
	"encoding/binary"
	"math"
	"reflect"
	"path/filepath"
	"testing"
)

func geoFixture(t testing.TB, fast ...bool) *indexedGeography {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test-geography.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	const schema = `
CREATE TABLE meta(k TEXT PRIMARY KEY,v TEXT);
INSERT INTO meta VALUES('version','1');
CREATE TABLE regions(id INTEGER PRIMARY KEY,rank INTEGER,name TEXT,source TEXT,geometry TEXT);
CREATE VIRTUAL TABLE region_boxes USING rtree(id,west,east,south,north);
CREATE TABLE points(id INTEGER PRIMARY KEY,name TEXT,source TEXT,lng REAL,lat REAL);
CREATE VIRTUAL TABLE point_boxes USING rtree(id,west,east,south,north);
INSERT INTO regions VALUES(1,1,'Enugu','OSM','[[[[7,6],[8,6],[8,7],[7,7],[7,6]]]]');
INSERT INTO region_boxes VALUES(1,7,8,6,7);
INSERT INTO regions VALUES(2,6,'','GRID3','[[[[7.45,6.45],[7.55,6.45],[7.55,6.55],[7.45,6.55],[7.45,6.45]]]]');
INSERT INTO region_boxes VALUES(2,7.45,7.55,6.45,6.55);
INSERT INTO points VALUES(1,'Example Settlement','GRID3',7.5,6.5);
INSERT INTO point_boxes VALUES(1,7.5,7.5,6.5,6.5);
INSERT INTO points VALUES(2,'Different Settlement','GRID3',7.503,6.5);
INSERT INTO point_boxes VALUES(2,7.503,7.503,6.5,6.5);
`
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if len(fast) > 0 && fast[0] {
		const acceleration = `
CREATE TABLE geo_fast_geometry(id INTEGER PRIMARY KEY,geometry BLOB NOT NULL);
CREATE VIRTUAL TABLE named_region_boxes USING rtree(id,west,east,south,north);
INSERT INTO named_region_boxes SELECT * FROM region_boxes WHERE id=1;
INSERT INTO meta VALUES('fast_geometry_version','1');`
		if _, err := db.Exec(acceleration); err != nil {
			db.Close()
			t.Fatal(err)
		}
		state := []boundaryPolygon{{{{7, 6}, {8, 6}, {8, 7}, {7, 7}, {7, 6}}}}
		if _, err := db.Exec("INSERT INTO geo_fast_geometry VALUES(1,?)", testFastGeometry(state)); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	ix, err := openIndexedGeography(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ix.db.Close() })
	return ix
}

func TestIndexedGeographyEstimate(t *testing.T) {
	ix := geoFixture(t)
	loc, err := ix.locate(context.Background(), 6.5, 7.5, 20)
	if err != nil || loc == nil || loc.State != "Enugu" || loc.Estimated != "Example Settlement" || loc.Neighbourhood != "" {
		t.Fatalf("indexed location: %+v, %v", loc, err)
	}
	loc, err = ix.locate(context.Background(), 6.5, 7.5015, 20)
	if err != nil || loc == nil || loc.Estimated != "" {
		t.Fatalf("ambiguous points: %+v, %v", loc, err)
	}
	loc, err = ix.locate(context.Background(), 6.5, 7.5, 500)
	if err != nil || loc == nil || loc.Estimated != "" {
		t.Fatalf("rough point: %+v, %v", loc, err)
	}
	loc, err = ix.locate(context.Background(), 6.4, 7.4, 20)
	if err != nil || loc == nil || loc.Estimated != "" {
		t.Fatalf("outside extent: %+v, %v", loc, err)
	}
}

func BenchmarkIndexedGeography(b *testing.B) {
	ix := geoFixture(b)
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if loc, err := ix.locate(ctx, 6.5, 7.5, 20); err != nil || loc == nil {
			b.Fatalf("lookup: %+v, %v", loc, err)
		}
	}
}


func testFastGeometry(parts []boundaryPolygon) []byte {
	raw := binary.LittleEndian.AppendUint32(nil, uint32(len(parts)))
	for _, poly := range parts {
		raw = binary.LittleEndian.AppendUint32(raw, uint32(len(poly)))
		for _, ring := range poly {
			raw = binary.LittleEndian.AppendUint32(raw, uint32(len(ring)))
			for _, p := range ring {
				raw = binary.LittleEndian.AppendUint64(raw, math.Float64bits(p[0]))
				raw = binary.LittleEndian.AppendUint64(raw, math.Float64bits(p[1]))
			}
		}
	}
	return raw
}

func TestFastGeometryRoundTrip(t *testing.T) {
	parts := []boundaryPolygon{
		{
			{{7.01234567890123, 6}, {8, 6}, {8, 7}, {7.01234567890123, 6}},
			{{7.2, 6.1}, {7.3, 6.1}, {7.3, 6.2}, {7.2, 6.1}},
		},
		{{{9, 6}, {10, 6}, {10, 7}, {9, 6}}},
	}
	raw := testFastGeometry(parts)
	got, err := decodeFastGeometry(raw)
	if err != nil || !reflect.DeepEqual(got, parts) {
		t.Fatalf("binary geometry mismatch: %v, %v", got, err)
	}
	for i := range raw {
		if _, err := decodeFastGeometry(raw[:i]); err == nil {
			t.Fatalf("accepted truncated binary geometry: %d", i)
		}
	}
	if _, err := decodeFastGeometry(append(raw, 0)); err == nil {
		t.Fatal("accepted trailing binary geometry bytes")
	}
}

func TestFastIndexedGeographyMatchesOriginal(t *testing.T) {
	original, fast := geoFixture(t), geoFixture(t, true)
	if !fast.fast {
		t.Fatal("fast path not enabled")
	}
	for _, lng := range []float64{7.4, 7.5, 7.5015, 7.503, 8.1} {
		a, err := original.locate(context.Background(), 6.5, lng, 20)
		if err != nil {
			t.Fatal(err)
		}
		b, err := fast.locate(context.Background(), 6.5, lng, 20)
		if err != nil || !reflect.DeepEqual(a, b) {
			t.Fatalf("lookup mismatch for %v: %+v versus %+v, %v", lng, a, b, err)
		}
	}
}
