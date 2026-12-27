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

// facilityKinds name the facilities sources write in many ways (T157):
// "Bar" and "Bar/lounge", "Restaurant" and "Restaurants", "24 Hours
// Electricity" and "Power backup" are one thing each. The first word list
// that matches gives the facility, shown by its one name.
var facilityKinds = []struct {
	name  string
	words []string // any of these words or phrases in the key
}{
	{"Wi-Fi", []string{"wifi", "wi fi", "wireless", "internet"}},
	{"Swimming pool", []string{"pool"}},
	{"Parking", []string{"parking", "car park", "carpark"}},
	{"Restaurant", []string{"restaurant", "eatery", "dining"}},
	{"Bar and lounge", []string{"bar", "lounge", "pub"}},
	{"Gym", []string{"gym", "fitness"}},
	{"Air conditioning", []string{"air conditioning", "air conditioner", "air condition", "a c", "ac"}},
	{"Power backup", []string{"electricity", "power", "generator", "inverter", "constant light", "24 hours light", "24hrs light"}},
	{"Event space", []string{"conference", "event", "meeting", "banquet", "hall"}},
	{"Security", []string{"security", "guard", "cctv"}},
	{"Laundry", []string{"laundry", "dry clean"}},
	{"Room service", []string{"room service"}},
	{"Breakfast", []string{"breakfast"}},
	{"Airport shuttle", []string{"shuttle", "airport pickup", "airport pick up", "airport transfer"}},
}

// facilityKind is the one name for a facility written any way, or "".
func facilityKind(x string) string {
	k := " " + Key(x) + " "
	for _, not := range []string{" pool table", " snooker", " billiard"} { // games, not a swimming pool
		if strings.Contains(k, not) {
			return ""
		}
	}
	for _, f := range facilityKinds {
		for _, w := range f.words {
			// whole words, with a plural s allowed: "restaurants", "bars"
			if strings.Contains(k, " "+w+" ") || strings.Contains(k, " "+w+"s ") {
				return f.name
			}
		}
	}
	return ""
}

// once leaves out a facility listed twice, also written two ways ("Pool" and
// "Swimming Pool", "Bar" and "Bar/lounge"), and shows each known one by its
// one name. Others keep the source's words.
func once(list []string) (out []string) {
	at := map[string]int{}
	for _, x := range list {
		x = strings.TrimSpace(x)
		if x == "" {
			continue
		}
		show, k := x, Key(x)
		if y := sameThing[k]; y != "" {
			k = y
		}
		if kind := facilityKind(x); kind != "" {
			show, k = kind, "kind:"+kind
		} else {
			k = strings.TrimSuffix(k, "s") // "Restaurants" and "Restaurant" when not known
		}
		if i, ok := at[k]; !ok {
			at[k] = len(out)
			out = append(out, show)
		} else if !strings.HasPrefix(k, "kind:") && len(show) > len(out[i]) { // the fuller name
			out[i] = show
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

// Bits finds the facilities guests can filter by in what a hotel wrote, one
// a line, in its own words: "Free WiFi", "24hrs light", "Car park".
func Bits(lines []string) (bits int) {
	for _, l := range lines {
		name := facilityKind(l)
		if name == "Bar and lounge" {
			name = "Bar"
		}
		for i, f := range Facilities {
			if name != "" && f.Name == name {
				bits |= 1 << i
			}
		}
	}
	return bits
}

// Names is Bits in words, in one fixed order.
func Names(bits int) []string { return facilityNames(bits) }
