package geoindex

import (
	"slices"
	"testing"
)

// One street, written the ways Nigerian addresses and maps write it, and
// streets that only look alike.
func TestOneStreetManySpellings(t *testing.T) {
	for _, p := range [][2]string{{"12 Dr. Nnamdi Azikwe Rd", "Nnamdi Azikiwe Road"}, {"Murtala Mohammed Way", "Murtala Muhammad Way"}, {"M.M. Way", "Murtala Muhammed Way"}, {"Chief Obafemi Awolowo Way", "Obafemi Awolowo Way"}, {"Alhaji Masha Rd", "Masha Road"},
		{"First Avenue", "1st Ave"}, {"Lagos Ibadan Exp Way", "Lagos-Ibadan Expressway"}, {"Lagos Ibadan Express Way", "Lagos-Ibadan Expressway"}, {"Bye Pass Road", "Bypass Road"}, {"Gen. Gowon Street", "General Gowon St."}, {"Engr. Wole Close", "Wole Cl"}} {
		a, b := StreetKey(p[0]), StreetKey(p[1])
		if StreetPlain(a) != StreetPlain(b) {
			t.Errorf("%q is %q, and %q is %q", p[0], StreetPlain(a), p[1], StreetPlain(b))
		}
		if a != b && !slices.Contains(StreetForms(a), b) && !slices.Contains(StreetForms(b), a) {
			t.Errorf("%q can't be found as %q", p[0], b)
		}
	}
	for _, p := range [][2]string{{"General Hospital Road", "Hospital Road"}, {"Chief Street", "Street"}, {"Azikiwe Road", "Nnamdi Azikiwe Road"}, {"1st Avenue", "11th Avenue"}, {"Aba Road", "Abak Road"}, {"Murtala Way", "Murtala Muhammed Way"}, {"Sir Road", "Drive Road"}} {
		a, b := StreetKey(p[0]), StreetKey(p[1])
		if StreetPlain(a) == StreetPlain(b) || slices.Contains(StreetForms(a), b) {
			t.Errorf("%q and %q are two streets", p[0], p[1])
		}
	}
	if n := len(StreetForms(StreetKey("Murtala Mohammed Way"))); n > 120 {
		t.Error("too many ways to ask the map:", n)
	}
}
