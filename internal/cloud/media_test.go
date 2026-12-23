package cloud

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log/slog"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"hms/internal/hotel"
)

func testJPEG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 7)
	}
	var buf bytes.Buffer
	jpeg.Encode(&buf, img, &jpeg.Options{Quality: 60})
	return buf.Bytes()
}

// uniqueJPEG is a small photo unlike any other it made: blocks of random
// brightness, so each has its own fingerprint.
var uniqueSeed int64

func uniqueJPEG() []byte {
	uniqueSeed++
	r := rand.New(rand.NewSource(uniqueSeed))
	img := image.NewRGBA(image.Rect(0, 0, 72, 64))
	for by := 0; by < 8; by++ {
		for bx := 0; bx < 9; bx++ {
			v := uint8(r.Intn(256))
			for y := by * 8; y < by*8+8; y++ {
				for x := bx * 8; x < bx*8+8; x++ {
					img.Set(x, y, color.RGBA{v, v, v, 255})
				}
			}
		}
	}
	var buf bytes.Buffer
	jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80})
	return buf.Bytes()
}

// mediaServer is just enough of a Server for the photo code.
func mediaServer(t *testing.T) (*Server, Tenant, Tenant) {
	t.Helper()
	dir := t.TempDir()
	c, err := openControl(filepath.Join(dir, "control.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.close() })
	var hotels []Tenant
	for _, slug := range []string{"palmview", "otherinn"} {
		tn, err := c.CreateTenant(context.Background(), SignupInput{Name: slug, Slug: slug, Phone: "+2348011111111",
			City: "Lagos", Email: slug + "@example.com", Password: "owner-password", Mode: "cloud"})
		if err != nil {
			t.Fatal(err)
		}
		hotels = append(hotels, tn)
	}
	return &Server{cfg: Config{DataDir: dir}, control: c, log: slog.New(slog.NewTextHandler(io.Discard, nil))}, hotels[0], hotels[1]
}

func mediaFiles(t *testing.T, s *Server, id int64) []string {
	t.Helper()
	entries, _ := os.ReadDir(s.mediaDir(id))
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

func isInvalid(err error) bool {
	var he *hotel.Error
	return errors.As(err, &he) && he.Code == "invalid"
}

func TestPhotoLimits(t *testing.T) {
	ctx := context.Background()
	s, a, b := mediaServer(t)
	small := uniqueJPEG // each a different picture: T123 refuses the same one twice

	for i := 0; i < MaxPhotosPerRoomType; i++ {
		if _, err := s.savePhoto(ctx, a, "room", 1, small()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.savePhoto(ctx, a, "room", 1, small()); !isInvalid(err) || !strings.Contains(err.Error(), "up to 6") {
		t.Fatalf("7th photo of a room type: %v", err)
	}
	if n := len(mediaFiles(t, s, a.ID)); n != MaxPhotosPerRoomType*3 {
		t.Fatalf("refused upload left files behind: %d files", n)
	}
	// Another hotel has limits of its own.
	if _, err := s.savePhoto(ctx, b, "room", 1, small()); err != nil {
		t.Fatal(err)
	}

	// A new cover replaces the old one, files and all.
	first, err := s.savePhoto(ctx, a, "cover", 0, small())
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.savePhoto(ctx, a, "cover", 0, testJPEG(80, 60))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range mediaFiles(t, s, a.ID) {
		if strings.HasPrefix(f, first.File) {
			t.Fatalf("old cover file kept: %s", f)
		}
	}
	photos, _ := s.control.Photos(ctx, a.ID)
	if len(photos) != MaxPhotosPerRoomType+1 || photos[0].ID != second.ID {
		t.Fatalf("photos after replacing the cover: %+v", photos)
	}

	// Photos per hotel, then disk per hotel.
	for rt := int64(2); len(photos) < MaxPhotosPerHotel; rt++ {
		for i := 0; i < MaxPhotosPerRoomType && len(photos) < MaxPhotosPerHotel; i++ {
			if _, err := s.savePhoto(ctx, a, "room", rt, small()); err != nil {
				t.Fatal(err)
			}
			photos, _ = s.control.Photos(ctx, a.ID)
		}
	}
	if _, err := s.savePhoto(ctx, a, "room", 99, small()); !isInvalid(err) || !strings.Contains(err.Error(), "40 photos") {
		t.Fatalf("41st photo: %v", err)
	}
	// Replacing the cover still works at the photo limit.
	if _, err := s.savePhoto(ctx, a, "cover", 0, small()); err != nil {
		t.Fatalf("replacing the cover at the limit: %v", err)
	}
	s.control.db.Exec(`UPDATE photos SET bytes = ? WHERE tenant_id = ?`, MaxMediaPerHotel/MaxPhotosPerHotel, b.ID)
	for i := 0; i < 3; i++ {
		s.savePhoto(ctx, b, "room", int64(10+i), small())
	}
	s.control.db.Exec(`UPDATE photos SET bytes = ? WHERE tenant_id = ?`, MaxMediaPerHotel/4, b.ID)
	if _, err := s.savePhoto(ctx, b, "room", 20, small()); !isInvalid(err) || !strings.Contains(err.Error(), "20 MB") {
		t.Fatalf("over the disk limit: %v", err)
	}
	use, err := s.control.MediaUsage(ctx)
	if err != nil || use[a.ID].Photos != MaxPhotosPerHotel || use[b.ID].Photos != 4 || use[b.ID].Bytes != MaxMediaPerHotel {
		t.Fatalf("usage: %+v %v", use, err)
	}

	// Not a photo.
	if _, err := s.savePhoto(ctx, b, "room", 30, []byte("<?php evil(); ?>")); !isInvalid(err) {
		t.Fatalf("not a photo: %v", err)
	}

	// Deleting needs the right hotel.
	if _, err := s.control.deletePhoto(ctx, b.ID, second.ID); !errors.Is(err, hotel.ErrNotFound) {
		t.Fatalf("deleted another hotel's photo: %v", err)
	}
}

func TestCleanMediaRemovesOnlyLeftovers(t *testing.T) {
	ctx := context.Background()
	s, a, _ := mediaServer(t)
	kept, err := s.savePhoto(ctx, a, "room", 1, testJPEG(64, 48))
	if err != nil {
		t.Fatal(err)
	}
	dir := s.mediaDir(a.ID)
	old := time.Now().Add(-2 * time.Hour)
	leftovers := []string{"0123456789abcdef0123-1600.jpg", "0123456789abcdef0123-400.jpg", "0123456789abcdef0123-800.jpg.tmp", "notes.txt"}
	for _, f := range leftovers {
		os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o640)
		os.Chtimes(filepath.Join(dir, f), old, old)
	}
	os.WriteFile(filepath.Join(dir, "fedcba9876543210fedc-400.jpg"), []byte("x"), 0o640) // an upload in progress
	for _, f := range []string{kept.Large(), kept.Medium(), kept.Small()} {
		os.Chtimes(filepath.Join(dir, f), old, old)
	}

	n, err := s.CleanMedia(ctx, a.ID)
	if err != nil || n != len(leftovers) {
		t.Fatalf("removed %d, %v", n, err)
	}
	want := []string{kept.Large(), kept.Small(), kept.Medium(), "fedcba9876543210fedc-400.jpg"}
	sort.Strings(want)
	if got := mediaFiles(t, s, a.ID); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("left %v, want %v", got, want)
	}
	if n, err := s.CleanMedia(ctx, 999); n != 0 || err != nil {
		t.Fatalf("hotel with no photos: %d %v", n, err)
	}
}

func TestPublicPageText(t *testing.T) {
	p, err := cleanPublicPage(PublicPage{
		Description: "  A quiet hotel.  ", Amenities: "- Free Wi-Fi\n\n • 24-hour power \n* Pool",
		MapURL: "https://maps.app.goo.gl/abc", WhatsApp: "0803 123 4567",
	})
	if err != nil || p.Description != "A quiet hotel." || p.Amenities != "Free Wi-Fi\n24-hour power\nPool" || p.WhatsApp != "2348031234567" {
		t.Fatalf("%+v %v", p, err)
	}
	for _, n := range []string{"+234 803 123 4567", "2348031234567", "(0803) 123-4567"} {
		if got, _ := whatsAppNumber(n); got != "2348031234567" {
			t.Errorf("%q became %q", n, got)
		}
	}
	for _, bad := range []PublicPage{
		{MapURL: "javascript:alert(1)"}, {MapURL: "http://maps.example.com"}, {MapURL: "https://"},
		{WhatsApp: "12345"}, {Description: strings.Repeat("a", 2001)}, {Policies: strings.Repeat("a", 3001)},
		{Amenities: strings.Repeat("x\n", 31)}, {Amenities: strings.Repeat("a", 61)},
	} {
		if _, err := cleanPublicPage(bad); !isInvalid(err) {
			t.Errorf("accepted %+v", bad)
		}
	}
	if s := summary(strings.Repeat("word ", 50), 30); s != "word word word word word word…" {
		t.Errorf("summary %q", s)
	}
	if p := (Photo{Width: 1600, Height: 1200}); p.Size(400) != [2]int{400, 300} || p.Size(1600) != [2]int{1600, 1200} {
		t.Errorf("sizes %v %v", p.Size(400), p.Size(1600))
	}
	if p := (Photo{Width: 900, Height: 1200}); p.Size(800) != [2]int{600, 800} {
		t.Errorf("portrait size %v", p.Size(800))
	}
}
