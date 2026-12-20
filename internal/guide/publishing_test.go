package guide

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hms/internal/imageutil"
)

// Publishing many photos, taking them back, and undoing a job (T92).

var waiting = Choice{List: &PhotoAsk{Status: "staged", Only: "ready"}}

func run(t *testing.T, g *Store, action string, c Choice, expect int) int64 {
	t.Helper()
	id, err := g.StartPhotoJob(ctx, "boss", action, "test", c, expect)
	if err != nil {
		t.Fatal(action, err)
	}
	if err := g.WorkPhotos(ctx); err != nil {
		t.Fatal(err)
	}
	return id
}

func undo(t *testing.T, g *Store, of int64) int64 {
	t.Helper()
	id, err := g.UndoPhotoJob(ctx, "boss", of)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.WorkPhotos(ctx); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestPublishEverythingAndUndo(t *testing.T) {
	g := manyPhotos(t, 10, 60)
	if _, err := g.StartPhotoJob(ctx, "boss", "approve", "all", waiting, 0); err == nil {
		t.Fatal("without a permission nothing is published, whoever asks")
	}
	p := letter
	p.Scope, p.Import, p.Hotels, p.File = "import", 50, nil, []byte("%PDF-1.4 contract")
	if _, n, err := g.AddPermission(ctx, "boss", p); err != nil || n != 600 {
		t.Fatal(n, err)
	}
	// One picture is also at another hotel, and one hotel may be a double.
	g.DB.Exec(`INSERT INTO images(hotel_id,sha256,original,width,height,bytes,import_id,created_at) SELECT 2,sha256,'x',800,600,3,50,'x' FROM images WHERE id=1`)
	g.DB.Exec(`INSERT INTO duplicates(a,b,reason,status,created_at) VALUES(9,10,'like','open','x') ON CONFLICT DO UPDATE SET status='open'`)
	c, err := g.Check(ctx, Choice{List: &PhotoAsk{Status: "staged"}})
	if err != nil || c.Eligible != 479 || c.Blocked["shared"] != 2 || c.Blocked["double"] != 120 || c.Hotels != 8 {
		t.Fatal(c, err)
	}
	job := run(t, g, "approve", waiting, 479)
	if n := count(t, g, `SELECT count(*) FROM images WHERE status='approved'`); n != 479 {
		t.Fatal(n)
	}
	if n := count(t, g, `SELECT count(*) FROM photo_log WHERE job_id=? AND was='staged' AND now='approved' AND permission_id>0 AND hotel_id>0 AND at!=''`, job); n != 479 {
		t.Error("each photo must be on the record:", n)
	}
	r, err := g.PhotoJob(ctx, job, 1)
	if j := r["job"].(Row); err != nil || j["hotels"] != 8 || j["status"] != "done" || j["worked_ms"].(int64) < 0 || j["beat_at"] == "" {
		t.Error(r, err)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE cover!=''`) != 8 || count(t, g, `SELECT count(*) FROM hotels h JOIN images i ON i.hotel_id=h.id AND i.sha256=h.cover WHERE i.category='exterior'`) != 8 {
		t.Error("each hotel's cover must be its own photo of the outside")
	}
	if _, err := g.DB.Exec(`UPDATE photo_log SET was='x'`); err == nil {
		t.Error("the log must not be changeable")
	}
	// Meanwhile somebody rejects one, and chooses a main photo.
	if err := decide(g, false, 5); err != nil {
		t.Fatal(err)
	}
	if err := g.SetMain(ctx, "rev", 70); err != nil {
		t.Fatal(err)
	}
	back := undo(t, g, job)
	if count(t, g, `SELECT count(*) FROM images WHERE status='approved'`) != 0 || count(t, g, `SELECT count(*) FROM images WHERE id=5 AND status='rejected'`) != 1 || count(t, g, `SELECT count(*) FROM hotels WHERE cover!=''`) != 0 {
		t.Error("undo must hide all it showed, and leave what a person decided since")
	}
	if count(t, g, `SELECT count(*) FROM photo_job_items WHERE job_id=? AND why='changed'`, back) != 1 {
		t.Error("the one that was left must be said")
	}
	if _, err := g.UndoPhotoJob(ctx, "boss", job); err == nil {
		t.Error("a job is undone once")
	}
	// The undo can be undone too, and gives the main photo back.
	undo(t, g, back)
	if count(t, g, `SELECT count(*) FROM images WHERE status='approved'`) != 478 || count(t, g, `SELECT count(*) FROM images WHERE main=1 AND id=70`) != 1 {
		t.Error("published again, with the main photo somebody chose")
	}
	if count(t, g, `SELECT count(*) FROM hotels h JOIN images i ON i.sha256=h.cover WHERE i.id=70`) != 1 {
		t.Error("the chosen cover must win")
	}
}

func TestUndoNeverShowsWhatMayNotBeShown(t *testing.T) {
	g := manyPhotos(t, 2, 4)
	a := permit(t, g, 1, 2, 3, 4)
	run(t, g, "approve", Choice{IDs: []int64{1, 2, 3, 4}}, 4)
	off := run(t, g, "unpublish", Choice{List: &PhotoAsk{Status: "approved", Hotel: 1}}, 4)
	if count(t, g, `SELECT count(*) FROM images WHERE status='staged' AND permission_id=?`, a) != 4 || count(t, g, `SELECT count(*) FROM hotels WHERE cover!=''`) != 0 {
		t.Fatal("unpublished photos wait, and keep their permission")
	}
	if _, err := g.EndPermission(ctx, "boss", a, "the hotel asked us to"); err != nil {
		t.Fatal(err)
	}
	permit(t, g, 3)
	os.Remove(filepath.Join(g.Dir, "photos", fmt.Sprintf("%064x", 3)+"-800.jpg"))
	job := undo(t, g, off)
	if count(t, g, `SELECT count(*) FROM images WHERE status='approved'`) != 0 || count(t, g, `SELECT count(*) FROM photo_job_items WHERE job_id=? AND result='skipped' AND why='permission'`, job) != 3 || count(t, g, `SELECT count(*) FROM images WHERE id=3 AND damage='missing'`) != 1 {
		t.Error("an undo published a photo without permission or without a file")
	}
	if _, err := g.StartPhotoJob(ctx, "boss", "unpublish", "x", Choice{IDs: []int64{1}}, 1); err == nil {
		t.Error("there is nothing to unpublish")
	}
	if _, err := g.StartPhotoJob(ctx, "boss", "undo", "x", Choice{IDs: []int64{1}}, 1); err == nil {
		t.Error("undo has its own way in")
	}
}

func TestPausedJobCanBeUndone(t *testing.T) {
	g := manyPhotos(t, 1, 450)
	p := letter
	p.Hotels = []int64{1}
	g.AddPermission(ctx, "rev", p)
	id, err := g.StartPhotoJob(ctx, "boss", "approve", "all", waiting, 450)
	if err != nil {
		t.Fatal(err)
	}
	g.photoBatch(ctx, id, 0, "approve", "boss", true, 0)
	if _, err := g.UndoPhotoJob(ctx, "boss", id); err == nil {
		t.Error("a running job must be paused first")
	}
	g.StopPhotoJob(ctx, "boss", id)
	g.WorkPhotos(ctx)
	undo(t, g, id)
	if count(t, g, `SELECT count(*) FROM images WHERE status!='staged'`) != 0 {
		t.Error("everything must be as before")
	}
	if g.ResumePhotoJob(ctx, "boss", id) == nil {
		t.Error("an undone job must not go on")
	}
}

func TestKindsComeOnlyFromTheSource(t *testing.T) {
	g := manyPhotos(t, 1, 1)
	for room, want := range map[string]string{"Executive Suite": "suite", "Deluxe Double Room": "room_deluxe", "Standard": "room_standard", "Executive room": "room_executive", "Single room": "room", "Deluxe bathroom": "bathroom",
		"Conference Hall": "conference", "Banquet hall": "event", "Pool side": "pool", "Bar": "bar", "Poolside bar": "bar", "Barracks view": "", "Main gate": "entrance", "Building": "exterior", "Lobby": "reception", "IMG_2041": "", "": "", "Car park": "parking"} {
		res, err := g.DB.Exec(`INSERT INTO images(hotel_id,sha256,original,room,width,height,bytes,import_id,created_at) VALUES(1,?,'x',?,1,1,1,1,'x')`, room+"x", room)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		var got string
		g.DB.QueryRow(`SELECT category FROM images WHERE id=?`, id).Scan(&got)
		if got != want {
			t.Errorf("%q: %q, want %q", room, got, want)
		}
		if got != "" && (KindWords[got] == "" || !category(got)) {
			t.Errorf("%q has no words", got)
		}
	}
}

func TestLookingAtPhotos(t *testing.T) {
	g := manyPhotos(t, 2, 4)
	draw := func(id int, logo bool, shift int) {
		img := image.NewRGBA(image.Rect(0, 0, 400, 300))
		for y := 0; y < 300; y++ {
			for x := 0; x < 400; x++ {
				c := color.RGBA{uint8((x*(3+shift) + y*y/7) % 256), uint8((y*5 + x*x/11) % 256), uint8((x ^ y) % 256), 255}
				if logo {
					c = color.RGBA{250, 250, 250, 255}
					if x/60%2 == 0 && y > 100 && y < 200 {
						c = color.RGBA{10, 40, 160, 255}
					}
				}
				img.SetRGBA(x, y, c)
			}
		}
		os.WriteFile(filepath.Join(g.Dir, "photos", fmt.Sprintf("%064x", id)+"-400.jpg"), imageutil.JPEG(img, 85), 0o644)
	}
	draw(1, true, 0) // a logo
	draw(2, false, 0)
	draw(3, false, 0) // the same picture again
	os.Remove(filepath.Join(g.Dir, "photos", fmt.Sprintf("%064x", 4)+"-400.jpg"))
	permit(t, g, 1, 2, 3)
	run(t, g, "approve", Choice{IDs: []int64{1, 2, 3}}, 3)
	g.DB.Exec(`UPDATE images SET category=''`)
	g.DB.Exec(`UPDATE hotels SET cover=(SELECT sha256 FROM images WHERE id=1) WHERE id=1`)
	if n, err := g.LookAtPhotos(ctx); err != nil || n != 8 {
		t.Fatal(n, err)
	}
	if count(t, g, `SELECT count(*) FROM images WHERE id=1 AND graphic=1`) != 1 || count(t, g, `SELECT count(*) FROM images WHERE id=4 AND damage='missing' AND broken=1`) != 1 || count(t, g, `SELECT count(*) FROM images WHERE hotel_id=2 AND damage='corrupt'`) != 4 {
		t.Error("a logo, a missing and a damaged file must be told apart")
	}
	if count(t, g, `SELECT count(*) FROM hotels h JOIN images i ON i.sha256=h.cover WHERE i.id=2`) != 1 {
		t.Error("a logo must not stay the cover")
	}
	for only, want := range map[string]int{"repeated": 1, "graphic": 1, "missing": 1, "corrupt": 4} {
		st := "staged"
		if only == "repeated" || only == "graphic" {
			st = "approved"
		}
		r, err := g.Photos(ctx, PhotoAsk{Status: st, Only: only})
		if err != nil || r["total"] != want {
			t.Errorf("%s: %v %v", only, r["total"], err)
		}
	}
	c, err := g.PhotoCounts(ctx)
	if err != nil || c["repeated"] != int64(1) || c["graphic"] != int64(1) || c["corrupt"] != int64(4) || c["unseen"] != int64(0) {
		t.Error(c, err)
	}
	g.DB.Exec(`UPDATE hotels SET lifecycle='published' WHERE id=1`)
	if h, err := g.Get(ctx, 1); err != nil || len(h.Photos) != 2 {
		t.Error("guests must not see one picture twice", len(h.Photos), err)
	}
	// A damaged file is still damaged although it is there.
	g.CheckFiles(ctx, 0)
	if count(t, g, `SELECT count(*) FROM images WHERE broken=1 AND damage='corrupt'`) != 4 {
		t.Error("damaged files became good by being there")
	}
	if n, _ := g.LookAtPhotos(ctx); n != 0 {
		t.Error("each photo is looked at once")
	}
}

func TestPhotosAtTheWrongHotel(t *testing.T) {
	g := manyPhotos(t, 3, 2)
	p := letter
	p.Hotels = []int64{1}
	g.AddPermission(ctx, "rev", p)
	run(t, g, "approve", Choice{IDs: []int64{1, 2}}, 2)
	g.DB.Exec(`INSERT INTO images(id,hotel_id,sha256,original,width,height,bytes,import_id,created_at) SELECT 90,2,sha256,'x',800,600,3,50,'x' FROM images WHERE id=2`)
	n, err := g.MovePhotos(ctx, "rev", []int64{1, 2}, 2)
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if count(t, g, `SELECT count(*) FROM images WHERE id=1 AND hotel_id=2 AND status='staged' AND permission_id=0`) != 1 || count(t, g, `SELECT count(*) FROM images WHERE id=2 AND hotel_id=1 AND status='rejected'`) != 1 || count(t, g, `SELECT count(*) FROM hotels WHERE cover!=''`) != 0 {
		t.Error("it waits at the right hotel, without the other hotel's permission, and leaves the old page")
	}
	if _, err := g.MovePhotos(ctx, "rev", []int64{3}, 99); err == nil {
		t.Error("there is no such hotel")
	}
	// One picture at three hotels, until somebody says whose it is.
	g.DB.Exec(`INSERT INTO images(id,hotel_id,sha256,original,width,height,bytes,import_id,created_at) SELECT 91,1,sha256,'x',800,600,3,50,'x' FROM images WHERE id=5`)
	g.DB.Exec(`INSERT INTO images(id,hotel_id,sha256,original,width,height,bytes,import_id,created_at) SELECT 92,2,sha256,'x',800,600,3,50,'x' FROM images WHERE id=5`)
	if n, err := g.KeepHere(ctx, "rev", 5); err != nil || n != 2 || count(t, g, `SELECT count(*) FROM images WHERE id IN (91,92) AND status='rejected'`) != 2 {
		t.Error(n, err)
	}
	if _, err := g.KeepHere(ctx, "rev", 5); err == nil {
		t.Error("it is settled already")
	}
	r, err := g.PhotoPlaces(ctx, "Lagos", 1, 10)
	if err != nil || r["total"].(int) == 0 || !strings.HasPrefix(r["rows"].([]Row)[0]["town"].(string), "Town") {
		t.Error(r, err)
	}
}
