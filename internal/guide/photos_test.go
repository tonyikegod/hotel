package guide

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// manyPhotos makes hotels with n photos each, with real (tiny) files.
func manyPhotos(t *testing.T, hotels, n int) *Store {
	t.Helper()
	g := open(t)
	var list []m
	for i := 1; i <= hotels; i++ {
		list = append(list, m{"hotel_id": i, "name": fmt.Sprintf("Sample%dx Lodge", i*7919), "state": []string{"Lagos", "Kano"}[i%2], "city": fmt.Sprintf("Town%d", i), "address": fmt.Sprintf("%d Palm Street", i)})
	}
	inbox(t, g, "h.json", list)
	load(t, g, "hotels", "h.json", false)
	g.DB.Exec(`UPDATE duplicates SET status='different'`)
	tx, _ := g.DB.Begin()
	tx.Exec(`INSERT INTO imports(id,kind,file,dry,status,asked_by,created_at) VALUES(50,'images','x.json',0,'done','boss','x')`)
	for i := 0; i < hotels*n; i++ {
		sha := fmt.Sprintf("%064x", i+1)
		for _, end := range []string{"-400.jpg", "-800.jpg"} {
			os.WriteFile(filepath.Join(g.Dir, "photos", sha+end), []byte("jpg"), 0o644)
		}
		if _, err := tx.Exec(`INSERT INTO images(hotel_id,sha256,original,room,width,height,bytes,import_id,created_at) VALUES(?,?,'x',?,800,600,3,50,'x')`, i/n+1, sha, []string{"Deluxe Room", "Exterior", ""}[i%3]); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return g
}

var letter = Permission{Scope: "hotels", Giver: "Ada Obi, owner", How: "letter", GivenOn: "2026-12-01", Details: "Every photo of the hotel, original in the office"}

func TestPermissionMustBeReal(t *testing.T) {
	g := manyPhotos(t, 2, 3)
	for name, change := range map[string]func(*Permission){
		"nobody gave it":         func(p *Permission) { p.Giver = "me" },
		"no way it was given":    func(p *Permission) { p.How = "by phone" },
		"a day in the future":    func(p *Permission) { p.GivenOn = "2999-01-01" },
		"no day":                 func(p *Permission) { p.GivenOn = "" },
		"nothing about it":       func(p *Permission) { p.Details = "yes" },
		"no hotel":               func(p *Permission) { p.Hotels = nil },
		"a hotel that isn't":     func(p *Permission) { p.Hotels = []int64{1, 99} },
		"a whole import, bare":   func(p *Permission) { p.Scope, p.Import = "import", 50 },
		"a program as a letter":  func(p *Permission) { p.File = []byte("MZ this is a program") },
		"no word what it covers": func(p *Permission) { p.Scope = "" },
	} {
		p := letter
		p.Hotels = []int64{1}
		change(&p)
		if _, _, err := g.AddPermission(ctx, "rev", p); err == nil {
			t.Errorf("accepted: %s", name)
		}
	}
	if count(t, g, `SELECT count(*) FROM permissions`) != 0 || count(t, g, `SELECT count(*) FROM images WHERE permission_id!=0`) != 0 {
		t.Error("a refused permission must leave nothing behind")
	}
	if f, _ := os.ReadDir(filepath.Join(g.Dir, "evidence")); len(f) != 0 {
		t.Error("nor a file")
	}
	// Nothing at all can be approved without one.
	if err := decide(g, true, 1, 2, 3); err == nil || !strings.Contains(err.Error(), "no permission") {
		t.Error(err)
	}
}

func TestHotelPermissionCoversItsPhotosAndLaterOnes(t *testing.T) {
	g := manyPhotos(t, 3, 4)
	p := letter
	p.Hotels, p.File, p.FileName = []int64{1, 2}, []byte("%PDF-1.4 letter"), "../letter.pdf"
	id, n, err := g.AddPermission(ctx, "rev", p)
	if err != nil || n != 8 {
		t.Fatal(id, n, err)
	}
	if path, mime, err := g.PermissionFile(ctx, id); err != nil || mime != "application/pdf" || filepath.Dir(path) != filepath.Join(g.Dir, "evidence") {
		t.Error(path, mime, err)
	}
	if count(t, g, `SELECT count(*) FROM images WHERE status='approved'`) != 0 {
		t.Error("writing a permission shows nothing by itself")
	}
	g.DB.Exec(`INSERT INTO images(hotel_id,sha256,original,width,height,bytes,import_id,created_at) VALUES(2,'later','x',800,600,3,51,'x'),(3,'other','x',800,600,3,51,'x')`)
	if count(t, g, `SELECT permission_id FROM images WHERE sha256='later'`) != int(id) || count(t, g, `SELECT permission_id FROM images WHERE sha256='other'`) != 0 {
		t.Error("a photo that comes later is covered too, and only for that hotel")
	}
	c := Choice{List: &PhotoAsk{}}
	v, err := g.Check(ctx, c)
	if err != nil || v.Chosen != 14 || v.Eligible != 9 || v.Blocked["permission"] != 5 || v.Hotels != 2 || v.Public != 0 || len(v.Records) != 1 {
		t.Fatalf("%+v %v", v, err)
	}
	for _, only := range []string{"ready", "permitted", "bare"} {
		r, err := g.Photos(ctx, PhotoAsk{Only: only})
		if want := map[string]int{"ready": 9, "permitted": 9, "bare": 5}[only]; err != nil || r["total"] != want {
			t.Error(only, r["total"], err)
		}
	}
	// The person agreed to 8, but it is 9 now.
	if _, err := g.StartPhotoJob(ctx, "rev", "approve", "", c, 8); err == nil {
		t.Error("a changed list must be looked at again")
	}
	job, err := g.StartPhotoJob(ctx, "rev", "approve", "all", c, 9)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.StartPhotoJob(ctx, "rev", "reject", "", Choice{IDs: []int64{1}}, 1); err == nil || !strings.Contains(err.Error(), "already working") {
		t.Error("two jobs on one photo:", err)
	}
	if err := g.WorkPhotos(ctx); err != nil {
		t.Fatal(err)
	}
	r, _ := g.PhotoJob(ctx, job, 1)
	j := r["job"].(Row)
	if j["status"] != "done" || j["ok"] != int64(8) || j["skipped"] != int64(6) || j["failed"] != int64(0) || r["total"] != 6 {
		t.Errorf("%v, %v left out", j, r["total"]) // the later one has no file
	}
	if count(t, g, `SELECT count(*) FROM images WHERE status='approved' AND decided_by='rev' AND decided_at!='' AND note='Ada Obi, owner, letter of 2026-12-01' AND permission_id=1`) != 8 || count(t, g, `SELECT count(*) FROM audit WHERE action='photo_approved'`) != 2 {
		t.Error("who, when and on what must be kept")
	}
	// Taken back: nothing of it may stay public.
	if n, err := g.EndPermission(ctx, "boss", id, "The owner asked us to stop"); err != nil || n != 8 {
		t.Error(n, err)
	}
	if count(t, g, `SELECT count(*) FROM images WHERE status='approved' OR permission_id!=0`) != 0 || count(t, g, `SELECT count(*) FROM hotels WHERE cover!=''`) != 0 || count(t, g, `SELECT count(*) FROM permissions`) != 1 {
		t.Error("ended, so hidden, and the record is kept")
	}
	if _, err := g.EndPermission(ctx, "boss", id, "again, please"); err == nil {
		t.Error("ended twice")
	}
}

func TestAnotherPermissionKeepsAPhoto(t *testing.T) {
	g := manyPhotos(t, 1, 3)
	one := permit(t, g, 1, 2)
	p := letter
	p.Hotels = []int64{1}
	g.AddPermission(ctx, "rev", p)
	if err := decide(g, true, 1, 2, 3); err != nil {
		t.Fatal(err)
	}
	if n, err := g.EndPermission(ctx, "rev", one, "it was a mistake"); err != nil || n != 0 || count(t, g, `SELECT count(*) FROM images WHERE status='approved' AND permission_id=2`) != 3 {
		t.Error("the hotel's letter covers them too", n, err)
	}
}

// Cut off in the middle, a job goes on with exactly what is left.
func TestLargePhotoJobGoesOn(t *testing.T) {
	g := manyPhotos(t, 60, 20)
	p := letter
	for i := int64(1); i <= 60; i++ {
		p.Hotels = append(p.Hotels, i)
	}
	if _, n, err := g.AddPermission(ctx, "rev", p); err != nil || n != 1200 {
		t.Fatal(n, err)
	}
	g.SetLifecycle(ctx, "a", p.Hotels, "published", "Owner confirmed, 17 Dec 2026")
	c := Choice{List: &PhotoAsk{State: "Lagos"}}
	v, _ := g.Check(ctx, c)
	job, err := g.StartPhotoJob(ctx, "rev", "approve", "Lagos", c, v.Eligible)
	if err != nil || v.Eligible != 600 || v.Public != 600 {
		t.Fatal(v, err)
	}
	more, err := g.photoBatch(ctx, job, 0, "approve", "rev", true, 0)
	if !more || err != nil || count(t, g, `SELECT ok FROM photo_jobs`) != 200 {
		t.Fatal(more, err)
	}
	// A dead context changes nothing half-way.
	off, cancel := context.WithCancel(ctx)
	cancel()
	g.photoBatch(off, job, 0, "approve", "rev", true, 0)
	if count(t, g, `SELECT count(*) FROM images WHERE status='approved'`) != 200 || count(t, g, `SELECT ok FROM photo_jobs`) != 200 {
		t.Error("a batch is all or nothing")
	}
	if err := g.StopPhotoJob(ctx, "rev", job); err != nil {
		t.Fatal(err)
	}
	g.WorkPhotos(ctx)
	if count(t, g, `SELECT count(*) FROM photo_jobs WHERE status='stopped' AND ok=200`) != 1 {
		t.Error("stopped, and what is decided stays")
	}
	if g.ResumePhotoJob(ctx, "rev", job) != nil || g.WorkPhotos(ctx) != nil {
		t.Fatal("it must go on")
	}
	if count(t, g, `SELECT count(*) FROM images WHERE status='approved'`) != 600 || count(t, g, `SELECT count(*) FROM photo_jobs WHERE status='done' AND ok=600 AND skipped+failed=0`) != 1 || count(t, g, `SELECT count(*) FROM photo_job_items`) != 0 {
		t.Error("exactly the rest, once")
	}
	if count(t, g, `SELECT count(*) FROM images i JOIN hotels h ON h.id=i.hotel_id WHERE i.status='approved' AND h.state!='Lagos'`) != 0 {
		t.Error("another state was touched")
	}
	if g.ResumePhotoJob(ctx, "rev", job) == nil || g.StopPhotoJob(ctx, "rev", job) == nil {
		t.Error("a finished job can't go on or stop")
	}
	n, err := g.PhotoCounts(ctx)
	if err != nil || n["total"] != int64(1200) || n["approved"] != int64(600) || n["public"] != int64(600) || n["hotels_cover"] != int64(30) || n["permitted"] != int64(600) || len(n["states"].([]Row)) != 2 {
		t.Error(n, err)
	}
	if l, err := g.Links(ctx, 0); err != nil || len(l) != 60 || len(l[0].Photos)+len(l[1].Photos) != 20 {
		t.Error("the site map lists approved photos only", len(l), err)
	}
}

func TestPhotoOrderAndWords(t *testing.T) {
	g := manyPhotos(t, 1, 3) // a room, the outside, not known
	p := letter
	p.Hotels = []int64{1}
	g.AddPermission(ctx, "rev", p)
	g.SetLifecycle(ctx, "a", []int64{1}, "published", "Owner confirmed, 17 Dec 2026")
	if err := decide(g, true, 1, 2, 3); err != nil {
		t.Fatal(err)
	}
	d, err := g.Get(ctx, 1)
	if err != nil || len(d.Photos) != 3 || !strings.HasSuffix(d.Photos[0].File, "2") || !strings.Contains(d.Photo, d.Photos[0].File) {
		t.Fatalf("the outside is the cover and comes first: %+v %s %v", d.Photos, d.Photo, err)
	}
	if want := "Deluxe Room at " + d.Name + ", Town1, Kano"; d.Photos[1].Alt != want {
		t.Errorf("%q, want %q", d.Photos[1].Alt, want)
	}
	for _, x := range [][6]string{{"", "", "Palm Inn", "Kano", "Kano", "Photo of Palm Inn, Kano"}, {"", "bathroom", "Palm Inn", "Ikeja", "Lagos", "Bathroom at Palm Inn, Ikeja, Lagos"}, {"Palm Inn", "", "Palm Inn", "", "Lagos", "Photo of Palm Inn, Lagos"}} {
		if got := PhotoWords(x[0], x[1], x[2], x[3], x[4]); got != x[5] {
			t.Errorf("%q, want %q", got, x[5])
		}
	}
}
