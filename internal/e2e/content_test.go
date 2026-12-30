package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

// T63 Part B: the hotel admin manages the booking page's photos and house
// rules from the staff app. Only those: prices, rooms and the owner's own
// words stay as they were, staff without the permission are refused, and
// one hotel can never reach another's photos.
func TestStaffManagesBookingPageContent(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "sunset", "cloud")
	owner := ownerLogin(t, ts.URL, "sunset")
	owner.must("POST", "/owner/api/page", map[string]any{"description": "Quiet rooms by the lagoon.", "rules": map[string]string{"children": "allowed"}})
	admin := staffLogin(t, ts.URL+"/h/sunset/staff", "admin", "owner-password")
	rt := admin.must("POST", "/api/v1/room-types", map[string]any{"name": "Deluxe", "rate_kobo": 3500000, "capacity": 2, "sell_online": true})
	rtID := jsonID(rt)
	admin.must("POST", "/api/v1/staff", map[string]any{"username": "desk", "password": "desk-password", "role": "frontdesk"})
	desk := staffLogin(t, ts.URL+"/h/sunset/staff", "desk", "desk-password")

	up := func(c *client, query string, data []byte) (int, map[string]any) {
		res, body := send(t, "POST", c.base+"/api/v1/content/photos?"+query, "", c.token, "", data)
		var out map[string]any
		json.Unmarshal([]byte(body), &out)
		return res.StatusCode, out
	}
	view := func() map[string]any { return admin.must("GET", "/api/v1/content", nil) }

	v := view()
	if v["rules"].(map[string]any)["children"] != "allowed" || len(v["room_types"].([]any)) != 1 {
		t.Fatalf("the screen should show the rules and room types the hotel has: %v", v)
	}
	// Front desk staff don't have the permission: refused on the server.
	if code, out := desk.call("GET", "/api/v1/content", nil); code != http.StatusForbidden || out["code"] != "no_permission" {
		t.Fatalf("front desk opened the booking page content: %d %v", code, out)
	}
	if code, _ := up(desk, "kind=hotel", phonePhoto(800, 600, false)); code != http.StatusForbidden {
		t.Fatalf("front desk uploaded a photo: %d", code)
	}

	// Photos: the cover, the hotel's own and a room's.
	front := phonePhoto(1200, 800, true)
	for _, q := range []string{"kind=cover", "kind=hotel", "kind=room&room_type_id=" + rtID} {
		data := front
		if q != "kind=cover" {
			data = phonePhoto(900, 600, false)
		}
		if code, out := up(admin, q, data); code != http.StatusOK {
			t.Fatalf("upload %s: %d %v", q, code, out)
		}
	}
	// The same picture twice, something that isn't a picture, an empty
	// body, a room type that doesn't exist, and no place at all.
	for name, c := range map[string]struct {
		q    string
		data []byte
	}{
		"same picture": {"kind=hotel", front}, "not a picture": {"kind=hotel", []byte("<?php system($_GET['x']); ?>")},
		"empty": {"kind=hotel", nil}, "no such room type": {"kind=room&room_type_id=999", phonePhoto(640, 480, false)},
		"no place": {"kind=garage", phonePhoto(640, 480, false)},
	} {
		if code, _ := up(admin, c.q, c.data); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, code)
		}
	}
	v = view()
	hotelPhotos := v["hotel_photos"].([]any)
	if v["cover"] == nil || len(hotelPhotos) != 1 || len(v["room_types"].([]any)[0].(map[string]any)["photos"].([]any)) != 1 || v["usage"].(map[string]any)["photos"] != float64(3) {
		t.Fatalf("after three uploads: %v", v)
	}
	photo := hotelPhotos[0].(map[string]any)
	pid, file := jsonID(photo), photo["file"].(string)

	// The small copy for the screen: only this hotel's own photos, only by name.
	res, body := send(t, "GET", admin.base+"/api/v1/content/thumb/"+file+"-400.jpg", "", admin.token, "", nil)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/jpeg" || len(body) < 100 {
		t.Fatalf("thumbnail: %d %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	for _, name := range []string{file + "-1600.jpg", "..%2F..%2Fcontrol.db", strings.Repeat("a", 20) + "-400.jpg"} {
		if res, _ := send(t, "GET", admin.base+"/api/v1/content/thumb/"+name, "", admin.token, "", nil); res.StatusCode != http.StatusNotFound {
			t.Errorf("thumbnail %q: %d, want 404", name, res.StatusCode)
		}
	}

	// Labels and house rules.
	admin.must("POST", "/api/v1/content/photos/"+pid+"/label", map[string]any{"label": "pool"})
	if code, _ := admin.call("POST", "/api/v1/content/photos/"+pid+"/label", map[string]any{"label": "secret"}); code != http.StatusBadRequest {
		t.Fatalf("an unknown label: %d", code)
	}
	if code, _ := admin.call("POST", "/api/v1/content/rules", map[string]any{"rules": map[string]string{"pets": "maybe"}}); code != http.StatusBadRequest {
		t.Fatalf("a rule answer that isn't allowed or not allowed: %d", code)
	}
	admin.must("POST", "/api/v1/content/rules", map[string]any{"rules": map[string]string{"pets": "not_allowed", "smoking": "not_allowed"}})
	page := owner.must("GET", "/owner/api/page", nil)["page"].(map[string]any)
	if page["description"] != "Quiet rooms by the lagoon." {
		t.Fatalf("a staff change to the rules changed the owner's words: %v", page)
	}
	if r := page["rules"].(map[string]any); r["pets"] != "not_allowed" || r["children"] != nil {
		t.Fatalf("rules as the owner sees them: %v", r)
	}
	public := getPage(t, ts.URL+"/h/sunset/")
	if !strings.Contains(public, "Pets") || !strings.Contains(public, "Pool") {
		t.Fatal("guests don't see the new rules and label")
	}

	// Another hotel's staff and photos stay apart.
	signup(t, ts.URL, "harbour", "cloud")
	other := staffLogin(t, ts.URL+"/h/harbour/staff", "admin", "owner-password")
	if code, _ := other.call("DELETE", "/api/v1/content/photos/"+pid, nil); code != http.StatusNotFound {
		t.Fatalf("another hotel removed this hotel's photo: %d", code)
	}
	if res, _ := send(t, "GET", other.base+"/api/v1/content/thumb/"+file+"-400.jpg", "", other.token, "", nil); res.StatusCode != http.StatusNotFound {
		t.Fatalf("another hotel read this hotel's photo: %d", res.StatusCode)
	}
	if code, _ := (&client{t: t, base: other.base, token: admin.token}).call("GET", "/api/v1/content", nil); code != http.StatusUnauthorized {
		t.Fatalf("a token crossed hotels: %d", code)
	}

	// Remove: off the page at once.
	admin.must("DELETE", "/api/v1/content/photos/"+pid, nil)
	if strings.Contains(getPage(t, ts.URL+"/h/sunset/"), file) {
		t.Fatal("the removed photo is still on the page")
	}

	// Nothing about money or rooms moved, and every change is in the log.
	if types := admin.must("GET", "/api/v1/room-types", nil); !strings.Contains(fmt.Sprint(types), `"rate_kobo":3500000`) {
		t.Fatalf("the room type's price changed: %v", types)
	}
	log := fmt.Sprint(admin.must("GET", "/api/v1/audit", nil))
	for _, a := range []string{"page_photo_added", "page_photo_labelled", "page_rules_changed", "page_photo_removed"} {
		if !strings.Contains(log, a) {
			t.Errorf("activity log has no %s", a)
		}
	}
}

