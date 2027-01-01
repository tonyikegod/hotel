package e2e

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// phonePhoto is a landscape JPEG whose EXIF says "turn right", as phones
// save portrait photos.
// phonePhoto is a different picture each time (blocks of random brightness),
// as T123 refuses the same picture twice on one hotel.
var phoneSeed int64

func phonePhoto(w, h int, turned bool) []byte {
	phoneSeed++
	r := rand.New(rand.NewSource(phoneSeed))
	var level [72]uint8
	for i := range level {
		level[i] = uint8(r.Intn(256))
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := level[(y*8/h)*9+x*9/w]
			img.Set(x, y, color.RGBA{v, v, v ^ uint8(x*13), 255})
		}
	}
	var buf bytes.Buffer
	jpeg.Encode(&buf, img, &jpeg.Options{Quality: 70})
	data := buf.Bytes()
	if !turned {
		return data
	}
	tiff := []byte{'M', 'M', 0, 42, 0, 0, 0, 8, 0, 1, 0x01, 0x12, 0, 3, 0, 0, 0, 1, 0, 6, 0, 0, 0, 0, 0, 0, 0, 0}
	seg := append([]byte("Exif\x00\x00"), tiff...)
	app1 := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(app1[2:], uint16(len(seg)+2))
	out := append([]byte{0xFF, 0xD8}, app1...)
	out = append(out, seg...)
	return append(out, data[2:]...)
}

func ownerLogin(t *testing.T, base, slug string) *client {
	t.Helper()
	c := &client{t: t, base: base}
	c.token = c.must("POST", "/owner/api/login", map[string]string{"email": slug + "@example.com", "password": "owner-password"})["token"].(string)
	return c
}

// uploadPhoto sends a photo the way the owner dashboard does: the file
// itself is the body.
func uploadPhoto(t *testing.T, owner *client, query string, data []byte) (int, map[string]any) {
	t.Helper()
	res, body := send(t, "POST", owner.base+"/owner/api/photos?"+query, "", owner.token, "", data)
	var out map[string]any
	json.Unmarshal([]byte(body), &out)
	return res.StatusCode, out
}

func countFiles(t *testing.T, dir string) int {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	return len(entries)
}

