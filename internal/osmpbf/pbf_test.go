package osmpbf

import (
	"bytes"
	"context"
	"math"
	"os"
	"sort"
	"testing"
)

func sample(t *testing.T, nodes int) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := NewWriter(&buf)
	for i := 1; i <= nodes; i++ {
		n := Node{ID: int64(i), Lat: 5.5 + float64(i)*1e-5, Lng: 5.75 - float64(i)*1e-5}
		if i%1000 == 0 {
			n.Tags = []Tag{{"tourism", "hotel"}, {"name", "Hotel " + string(rune('A'+i/1000))}}
		}
		w.Node(n)
	}
	w.Way(Way{ID: 10, Refs: []int64{3, 2, 1}, Tags: []Tag{{"highway", "residential"}, {"name", "Okumagba Avenue"}}})
	w.Way(Way{ID: 11, Refs: []int64{4, 5}}) // no tags: never kept
	w.Relation(Relation{ID: 20, Tags: []Tag{{"boundary", "administrative"}, {"admin_level", "6"}, {"name", "Warri South"}},
		Members: []Member{{Type: "way", Role: "outer", ID: 10}, {Type: "node", Role: "admin_centre", ID: 7}}})
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestReadsWhatWasWritten(t *testing.T) {
	file := sample(t, 20000)
	var nodes []Node
	var ways []Way
	var rels []Relation
	err := Read(context.Background(), bytes.NewReader(file), Options{
		Workers:      3,
		KeepWay:      func(tags []Tag) bool { return Get(tags, "highway") != "" },
		KeepRelation: func(tags []Tag) bool { return Get(tags, "boundary") == "administrative" },
	}, func(b *Block) error {
		nodes, ways, rels = append(nodes, b.Nodes...), append(ways, b.Ways...), append(rels, b.Relations...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })
	if len(nodes) != 20 {
		t.Fatalf("kept %d tagged nodes, want 20", len(nodes))
	}
	n := nodes[0]
	if n.ID != 1000 || Get(n.Tags, "tourism") != "hotel" || math.Abs(n.Lat-5.51) > 1e-7 || math.Abs(n.Lng-5.74) > 1e-7 {
		t.Fatalf("node read as %+v", n)
	}
	if len(ways) != 1 || ways[0].ID != 10 || len(ways[0].Refs) != 3 || ways[0].Refs[0] != 3 || Get(ways[0].Tags, "name") != "Okumagba Avenue" {
		t.Fatalf("ways %+v", ways)
	}
	if len(rels) != 1 || len(rels[0].Members) != 2 || rels[0].Members[1] != (Member{"node", "admin_centre", 7}) {
		t.Fatalf("relations %+v", rels)
	}
}

func TestPicksNodesByID(t *testing.T) {
	file := sample(t, 20000)
	want := map[int64]bool{1: true, 17999: true}
	var got []int64
	err := Read(context.Background(), bytes.NewReader(file), Options{NodesOnly: true, KeepNode: func(id int64, _ bool) bool { return want[id] }}, func(b *Block) error {
		for _, n := range b.Nodes {
			got = append(got, n.ID)
		}
		return nil
	})
	if err != nil || len(got) != 2 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestRefusesBrokenFiles(t *testing.T) {
	file := sample(t, 100)
	for name, b := range map[string][]byte{
		"cut short": file[:len(file)-7],
		"not a pbf": []byte("<?xml version='1.0'?><osm></osm>"),
		"no header": file[len(sample(t, 0)):], // only the data part
	} {
		err := Read(context.Background(), bytes.NewReader(b), Options{}, func(*Block) error { return nil })
		if err == nil {
			t.Errorf("%s: read without complaint", name)
		}
	}
}

// With HMS_OSM_PBF set to a real extract, counts what it holds.
func TestRealFile(t *testing.T) {
	path := os.Getenv("HMS_OSM_PBF")
	if path == "" {
		t.Skip("set HMS_OSM_PBF to a .osm.pbf file to read a real one")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var hotels int
	err = Read(context.Background(), f, Options{}, func(b *Block) error {
		for _, n := range b.Nodes {
			if Get(n.Tags, "tourism") == "hotel" {
				hotels++
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d hotel points", hotels)
}
