package e2e

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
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
	if !strings.Contains(page, ".review-cost{") || strings.Contains(page, "/hotel.css") {
		t.Fatal("a small hotel page should include its styles without a blocking request")
	}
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
	// Alternating responses must never reuse content from another query.
	for _, slug := range []string{"alpha", "beta", "alpha"} {
		result := getPage(t, ts.URL+"/find?q="+slug)
		if !strings.Contains(result, "/h/"+slug+"/?from=directory") {
			t.Fatalf("missing hotel link for %s", slug)
		}
	}
	home := getPage(t, ts.URL+"/")
	if !strings.Contains(home, "<strong>Garden room alpha</strong>") || strings.Contains(home, "Garden room beta") {
		t.Fatal("Rooms to book should show alpha's room (it has a photo) and not beta's")
	}
	// T67: tapping it shows it bigger, with a button to the hotel's own page.
	if !strings.Contains(home, `class="gal-view" id="r`) || !strings.Contains(home, `href="`+ts.URL+`/h/alpha/?from=directory`) ||
		!strings.Contains(home, ">See Hotel alpha</a>") {
		t.Fatal("the main page's room should open bigger with a link to the hotel's own page")
	}
	// Check the actual no-JavaScript sharing links, rather than an optional
	// duplicate data attribute. Both hotel links must carry their own URL.
	shares := map[string]bool{}
	for _, match := range regexp.MustCompile(`<a class="share" href="([^"]+)">`).FindAllStringSubmatch(home, -1) {
		u, err := url.Parse(html.UnescapeString(match[1]))
		if err == nil && u.Scheme == "https" && u.Host == "wa.me" {
			shares[u.Query().Get("text")] = true
		}
	}
	for _, slug := range []string{"alpha", "beta"} {
		if !shares[ts.URL+"/h/"+slug+"/"] {
			t.Fatalf("a card's Share should use the hotel's own address: %s", slug)
		}
	}
	if len(home) > 50000 {
		t.Fatalf("main page is %d bytes", len(home))
	}
}

// T67: a hotel's page slides its room photos and opens each one bigger,
// with no script, and stays small with the most photos the strip holds.
func TestHotelPageSlideshow(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "gamma", "cloud")
	o := ownerLogin(t, ts.URL, "gamma")
	staff := staffLogin(t, ts.URL+"/h/gamma/staff", "admin", "owner-password")
	var first string
	for i := 0; i < 5; i++ { // 5 room types × 6 photos = 30, more than the strip's 20
		rt := staff.must("POST", "/api/v1/room-types", map[string]any{"name": "Room kind " + string(rune('A'+i)), "rate_kobo": 2000000 + 100000*i, "sell_online": true})
		staff.must("POST", "/api/v1/rooms", map[string]any{"number": "10" + string(rune('1'+i)), "room_type_id": rt["id"], "active": true})
		for j := 0; j < 6; j++ {
			code, p := uploadPhoto(t, o, "kind=room&room_type_id="+jsonID(rt), phonePhoto(300+j, 200, false))
			if code != http.StatusOK && code != http.StatusCreated {
				t.Fatalf("upload: %d %v", code, p)
			}
			if first == "" { // the reply is the page's photos, by room type
				first = p["room_types"].([]any)[0].(map[string]any)["photos"].([]any)[0].(map[string]any)["file"].(string)
			}
		}
	}
	page := getPage(t, ts.URL+"/h/gamma/")
	if !strings.Contains(page, "/hotel.css") || strings.Contains(page, ".review-cost{") {
		t.Fatal("a large gallery should use the shared stylesheet")
	}
	if n := strings.Count(page, `class="gal-view"`); n != 20 {
		t.Fatalf("%d bigger views, want 20 (the strip's limit)", n)
	}
	// T124: the photos show as a mosaic (one big, four small) that opens
	// every bigger view, rather than a strip moving on its own.
	if strings.Count(page[strings.Index(page, `class="mosaic n5"`):strings.Index(page, `class="gal-view"`)], "<img") != 5 ||
		!strings.Contains(page, ">See all 20 photos</span>") {
		t.Fatal("the photos should show as a mosaic of five")
	}
	if strings.Contains(page, "<script>") || strings.Contains(page, "onclick") {
		t.Fatal("public pages run no script")
	}
	key := "p" + first[:10]
	if !strings.Contains(page, `id="`+key+`"`) || !strings.Contains(page, `href="#`+key+`"><img`) {
		t.Fatal("the first room photo should open in its bigger view, from the strip and from the room card")
	}
	if !strings.Contains(page, `>See this room</a>`) || !strings.Contains(page, `id="room-`) {
		t.Fatal("the bigger view should link to its room")
	}
	if !strings.Contains(page, `-1600.jpg 1600w`) || !strings.Contains(page, `loading="lazy"`) {
		t.Fatal("big pictures should load only when opened, at the size the screen needs")
	}
	// Each room type's 5th and 6th photos are past the strip's 20 (taken
	// in turn): they still open bigger, as the picture itself.
	if !strings.Contains(page, `-1600.jpg"><img`) {
		t.Fatal("photos outside the strip should still open bigger")
	}
	if len(page) > 50000 {
		t.Fatalf("hotel page is %d bytes, over the 50 KB budget", len(page))
	}
	t.Logf("hotel page with 30 photos: %d bytes", len(page))
}
