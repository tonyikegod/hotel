package guide

import (
	"strings"
	"testing"
)

// The table names real states and towns we know, and nothing that is a town
// or a state by itself.
func TestInsideTable(t *testing.T) {
	towns, states := map[string]bool{}, map[string]bool{}
	for _, p := range Places {
		towns[strings.Join(plain(p.City), " ")+"|"+p.State] = true
	}
	for _, s := range States {
		states[s] = true
	}
	for k, x := range insides {
		if !states[x.State] {
			t.Errorf("%s: no state %q", x.Name, x.State)
		}
		if len(strings.Fields(k)) > 5 {
			t.Errorf("%s has too many words to be found", x.Name)
		}
		if towns[k+"|"+x.State] {
			t.Errorf("%s is a town of ours already", x.Name)
		}
	}
	if len(insides) < 90 {
		t.Error("only", len(insides))
	}
}

func TestVague(t *testing.T) {
	for q, want := range map[string]string{"hotel close to a university": "university", "hotels near the airport": "airport", "hotels near Enugu airport": "", "hotels near a hospital in Kano": "",
		"university hotel": "", "hotels near me": "", "hotels near the teaching hospital": "hospital", "": ""} {
		if got := vague(plain(q)); got != want {
			t.Errorf("%q: %q, want %q", q, got, want)
		}
	}
}
