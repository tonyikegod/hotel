package guide

import (
	"strings"
	"testing"
)

func TestInventoryCountsEveryRecordOnce(t *testing.T) {
	g := madeDirectory(t, 4, 1500)
	g.DB.Exec(`UPDATE hotels SET lifecycle='archived' WHERE id IN (5,6,7)`)
	g.DB.Exec(`UPDATE hotels SET tenant_id=id WHERE id IN (8,9)`)
	g.DB.Exec(`UPDATE hotels SET state='' WHERE id=10`)
	g.DB.Exec(`UPDATE hotels SET city='' WHERE id=11`)
	g.DB.Exec(`INSERT INTO duplicates(a,b,reason,created_at) VALUES(12,13,'same phone','x')`)
	var states, towns []InventoryRow
	for i, byTown := range []bool{false, true} {
		list, err := g.Inventory(ctx, byTown, map[string]int{"Lagos": 3})
		if err != nil {
			t.Fatal(err)
		}
		n, doubles, reg, put := 0, 0, 0, 0
		for _, r := range list {
			n += r.Public + r.Waiting + r.Registered + r.Put
			doubles, reg, put = doubles+r.Doubles, reg+r.Registered, put+r.Put
		}
		if n != 1500 || doubles != 2 || reg != 2 || put != 3 {
			t.Errorf("counted %d records, %d doubles, %d registered, %d put away", n, doubles, reg, put)
		}
		if i == 0 {
			states = list
		} else {
			towns = list
		}
	}
	if len(states) != 38 || states[len(states)-1].State != NoState { // 36, Abuja, and not known
		t.Errorf("%d states, last %q", len(states), states[len(states)-1].State)
	}
	var out strings.Builder
	WriteInventory(&out, states, false)
	WriteInventory(&out, towns, true)
	for _, w := range []string{"Zamfara", "All", "Lagos, Ikeja", "no town"} {
		if !strings.Contains(out.String(), w) {
			t.Errorf("no %q in the report", w)
		}
	}
}

func TestDoubts(t *testing.T) {
	g := open(t)
	for i := range 4 {
		put(t, g, "Marina "+string(rune('A'+i)), "Akwa Ibom", "Eket", "3 Marina Road, Eket")
		put(t, g, "Aba "+string(rune('A'+i)), "Abia", "Aba", "9 Azikiwe Road, Aba")
	}
	wrong := put(t, g, "Grand Ville", "Abia", "Aba", "4 Afaha Uqua Road, Eket")
	broken := put(t, g, "Azikiwe House", "Abia", "Aba", "Â 230 Azikiwe Road, Aba")
	put(t, g, "Road House", "Rivers", "Port Harcourt", "12 Aba Road, Port Harcourt") // a road, not the town
	put(t, g, "Both", "Abia", "Aba", "Eket Close, Eket, Aba")                        // names its own town too
	g.DB.Exec(`UPDATE hotels SET lifecycle='published'`)
	list, err := g.Doubts(ctx)
	if err != nil || len(list) != 2 {
		t.Fatal(list, err)
	}
	for _, d := range list {
		if d.ID != wrong && d.ID != broken {
			t.Error(d)
		}
	}
	if l, err := g.Numbered(ctx, Find{Q: "azikiwe house"}, 1, 5); err != nil || len(l.Hotels) == 0 || l.Hotels[0].Address != "230 Azikiwe Road, Aba" {
		t.Error(l.Hotels, err)
	}
}

// TestReasonsAreTrue checks every reason given against the record itself.
func TestReasonsAreTrue(t *testing.T) {
	g := madeDirectory(t, 6, 3000)
	seen := map[string]int{}
	for _, q := range []string{"royal hotel", "royal hotel aba", "golden palm ibadan", "hotels in aba", "hotels in lagos", "lagos palace", "hotels with pool in enugu", "with gym", "opebi", "aba road port harcourt",
		"harmny hotel", "crystal zzqq kano", "hotels in uyo with bar and gym", "grace", "ikeja", "peace hotel prices", "goldn", "hotels in effurun warri"} {
		l, err := g.Numbered(ctx, Find{Q: q}, 1, 24)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range l.Hotels {
			if len(h.Why) == 0 {
				t.Errorf("%s: %s has no reason", q, h.Name)
			}
			name, address := ExpandPlaces(h.Name), ExpandPlaces(h.Address+" "+h.City+" "+h.State)
			for _, r := range h.Why {
				seen[r.Code]++
				_, word, _ := strings.Cut(r.Say, "“")
				word, _, _ = strings.Cut(word, "”")
				all := func(in string) bool {
					for _, w := range strings.Fields(word) {
						if !strings.Contains(in, " "+strings.TrimSuffix(w, "s")) {
							return false
						}
					}
					return true
				}
				ok := true
				switch r.Code {
				case WhyInName, WhyOnly, WhyNear:
					ok = all(name)
				case WhyAddress:
					ok = all(address)
				case WhySome:
					ok = all(name + address)
				case WhyTown:
					ok = strings.EqualFold(r.Say, "In "+h.City)
				case WhyThere:
					ok = strings.Contains(address, strings.TrimSpace(ExpandPlaces(strings.TrimPrefix(r.Say, "Its address names "))))
				case WhyState:
					ok = r.Say == "In "+stateSaid(h.State)
				case WhyHas:
					for _, i := range []int{1, 4, 5} {
						if strings.Contains(r.Say, Facilities[i].With()) {
							ok = ok && strings.Contains(strings.Join(h.Has, ","), Facilities[i].Name)
						}
					}
				}
				if !ok {
					t.Errorf("%s: %s, %s, %s, %s: untrue: %s", q, h.Name, h.Address, h.City, h.State, r.Say)
				}
			}
		}
	}
	for _, c := range []string{WhyName, WhyInName, WhyNear, WhyAddress, WhyTown, WhyState, WhyHas, WhySome} {
		if seen[c] == 0 {
			t.Errorf("no result had the reason %s: %v", c, seen)
		}
	}
}
