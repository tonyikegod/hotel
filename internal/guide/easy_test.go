package guide

import (
	"context"
	"fmt"
	"testing"
)

// TestEasySearch is what a guest typed on the real site on 31 December 2026
// (T224): a town spelt wrong that is also a word of one far address, and a
// hotel of another state among those near an airport.
func TestEasySearch(t *testing.T) {
	was := Places
	Places = []Place{{"Lagos", "Ikeja", 6.60, 3.35}, {"Delta", "Warri", 5.55, 5.79}, {"Kogi", "Lokoja", 7.80, 6.74}}
	t.Cleanup(func() { Places = was })
	var list []map[string]any
	add := func(name, state, town, addr string) {
		list = append(list, map[string]any{"name": name, "state": state, "city": town, "address": addr})
	}
	for i := 0; i < 20; i++ {
		add(fmt.Sprintf("Number%d Hotel", i), "Lagos", "Ikeja", fmt.Sprintf("%d Allen Avenue", i+1))
	}
	add("Harmony Hotel", "Kogi", "Odo-Ere", "Ikaja, Odo-Ere")                                           // 21
	add("Lagos Airport Hotel", "Lagos", "Ikeja", "111 Obafemi Awolowo Way")                             // 22
	add("Golden Tulip Warri Airport Hotel", "Delta", "Warri", "3 Lisabi Road, Apapa, Lagos")            // 23
	add("Encore Lagos Hotel", "Lagos", "Ajao Estate", "1 Ahanor Drive, off International Airport Road") // 24
	add("Ikoya Lodge", "Delta", "Warri", "2 Ikoya Close")                                               // 25
	g, ctx := shown(t, list...), context.Background()
	ask := func(q string) Listing {
		l, err := g.Numbered(ctx, Find{Q: q}, 1, 24)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	for _, q := range []string{"Ikaja", "hotels in ikaja", "Ikaja hotels"} {
		l := ask(q)
		if l.Maybe == nil || l.Maybe.Town != "Ikeja" || l.Maybe.State != "Lagos" || l.Maybe.N < 20 {
			t.Errorf("%q: Ikeja isn't offered: %+v", q, l.Maybe)
		}
		if l.Total != 1 || l.Hotels[0].State != "Kogi" {
			t.Errorf("%q: what was typed must still be shown: %d", q, l.Total)
		}
	}
	for _, q := range []string{"Ikeja", "harmony hotel", "Warri", "Lagos", "hotel", "", "number5 hotel"} {
		if l := ask(q); l.Maybe != nil {
			t.Errorf("%q: nothing to offer, but %+v", q, l.Maybe)
		}
	}
	if l, _ := g.Numbered(ctx, Find{Q: "Ikaja", State: "Kogi"}, 1, 24); l.Maybe != nil {
		t.Error("a chosen state is never argued with")
	}
	for _, q := range []string{"hotel near lagos airport", "hotels near airport lagos"} {
		l := ask(q)
		for _, h := range l.Hotels {
			if h.State != "Lagos" {
				t.Errorf("%q: %s is in %s", q, h.Name, h.State)
			}
		}
		if l.Total != 2 {
			t.Errorf("%q: %d", q, l.Total)
		}
	}

	// near a place on the map
	if err := g.KeepPlaces(ctx, "1", []MapPlace{
		{Name: "Murtala Muhammed International Airport", Kind: "aerodrome", Lat: 6.577, Lng: 3.321},
		{Name: "Small Flying Club Airport", Kind: "aerodrome", Lat: 6.70, Lng: 3.40},
		{Name: "Osubi Airport", Kind: "aerodrome", Lat: 5.596, Lng: 5.818},
		{Name: "Ikeja City Mall", Kind: "mall", Lat: 6.614, Lng: 3.358},
		{Name: "City Mall", Kind: "mall", Lat: 6.44, Lng: 3.40},
		{Name: "General Hospital", Kind: "hospital", Lat: 6.60, Lng: 3.34}, {Name: "General Hospital", Kind: "hospital", Lat: 5.52, Lng: 5.75},
	}); err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string]string{
		"hotel near lagos airport": "Murtala Muhammed International Airport", "hotels near warri airport": "Osubi Airport", "hotels close to ikeja city mall": "Ikeja City Mall",
		"hotel near murtala muhammed airport": "Murtala Muhammed International Airport",
		"hotels near airport":                 "", "hotels near ikeja": "", "hotels near me": "", "near general hospital": "", "lagos airport hotel": "", "hotels near a mall": "", "hotels near zzz": "",
	} {
		p, err := g.Read(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if s, ok := g.SpotAsked(ctx, q, p); s.Name != want || ok != (want != "") {
			t.Errorf("%q: %q, want %q", q, s.Name, want)
		}
	}
	g.DB.Exec(`UPDATE hotels SET lat_e6=6580000,lng_e6=3330000,pin_precision='building',facilities=1 WHERE name='Encore Lagos Hotel'`)
	g.DB.Exec(`UPDATE hotels SET lat_e6=6600000,lng_e6=3350000,pin_precision='building' WHERE name='Number3 Hotel'`)
	g.DB.Exec(`UPDATE hotels SET lat_e6=5550000,lng_e6=5790000,pin_precision='building' WHERE name='Golden Tulip Warri Airport Hotel'`)
	g.DB.Exec(`UPDATE meta SET v=v+1 WHERE k='rev'`)
	at := Known{Name: "", Lat: 6.577, Lng: 3.321}
	near, n, err := g.NearSpot(ctx, at, Find{}, 24)
	if err != nil || n != 2 || near[0].Name != "Encore Lagos Hotel" || near[0].Km < .9 || near[0].Km > 1.2 || near[1].Km < 3 || near[1].Km > 5 {
		t.Errorf("closest first, with how far: %+v %v", near, err)
	}
	if near, _, _ = g.NearSpot(ctx, at, Find{Has: 1}, 24); len(near) != 1 {
		t.Errorf("a facility asked for still counts: %+v", near)
	}
	within, err := g.NearWithin(ctx, at.Lat, at.Lng, 2, 1, 24)
	if err != nil || len(within) != 1 || within[0].Name != "Encore Lagos Hotel" || within[0].Km > 2 {
		t.Fatalf("fixed radius and requested facilities: %+v %v", within, err)
	}
	within, err = g.NearWithin(ctx, at.Lat, at.Lng, .1, 1, 24)
	if err != nil || len(within) != 0 {
		t.Fatalf("no radius expansion: %+v %v", within, err)
	}

}
