package guide

import (
	"strings"
	"testing"
)

// TestFacilitiesOnce: a facility sources write several ways shows once, by
// one name; things that only look alike stay apart (T157).
func TestFacilitiesOnce(t *testing.T) {
	got := once([]string{"24 Hours Electricity", "Adequate Parking", "Air Conditioning", "Bar", "Bar/lounge", "Laundry", "Restaurant", "Restaurants",
		"Room Service", "Security", "Power backup", "Free WiFi", "Wi-Fi", "Pool table", "Light breakfast", "Swimming Pool", "Pool", "Conference hall", "Kids play area", "kids play area"})
	want := []string{"Power backup", "Parking", "Air conditioning", "Bar and lounge", "Laundry", "Restaurant", "Room service", "Security", "Wi-Fi", "Pool table", "Breakfast", "Swimming pool", "Event space", "Kids play area"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}