// The owner writes the booking page and adds photos in the owner dashboard;
// guests see them on the hotel's page, which stays small and fast (T26).
func TestBookingPagePhotosAndText(t *testing.T) {
	data := t.TempDir()
	ts, _, _ := startCloudAt(t, data, "")
	signup(t, ts.URL, "palmview", "cloud")
	signup(t, ts.URL, "otherinn", "cloud")
	owner := ownerLogin(t, ts.URL, "palmview")
	staff := staffLogin(t, ts.URL+"/h/palmview/staff", "admin", "owner-password")
	std := staff.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000, "capacity": 2, "sell_online": true})
	staff.must("POST", "/api/v1/rooms", map[string]any{"number": "1", "room_type_id": std["id"], "active": true})
	stdID := jsonID(std)
	media := filepath.Join(data, "media", "1")

	v := owner.must("GET", "/owner/api/page", nil)
	if rts := v["room_types"].([]any); len(rts) != 1 || v["media_base"] != "/h/palmview/media/" {
		t.Fatalf("page view: %v", v)
	}

	// The text, checked.
	for _, bad := range []map[string]any{{"map_url": "javascript:alert(1)"}, {"whatsapp": "123"}} {
		if status, _ := owner.call("POST", "/owner/api/page", bad); status != http.StatusBadRequest {
			t.Fatalf("accepted %v: %d", bad, status)
		}
	}
	v = owner.must("POST", "/owner/api/page", map[string]any{
		"description": "A quiet hotel five minutes from the airport, with a pool and 24-hour power.\n\nBreakfast is served from 7:00.",
		"amenities":   "- Free Wi-Fi\n\n24-hour power\nSwimming pool",
		"policies":    "Valid ID is required at check-in.\nNo smoking in the rooms.",
		"map_url":     "https://maps.app.goo.gl/palmview",
		"whatsapp":    "0803 123 4567",
	})
	if p := v["page"].(map[string]any); p["whatsapp"] != "2348031234567" || p["amenities"] != "Free Wi-Fi\n24-hour power\nSwimming pool" {
		t.Fatalf("saved page: %v", p)
	}

	// Photos: a phone photo is turned upright and stripped of camera data.
	status, v := uploadPhoto(t, owner, "kind=cover", phonePhoto(1200, 900, true))
	if status != http.StatusOK {
		t.Fatalf("cover upload: %d %v", status, v)
	}
	cover := v["cover"].(map[string]any)
	if cover["width"] != float64(900) || cover["height"] != float64(1200) {
		t.Fatalf("cover not turned upright: %v", cover)
	}
	for i := 0; i < 6; i++ {
		if status, v = uploadPhoto(t, owner, "kind=room&room_type_id="+stdID, phonePhoto(640, 480, false)); status != http.StatusOK {
			t.Fatalf("room photo %d: %d %v", i, status, v)
		}
	}
	if status, v = uploadPhoto(t, owner, "kind=room&room_type_id="+stdID, phonePhoto(640, 480, false)); status != http.StatusBadRequest ||
		!strings.Contains(v["error"].(string), "up to 6") {
		t.Fatalf("7th room photo: %d %v", status, v)
	}
	for _, c := range []struct {
		query string
		body  []byte
	}{
		{"kind=room&room_type_id=99", phonePhoto(64, 48, false)}, // no such room type
		{"kind=poster", phonePhoto(64, 48, false)},
		{"kind=cover", []byte("not a photo")},
		{"kind=cover", nil},
	} {
		if status, v = uploadPhoto(t, owner, c.query, c.body); status != http.StatusBadRequest {
			t.Fatalf("%s: %d %v", c.query, status, v)
		}
	}
	if status, _ = uploadPhoto(t, owner, "kind=cover", make([]byte, 11<<20)); status != http.StatusRequestEntityTooLarge && status != http.StatusBadRequest {
		t.Fatalf("an 11 MB upload: %d", status)
	}
	if n := countFiles(t, media); n != 7*3 {
		t.Fatalf("refused uploads left files: %d files", n)
	}
	// The other hotel's owner can neither see nor delete these photos, nor
	// use a room type that isn't theirs.
	other := ownerLogin(t, ts.URL, "otherinn")
	if status, _ = other.call("DELETE", fmt.Sprintf("/owner/api/photos/%d", int(cover["id"].(float64))), nil); status != http.StatusNotFound {
		t.Fatalf("other owner deleted a photo: %d", status)
	}
	if status, _ = uploadPhoto(t, other, "kind=room&room_type_id="+stdID, phonePhoto(64, 48, false)); status != http.StatusBadRequest {
		t.Fatalf("other owner used this hotel's room type: %d", status)
	}
	if v := other.must("GET", "/owner/api/page", nil); v["cover"] != nil || v["usage"].(map[string]any)["photos"] != float64(0) {
		t.Fatalf("other hotel sees photos: %v", v)
	}
	// Without a login, nothing.
	if res, _ := send(t, "POST", ts.URL+"/owner/api/photos?kind=cover", "", "", "", phonePhoto(64, 48, false)); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("upload without login: %d", res.StatusCode)
	}

	// Replacing the cover removes the old files.
	oldCover := cover["file"].(string)
	_, v = uploadPhoto(t, owner, "kind=cover", phonePhoto(2000, 1000, false))
	cover = v["cover"].(map[string]any)
	if _, err := os.Stat(filepath.Join(media, oldCover+"-1600.jpg")); !os.IsNotExist(err) || countFiles(t, media) != 7*3 {
		t.Fatalf("old cover kept: %v, %d files", err, countFiles(t, media))
	}

	// The guest's page.
	res, page := send(t, "GET", ts.URL+"/h/palmview/", "", "", "", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("hotel page: %d", res.StatusCode)
	}
	coverURL := ts.URL + "/h/palmview/media/" + cover["file"].(string) + "-1600.jpg"
	for _, want := range []string{
		`<meta property="og:image" content="` + coverURL + `">`,
		`<meta property="og:image:width" content="1600">`,
		`<meta name="description" content="A quiet hotel five minutes from the airport, with a pool and 24-hour power. Breakfast is served from 7:00.">`,
		`<link rel="canonical" href="` + ts.URL + `/h/palmview/">`,
		`<script type="application/ld+json">{"@context":"https://schema.org","@type":"Hotel"`,
		`"amenityFeature":[{"@type":"LocationFeatureSpecification","name":"Free Wi-Fi","value":true}`,
		`<li>24-hour power</li>`, `<p>Breakfast is served from 7:00.</p>`, `<p class="muted">No smoking in the rooms.</p>`,
		`href="https://wa.me/2348031234567?text=Hello%2C&#43;I%27d&#43;like`, `href="https://maps.app.goo.gl/palmview"`,
		`fetchpriority="high"`, `width="800" height="400"`, `alt="Standard, photo 6"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("hotel page lacks %s", want)
		}
	}
	// Every picture but the cover and logo waits until it is near the screen
	// (the T67 slideshow's big pictures, until they are opened).
	for _, img := range regexp.MustCompile(`<img [^>]*>`).FindAllString(page, -1) {
		if !strings.Contains(img, `loading="lazy"`) && !strings.Contains(img, `class="hero-img"`) && !strings.Contains(img, `class="logo"`) {
			t.Errorf("picture loads straight away: %s", img)
		}
	}
	if n := len(regexp.MustCompile(`alt="Standard, photo \d"`).FindAllString(page, -1)); n != 6 { // the strip's say "photo 2 of 6"
		t.Errorf("%d room card photos, want 6", n)
	}
	if len(page) > 50<<10 {
		t.Errorf("hotel page is %d bytes, over 50 KB", len(page))
	}
	if strings.Contains(page, "<script>") || regexp.MustCompile(`<script(?: src| type="(?:text|application)/javascript)`).MatchString(page) {
		t.Error("the hotel page runs script")
	}

	// The photos themselves.
	res, img := send(t, "GET", coverURL, "", "", "", nil)
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "image/jpeg" || !strings.Contains(res.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("cover photo: %d %v", res.StatusCode, res.Header)
	}
	if cfg, err := jpeg.DecodeConfig(strings.NewReader(img)); err != nil || cfg.Width != 1600 || cfg.Height != 800 || strings.Contains(img, "Exif") {
		t.Fatalf("cover photo: %v %+v", err, cfg)
	}
	for _, u := range []string{
		ts.URL + "/h/otherinn/media/" + cover["file"].(string) + "-1600.jpg", // another hotel's address
		ts.URL + "/h/palmview/media/..%2f..%2fcontrol.db",
		ts.URL + "/h/palmview/media/" + cover["file"].(string) + "-1600.jpg.tmp",
	} {
		if res, _ := send(t, "GET", u, "", "", "", nil); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", u, res.StatusCode)
		}
	}

	// Deleting a photo removes its files.
	rts := v["room_types"].([]any)
	first := rts[0].(map[string]any)["photos"].([]any)[0].(map[string]any)
	v = owner.must("DELETE", fmt.Sprintf("/owner/api/photos/%d", int(first["id"].(float64))), nil)
	if v["usage"].(map[string]any)["photos"] != float64(6) || countFiles(t, media) != 6*3 {
		t.Fatalf("after delete: %v, %d files", v["usage"], countFiles(t, media))
	}
	if res, _ := send(t, "GET", ts.URL+"/h/palmview/media/"+first["file"].(string)+"-400.jpg", "", "", "", nil); res.StatusCode != http.StatusNotFound {
		t.Fatalf("deleted photo still served: %d", res.StatusCode)
	}

	// The dashboard's script for this tab is served on its own.
	if res, js := send(t, "GET", ts.URL+"/owner/owner_page.js", "", "", "", nil); res.StatusCode != http.StatusOK || !strings.Contains(js, "function ownerPage()") {
		t.Fatalf("owner_page.js: %d", res.StatusCode)
	}
}

