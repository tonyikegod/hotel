package guide

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const basis = "Names and addresses only, confirmed by the owner, 18 Dec 2026"

func TestWhatAHotelNeedsToBePublic(t *testing.T) {
	g := open(t)
	inbox(t, g, "h.json", []map[string]any{
		{"hotel_id": 1, "name": "Palm Court Hotel", "state": "Lagos12", "city": "Ikeja", "address": "12 Allen Avenue, Ikeja", "phone": "08031110001", "latitude": 6.6012, "longitude": 3.3512},
		{"hotel_id": 2, "name": "Palm Court Suites", "state": "Lagos", "city": "Ikeja", "address": "14 Opebi Road, Ikeja"},
		{"hotel_id": 3, "name": "No Street Inn", "state": "Kano", "city": "Kano", "address": "Kano"},
		{"hotel_id": 4, "name": "Where Lodge", "state": "Atlantis", "address": "1 Sea Road, Deep"},
		{"hotel_id": 5, "name": "Test Hotel", "state": "Edo", "address": "1 Ring Road, Benin"},
		{"hotel_id": 6, "name": "Joined Place Hotel", "state": "Abuja", "city": "Garki", "address": "1 Area Road, Garki"},
		{"hotel_id": 7, "name": "Not Ours Inn", "state": "Edo", "city": "Benin", "address": "2 Ring Road, Benin", "reuse_status": "Prohibited"},
		{"hotel_id": 8, "name": "Good Inn", "state": "Edo", "city": "Auchi", "address": "9 Main Road, Auchi", "reported_room_count": 24},
	})
	load(t, g, "hotels", "h.json", false)
	if err := g.MarkJoined(ctx, []Joined{{"Joined Place", "FCT"}}); err != nil {
		t.Fatal(err)
	}
	p, err := g.Publishing(ctx, "ineligible", "", 0, 1)
	if err != nil || p["eligible"] != 1 || p["pending"] != 2 || p["ineligible"] != 5 || p["published"] != 0 {
		t.Fatalf("%v %v", p, err)
	}
	why := map[int64]string{}
	for _, r := range p["hotels"].([]Row) {
		why[r["id"].(int64)] = r["why"].(string)
	}
	for id, part := range map[int64]string{3: "No street address", 4: "State not known", 5: "not a hotel's name", 6: "already joined", 7: "does not allow"} {
		if !strings.Contains(why[id], part) {
			t.Errorf("hotel %d: %q", id, why[id])
		}
	}
	// No reason written: nothing moves.
	for _, short := range []string{"", "ok", "          "} {
		if _, err := g.SetLifecycle(ctx, "rev", []int64{8}, "published", short); err == nil {
			t.Errorf("published with the basis %q", short)
		}
	}
	m, err := g.SetLifecycle(ctx, "rev", []int64{1, 2, 3, 4, 5, 6, 7, 8}, "published", basis)
	if err != nil || m.Changed != 1 || m.Asked != 8 || len(m.Refused) != 7 || !strings.Contains(m.Refused[0].Why, "May be the same hotel") {
		t.Fatalf("%+v %v", m, err)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE lifecycle='published' AND id=8 AND publish_basis=? AND publish_by='rev' AND publish_at!=''`, basis) != 1 ||
		count(t, g, `SELECT count(*) FROM audit WHERE action='set_published' AND hotel_id=8 AND who='rev' AND details=?`, basis) != 1 {
		t.Error("who published it and why must be on the record and in the history")
	}
	// A decision on the double frees the one that is kept.
	if err := g.DecideDuplicate(ctx, "rev", 1, true, 1); err != nil {
		t.Fatal(err)
	}
	if m, _ := g.SetLifecycle(ctx, "rev", []int64{1}, "published", basis); m.Changed != 1 {
		t.Errorf("%+v", m)
	}
	// Publishing approves the listing and nothing else.
	if count(t, g, `SELECT count(*) FROM hotels WHERE id=1 AND phone='' AND lat_e6 IS NULL AND cover='' AND claim_state='unclaimed' AND tenant_id IS NULL`) != 1 ||
		count(t, g, `SELECT count(*) FROM contacts WHERE status!='candidate'`) != 0 || count(t, g, `SELECT count(*) FROM pins WHERE status!='candidate'`) != 0 {
		t.Error("a phone, position or claim was approved by publishing")
	}
	if d, err := g.Get(ctx, 8); err != nil || d.Reported != 24 {
		t.Error("rooms reported", d.Reported, err)
	}
	// A public hotel that loses its street leaves the site.
	if err := g.Edit(ctx, "rev", 8, Edit{Name: "Good Inn", State: "Edo", City: "Auchi", Address: "Auchi"}); err != nil {
		t.Fatal(err)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE id=8 AND lifecycle='reviewed'`) != 1 {
		t.Error("still public without a street")
	}
	var out bytes.Buffer
	if err := g.Counts(ctx, &out); err != nil || !strings.Contains(out.String(), "PUBLIC in the directory") {
		t.Error(out.String(), err)
	}
}

