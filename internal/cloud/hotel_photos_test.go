package cloud

import (
	"io/fs"
	"path/filepath"

	"context"
	"hms/internal/store"
	"testing"
)

// T121: photos of the hotel itself, besides the cover and room photos.
func TestHotelPhotos(t *testing.T) {
	ctx := context.Background()
	s, a, _ := mediaServer(t)
	small := testJPEG(64, 48)
	for i := 0; i < MaxHotelPhotos; i++ {
		if _, err := s.savePhoto(ctx, a, "hotel", 0, small); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.savePhoto(ctx, a, "hotel", 0, small); !isInvalid(err) {
		t.Fatalf("photo %d of the hotel: %v", MaxHotelPhotos+1, err)
	}
	if _, err := s.savePhoto(ctx, a, "cover", 0, small); err != nil {
		t.Fatalf("the cover is counted apart: %v", err)
	}
	all, err := s.control.Photos(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	var own []Photo
	for _, p := range all {
		if p.Kind == "hotel" {
			own = append(own, p)
		}
	}
	if len(own) != MaxHotelPhotos || len(all) != MaxHotelPhotos+1 {
		t.Fatalf("%d hotel photos of %d", len(own), len(all))
	}

	// The gallery opens with the hotel's photos, even with no room photos.
	g := hotelGallery("/h/palmview/", "Palm View", own[:2], nil, nil)
	if g == nil || len(g.Slides) != 2 || g.Slides[0].Caption != "Palm View" {
		t.Fatalf("gallery: %+v", g)
	}
}

// The photos table is made again by migration 0031: the photos a hotel
// already has stay, with their ids, and the directory still hears of new ones.
func TestHotelPhotosMigrationKeepsPhotos(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "control.db")
	c, err := openControl(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.close() })
	tn, err := c.CreateTenant(ctx, SignupInput{Name: "Old Inn", Slug: "oldinn", Phone: "+2348011111111",
		City: "Lagos", Email: "old@example.com", Password: "owner-password", Mode: "cloud"})
	if err != nil {
		t.Fatal(err)
	}
	c.close()

	// Back to the old schema's data: one cover, one room photo, then upgrade.
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.Exec(`DELETE FROM schema_migrations WHERE name LIKE '0031%'`)
	for _, q := range []string{`DROP TABLE photos`, `CREATE TABLE photos (id INTEGER PRIMARY KEY, tenant_id INTEGER NOT NULL REFERENCES tenants(id),
		kind TEXT NOT NULL CHECK (kind IN ('cover', 'room')), room_type_id INTEGER NOT NULL DEFAULT 0, file TEXT NOT NULL UNIQUE,
		width INTEGER NOT NULL, height INTEGER NOT NULL, bytes INTEGER NOT NULL, created_at TEXT NOT NULL)`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Exec(`INSERT INTO photos VALUES (7, ?, 'cover', 0, 'a.jpg', 1600, 900, 1000, 'x'), (9, ?, 'room', 3, 'b.jpg', 1600, 900, 1000, 'x')`, tn.ID, tn.ID)
	if _, err := db.Exec(`INSERT INTO photos VALUES (10, ?, 'hotel', 0, 'c.jpg', 1, 1, 1, 'x')`, tn.ID); err == nil {
		t.Fatal("the old table refuses hotel photos")
	}
	sub, _ := fs.Sub(migrationsFS, "migrations")
	if err := store.Migrate(db, sub); err != nil {
		t.Fatal(err)
	}
	var n int
	db.QueryRow(`SELECT count(*) FROM photos WHERE (id=7 AND kind='cover' AND file='a.jpg') OR (id=9 AND room_type_id=3)`).Scan(&n)
	if n != 2 {
		t.Fatalf("%d of 2 photos kept", n)
	}
	if _, err := db.Exec(`INSERT INTO photos VALUES (10, ?, 'hotel', 0, 'c.jpg', 1, 1, 1, 'x')`, tn.ID); err != nil {
		t.Fatal(err)
	}
	var things int
	db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE tbl_name='photos' AND name IN ('photos_tenant', 'listing_photo', 'listing_photo_deleted')`).Scan(&things)
	if things != 3 {
		t.Fatalf("%d of the index and two triggers", things)
	}
}