// A hotel with its own PC: the room types come from the VPS copy, so the
// owner can add photos for them from anywhere, and the page shows them.
func TestBookingPageForHotelWithItsOwnPC(t *testing.T) {
	ts, _ := startCloud(t)
	code := signup(t, ts.URL, "harbourview", "edge")
	pc := startEdge(t, t.TempDir(), ts.URL, code)
	desk := staffLogin(t, pc.http.URL, "admin", "admin-password")
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Sea view", "rate_kobo": 4000000, "sell_online": true})
	desk.must("POST", "/api/v1/rooms", map[string]any{"number": "7", "room_type_id": rt["id"], "active": true})

	owner := ownerLogin(t, ts.URL, "harbourview")
	eventually(t, "room type on the VPS", func() bool {
		return len(owner.must("GET", "/owner/api/page", nil)["room_types"].([]any)) == 1
	})
	if status, v := uploadPhoto(t, owner, "kind=room&room_type_id="+jsonID(rt), phonePhoto(640, 480, false)); status != http.StatusOK {
		t.Fatalf("room photo: %d %v", status, v)
	}
	owner.must("POST", "/owner/api/page", map[string]any{"description": "On the beach in Lekki."})
	eventually(t, "page shows the room photo", func() bool {
		_, page := send(t, "GET", ts.URL+"/h/harbourview/", "", "", "", nil)
		return strings.Contains(page, `alt="Sea view, photo 1"`) && strings.Contains(page, "On the beach in Lekki.")
	})
	// No cover: the link preview falls back to nothing rather than a broken
	// picture, and the map link searches for the address, the sign-up
	// address when the hotel's profile has none (T124).
	_, page := send(t, "GET", ts.URL+"/h/harbourview/", "", "", "", nil)
	if strings.Contains(page, "og:image") || !strings.Contains(page, "https://www.google.com/maps/search/?api=1&amp;query=Hotel&#43;harbourview%2C&#43;3&#43;Road%2C&#43;Ikeja%2C&#43;Lagos") {
		t.Fatalf("page without cover: %s", page)
	}
	// Booking confirmations stay out of search engines; the hotel page doesn't.
	if strings.Contains(page, "noindex") {
		t.Fatal("the hotel page is hidden from search engines")
	}
	form := url.Values{"request_id": {"pp-1"}, "room_type_id": {jsonID(rt)}, "check_in": {addDate(t, lagosToday(), 2)},
		"check_out": {addDate(t, lagosToday(), 3)}, "name": {"Ada Obi"}, "phone": {"08031112222"}}
	resp, err := http.PostForm(ts.URL+"/h/harbourview/book", form)
	if err != nil {
		t.Fatal(err)
	}
	booked, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(booked), `<meta name="robots" content="noindex">`) {
		t.Fatalf("booking confirmation: %d, noindex missing", resp.StatusCode)
	}
}

