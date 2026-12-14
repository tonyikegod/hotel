package staffapi

import (
	"fmt"
	"strings"
	"testing"

	"hms/internal/hotel"
)

// The staff app's room features and beds (T63) use the same codes and words
// as the server, which checks them and shows them on the booking page.
func TestRoomDetailWordsMatchTheServer(t *testing.T) {
	js, err := webFS.ReadFile("web/app.js")
	if err != nil {
		t.Fatal(err)
	}
	for name, list := range map[string][]hotel.Choice{"ROOM_FEATURES": hotel.RoomFeatures, "BED_TYPES": hotel.BedTypes} {
		var want []string
		for _, c := range list {
			want = append(want, fmt.Sprintf("['%s', '%s']", c.Code, c.Label))
		}
		start := strings.Index(string(js), "const "+name+" = [")
		end := strings.Index(string(js)[start:], "];")
		got := strings.Join(strings.Fields(string(js)[start+len("const "+name+" = ["):start+end]), " ")
		if got != strings.Join(want, ", ") {
			t.Errorf("%s in app.js:\n got  %s\n want %s", name, got, strings.Join(want, ", "))
		}
	}
}