// On a hotel PC the same screen sends each change to ghms.ng at once. With
// the internet down it says so (503, "offline") and changes nothing; back
// online, the change goes through.
func TestHotelPCBookingPageContentNeedsInternet(t *testing.T) {
	ts, _ := startCloud(t)
	code := signup(t, ts.URL, "lagoon", "edge")
	var down atomic.Bool
	target, _ := url.Parse(ts.URL)
	rp := httputil.NewSingleHostReverseProxy(target)
	line := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			if c, _, err := w.(http.Hijacker).Hijack(); err == nil {
				c.Close()
				return
			}
		}
		rp.ServeHTTP(w, r)
	}))
	defer line.Close()
	pc := startEdge(t, t.TempDir(), line.URL, code)
	admin := staffLogin(t, pc.http.URL, "admin", "admin-password")
	owner := ownerLogin(t, ts.URL, "lagoon")
	eventually(t, "hotel online", func() bool { _, st := owner.call("GET", "/owner/api/status", nil); return st["online"] == true })

	if v := admin.must("GET", "/api/v1/content", nil); v["cover"] != nil {
		t.Fatalf("a new hotel has no cover yet: %v", v)
	}
	res, body := send(t, "POST", pc.http.URL+"/api/v1/content/photos?kind=cover", "", admin.token, "", phonePhoto(1000, 700, false))
	if res.StatusCode != 200 {
		t.Fatalf("upload from the hotel PC: %d %s", res.StatusCode, body)
	}
	if owner.must("GET", "/owner/api/page", nil)["cover"] == nil {
		t.Fatal("the photo sent from the hotel PC didn't reach the booking page")
	}

	down.Store(true)
	if code, out := admin.call("GET", "/api/v1/content", nil); code != http.StatusServiceUnavailable || out["code"] != "offline" {
		t.Fatalf("offline: %d %v", code, out)
	}
	if code, out := admin.call("POST", "/api/v1/content/rules", map[string]any{"rules": map[string]string{"pets": "allowed"}}); code != http.StatusServiceUnavailable || !strings.Contains(fmt.Sprint(out["error"]), "Nothing was changed") {
		t.Fatalf("a rule change offline: %d %v", code, out)
	}
	// The hotel's own work goes on.
	admin.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2000000, "capacity": 2})

	down.Store(false)
	admin.must("POST", "/api/v1/content/rules", map[string]any{"rules": map[string]string{"pets": "allowed"}})
	if r := owner.must("GET", "/owner/api/page", nil)["page"].(map[string]any)["rules"].(map[string]any); r["pets"] != "allowed" {
		t.Fatalf("the rule sent once back online: %v", r)
	}
}
