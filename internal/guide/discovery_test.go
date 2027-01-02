package guide

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestDiscoveryEvidenceDoesNotPublishPins(t *testing.T) {
	g := open(t)
	inbox(t, g, "h.json", m{"schema": 7, "hotels": sample()})
	load(t, g, "hotels", "h.json", false)
	if _, err := g.DB.Exec("UPDATE hotels SET lifecycle='published' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	var r discoveryRecord
	if err := g.DB.QueryRow("SELECT id,name,address,city,state,lga FROM hotels WHERE id=1").Scan(&r.id, &r.name, &r.address, &r.city, &r.state, &r.lga); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "discovery.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec("CREATE TABLE meta(k,v); INSERT INTO meta VALUES('version','1'); CREATE TABLE areas(state_scope,lga_scope,place,hotel_id,name,address,city,state,lga)"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec("INSERT INTO areas VALUES(?,?,?,?,?,?,?,?,?)", "Lagos", "Ikeja", "Example Area", r.id, r.name, r.address, r.city, r.state, r.lga); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HMS_DISCOVERY_DB", path)
	got, err := g.AroundEvidence(ctx, "Lagos", "Ikeja LGA", "Example Area", 0, 6)
	if err != nil || got == nil || got.Total != 1 || len(got.Hotels) != 1 || got.Hotels[0].Lat != 0 || got.Hotels[0].Lng != 0 || got.Hotels[0].Km != 0 {
		t.Fatalf("unmeasured area result: %+v %v", got, err)
	}
	for _, scope := range [][2]string{{"Lagos", "Other"}, {"FCT", "Ikeja"}, {"Lagos", ""}} {
		got, err := g.AroundEvidence(ctx, scope[0], scope[1], "Example Area", 0, 6)
		if err != nil || got != nil {
			t.Fatalf("unrelated scope: %+v %v", got, err)
		}
	}
	for _, update := range []string{
		"UPDATE hotels SET address='Changed address' WHERE id=1",
		"UPDATE hotels SET lifecycle='draft' WHERE id=1",
	} {
		if _, err := g.DB.Exec(update); err != nil {
			t.Fatal(err)
		}
		got, err := g.AroundEvidence(ctx, "Lagos", "Ikeja", "Example Area", 0, 6)
		if err != nil || got != nil {
			t.Fatalf("stale or private hotel exposed: %+v %v", got, err)
		}
		if _, err := g.DB.Exec("UPDATE hotels SET address=?,lifecycle='published' WHERE id=1", r.address); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMappedAreaRequiresAddressEvidence(t *testing.T) {
	g := open(t)
	inbox(t, g, "h.json", m{"schema": 7, "hotels": sample()})
	load(t, g, "hotels", "h.json", false)
	if _, err := g.DB.Exec("UPDATE hotels SET lifecycle='published' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	got, err := g.AroundMapped(ctx, "Palm Court", "", "Lagos", 0, 6)
	if err != nil || got != nil {
		t.Fatalf("name-only match was treated as an address: %+v %v", got, err)
	}
	got, err = g.AroundMapped(ctx, "Ikeja", "", "Lagos", 0, 6)
	if err != nil || got == nil || got.Total != 1 || len(got.Hotels) != 1 {
		t.Fatalf("address/city match not found: %+v %v", got, err)
	}
}
