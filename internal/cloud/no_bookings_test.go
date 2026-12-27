package cloud

import (
	"html"
	"strings"
	"testing"
)

// TestNoBookingsHereIsSaidPlainly: on ghms.ng/find?open=on (27 Dec) no hotel
// took bookings yet, and the page blamed the guest's spelling. With only
// directory hotels it must say that none takes bookings now and offer the
// same search without that filter, never the spelling advice (T166).
func TestNoBookingsHereIsSaidPlainly(t *testing.T) {
	s, _ := guideServer(t)
	for _, c := range []struct{ path, title, instead string }{
		{"/find?open=on", "No hotel here takes online bookings right now", `href="/find"`},
		{"/find?q=Ikeja&open=on", "No hotel here takes online bookings right now", `href="/find?q=Ikeja"`},
		{"/find?q=Ikeja&pay=online", "No hotel here takes online bookings right now", `href="/find?q=Ikeja"`},
		{"/find?q=Ikeja&check_in=2030-03-01&check_out=2030-03-03&free=on", "No hotel here has a room free on your dates", `href="/find?check_in=2030-03-01&amp;check_out=2030-03-03&amp;q=Ikeja"`},
	} {
		w := get(s, c.path)
		b := w.Body.String()
		if w.Code != 200 || !strings.Contains(html.UnescapeString(b), c.title) {
			t.Errorf("%s: %d, wanted %q", c.path, w.Code, c.title)
			continue
		}
		if strings.Contains(b, "Check the spelling") {
			t.Errorf("%s blames the spelling", c.path)
		}
		if !strings.Contains(b, c.instead) {
			t.Errorf("%s: no way back to the hotels without the filter (%s)", c.path, c.instead)
		}
	}
	// A real slip still gets the spelling advice.
	if b := get(s, "/find?q=zzqqxx").Body.String(); !strings.Contains(b, "Check the spelling") {
		t.Error("a search that finds nothing at all lost its advice")
	}
}
