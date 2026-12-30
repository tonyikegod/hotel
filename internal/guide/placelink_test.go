package guide

import (
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHotelSendsItsPlace(t *testing.T) {
	warri(t)
	g := open(t)
	id := hotel(t, g, "Blue Moon Hotel", "Delta", "Warri", "3 Airport Rd")
	g.DB.Exec(`UPDATE hotels SET phone='+2348031234567',lifecycle='published' WHERE id=?`, id)
	old, err := g.MakePlaceLink(ctx, "ada@ghms.ng", id)
	if err != nil {
		t.Fatal(err)
	}
	l, err := g.MakePlaceLink(ctx, "ada@ghms.ng", id)
	if err != nil || l.Phone != "+2348031234567" || len(l.Token) != 32 {
		t.Fatal(l, err)
	}
	if count(t, g, `SELECT count(*) FROM place_links WHERE token_hash=?`, l.Token) != 0 {
		t.Fatal("the link itself is kept")
	}
	if _, err := g.OpenPlaceLink(ctx, old.Token); err != ErrNotFound {
		t.Fatal("a newer link ends the old one:", err)
	}
	if p, err := g.OpenPlaceLink(ctx, l.Token); err != nil || p.Name != "Blue Moon Hotel" || p.Where != "Warri, Delta" {
		t.Fatal(p, err)
	}
	for _, bad := range []struct {
		name, role string
		lat, lng   float64
	}{{"Jo", "Manager", 5.55, 5.78}, {"John Okoro", "", 5.55, 5.78}, {"John Okoro", "Manager", 51.5, -.1}, {"John Okoro", "Manager", 12.0, 8.5}, {"John Okoro", "Manager", 5.5167, 5.75}} {
		if _, err := g.SendPlace(ctx, l.Token, bad.name, bad.role, "", How{Way: "phone", Accuracy: 8}, bad.lat, bad.lng); err == nil {
			t.Errorf("accepted: %+v", bad)
		}
	}
	if _, err := g.SendPlace(ctx, l.Token, "John Okoro", "Manager", "5 Airport Road", How{Way: "phone", Accuracy: 8}, 5.5508, 5.7802); err != nil {
		t.Fatal("a mistake must not use up the link:", err)
	}
	if _, err := g.SendPlace(ctx, l.Token, "John Okoro", "Manager", "", How{Way: "phone", Accuracy: 8}, 5.6, 5.7); err != ErrNotFound {
		t.Fatal("a link works once:", err)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE lat_e6 IS NOT NULL`) != 0 {
		t.Fatal("shown before a person approved it")
	}
	list, err := g.LocateCandidates(ctx, ClassOwner, "", 1, 50)
	if err != nil || list["total"] != int64(1) {
		t.Fatal(list, err)
	}
	r := list["rows"].([]Row)[0]
	if why := r["evidence"].(string); !strings.Contains(why, "John Okoro, Manager") || !strings.Contains(why, "ada@ghms.ng") || !strings.Contains(why, "5 Airport Road") {
		t.Error(why)
	}
	// Rejected, then sent again from the same gate: it waits again.
	pin := r["id"].(int64)
	if n, _, err := g.DecidePins(ctx, "r", []PinChoice{{ID: pin}}, false, ""); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	l, _ = g.MakePlaceLink(ctx, "ada@ghms.ng", id)
	if _, err := g.SendPlace(ctx, l.Token, "Ada Eze", "Owner", "", How{Way: "phone", Accuracy: 8}, 5.5508, 5.7802); err != nil {
		t.Fatal(err)
	}
	if n, probs, err := g.DecidePins(ctx, "r", []PinChoice{{ID: pin, Exact: "building"}}, true, "Called the hotel, and the satellite view fits"); err != nil || n != 1 {
		t.Fatal(n, probs, err)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE id=? AND pin_precision='building' AND lat_e6=5550800`, id) != 1 {
		t.Fatal("not the hotel's place")
	}

	l, _ = g.MakePlaceLink(ctx, "ada@ghms.ng", id)
	g.Now = func() time.Time { return time.Now().Add(15 * 24 * time.Hour) }
	if _, err := g.OpenPlaceLink(ctx, l.Token); err != ErrNotFound {
		t.Fatal("too old:", err)
	}
	g.DB.Exec(`INSERT INTO opt_outs(phone,created_at) VALUES('+2348031234567','x')`)
	if _, err := g.MakePlaceLink(ctx, "ada@ghms.ng", id); err == nil {
		t.Fatal("this number asked not to be messaged")
	}
}

// T144 under pressure: a link opened on two phones and sent at the same
// moment is used once; a broken or made-up token finds nothing; and the
// way the pin was placed reaches the person who checks, as evidence only.
func TestPlaceLinkOnceUnderRacesAndSaysHow(t *testing.T) {
	warri(t)
	g := open(t)
	id := hotel(t, g, "Delta Rest", "Delta", "Warri", "8 Airport Rd")
	g.DB.Exec(`UPDATE hotels SET phone='+2348035550000',lifecycle='published' WHERE id=?`, id)
	l, err := g.MakePlaceLink(ctx, "ada@ghms.ng", id)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", l.Token[:31], l.Token + "x", strings.ToUpper(l.Token), "../" + l.Token, strings.Repeat("0", 32)} {
		if _, err := g.OpenPlaceLink(ctx, bad); err != ErrNotFound {
			t.Errorf("token %q opened: %v", bad, err)
		}
	}
	var wg sync.WaitGroup
	var won atomic.Int32
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := g.SendPlace(ctx, l.Token, "John Okoro", "Manager", "", How{Way: "phone", Accuracy: 7.2}, 5.5508+float64(i)*1e-5, 5.7802); err == nil {
				won.Add(1)
			}
		}()
	}
	wg.Wait()
	if won.Load() != 1 || count(t, g, `SELECT count(*) FROM pins WHERE hotel_id=?`, id) != 1 {
		t.Fatalf("one link, %d sends taken, %d pins", won.Load(), count(t, g, `SELECT count(*) FROM pins WHERE hotel_id=?`, id))
	}
	var why, status string
	g.DB.QueryRow(`SELECT evidence,status FROM pins WHERE hotel_id=?`, id).Scan(&why, &status)
	if !strings.Contains(why, "phone's own location") || !strings.Contains(why, "about 8 m") || status != "candidate" {
		t.Fatalf("evidence %q, status %q", why, status)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE id=? AND lat_e6 IS NOT NULL`, id) != 0 {
		t.Fatal("a sent position must wait for a person")
	}
	for way, says := range map[string]string{"hand": "by hand", "typed": "typed", "search": "not checked on the ground", "": "not known"} {
		if w := (How{Way: way}).words(); !strings.Contains(w, says) {
			t.Errorf("%q: %q", way, w)
		}
	}
	l2, _ := g.MakePlaceLink(ctx, "ada@ghms.ng", id)
	if _, err := g.SendPlace(ctx, l2.Token, "John Okoro", "Manager", "", How{}, math.NaN(), 5.78); err == nil {
		t.Fatal("NaN accepted")
	}
}
