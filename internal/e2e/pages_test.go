package e2e

import (
	"net/http"
	"strings"
	"testing"
)

// T66: each hotel's own page carries its own announcements and nothing of
// another hotel's; ghms.ng shows hotels and their rooms, and its cards open
// and share the hotel's own address.
func TestHotelPagesAndTheMainPage(t *testing.T) {
	ts, _, _ := startCloudAt(t, t.TempDir(), "") // with background jobs: the main page's list is built by one
	owners := map[string]*client{}
	for _, slug := range []string{"alpha", "beta"} {
		signup(t, ts.URL, slug, "cloud")
		o := ownerLogin(t, ts.URL, slug)
		owners[slug] = o
		staff := staffLogin(t, ts.URL+"/h/"+slug+"/staff", "admin", "owner-password")
		rt := staff.must("POST", "/api/v1/room-types", map[string]any{"name": "Garden room " + slug, "rate_kobo": 2500000, "sell_online": true})
		staff.must("POST", "/api/v1/rooms", map[string]any{"number": "101", "room_type_id": rt["id"], "active": true})
		uploadPhoto(t, o, "kind=cover", phonePhoto(100, 100, false))
		if slug == "alpha" { // only alpha has a room photo
			uploadPhoto(t, o, "kind=room&room_type_id="+jsonID(rt), phonePhoto(300, 200, false))
		}
	}

	// Announcements: posted by the owner, shown on that hotel's page only.
	a := owners["alpha"]
	a.must("POST", "/owner/api/announcements", map[string]any{"title": "Christmas: 20% off weekends", "body": "Book any Friday or Saturday in December."})
	a.must("POST", "/owner/api/announcements", map[string]any{"title": "Pool closed", "show_until": "2020-01-01"}) // ended
	soon := a.must("POST", "/owner/api/announcements", map[string]any{"title": "New Year party", "show_from": "2099-12-31"})
	for _, bad := range []map[string]any{{"title": ""}, {"title": strings.Repeat("x", 81)}, {"title": "X", "show_from": "2026-12-20", "show_until": "2026-12-10"}, {"title": "X", "show_until": "24/12/2026"}} {
		if code, _ := a.call("POST", "/owner/api/announcements", bad); code != http.StatusBadRequest {
			t.Errorf("accepted %v: %d", bad, code)
		}
	}
	page := getPage(t, ts.URL+"/h/alpha/")
	if !strings.Contains(page, "Christmas: 20% off weekends") || strings.Contains(page, "Pool closed") || strings.Contains(page, "New Year party") {
		t.Fatal("alpha's page should show only the announcement running today")
	}
	if strings.Contains(getPage(t, ts.URL+"/h/beta/"), "Christmas") {
		t.Fatal("alpha's announcement shows on beta's page")
	}
	// Another hotel's owner can't change or delete it.
	if code, _ := owners["beta"].call("DELETE", "/owner/api/announcements/"+jsonID(soon), nil); code != http.StatusNotFound {
		t.Fatalf("beta deleted alpha's announcement: %d", code)
	}
	if code, _ := owners["beta"].call("POST", "/owner/api/announcements", map[string]any{"id": soon["id"], "title": "Hacked"}); code != http.StatusNotFound {
		t.Fatalf("beta changed alpha's announcement: %d", code)
	}
	a.must("DELETE", "/owner/api/announcements/"+jsonID(soon), nil)
	if n := len(a.must("GET", "/owner/api/announcements", nil)["announcements"].([]any)); n != 2 {
		t.Fatalf("after deleting one: %d left", n)
	}

	// A hotel's page never shows or links another hotel.
	if strings.Contains(page, "Hotel beta") || strings.Contains(page, "/h/beta/") || strings.Contains(page, "Garden room beta") {
		t.Fatal("alpha's page mentions beta")
	}

	// ghms.ng: hotels and a room with a photo; cards open each hotel's own page.
	eventually(t, "both hotels listed", func() bool {
		home := getPage(t, ts.URL+"/")
		return strings.Contains(home, "Hotel alpha") && strings.Contains(home, "Hotel beta") && strings.Contains(home, "Rooms to book")
	})
	home := getPage(t, ts.URL+"/")
	if !strings.Contains(home, "<h3>Garden room alpha</h3>") || strings.Contains(home, "<h3>Garden room beta</h3>") {
		t.Fatal("Rooms to book should show alpha's room (it has a photo) and not beta's")
	}
	if !strings.Contains(home, `data-link="`+ts.URL+`/h/alpha/"`) {
		t.Fatal("a card's Share should use the hotel's own address")
	}
	if len(home) > 50000 {
		t.Fatalf("main page is %d bytes", len(home))
	}
}