// T63: the hotel's admin describes each room type on the hotel PC (bed,
// features, a short paragraph); the owner sets the house rules in the
// owner dashboard; guests see both on the booking page.
func TestRoomDetailsAndHouseRules(t *testing.T) {
	ts, _ := startCloud(t)
	code := signup(t, ts.URL, "gardenview", "edge")
	pc := startEdge(t, t.TempDir(), ts.URL, code)
	desk := staffLogin(t, pc.http.URL, "admin", "admin-password")
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Garden suite", "rate_kobo": 5500000, "sell_online": true,
		"description": "Ground floor, opens onto the garden.", "bed": "king", "features": []string{"wifi", "ac", "fridge"}})
	desk.must("POST", "/api/v1/rooms", map[string]any{"number": "12", "room_type_id": rt["id"], "active": true})
	if f := rt["features"].([]any); len(f) != 3 || f[0] != "ac" {
		t.Fatalf("features not in the usual order: %v", f)
	}
	if res, _ := send(t, "POST", pc.http.URL+"/api/v1/room-types", "", desk.token, "application/json",
		[]byte(`{"name":"X","bed":"waterbed"}`)); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown bed: %d", res.StatusCode)
	}

	owner := ownerLogin(t, ts.URL, "gardenview")
	var v map[string]any
	eventually(t, "room details on the VPS", func() bool {
		v = owner.must("GET", "/owner/api/page", nil)
		types := v["room_types"].([]any)
		return len(types) == 1 && types[0].(map[string]any)["bed"] == "king"
	})
	if v["rooms_editable"] != false || len(v["house_rules"].([]any)) != 6 || len(v["room_features"].([]any)) != 8 {
		t.Fatalf("owner page answer: rooms_editable %v, %d rules, %d features", v["rooms_editable"], len(v["house_rules"].([]any)), len(v["room_features"].([]any)))
	}
	// The hotel PC owns its room types: the owner can't change them here.
	if res, _ := send(t, "POST", ts.URL+"/owner/api/room-types", "", owner.token, "application/json",
		[]byte(`{"id":`+jsonID(rt)+`,"name":"Garden suite","bed":"twin"}`)); res.StatusCode < 400 {
		t.Fatalf("owner changed a hotel PC's room type: %d", res.StatusCode)
	}

	owner.must("POST", "/owner/api/page", map[string]any{"rules": map[string]string{"smoking": "not_allowed", "pets": "allowed"},
		"policies": "Please bring a valid ID."})
	if res, _ := send(t, "POST", ts.URL+"/owner/api/page", "", owner.token, "application/json",
		[]byte(`{"rules":{"pets":"sometimes"}}`)); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("a rule that is neither allowed nor not allowed: %d", res.StatusCode)
	}
	// An older dashboard that doesn't send rules keeps them.
	owner.must("POST", "/owner/api/page", map[string]any{"description": "A garden hotel in Ikeja.", "policies": "Please bring a valid ID."})
	if r := owner.must("GET", "/owner/api/page", nil)["page"].(map[string]any)["rules"].(map[string]any); r["smoking"] != "not_allowed" || r["pets"] != "allowed" {
		t.Fatalf("rules lost: %v", r)
	}

	in, out := addDate(t, lagosToday(), 2), addDate(t, lagosToday(), 3)
	_, page := send(t, "GET", ts.URL+"/h/gardenview/?check_in="+in+"&check_out="+out, "", "", "", nil)
	for _, want := range []string{"Ground floor, opens onto the garden.", "<li>King bed</li>", "<li>Air conditioning</li>",
		"<li>Wi-Fi</li>", "<li>Fridge</li>", "<h2>House rules</h2>", "Smoking in rooms: <strong>not allowed</strong>",
		"Pets: <strong>allowed</strong>", "Please bring a valid ID."} {
		if !strings.Contains(page, want) {
			t.Errorf("booking page lacks %q", want)
		}
	}
	if strings.Contains(page, "Children:") {
		t.Error("a rule the hotel didn't answer is shown")
	}
	if len(page) > 50<<10 {
		t.Errorf("booking page is %d bytes (rule 13: under about 50 KB)", len(page))
	}
}

