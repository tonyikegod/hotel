package guide

import (
	"strings"
	"sync"
	"testing"
)

const looked = "Compared with the satellite view"

func pinID(t *testing.T, g *Store, hotel, lat int) (id int64) {
	t.Helper()
	if err := g.DB.QueryRow(`SELECT id FROM pins WHERE hotel_id=? AND lat_e6=?`, hotel, lat).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func says(t *testing.T, err error, words string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), words) {
		t.Errorf("got %v, want %q", err, words)
	}
}

// reviewable are the hotels of covered with real addresses for their points.
func reviewable(t *testing.T) *Store {
	g := covered(t)
	for _, h := range []int{1, 2, 3} { // points in Lagos
		if _, err := g.DB.Exec(`UPDATE pins SET evidence='What the source said' WHERE hotel_id=?`, h); err != nil {
			t.Fatal(err)
		}
	}
	return g
}

func TestAPlacedHotelIsOnlyChangedOnPurpose(t *testing.T) {
	g := reviewable(t)
	street := pinID(t, g, 2, 6500004)
	says(t, g.DecidePin(ctx, "ben", street, true, "street", looked), "already has an approved position")
	if n, probs, err := g.DecidePins(ctx, "ben", []PinChoice{{ID: street, Exact: "street"}}, true, looked); n != 0 || len(probs) != 1 || err != nil {
		t.Error(n, probs, err)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE id=2 AND lat_e6=6500003 AND pin_precision='building'`) != 1 {
		t.Fatal("a street took the place of an approved building")
	}
	// Taking an approved position off the map is on purpose too, with a reason.
	building := pinID(t, g, 2, 6500003)
	says(t, g.DecidePin(ctx, "ben", building, false, "", looked), "already approved")
	says(t, g.CorrectPin(ctx, "ben", PinChoice{ID: building}, false, ""), "why")
	says(t, g.CorrectPin(ctx, "ben", PinChoice{ID: street, Exact: "street"}, true, "wrong"), "why")
	if err := g.CorrectPin(ctx, "ben", PinChoice{ID: street, Exact: "street"}, true, "The hotel moved, the owner called"); err != nil {
		t.Fatal(err)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE id=2 AND lat_e6=6500004 AND pin_precision='street'`) != 1 || count(t, g, `SELECT count(*) FROM pins WHERE hotel_id=2 AND status='approved'`) != 1 {
		t.Error("the correction was not kept")
	}
	if count(t, g, `SELECT count(*) FROM audit WHERE hotel_id=2 AND action='pin_corrected' AND details LIKE '%6.500003%building%The hotel moved%'`) != 1 {
		t.Error("the history doesn't say what was there and why it changed")
	}
	if err := g.CorrectPin(ctx, "ben", PinChoice{ID: street}, false, "The owner says it is wrong"); err != nil {
		t.Fatal(err)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE id=2 AND lat_e6 IS NULL`) != 1 {
		t.Error("the position is still on the map")
	}
}

func TestADecisionOnAnOldScreenIsRefused(t *testing.T) {
	g := reviewable(t)
	seen := func() map[int64]string {
		l, err := g.LocateCandidates(ctx, "", "Lagos", 1, 50)
		if err != nil {
			t.Fatal(err)
		}
		m := map[int64]string{}
		for _, r := range l["rows"].([]Row) {
			m[r["id"].(int64)] = r["version"].(string)
		}
		return m
	}
	id := pinID(t, g, 1, 6500002)
	v := seen()[id]
	if v == "" {
		t.Fatal("the list gives no version")
	}
	// The address changes while the reviewer looks at the old one.
	if _, err := g.DB.Exec(`UPDATE hotels SET address='99 Other Road' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if n, probs, _ := g.DecidePins(ctx, "ben", []PinChoice{{ID: id, Version: v, Exact: "building"}}, true, looked); n != 0 || len(probs) != 1 || !strings.Contains(probs[0], "changed") {
		t.Error(n, probs)
	}
	v = seen()[id]
	if n, probs, _ := g.DecidePins(ctx, "ben", []PinChoice{{ID: id, Version: v, Exact: "building"}}, true, looked); n != 1 {
		t.Error(probs)
	}
	if n, _, _ := g.DecidePins(ctx, "ada", []PinChoice{{ID: id, Version: v}}, false, ""); n != 0 {
		t.Error("a second reviewer undid the first from an old screen")
	}
	// What the source said stays beside what the reviewer wrote.
	if count(t, g, `SELECT count(*) FROM pins WHERE id=? AND evidence='What the source said' AND review_note=? AND proposed_precision='unknown' AND precision='building'`, id, looked) != 1 {
		t.Error("the source's evidence was written over")
	}
	r, err := g.Record(ctx, 1)
	if err != nil || r["pins"].([]Row)[0]["version"] == "" {
		t.Error("the record gives no version", err)
	}
}

func TestOneApprovalForAHotel(t *testing.T) {
	g := reviewable(t)
	a, b := pinID(t, g, 1, 6500001), pinID(t, g, 1, 6500002)
	n, probs, err := g.DecidePins(ctx, "ben", []PinChoice{{ID: a, Exact: "street"}, {ID: b, Exact: "building"}}, true, looked)
	if n != 0 || len(probs) != 1 || err != nil {
		t.Error("two positions of one hotel at once:", n, probs, err)
	}
	if n, probs, _ := g.DecidePins(ctx, "ben", []PinChoice{{ID: b}}, true, looked); n != 0 || len(probs) != 1 {
		t.Error("approved without saying what was seen there:", probs)
	}
	// Two people at the same moment: one wins.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, id := range []int64{a, b} {
		wg.Add(1)
		go func() { defer wg.Done(); errs[i] = g.DecidePin(ctx, "both", id, true, "street", looked) }()
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) || count(t, g, `SELECT count(*) FROM pins WHERE hotel_id=1 AND status='approved'`) != 1 {
		t.Error(errs)
	}
	// Archived and registered hotels are not placed here.
	if _, err := g.DB.Exec(`UPDATE hotels SET address_ok=1,address='1 Road',state='Lagos',tenant_id=5 WHERE id=4`); err != nil {
		t.Fatal(err)
	}
	says(t, g.DecidePin(ctx, "ben", pinID(t, g, 4, 6500007), true, "building", looked), "registered")
}
