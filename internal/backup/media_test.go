package backup

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writePhoto(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o640); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Photos are copied once, deleted ones wait 30 days in the trash, and a
// restore brings back every photo, deleted ones included
// (docs/decisions.md, decision 6).
func TestNightlyPhotoBackup(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	media := filepath.Join(dir, "data", "media")
	root := filepath.Join(dir, "backups")
	a, b := filepath.Join(media, "1", "aaaa-800.jpg"), filepath.Join(media, "2", "bbbb-800.jpg")
	writePhoto(t, a, "photo A")
	writePhoto(t, b, "photo B")
	writePhoto(t, filepath.Join(media, "1", "cccc-800.jpg.tmp"), "half an upload")
	writePhoto(t, filepath.Join(media, "notes.txt"), "not a hotel folder")

	res, err := SyncMedia(ctx, media, root, "2026-12-12", 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Copied != 2 || res.Files != 2 || res.Bytes != 14 {
		t.Fatalf("first night %+v", res)
	}
	if readFile(t, filepath.Join(root, "media", "1", "aaaa-800.jpg")) != "photo A" {
		t.Fatal("photo A not copied")
	}
	if _, err := os.Stat(filepath.Join(root, "media", "1", "cccc-800.jpg.tmp")); err == nil {
		t.Fatal("a photo still being written was copied")
	}
	if fi, _ := os.Stat(filepath.Join(root, "media", "1", "aaaa-800.jpg")); runtime.GOOS != "windows" && fi.Mode().Perm() != filePerm {
		t.Fatalf("copy has mode %v", fi.Mode().Perm())
	}

	// Nothing new: nothing copied. A new photo: only it is copied.
	if res, _ := SyncMedia(ctx, media, root, "2026-12-13", 0); res.Copied != 0 || res.Trashed != 0 {
		t.Fatalf("second night %+v", res)
	}
	writePhoto(t, filepath.Join(media, "1", "dddd-800.jpg"), "photo D")
	if res, _ := SyncMedia(ctx, media, root, "2026-12-14", 0); res.Copied != 1 || res.Files != 3 {
		t.Fatalf("third night %+v", res)
	}

	// Hotel 2 deletes its photo: the copy moves to that night's trash.
	os.Remove(b)
	res, err = SyncMedia(ctx, media, root, "2026-12-15", 0)
	if err != nil || res.Trashed != 1 || res.Files != 2 {
		t.Fatalf("after a delete %+v %v", res, err)
	}
	if readFile(t, filepath.Join(root, "media-trash", "2026-12-15", "2", "bbbb-800.jpg")) != "photo B" {
		t.Fatal("deleted photo not in the trash")
	}
	if _, err := os.Stat(filepath.Join(root, "media", "2")); err == nil {
		t.Fatal("empty hotel folder left in the copy")
	}

	// A restore of an older backup gets the deleted photo back too.
	day := filepath.Join(root, "2026-12-14")
	os.MkdirAll(day, 0o700)
	newHotelDB(t, filepath.Join(day, "control.db")).Close()
	target := filepath.Join(dir, "new-vps")
	got, err := Restore(ctx, day, target)
	if err != nil {
		t.Fatal(err)
	}
	if got.Media != 3 || readFile(t, filepath.Join(target, "media", "2", "bbbb-800.jpg")) != "photo B" ||
		readFile(t, filepath.Join(target, "media", "1", "dddd-800.jpg")) != "photo D" {
		t.Fatalf("restored %+v", got)
	}

	// 30 days later the trash day is gone; folders that aren't days stay.
	os.MkdirAll(filepath.Join(root, "media-trash", "keep-me"), 0o700)
	if res, _ := SyncMedia(ctx, media, root, "2027-01-14", 0); res.Purged != 0 {
		t.Fatalf("trash purged after 30 days: %+v", res)
	}
	if res, _ := SyncMedia(ctx, media, root, "2027-01-15", 0); res.Purged != 1 {
		t.Fatalf("trash kept after 31 days: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(root, "media-trash", "keep-me")); err != nil {
		t.Fatal("a folder that is not a trash day was removed")
	}

	// A missing media folder (wrong path, lost disk) never empties the copy.
	if res, err := SyncMedia(ctx, filepath.Join(dir, "nowhere"), root, "2027-01-16", 0); err != nil || res.Trashed != 0 {
		t.Fatalf("missing source %+v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(root, "media", "1", "aaaa-800.jpg")); err != nil {
		t.Fatal("copy emptied when the source folder was missing")
	}
	// The photo folders never count as backup days, so pruning leaves them.
	if d, _ := Days(root); len(d) != 1 || d[0] != "2026-12-14" {
		t.Fatalf("backup days %v", d)
	}
}

// The nightly job copies photos after the databases, and a USB copy
// ("Back up now" into another folder) leaves them out.
func TestJobBacksUpPhotos(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	src := filepath.Join(dir, "hotel.db")
	newHotelDB(t, src)
	media := filepath.Join(dir, "media")
	writePhoto(t, filepath.Join(media, "7", "eeee-400.jpg"), "photo E")
	now := time.Date(2026, 12, 12, 2, 0, 0, 0, time.UTC)
	j := &Job{Dir: filepath.Join(dir, "backups"), MediaDir: media, Now: func() time.Time { return now },
		Sources: func() ([]Source, error) { return []Source{{Path: src, Name: "hotel.db"}}, nil }}
	res, err := j.Nightly(ctx)
	if err != nil || res.Media == nil || res.Media.Copied != 1 {
		t.Fatalf("nightly %+v %v", res, err)
	}
	if readFile(t, filepath.Join(dir, "backups", "media", "7", "eeee-400.jpg")) != "photo E" {
		t.Fatal("photo not in the nightly backup")
	}
	usb := filepath.Join(dir, "usb")
	if res, err := j.Into(ctx, usb); err != nil || res.Media != nil {
		t.Fatalf("USB %+v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(usb, "media")); err == nil {
		t.Fatal("photos copied to the USB folder")
	}
}

// New photos go off-site once each; one that fails is tried again the next
// night.
func TestUploadNewPhotosOnce(t *testing.T) {
	ctx := context.Background()
	fake := &fakeS3{objects: map[string][]byte{}, fail: "/bucket/vps1/media/2/bbbb-800.jpg"}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	dir := t.TempDir()
	media := filepath.Join(dir, "media")
	done := filepath.Join(dir, "media-uploaded.txt")
	writePhoto(t, filepath.Join(media, "1", "aaaa-800.jpg"), "photo A")
	writePhoto(t, filepath.Join(media, "2", "bbbb-800.jpg"), "photo B")
	s := &S3{Endpoint: srv.URL, Bucket: "bucket", Prefix: "vps1", AccessKey: "AK", SecretKey: "SK"}

	n, err := s.UploadNew(ctx, media, "media", done)
	if n != 1 || err == nil || !strings.Contains(err.Error(), "AccessDenied") {
		t.Fatalf("first night: %d %v", n, err)
	}
	if string(fake.objects["/bucket/vps1/media/1/aaaa-800.jpg"]) != "photo A" {
		t.Fatalf("objects %v", fake.objects)
	}
	fake.fail = ""
	delete(fake.objects, "/bucket/vps1/media/1/aaaa-800.jpg")
	if n, err := s.UploadNew(ctx, media, "media", done); n != 1 || err != nil {
		t.Fatalf("second night: %d %v", n, err)
	}
	if _, again := fake.objects["/bucket/vps1/media/1/aaaa-800.jpg"]; again {
		t.Fatal("a photo already sent was sent again")
	}
	if string(fake.objects["/bucket/vps1/media/2/bbbb-800.jpg"]) != "photo B" {
		t.Fatal("the photo that failed was not retried")
	}
	if n, err := s.UploadNew(ctx, filepath.Join(dir, "none"), "media", done); n != 0 || err != nil {
		t.Fatalf("no photo folder: %d %v", n, err)
	}
}