func TestPublishingGoes500AtATime(t *testing.T) {
	g := open(t)
	var list []map[string]any
	var ids []int64
	for i := range 620 {
		list = append(list, map[string]any{"hotel_id": i + 1, "name": fmt.Sprintf("Inn Number %d", i+1), "state": "Lagos", "city": "Ikeja", "address": fmt.Sprintf("%d Allen Avenue, Ikeja", i+1)})
		ids = append(ids, int64(i+1))
	}
	inbox(t, g, "h.json", list)
	load(t, g, "hotels", "h.json", false)
	if _, err := g.SetLifecycle(ctx, "rev", ids, "published", basis); err == nil {
		t.Error("620 at once")
	}
	m, left, err := g.PublishNext(ctx, "boss", basis, "")
	if err != nil || m.Changed != 500 || left != 120 {
		t.Fatalf("%d, %d left: %v", m.Changed, left, err)
	}
	if m, left, _ = g.PublishNext(ctx, "boss", basis, "Kano"); m.Changed != 0 || left != 0 {
		t.Error("the state filter")
	}
	if m, left, _ = g.PublishNext(ctx, "boss", basis, "Lagos"); m.Changed != 120 || left != 0 {
		t.Errorf("%d, %d left", m.Changed, left)
	}
	if count(t, g, `SELECT count(*) FROM audit WHERE action='set_published'`) != 620 {
		t.Error("each hotel has its own line in the history")
	}
	// All or nothing: a failure half way leaves no hotel published.
	g.DB.Exec(`UPDATE hotels SET lifecycle='draft'`)
	g.DB.Exec(`CREATE TRIGGER fail BEFORE UPDATE OF lifecycle ON hotels WHEN new.id=40 BEGIN SELECT RAISE(ABORT,'no'); END`)
	if m, err := g.SetLifecycle(ctx, "rev", ids[:100], "published", basis); err == nil || m.Changed != 0 || count(t, g, `SELECT count(*) FROM hotels WHERE lifecycle='published'`) != 0 {
		t.Errorf("%+v %v", m, err)
	}
}

func TestFarApartDoublesNeedAPersonsWord(t *testing.T) {
	g := open(t)
	inbox(t, g, "h.json", []map[string]any{
		{"hotel_id": 1, "name": "Grand Hotel", "state": "Lagos", "city": "Ikeja", "address": "1 Allen Avenue, Ikeja"},
		{"hotel_id": 2, "name": "Grand Suites", "state": "Lagos", "city": "Lekki", "address": "2 Admiralty Way, Lekki"},
		{"hotel_id": 3, "name": "Grand Lodge", "state": "Lagos", "city": "Ikeja", "address": "3 Opebi Road, Ikeja"},
		{"hotel_id": 4, "name": "The Grand Inn", "state": "Lagos", "city": "Lekki", "address": "2 Admiralty Way, Lekki Phase 1"},
	})
	load(t, g, "hotels", "h.json", false)
	if _, _, err := g.SettleFar(ctx, "rev", ""); err == nil {
		t.Error("settled without a word")
	}
	if n, left, err := g.SettleFar(ctx, "rev", "Different towns and streets, 18 Dec"); n != 2 || left != 0 || err != nil {
		t.Fatal(n, left, err)
	}
	if p, _ := g.Publishing(ctx, "pending", "", 0, 1); p["eligible"] != 0 || p["pending"] != 4 {
		t.Errorf("the pairs in one town still wait: %v", p)
	}
}

