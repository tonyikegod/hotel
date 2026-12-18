package guide

import "strings"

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
