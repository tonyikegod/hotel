package e2e

import (
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"hms/internal/cloud"
)

// TestQuestionInWordsLeadsToTheBooking (T210): the dates and people in a
// question reach the hotel's own page, and the last room, once sold, is no
// longer offered to the same question.
func TestQuestionInWordsLeadsToTheBooking(t *testing.T) {
	ts, _ := startCloudWith(t, t.TempDir(), func(*cloud.Config) {})
	code := signup(t, ts.URL, "grandview", "edge")
	pc := startEdgeWith(t, t.TempDir(), ts.URL, code, &http.Client{Timeout: 5 * time.Second})
	desk := staffLogin(t, pc.http.URL, "admin", "admin-password")
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Deluxe", "rate_kobo": 4500000, "capacity": 2, "sell_online": true})
	room := desk.must("POST", "/api/v1/rooms", map[string]any{"number": "201", "room_type_id": rt["id"], "active": true})
	owner := ownerLogin(t, ts.URL, "grandview")
	uploadPhoto(t, owner, "kind=cover", phonePhoto(100, 100, false))
	in, out := stayIn(6)
	day, _ := time.Parse("2006-01-02", in)
	ask := func(rest string) string {
		return html.UnescapeString(getPage(t, ts.URL+"/find?q="+url.QueryEscape("grandview "+day.Format("2 January 2006")+" for 2 nights"+rest)))
	}
	card := func(page string) string { // the hotel's own part of the page
		_, page, _ = strings.Cut(page, `<h2 class="vh">Hotels</h2>`)
		return page
	}
	eventually(t, "the question finds the free room", func() bool { return strings.Contains(card(ask(" for 2 adults")), "Available on your dates") })
	page := card(ask(" for 2 adults"))
	for _, want := range []string{"check_in=" + in, "check_out=" + out, "adults=2"} {
		if !strings.Contains(page, want) {
			t.Errorf("the hotel’s link has no %s", want)
		}
	}
	if strings.Contains(card(ask(" for 3 adults")), "Available on your dates") {
		t.Error("a room for two offered to three")
	}
	if strings.Contains(card(ask(" under 20k")), "Available on your dates") {
		t.Error("a room of ₦45,000 offered under ₦20,000")
	}
	desk.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": in, "check_out": out, "guest": map[string]string{"name": "Walk In", "phone": "08030000000"}})
	eventually(t, "a sold room isn't offered", func() bool { return !strings.Contains(card(ask(" for 2 adults")), "Available on your dates") })
}