// For a hotel with no hotel PC the owner describes the room types too (T63).
func TestOwnerDescribesRoomsWithoutAHotelPC(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "cloudinn", "cloud")
	owner := ownerLogin(t, ts.URL, "cloudinn")
	rt := owner.must("POST", "/owner/api/room-types", map[string]any{"name": "Classic", "rate_kobo": 2000000, "sell_online": true})
	v := owner.must("GET", "/owner/api/page", nil)
	if v["rooms_editable"] != true {
		t.Fatal("a cloud hotel's owner can't edit room details")
	}
	rt["bed"], rt["features"], rt["description"] = "double", []string{"tv"}, "Cosy room on the first floor."
	owner.must("POST", "/owner/api/room-types", rt)
	got := owner.must("GET", "/owner/api/page", nil)["room_types"].([]any)[0].(map[string]any)
	if got["bed"] != "double" || got["description"] != "Cosy room on the first floor." || got["rate_kobo"].(float64) != 2000000 {
		t.Fatalf("saved room type: %v", got)
	}
}

// T124: a hotel that has only signed up still gets a full page: its sign-up
// address, a clear way to book by phone while rooms are not listed, and no
// promise of online booking while its PC is offline.
func TestNewHotelPageWhileOffline(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "newlodge", "edge") // no hotel PC connected yet
	page := getPage(t, ts.URL+"/h/newlodge/")
	for _, want := range []string{"<span>3 Road, Ikeja, Lagos</span>", "Ikeja · Lagos</p>", "Online booking opens soon.",
		"Rooms and prices are coming soon.", `To book now, call <a href="tel:`, `class="hp-search dates"`, "Share on WhatsApp"} {
		if !strings.Contains(page, want) {
			t.Errorf("new hotel's page lacks %q", want)
		}
	}
	for _, never := range []string{"Book directly with the hotel", "✓ Book online", "Book this room", "No rooms are listed yet"} {
		if strings.Contains(page, never) {
			t.Errorf("offline hotel's page shows %q", never)
		}
	}
}

// A link shared on an earlier day opens on today's dates, with no error.
func TestOldLinkStartsToday(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "oldlink", "cloud")
	page := getPage(t, ts.URL+"/h/oldlink/?check_in=2020-01-01&check_out=2020-01-02")
	if strings.Contains(page, "cannot be in the past") || strings.Contains(page, `value="2020-01-01"`) {
		t.Fatal("an old link should start today, with no error")
	}
}
