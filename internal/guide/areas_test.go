package guide

import (
	"fmt"
	"testing"
)

func TestAreasCountEveryPublicHotel(t *testing.T) {
	warri(t)
	x, g := pilotMap(t), open(t)
	add := func(n int, state, city string) {
		for i := 0; i < n; i++ {
			id := put(t, g, fmt.Sprintf("%s %s Hotel %d", state, city, i), state, city, "1 Some Road")
			g.DB.Exec(`UPDATE hotels SET lifecycle='published' WHERE id=?`, id)
		}
	}
	add(5, "FCT", "Garki")
	add(2, "FCT", "Abuja")
	add(3, "FCT", "Nowhere Quarter")
	add(1, "FCT", "")
	add(4, "Lagos", "Oregun")
	add(6, "Lagos", "Ikeja")
	add(2, "Rivers", "Port Harcourt")
	put(t, g, "A Draft", "Lagos", "Ikeja", "1 Some Road") // not public: never counted
	// one of Garki's is approved, so it has a pin and leaves the number
	g.DB.Exec(`UPDATE hotels SET lat_e6=9031000,lng_e6=7491000,pin_precision='building' WHERE id=(SELECT min(id) FROM hotels WHERE city='Garki')`)
	g.DB.Exec(`UPDATE meta SET v=v+1 WHERE k='rev'`)

	far, err := g.Areas(ctx, x, "", 2, 4, 15, 14, 6)
	if err != nil {
		t.Fatal(err)
	}
	all := 0
	for _, m := range far.Marks {
		if !m.Whole || len(m.Areas) != 1 || m.Areas[0].Name != "" {
			t.Errorf("%+v", m)
		}
		all += m.N
	}
	if all != 23 || len(far.Marks) != 3 {
		t.Fatalf("%d of 23 hotels in %d states", all, len(far.Marks))
	}

	near, err := g.Areas(ctx, x, "FCT", 7, 8.8, 7.8, 9.3, 16)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, m := range near.Marks {
		for _, a := range m.Areas {
			got[a.Name] = a.N
			if a.Name == "Garki" && Km(m.Lat, m.Lng, 9.03, 7.49) > 0.1 {
				t.Errorf("Garki is at %v,%v", m.Lat, m.Lng)
			}
			if a.Name == "Abuja" && Km(m.Lat, m.Lng, 9.175833, 7.180833) < 5 {
				t.Error("Abuja is at Suleja again")
			}
		}
	}
	if got["Garki"] != 4 || got["Abuja"] != 2 || len(got) != 2 || near.Unplaced != 4 {
		t.Fatalf("%v, %d not placed", got, near.Unplaced)
	}
	// Close to each other they become one number that names both.
	wide, err := g.Areas(ctx, x, "Lagos", 2, 5, 8, 9, 8)
	if err != nil || len(wide.Marks) != 1 || wide.Marks[0].N != 10 || wide.Marks[0].Areas[0] != (AreaName{"Lagos", "Ikeja", 6}) || wide.Unplaced != 0 {
		t.Fatalf("%+v %v", wide, err)
	}
	// Without the map index the towns we know are still there.
	bare, err := g.Areas(ctx, nil, "Lagos", 2, 5, 8, 9, 8)
	if err != nil || len(bare.Marks) != 1 || bare.Marks[0].N != 6 || bare.Unplaced != 4 {
		t.Fatalf("%+v %v", bare, err)
	}
	if _, err := g.Areas(ctx, x, "", 5, 5, 2, 9, 8); err == nil {
		t.Error("a view inside out")
	}
}
