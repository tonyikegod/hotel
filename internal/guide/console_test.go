package guide

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The console's photo, import and follow-up screens (T88).

func gallery(t *testing.T) *Store {
	t.Helper()
	g := open(t)
	inbox(t, g, "h.json", []m{{"hotel_id": 1, "name": "First Inn", "state": "Lagos", "city": "Ikeja", "address": "1 Palm Street"}, {"hotel_id": 2, "name": "Second Inn", "state": "Kano"}, {"hotel_id": 3, "name": "No Photo Inn", "state": "Kano"}})
	load(t, g, "hotels", "h.json", false)
	var list []m
	for i, room := range []string{"Front view", "Deluxe Room", "Bathroom", "", "Swimming pool"} {
		f := fmt.Sprintf("p%d.jpg", i)
		inbox(t, g, f, photo(t, 640+i*8, 480))
		list = append(list, m{"hotel_id": 1 + i/4, "file": f, "room_type": room, "room": room})
	}
	inbox(t, g, "i.json", list)
	load(t, g, "images", "i.json", false)
	return g
}

func TestPhotoCentre(t *testing.T) {
	g := gallery(t)
	ask := func(p PhotoAsk) int {
		t.Helper()
		r, err := g.Photos(ctx, p)
		if err != nil {
			t.Fatal(p, err)
		}
		return r["total"].(int)
	}
	if ask(PhotoAsk{}) != 5 || ask(PhotoAsk{State: "Lagos"}) != 4 || ask(PhotoAsk{State: "Lagos", City: "ikeja"}) != 4 || ask(PhotoAsk{State: "Kano", City: "Ikeja"}) != 0 || ask(PhotoAsk{Q: "second"}) != 1 || ask(PhotoAsk{Hotel: 2}) != 1 {
		t.Error("the filters")
	}
	// Sorted by a person, and never guessed over.
	if g.SetCategory(ctx, "rev", []int64{4}, "nonsense") == nil || g.SetCategory(ctx, "rev", nil, "room") == nil || g.SetCategory(ctx, "rev", []int64{4}, "restaurant") != nil || ask(PhotoAsk{Category: "restaurant"}) != 1 {
		t.Error("sorting")
	}
	// Imported is not permission: nothing shows, and none can be the main photo.
	if g.SetMain(ctx, "rev", 1) == nil || count(t, g, `SELECT count(*) FROM hotels WHERE cover!=''`) != 0 {
		t.Error("a photo nobody approved must stay private")
	}
	permit(t, g, 1, 2)
	if err := decide(g, true, 1, 2); err != nil {
		t.Fatal(err)
	}
	cover := func() (id int) {
		g.DB.QueryRow(`SELECT i.id FROM hotels h JOIN images i ON i.sha256=h.cover WHERE h.id=1`).Scan(&id)
		return
	}
	if cover() != 1 || g.SetMain(ctx, "rev", 2) != nil || cover() != 2 {
		t.Error("the photo a person chose is the main one", cover())
	}
	if err := decide(g, false, 2); err != nil || cover() != 1 {
		t.Error("when it is rejected, another approved one takes its place", err, cover())
	}
	c, err := g.PhotoCounts(ctx)
	if err != nil || c["staged"] != int64(3) || c["approved"] != int64(1) || c["rejected"] != int64(1) || c["hotels_without"] != int64(1) {
		t.Error("counts", c, err)
	}
	// A file that is gone is found, and found again when it comes back.
	var sha string
	g.DB.QueryRow(`SELECT sha256 FROM images WHERE id=3`).Scan(&sha)
	f := filepath.Join(g.Dir, "photos", sha+"-800.jpg")
	b, _ := os.ReadFile(f)
	os.Remove(f)
	if next, looked, broken, err := g.CheckFiles(ctx, 0); next != 0 || looked != 4 || broken != 1 || err != nil || ask(PhotoAsk{Only: "broken"}) != 1 {
		t.Error("a missing file", next, looked, broken, err)
	}
	os.WriteFile(f, b, 0o644)
	if g.CheckFiles(ctx, 0); ask(PhotoAsk{Only: "broken"}) != 0 {
		t.Error("it is back")
	}
	if _, err := g.Photos(ctx, PhotoAsk{Status: "x"}); err == nil {
		t.Error("an unknown list")
	}
}

