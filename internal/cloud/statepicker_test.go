package cloud

import (
	"strings"
	"testing"

	"hms/internal/guide"
)

// T79: the home page shows a few states; the rest are in the page, found by
// typing, so the list is short but every state and city is still reachable.
func TestHomePicker(t *testing.T) {
	// Without guide counts: popular states first, every state, then cities.
	p := homePicker(nil)
	top, states, towns := 0, 0, 0
	for _, it := range p.Items {
		switch {
		case it.City:
			towns++
		default:
			states++
			if it.Top {
				top++
			}
		}
	}
	if top != pickerTop || states != len(guide.States) || towns != len(cities) || p.States != len(guide.States) || p.More != "/find" {
		t.Fatalf("top %d, states %d, towns %d, %+v", top, states, towns, p.More)
	}
	if p.Items[0].Name != "Lagos" || p.Items[1].Name != "FCT" || !strings.Contains(p.Items[1].Key, "abuja") {
		t.Fatalf("Lagos then FCT (found by typing Abuja) should lead: %+v %+v", p.Items[0], p.Items[1])
	}
	if p.Items[1].URL != "/hotels/FCT" {
		t.Fatalf("state link %q", p.Items[1].URL)
	}

	// With guide counts: ranked by hotels, with the count, linking to the guide.
	rows := []stateRow{{"Kano", "/directory/Kano", 3}, {"Lagos", "/directory/Lagos", 120}, {"Oyo", "/directory/Oyo", 1}}
	g := homePicker(rows)
	if g.Items[0].Name != "Lagos" || g.Items[0].Sub != "120 hotels" || g.Items[2].Sub != "1 hotel" || g.More != "/directory" || g.States != 3 {
		t.Fatalf("guide picker: %+v", g)
	}
	for _, it := range g.Items {
		if it.City {
			t.Fatal("the guide's box lists states only")
		}
	}
}
