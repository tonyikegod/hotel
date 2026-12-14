package cloud

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"hms/internal/hotel"
)

func TestHotelDiscovery(t *testing.T) {
	ctx := context.Background()
	s, e := New(Config{PublicURL: "https://gethotel.ng", DataDir: t.TempDir(), Secret: strings.Repeat("x", 40)})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	tn, e := s.control.CreateTenant(ctx, SignupInput{Name: "First Hotel", Slug: "firsthotel", Email: "first@example.com", Password: "example-password", Mode: "cloud"})
	if e != nil {
		t.Fatal(e)
	}
	base := "https://firsthotel.gethotel.ng/"
	if s.HotelURL(tn.Slug) != base || s.available(ctx, tn.Slug) || s.available(ctx, "admin") {
		t.Fatal("hotel address")
	}
	exec := func(q string, args ...any) {
		if _, e := s.control.db.Exec(q, args...); e != nil {
			t.Fatal(e)
		}
	}
	exec("INSERT INTO listings(tenant_id) VALUES(?)", tn.ID)
	exec("UPDATE tenants SET lat_e6=6500000,lng_e6=3400000,city='Ikeja',state='Lagos'")
	h, _ := s.hotelDB(tn)
	rt, e := h.SaveRoomType(ctx, hotel.RoomType{Name: "King", RateKobo: 500000, SellOnline: true})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = h.SaveRoom(ctx, hotel.Room{Number: "1", Active: true, RoomTypeID: rt.ID}); e != nil {
		t.Fatal(e)
	}
	exec("INSERT INTO photos(tenant_id,kind,file,width,height,bytes,created_at,room_type_id) VALUES(1,'cover','front',10,10,10,'',0),(1,'room','king',10,10,10,'',?),(1,'room','private',10,10,10,'',999)", rt.ID)
	if e = s.refreshDirectory(ctx, true); e != nil {
		t.Fatal(e)
	}
	get := func(u string, code int, wants ...string) string {
		t.Helper()
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("GET", u, nil))
		if w.Code != code {
			t.Fatal(u, w.Code)
		}
		b := w.Body.String()
		for _, v := range wants {
			if !strings.Contains(b, v) {
				t.Fatal(u, "missing", v)
			}
		}
		return b
	}
	post := func(id int64, tn Tenant, code int) {
		w := httptest.NewRecorder()
		s.ownerPosts(w, httptest.NewRequest("POST", "/", strings.NewReader(fmt.Sprintf(`{"title":"Pool & brunch","body":"Weekends <b>only</b>","photo_id":%d,"alt":"View of pool"}`, id))), tn)
		if w.Code != code {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	post(2, Tenant{ID: 12, Slug: "otherinn"}, 400)
	post(3, tn, 400)
	post(2, tn, 200)
	get("https://gethotel.ng/", 200, base+"?from=directory", "First Hotel in Ikeja")
	get("https://gethotel.ng/sitemap.xml", 200, base, "/hotels/Lagos/Ikeja")
	get(base+"robots.txt", 200, "Sitemap: "+base+"sitemap.xml")
	sm := get(base+"sitemap.xml", 200, base+"media/king-1600.jpg", base+"media/front-1600.jpg", base+"posts/1")
	if xml.Unmarshal([]byte(sm), new(struct{})) != nil || strings.Contains(sm, "private") || strings.Contains(sm, "staff") {
		t.Fatal(sm)
	}
	get(base, 200, "GeoCoordinates", base+"posts/1", base+"media/king-1600.jpg")
	get(base+"posts/1", 200, "BlogPosting", "Weekends &lt;b&gt;only&lt;/b&gt;", "View of pool")
	get(base+"staff/", 200)
	if strings.Contains(get("https://gethotel.ng/h/firsthotel/", 200, base), "private-1600") {
		t.Fatal("private photo indexed")
	}
	exec("UPDATE listings SET hidden_reason='unlisted'")
	if strings.Contains(get(base+"sitemap.xml", 200), "<loc>") {
		t.Fatal("hidden listing indexed")
	}
	get(base, 200, `name="robots" content="noindex"`)
	get(base+"posts/1", 404)
	exec("UPDATE listings SET hidden_reason=''")
	exec("DELETE FROM photos WHERE id=2")
	if strings.Contains(get(base+"posts/1", 200), "king-1600") {
		t.Fatal("deleted photo")
	}
	req := httptest.NewRequest("DELETE", "/", nil)
	req.SetPathValue("id", "1")
	s.ownerPosts(httptest.NewRecorder(), req, tn)
	get(base+"posts/1", 404)
}

func TestClosestBeforeFeaturedAndRouting(t *testing.T) {
	s := &Server{}
	s.directory.list = []listing{{Slug: "further", Name: "Further", Lat: 6.002, Lng: 3, Featured: true}, {Slug: "first", Name: "First", Lat: 6.001, Lng: 3}}
	found, e := s.search(url.Values{"lat": {"6"}, "lng": {"3"}, "limit": {"1"}})
	if e != nil || len(found) != 1 || found[0].Slug != "first" {
		t.Fatal(found, e)
	}
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/route/v1/driving/3.000000,6.000000;3.000000,6.001000" {
			t.Error(r.URL.Path)
		}
		fmt.Fprint(w, `{"code":"Ok","routes":[{"geometry":{"coordinates":[[3,6],[3,6.001]]},"distance":115,"duration":25}]}`)
	}))
	defer mock.Close()
	t.Setenv("HMS_ROUTE_URL", mock.URL)
	for slug, want := range map[string]int{"first": 200, "unknown": 404} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/", strings.NewReader("lat=6&lng=3&slug="+slug))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		s.drivingRoute(w, req)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(w.Code)
		}
	}
}