// Publishing doesn't freeze a record: imports go on updating what the source
// says, and never what a person set.
func TestImportsUpdateAllButWhatAPersonSet(t *testing.T) {
	g := open(t)
	inbox(t, g, "h.json", []map[string]any{{"hotel_id": 1, "name": "Palm Court", "state": "Lagos", "city": "Ikeja", "lga": "Ikeja", "address": "12 Allen Avenue, Ikeja", "amenities": []string{"Wifi"}, "room_count": 12, "phone": "08031110001"}})
	load(t, g, "hotels", "h.json", false)
	g.SetLifecycle(ctx, "rev", []int64{1}, "published", basis)
	if err := g.DecideContact(ctx, "rev", 1, true, "Called, the manager answered", ""); err != nil {
		t.Fatal(err)
	}
	if err := g.Edit(ctx, "rev", 1, Edit{Name: "Palm Court Hotel Ikeja", State: "Lagos", City: "Ikeja", LGA: "Ikeja", Address: "12 Allen Avenue, Ikeja"}); err != nil {
		t.Fatal(err)
	}
	inbox(t, g, "h2.json", []map[string]any{{"hotel_id": 1, "name": "Palm Crt", "state": "Lagos", "city": "Ikeja", "address": "12B Allen Avenue, Ikeja", "amenities": []string{"Wifi", "Gym"}, "room_count": 20, "phone": "08039999999"}})
	n, notes := load(t, g, "hotels", "h2.json", false)
	if n[1] != 1 || !has(notes, "Ours was kept: name") {
		t.Errorf("%v %v", n, notes)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE name='Palm Court Hotel Ikeja' AND address='12B Allen Avenue, Ikeja' AND reported_rooms=20 AND amenities LIKE '%Gym%' AND phone='+2348031110001' AND lifecycle='published' AND publish_basis!=''`) != 1 {
		t.Error("the person's name and phone should stay, and the rest be new")
	}
	if count(t, g, `SELECT count(*) FROM contacts WHERE value='+2348039999999' AND status='candidate'`) != 1 {
		t.Error("the new number waits for a person")
	}
	// A page read half way must not empty a listing guests can see.
	inbox(t, g, "h3.json", []map[string]any{{"hotel_id": 1, "name": "Test", "state": "", "address": "Ikeja"}})
	load(t, g, "hotels", "h3.json", false)
	if count(t, g, `SELECT count(*) FROM hotels WHERE state='Lagos' AND city='Ikeja' AND lga='Ikeja' AND address='12B Allen Avenue, Ikeja' AND address_ok=1 AND amenities!='[]' AND reported_rooms=20 AND lifecycle='published'`) != 1 {
		t.Error("something was swapped for nothing")
	}
	// "I have checked them all": then nothing changes.
	if err := g.Edit(ctx, "rev", 1, Edit{Name: "Palm Court Hotel Ikeja", State: "Lagos", City: "Ikeja", LGA: "Ikeja", Address: "12B Allen Avenue, Ikeja", Keep: true}); err != nil {
		t.Fatal(err)
	}
	load(t, g, "hotels", "h2.json", false)
	inbox(t, g, "h4.json", []map[string]any{{"hotel_id": 1, "name": "Other", "state": "Kano", "city": "Kano", "address": "9 Bompai Road, Kano"}})
	load(t, g, "hotels", "h4.json", false)
	if count(t, g, `SELECT count(*) FROM hotels WHERE state='Lagos' AND address='12B Allen Avenue, Ikeja' AND name='Palm Court Hotel Ikeja'`) != 1 {
		t.Error("checked facts were overwritten")
	}
	// An approved owner's record is theirs.
	g.DB.Exec(`UPDATE hotels SET claim_state='approved',fixed=''`)
	inbox(t, g, "h5.json", []map[string]any{{"hotel_id": 1, "name": "Taken Over", "state": "Kano", "address": "9 Bompai Road, Kano"}})
	load(t, g, "hotels", "h5.json", false)
	if count(t, g, `SELECT count(*) FROM hotels WHERE name='Palm Court Hotel Ikeja'`) != 1 {
		t.Error("an import changed an owner's hotel")
	}
}

func TestPhotoFolder(t *testing.T) {
	g := open(t)
	inbox(t, g, "h.json", []map[string]any{{"hotel_id": 7, "name": "Palm Court", "state": "Lagos"}})
	load(t, g, "hotels", "h.json", false)
	inbox(t, g, "p/7/a.jpg", photo(t, 640, 480))
	inbox(t, g, "p/7/.b.jpg.Xy1", []byte("half"))
	inbox(t, g, "p/7/c.webp", []byte("x"))
	inbox(t, g, "p/7/notes.json", []byte(`{"images":[{"local_path":"out/images/7/a.jpg","room_name":"Deluxe"}]}`))
	inbox(t, g, "p/404/a.jpg", photo(t, 650, 480)) // no such hotel
	os.Symlink("/etc/passwd", filepath.Join(g.Dir, "inbox", "p/7/z.jpg"))
	f, err := g.PhotoFolder("p", "photos.jsonl")
	if err != nil || f != (Folder{Hotels: 2, Photos: 2, Unusable: 1, Unfinished: 1}) {
		t.Fatalf("%+v %v", f, err)
	}
	n, _ := load(t, g, "images", "photos.jsonl", false)
	if n[0] != 1 || n[3] != 1 || count(t, g, `SELECT count(*) FROM images WHERE hotel_id=1 AND room='Deluxe' AND status='staged'`) != 1 {
		t.Errorf("only its own hotel's photo, waiting for a person: %v", n)
	}
	if _, err := g.PhotoFolder("../..", "x.jsonl"); err == nil {
		t.Error("left the inbox")
	}
}
