package cloud

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"io/fs"
	"math"
	"path/filepath"
	"strings"

	"context"
	"hms/internal/store"
	"testing"
)

// T121: photos of the hotel itself, besides the cover and room photos.
func TestHotelPhotos(t *testing.T) {
	ctx := context.Background()
	s, a, _ := mediaServer(t)
	for i := 0; i < MaxHotelPhotos; i++ {
		if _, err := s.savePhoto(ctx, a, "hotel", 0, uniqueJPEG()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.savePhoto(ctx, a, "hotel", 0, uniqueJPEG()); !isInvalid(err) {
		t.Fatalf("photo %d of the hotel: %v", MaxHotelPhotos+1, err)
	}
	if _, err := s.savePhoto(ctx, a, "cover", 0, uniqueJPEG()); err != nil {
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
	if _, err := db.Exec(`INSERT INTO photos (id, tenant_id, kind, room_type_id, file, width, height, bytes, created_at) VALUES (10, ?, 'hotel', 0, 'c.jpg', 1, 1, 1, 'x')`, tn.ID); err != nil {
		t.Fatal(err)
	}
	var things int
	db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE tbl_name='photos' AND name IN ('photos_tenant', 'listing_photo', 'listing_photo_deleted')`).Scan(&things)
	if things != 3 {
		t.Fatalf("%d of the index and two triggers", things)
	}
}

// T123: the same picture can't go on one hotel twice, also as a smaller or
// re-saved copy, also when the first copy was saved before fingerprints.
func TestSamePhotoOnceAHotel(t *testing.T) {
	ctx := context.Background()
	s, a, b := mediaServer(t)
	front, lobby := sceneJPEG(1600, 1000, 1, 90), sceneJPEG(1600, 1000, 4, 90)
	if _, err := s.savePhoto(ctx, a, "cover", 0, front); err != nil {
		t.Fatal(err)
	}
	again := sceneJPEG(800, 500, 1, 60) // the same front, smaller and saved again
	if _, err := s.savePhoto(ctx, a, "hotel", 0, again); !isInvalid(err) || !strings.Contains(err.Error(), "already your cover") {
		t.Fatalf("the cover again: %v", err)
	}
	if _, err := s.savePhoto(ctx, a, "hotel", 0, lobby); err != nil {
		t.Fatalf("another photo: %v", err)
	}
	if _, err := s.savePhoto(ctx, a, "room", 3, lobby); !isInvalid(err) || !strings.Contains(err.Error(), "Photos of the hotel") {
		t.Fatalf("a hotel photo as a room photo: %v", err)
	}
	if _, err := s.savePhoto(ctx, b, "cover", 0, front); err != nil {
		t.Fatalf("another hotel may have the same picture: %v", err)
	}
	// Photos saved before T123 have no fingerprint until the next upload.
	s.control.db.Exec(`UPDATE photos SET print = 0`)
	if _, err := s.savePhoto(ctx, a, "room", 3, again); !isInvalid(err) {
		t.Fatalf("an older photo again: %v", err)
	}
	var unknown int
	s.control.db.QueryRow(`SELECT count(*) FROM photos WHERE tenant_id = ? AND print = 0`, a.ID).Scan(&unknown)
	if unknown != 0 {
		t.Fatalf("%d older photos still without a fingerprint", unknown)
	}
	if n := len(mediaFiles(t, s, a.ID)); n != 6 {
		t.Fatalf("%d files: a refused photo leaves none behind", n)
	}
}

func sceneJPEG(w, h, kind, q int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			fx, fy := float64(x)/float64(w), float64(y)/float64(h)
			v := 128 + 100*math.Sin(fx*float64(3+kind)*2.1+float64(kind))*math.Cos(fy*float64(2+kind*2)+float64(kind)*0.7)
			img.Set(x, y, color.RGBA{uint8(v), uint8(255 - v), uint8(fx * 255), 255})
		}
	}
	var b bytes.Buffer
	jpeg.Encode(&b, img, &jpeg.Options{Quality: q})
	return b.Bytes()
}
