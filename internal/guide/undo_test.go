package guide

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUndoAnImport(t *testing.T) {
	g := open(t)
	inbox(t, g, "old.json", []map[string]any{{"hotel_id": 1, "name": "First Inn", "state": "Lagos"}})
	load(t, g, "hotels", "old.json", false)
	inbox(t, g, "new.json", []map[string]any{{"hotel_id": 1, "name": "First Inn", "state": "Lagos", "city": "Ikeja"}, {"hotel_id": 2, "name": "Second Inn", "state": "Kano"}, {"hotel_id": 3, "name": "Third Inn", "state": "Kano"}, {"hotel_id": 4, "name": "Claimed Inn", "state": "Edo"}})
	load(t, g, "hotels", "new.json", false)
	if _, err := g.SetLifecycle(ctx, "rev", []int64{2}, "published", "Owner confirmed, 17 Dec 2026"); err != nil {
		t.Fatal(err)
	}
	g.DB.Exec(`UPDATE hotels SET claim_state='pending' WHERE id=4`)
	if n, err := g.Undo(ctx, "boss", 2); err != nil || n != 2 {
		t.Fatalf("took back %d: %v", n, err)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE lifecycle='archived' AND id IN (2,3)`) != 2 || count(t, g, `SELECT count(*) FROM hotels WHERE lifecycle='draft' AND id IN (1,4)`) != 2 {
		t.Error("only what the import brought, and nobody claims, should go")
	}
	if n, _ := load(t, g, "hotels", "new.json", false); n != [4]int{0, 2, 2, 0} || count(t, g, `SELECT count(*) FROM hotels WHERE lifecycle='draft'`) != 4 {
		t.Errorf("importing again should bring them back: %v", n)
	}
	inbox(t, g, "c.json", []map[string]any{{"hotel_id": 1, "value": "08031110001"}})
	load(t, g, "contacts", "c.json", false)
	if n, err := g.Undo(ctx, "boss", 4); n != 1 || err != nil || count(t, g, `SELECT count(*) FROM contacts WHERE status='rejected'`) != 1 {
		t.Errorf("contacts: %d %v", n, err)
	}
	if n, _ := load(t, g, "contacts", "c.json", false); n[0] != 1 || count(t, g, `SELECT count(*) FROM contacts WHERE status='candidate'`) != 1 {
		t.Errorf("contacts again: %v", n)
	}
	load(t, g, "hotels", "new.json", true)
	if _, err := g.Undo(ctx, "boss", 6); err == nil {
		t.Error("a trial run can't be undone")
	}
	if _, err := g.Undo(ctx, "boss", 99); err != ErrNotFound {
		t.Error(err)
	}
}

func TestPhotosTogether(t *testing.T) {
	g := open(t)
	inbox(t, g, "h.json", []map[string]any{{"hotel_id": 1, "name": "First Inn", "state": "Lagos"}, {"hotel_id": 2, "name": "Second Inn", "state": "Kano"}})
	load(t, g, "hotels", "h.json", false)
	for i := 0; i < 2; i++ {
		inbox(t, g, []string{"a.jpg", "b.jpg"}[i], photo(t, 640+i, 480))
	}
	inbox(t, g, "i.json", []map[string]any{{"hotel_id": 1, "file": "a.jpg"}, {"hotel_id": 2, "file": "b.jpg"}})
	load(t, g, "images", "i.json", false)
	v, err := g.Photos(ctx, PhotoAsk{})
	if err != nil || v["total"] != 2 || len(v["photos"].([]Row)) != 2 {
		t.Fatalf("waiting: %v %v", v, err)
	}
	if v, _ := g.Photos(ctx, PhotoAsk{State: "Kano"}); v["total"] != 1 {
		t.Error("the state filter")
	}
	if g.DecideImages(ctx, "rev", []int64{1, 2}, true, "yes") == nil || count(t, g, `SELECT count(*) FROM images WHERE status='staged'`) != 2 {
		t.Error("no permission written, so none may be shown")
	}
	if err := g.DecideImages(ctx, "rev", []int64{1, 2}, true, "Letter from both owners, 1 Dec 2026"); err != nil || count(t, g, `SELECT count(*) FROM hotels WHERE cover!=''`) != 2 {
		t.Error("both should show", err)
	}
	if n, err := g.Undo(ctx, "boss", 2); n != 2 || err != nil || count(t, g, `SELECT count(*) FROM hotels WHERE cover!=''`) != 0 {
		t.Errorf("undone photos must leave the site: %d %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(g.Dir, "originals")); err != nil {
		t.Error("nothing is deleted")
	}
}

func TestFacilitiesAreRead(t *testing.T) {
	g := open(t)
	for i, c := range []struct {
		list []string
		want string
	}{
		{[]string{"Free Wi-Fi", "Outdoor swimming pool"}, "Wi-Fi Swimming pool"},
		{[]string{"Pool table", "Barbecue", "Fishing"}, ""},
		{[]string{"24 hours electricity", "Bar/Lounge", "Conference hall", "Fitness centre"}, "Bar Gym Power backup Event space"},
	} {
		inbox(t, g, "h.json", []map[string]any{{"hotel_id": i + 1, "name": "Inn", "state": "Lagos", "amenities": c.list}})
		load(t, g, "hotels", "h.json", false)
		var bits int
		g.DB.QueryRow(`SELECT facilities FROM hotels WHERE source_id=?`, i+1).Scan(&bits)
		got := ""
		for _, n := range facilityNames(bits) {
			if got != "" {
				got += " "
			}
			got += n
		}
		if got != c.want {
			t.Errorf("%v: %q", c.list, got)
		}
	}
}