func TestSamePictureFilter(t *testing.T) {
	g := open(t)
	inbox(t, g, "h.json", []m{{"hotel_id": 1, "name": "First Inn", "state": "Lagos"}, {"hotel_id": 2, "name": "Second Inn", "state": "Kano"}})
	load(t, g, "hotels", "h.json", false)
	inbox(t, g, "a.jpg", photo(t, 640, 480))
	inbox(t, g, "b.jpg", photo(t, 660, 480))
	inbox(t, g, "i.json", []m{{"hotel_id": 1, "file": "a.jpg"}, {"hotel_id": 2, "file": "a.jpg"}, {"hotel_id": 2, "file": "b.jpg"}})
	load(t, g, "images", "i.json", false)
	slow := count(t, g, `SELECT count(*) FROM images i WHERE i.status='staged' AND `+sharedPhoto)
	r, err := g.Photos(ctx, PhotoAsk{Only: "shared"})
	if err != nil || r["total"] != 2 || slow != 2 {
		t.Error("one picture at two hotels", r["total"], slow, err)
	}
}

func TestImportCentre(t *testing.T) {
	g := open(t)
	var list []m
	for i := 1; i <= 700; i++ {
		list = append(list, m{"hotel_id": i, "name": fmt.Sprintf("Test Hotel %d", i), "state": "Kano"})
	}
	inbox(t, g, "big.json", list)
	// A trial shows how far it came, and saves nothing.
	load(t, g, "hotels", "big.json", true)
	if count(t, g, `SELECT count(*) FROM hotels`) != 0 || count(t, g, `SELECT total FROM imports WHERE id=1`) != 700 {
		t.Error("a trial run saves nothing, and knows the size of the file")
	}
	id, err := g.Queue(ctx, "hotels", "big.json", false, "boss")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.Queue(ctx, "hotels", "big.json", false, "boss"); err == nil {
		t.Error("the same file must not wait twice")
	}
	// Stopped half-way: what is saved stays, and it goes on from there.
	g.DB.Exec(`UPDATE imports SET status='running',beat_at='2000-01-01T00:00:00Z',position=250,added=250 WHERE id=?`, id)
	if err := g.StopImport(ctx, "boss", id); err != nil {
		t.Fatal(err)
	}
	if err := g.ResumeImport(ctx, "boss", id); err == nil {
		t.Error("one that still runs can't be started again")
	}
	g.WorkOne(ctx, "")
	var status, note string
	var pos int
	row := func() {
		g.DB.QueryRow(`SELECT status,note,position FROM imports WHERE id=?`, id).Scan(&status, &note, &pos)
	}
	if row(); status != "failed" || !strings.HasPrefix(note, stopped) || pos >= 700 {
		t.Fatalf("stopped: %s %q at %d", status, note, pos)
	}
	was := pos
	if err := g.ResumeImport(ctx, "boss", id); err != nil {
		t.Fatal(err)
	}
	if _, err := g.WorkOne(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if row(); status != "done" || pos != 700 || count(t, g, `SELECT count(*) FROM hotels`) != 700-250 || was < 250 {
		t.Errorf("it goes on after record %d: %s, %d, %d hotels", was, status, pos, count(t, g, `SELECT count(*) FROM hotels`))
	}
	if g.StopImport(ctx, "boss", id) == nil || g.ResumeImport(ctx, "boss", id) == nil {
		t.Error("a finished one can't be stopped or go on")
	}
	// One that still waits leaves the line.
	inbox(t, g, "next.json", list[:2])
	n, _ := g.Queue(ctx, "hotels", "next.json", false, "boss")
	if g.StopImport(ctx, "boss", n) != nil {
		t.Error("a waiting one can be taken out")
	}
	if did, _ := g.WorkOne(ctx, ""); did {
		t.Error("and is not done")
	}
}

func TestFollowUpOfListedHotels(t *testing.T) {
	g := shown(t, m{"hotel_id": 1, "name": "Palm Court", "state": "Lagos", "address": "1 Palm Street", "phone": "08031110001"}, m{"hotel_id": 2, "name": "Hill View", "state": "Kano", "address": "2 Hill Road"}, m{"hotel_id": 3, "name": "Joined Lodge", "state": "Kano", "address": "3 Hill Road"})
	stage := func(id int) string {
		t.Helper()
		r, err := g.Leads(ctx, LeadAsk{}, "2026-12-19")
		if err != nil {
			t.Fatal(err)
		}
		sum := int64(0)
		for _, n := range r["counts"].(map[string]int64) {
			sum += n
		}
		if sum != 3 {
			t.Error("every hotel is at one step", r["counts"])
		}
		for _, x := range r["rows"].([]Row) {
			if x["id"] == int64(id) {
				return x["stage"].(string)
			}
		}
		return ""
	}
	if stage(1) != "discovered" {
		t.Error("a number nobody checked is not a contact:", stage(1))
	}
	if err := g.DecideContact(ctx, "rev", 1, true, "Called, the manager answered", ""); err != nil {
		t.Fatal(err)
	}
	if stage(1) != "ready" {
		t.Error(stage(1))
	}
	if g.UpdateLead(ctx, "rev", 1, LeadUpdate{Said: "interested"}) == nil || g.UpdateLead(ctx, "rev", 1, LeadUpdate{Said: "registered", Note: "they did"}) == nil || g.UpdateLead(ctx, "rev", 1, LeadUpdate{Due: "tomorrow"}) == nil {
		t.Error("what was said is needed, nobody registers a hotel by hand, and a date is a date")
	}
	if err := g.UpdateLead(ctx, "rev", 1, LeadUpdate{Said: "interested", Who: "rev@x", Due: "2026-12-10", Note: "Spoke to Mrs Bello"}); err != nil || stage(1) != "interested" {
		t.Error(err, stage(1))
	}
	if r, _ := g.Leads(ctx, LeadAsk{Due: "late", Who: "rev@x"}, "2026-12-19"); r["total"] != 1 || r["late"] != 1 {
		t.Error("late ones", r["total"], r["late"])
	}
	g.DB.Exec(`UPDATE hotels SET tenant_id=9 WHERE id=3`)
	if g.UpdateLead(ctx, "rev", 3, LeadUpdate{Said: "contacted", Note: "hello there"}) == nil || stage(3) != "registered" {
		t.Error("a hotel that joined is no longer followed up here")
	}
	if n, _ := g.LeadNotes(ctx, 1); len(n) != 1 || n[0]["note"] != "Spoke to Mrs Bello" {
		t.Error(n)
	}
	// Somebody who asked us to stop is never ready to contact.
	g.DB.Exec(`DELETE FROM lead_notes`)
	g.DB.Exec(`DELETE FROM leads`)
	g.DB.Exec(`INSERT INTO opt_outs(phone,created_at) SELECT phone,'x' FROM hotels WHERE id=1`)
	if stage(1) == "ready" {
		t.Error("they asked us to stop")
	}
}

// permit writes down a permission for some photos, the way an administrator does.
func permit(t *testing.T, g *Store, ids ...int64) int64 {
	t.Helper()
	id, _, err := g.AddPermission(ctx, "rev", Permission{Scope: "photos", Photos: ids, Giver: "Ada Obi, owner", How: "letter", GivenOn: "2026-12-01", Details: "All photos of the hotel, letter kept in the office"})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// decide approves or rejects photos and waits for it, as one job.
func decide(g *Store, approve bool, ids ...int64) error {
	c, action := Choice{IDs: ids}, "reject"
	expect := len(ids)
	if approve {
		p, err := g.Check(ctx, c)
		if err != nil {
			return err
		}
		action, expect = "approve", p.Eligible
	}
	if _, err := g.StartPhotoJob(ctx, "rev", action, "test", c, expect); err != nil {
		return err
	}
	return g.WorkPhotos(ctx)
}
