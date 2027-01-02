package e2e

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// Exercise the real public booking page, directory cache, room inventory and
// owner facilities through HTTP, without any external services.
func TestSoldOutStayRecovery(t *testing.T) {
	ts, _, _ := startCloudAt(t, t.TempDir(), "")
	today := time.Now().In(time.FixedZone("WAT", 3600))
	in := today.AddDate(0, 0, 5).Format("2006-01-02")
	out := today.AddDate(0, 0, 7).Format("2006-01-02")
	for _, slug := range []string{"soldoutinn", "matchinginn", "nopoolinn"} {
		signup(t, ts.URL, slug, "cloud")
		o := ownerLogin(t, ts.URL, slug)
		amenities := "Swimming pool\nWi-Fi"
		if slug == "nopoolinn" {
			amenities = "Wi-Fi"
		}
		o.must("POST", "/owner/api/page", map[string]any{"amenities": amenities})
		staff := staffLogin(t, ts.URL+"/h/"+slug+"/staff", "admin", "owner-password")
		rt := staff.must("POST", "/api/v1/room-types", map[string]any{"name": "Double", "capacity": 2, "rate_kobo": 3000000, "sell_online": true})
		room := staff.must("POST", "/api/v1/rooms", map[string]any{"number": "101", "room_type_id": rt["id"], "active": true})
		if slug == "soldoutinn" {
			staff.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": in, "check_out": out,
				"guest": map[string]any{"name": "Guest", "phone": "08030000001"}})
		}
		if code, _ := uploadPhoto(t, o, "kind=cover", phonePhoto(100, 100, false)); code != http.StatusOK {
			t.Fatal("photo upload failed", code)
		}
	}
	dates := "?check_in=" + in + "&check_out=" + out + "&adults=2&children=0"
	pageURL := ts.URL + "/h/soldoutinn/" + dates
	eventually(t, "matching hotel and complete future stay are visible", func() bool {
		page := getPage(t, pageURL)
		return strings.Contains(page, "View rooms at Hotel matchinginn") && strings.Contains(page, "Flexible dates? Book ahead here")
	})
	page := getPage(t, pageURL)
	for _, want := range []string{"Nearby hotels within 3.5 km", "Swimming pool", "Wi-Fi", "straight-line", "check_in=" + in, "check_out=" + out, "adults=2", "rooms=1"} {
		if !strings.Contains(page, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(page, "View rooms at Hotel nopoolinn") || !strings.Contains(page, "</html>") || len(page) > 50000 {
		t.Fatalf("incorrect alternative or broken page, bytes=%d", len(page))
	}
	if p := getPage(t, ts.URL+"/h/matchinginn/"+dates); strings.Contains(p, "Still need a room?") {
		t.Fatal("guest diverted away from an available hotel")
	}
}
