package guide

import (
	"testing"
	"time"
)

func TestPinDesk(t *testing.T) {
	warri(t)
	g := open(t)
	at := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	g.Now = func() time.Time { return at }
	small := hotel(t, g, "Lonely Lodge", "Delta", "Asaba", "1 Quiet Road")
	big := []int64{hotel(t, g, "First Hotel", "Delta", "Warri", "1 Deco Road"), hotel(t, g, "Second Hotel", "Delta", "Warri", "2 Deco Road"), hotel(t, g, "Third Hotel", "Delta", "Warri", "3 Deco Road")}
	noAddress := hotel(t, g, "No Address Hotel", "Delta", "Warri", "")
	g.DB.Exec(`UPDATE hotels SET address_ok=(address!='')`)
	next := func(who, state string) int64 {
		t.Helper()
		h, err := g.DeskNext(ctx, who, state)
		if err != nil {
			t.Fatal(err)
		}
		if h == nil {
			return 0
		}
		return h["id"].(int64)
	}
	ada, ben := next("ada", ""), next("ben", "")
	if ada != big[0] || ben != big[1] {
		t.Fatalf("two people have %d and %d: the biggest town first, never the same hotel", ada, ben)
	}
	if next("ada", "") != ada {
		t.Fatal("asking again gives the hotel they have")
	}
	if err := g.DeskPlace(ctx, "ben", ada, 5.55, 5.78, "building", "Called the hotel today"); err == nil {
		t.Fatal("placed a hotel someone else has")
	}
	for _, bad := range []struct {
		lat, lng   float64
		exact, how string
	}{{5.55, 5.78, "area", "Called the hotel today"}, {5.55, 5.78, "building", "yes"}, {51, 0, "building", "Called the hotel today"}, {5.5167, 5.75, "building", "Called the hotel today"}} {
		if err := g.DeskPlace(ctx, "ada", ada, bad.lat, bad.lng, bad.exact, bad.how); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if count(t, g, `SELECT count(*) FROM pins`) != 0 {
		t.Fatal("a refused position was kept")
	}
	if err := g.DeskPlace(ctx, "ada", ada, 5.5508, 5.7802, "building", "Called the hotel today"); err != nil {
		t.Fatal(err)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE id=? AND lat_e6=5550800 AND pin_precision='building'`, ada) != 1 ||
		count(t, g, `SELECT count(*) FROM audit WHERE action='pin_approved' AND who='ada'`) != 1 {
		t.Fatal("not on the map, or not in the history")
	}
	if err := g.DeskLeave(ctx, "ben", ben, "because"); err == nil {
		t.Fatal("left without a real reason")
	}
	if err := g.DeskLeave(ctx, "ben", ben, "not_found"); err != nil {
		t.Fatal(err)
	}
	if next("ben", "") != big[2] || next("ada", "") != small || next("eve", "") != 0 || next("eve", "Lagos") != 0 {
		t.Fatal("the line is not right")
	}
	n, err := g.DeskCounts(ctx, "ada", "Delta")
	if err != nil || n["left_"] != int64(2) || n["set_aside"] != int64(1) || n["mine_today"] != int64(1) || n["no_address"] != int64(1) {
		t.Fatal(n, err)
	}
	at = at.Add(21 * time.Minute) // ben went home: his hotel goes back in line
	if next("eve", "") != big[2] {
		t.Fatal("a hotel nobody works on any more should come back")
	}
	if err := g.DeskPlace(ctx, "ben", big[2], 5.55, 5.78, "building", "Called the hotel today"); err == nil {
		t.Fatal("ben's time was over and eve has it")
	}
	at = at.Add(61 * 24 * time.Hour)
	if next("ben", "") == 0 || count(t, g, `SELECT count(*) FROM pin_desk WHERE hotel_id=?`, noAddress) != 0 {
		t.Fatal("after two months a hotel that was left comes back; one without an address never does")
	}
}
