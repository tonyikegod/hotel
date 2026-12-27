package guide

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Facility is something a hotel is said to have that guests can filter by.
type Facility struct{ Key, Name string }

// Facilities are in the order of their bits in 0002_facilities.sql: add new
// ones at the end, with a migration.
var Facilities = []Facility{{"wifi", "Wi-Fi"}, {"pool", "Swimming pool"}, {"parking", "Parking"}, {"restaurant", "Restaurant"}, {"bar", "Bar"}, {"gym", "Gym"}, {"ac", "Air conditioning"}, {"power", "Power backup"}, {"events", "Event space"}}

// Wanted reads facility keys ("wifi", "wifi,pool") as bits, and gives them
// back in one fixed order, so each choice has one address.
func Wanted(asked []string) (bits int, keys string) {
	all := "," + strings.ToLower(strings.Join(asked, ",")) + ","
	var out []string
	for i, f := range Facilities {
		if strings.Contains(all, ","+f.Key+",") {
			bits |= 1 << i
			out = append(out, f.Key)
		}
	}
	return bits, strings.Join(out, ",")
}

func facilityNames(bits int) (out []string) {
	for i, f := range Facilities {
		if bits&(1<<i) != 0 {
			out = append(out, f.Name)
		}
	}
	return out
}

// With is a facility as people ask for it: "hotels with a swimming pool".
func (f Facility) With() string {
	switch f.Key {
	case "wifi":
		return "Wi-Fi"
	case "pool", "restaurant", "bar", "gym":
		return "a " + strings.ToLower(f.Name)
	case "events":
		return "an event space"
	}
	return strings.ToLower(f.Name)
}

// sameThing is other names sources give one facility.
var sameThing = map[string]string{"pool": "swimming pool", "wi fi": "wifi", "free wifi": "wifi", "free wi fi": "wifi", "air conditioner": "air conditioning", "ac": "air conditioning"}

// once leaves out a facility listed twice, also as "Pool" and "Swimming Pool".
func once(list []string) (out []string) {
	at := map[string]int{}
	for _, x := range list {
		k := Key(x)
		if y := sameThing[k]; y != "" {
			k = y
		}
		if i, ok := at[k]; !ok {
			at[k] = len(out)
			out = append(out, x)
		} else if len(x) > len(out[i]) { // the fuller name
			out[i] = x
		}
	}
	return out
}

// guestName is a hotel's name for guests. One typed with no capital letter at all
// ("luciano hotels and bar") gets them; any other is left as it is, because
// the owner may write it that way. The record itself is not changed.
func guestName(name string) string {
	if strings.IndexFunc(name, unicode.IsUpper) >= 0 {
		return name
	}
	words := strings.Split(name, " ")
	for i, w := range words {
		if i > 0 && (w == "and" || w == "of" || w == "the" || w == "by" || w == "in" || w == "at") {
			continue
		}
		if r, n := utf8.DecodeRuneInString(w); n > 0 {
			words[i] = string(unicode.ToUpper(r)) + w[n:]
		}
	}
	return strings.Join(words, " ")
}
