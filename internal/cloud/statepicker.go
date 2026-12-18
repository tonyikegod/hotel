package cloud

import (
	"net/url"
	"sort"
	"strconv"

	"hms/internal/guide"
)

// The home page's "find your state" box (T79). Instead of a long list of every
// state and city, the page shows a few states and a box: typing narrows the
// list at once to matching states and cities, and "Show all states" opens the
// rest. Every link is in the page, so search engines and phones without
// scripts still reach /directory or /find.

// pickItem is one state or city in the box.
type pickItem struct {
	Name, Sub, URL string
	Key            string // other names typing should match, beyond the name and Sub shown
	Top            bool   // shown before anything is typed
	City           bool   // shown only when typing matches it
}

type picker struct {
	Items  []pickItem
	States int    // how many states, for "Show all 37 states"
	More   string // where to go without scripts: the full list of states
}

// popularStates are shown first when there are no hotel counts to rank by.
var popularStates = []string{"Lagos", "FCT", "Rivers", "Oyo", "Enugu", "Kano"}

// pickerTop is how many states show before anything is typed.
const pickerTop = 6

// stateKey is other names people type for a state. The name and the line
// under it are matched from the page itself, keeping the page small.
func stateKey(name string) string {
	return map[string]string{"FCT": "abuja federal capital territory", "Akwa Ibom": "akwaibom uyo", "Cross River": "crossriver calabar"}[name]
}

// homePicker builds the box. With hotel counts from the guide, states link to
// the guide and are ranked by how many hotels they have, showing the count;
// without, states and cities link to the hotels that take bookings.
func homePicker(rows []stateRow) *picker {
	p := &picker{}
	if len(rows) > 0 {
		sorted := append([]stateRow(nil), rows...)
		sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].N > sorted[j].N })
		for i, r := range sorted {
			sub := strconv.Itoa(r.N) + " hotels"
			if r.N == 1 {
				sub = "1 hotel"
			}
			p.Items = append(p.Items, pickItem{Name: r.Name, Sub: sub, URL: r.URL, Key: stateKey(r.Name), Top: i < pickerTop})
		}
		p.States, p.More = len(sorted), "/directory"
		return p
	}
	top := map[string]bool{}
	for _, n := range popularStates {
		top[n] = true
	}
	names := append([]string(nil), popularStates...)
	for _, n := range guide.States {
		if !top[n] {
			names = append(names, n)
		}
	}
	for _, n := range names {
		p.Items = append(p.Items, pickItem{Name: n, URL: "/hotels/" + url.PathEscape(n), Key: stateKey(n), Top: top[n]})
	}
	for _, c := range cities {
		p.Items = append(p.Items, pickItem{Name: c.City, Sub: c.State, URL: "/hotels/" + url.PathEscape(c.State) + "/" + url.PathEscape(c.City), City: true})
	}
	p.States, p.More = len(names), "/find"
	return p
}
