package cloud

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"

	"hms/internal/guide"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var ldJSON = regexp.MustCompile(`(?s)<script type="application/ld\+json">(.*?)</script>`)

// parts reads a page's search-engine data: each kind, and that it is valid.
func ldParts(t *testing.T, page string) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	m := ldJSON.FindStringSubmatch(page)
	if m == nil {
		return out
	}
	var v struct {
		Graph []map[string]any `json:"@graph"`
	}
	if err := json.Unmarshal([]byte(m[1]), &v); err != nil {
		t.Fatalf("search-engine data isn't valid: %v", err)
	}
	for _, p := range v.Graph {
		out[p["@type"].(string)] = p
	}
	return out
}

// bigGuide adds enough hotels for a town to have its own page: 4 in Lekki,
// one of them with nothing but a name and town.
func bigGuide(t *testing.T) *Server {
	s, _ := guideServer(t)
	ctx := context.Background()
	var list []map[string]any
	for i := 10; i < 14; i++ {
		h := map[string]any{"hotel_id": i, "name": fmt.Sprintf("Lekki Stay %d", i), "state": "Lagos", "city": "Lekki"}
		if i < 13 {
			h["address"] = fmt.Sprintf("%d Example Street", i)
		}
		list = append(list, h)
	}
	b, _ := json.Marshal(list)
	os.WriteFile(filepath.Join(s.guide.Dir, "inbox", "l.json"), b, 0o644)
	s.guide.Queue(ctx, "hotels", "l.json", false, "test")
	if _, err := s.guide.WorkOne(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.guide.SetLifecycle(ctx, "rev", []int64{4, 5, 6, 7}, "published", "Owner confirmed, 17 Dec 2026"); err != nil {
		t.Fatal(err)
	}
	// The last one went public before a street address was needed.
	s.guide.DB.Exec(`UPDATE hotels SET lifecycle='published' WHERE id=7`)
	return s
}

func TestTownsHaveTheirOwnPages(t *testing.T) {
	s := bigGuide(t)
	b := get(s, "/directory/Lagos/Lekki").Body.String()
	for _, want := range []string{"<h1>Hotels in Lekki, Lagos</h1>", "4 hotels in Lekki, Lagos.", `rel="canonical" href="https://ghms.ng/directory/Lagos/Lekki"`, `href="/directory/Lagos/Ikeja"`} {
		if !strings.Contains(b, want) {
			t.Errorf("the town's page lacks %q", want)
		}
	}
	if strings.Contains(b, "Palm Court") || strings.Contains(b, "noindex") {
		t.Error("a town's page must be its own hotels, and offered to search engines")
	}
	if l := ldParts(t, b)["BreadcrumbList"]["itemListElement"].([]any); len(l) != 4 {
		t.Errorf("the path to a town has %d steps", len(l))
	}
	// Two hotels aren't enough, and one place has one address.
	if !strings.Contains(get(s, "/directory/Lagos/Ikeja").Body.String(), "noindex") {
		t.Error("a town with two hotels is too thin for a search engine")
	}
	for from, to := range map[string]string{
		"/directory/Lagos?city=lekki":        "/directory/Lagos/Lekki",
		"/directory/lagos/LEKKI":             "/directory/Lagos/Lekki",
		"/directory/Lagos?city=Lekki&q=stay": "/directory/Lagos/Lekki?q=stay",
		"/directory/abuja":                   "/directory/FCT",
	} {
		if w := get(s, from); w.Code != 301 || w.Header().Get("Location") != to {
			t.Errorf("%s went to %d %q", from, w.Code, w.Header().Get("Location"))
		}
	}
	if w := get(s, "/directory/Lagos/Nowhere"); w.Code != 404 {
		t.Errorf("a town we don't know: %d", w.Code)
	}
	// The booking site's page for the same place points here.
	if b := get(s, "/hotels/Lagos").Body.String(); !strings.Contains(b, `rel="canonical" href="https://ghms.ng/directory/Lagos"`) {
		t.Error("two pages about Lagos would compete")
	}
}

func TestHotelPagesSayOnlyWhatWeKnow(t *testing.T) {
	s := bigGuide(t)
	b := get(s, "/directory/hotel/1/palm-court-hotel").Body.String()
	for _, want := range []string{
		"<title>Palm Court Hotel, Ikeja, Lagos: phone, address and map · ghms.ng</title>",
		"Palm Court Hotel is at 12 Example Close, Ikeja, Lagos. Call 08031110001. See kinds of room and directions.",
		`property="og:title"`, `property="og:image" content="https://ghms.ng/platform_web/share.jpg"`, "More hotels in"} {
		if !strings.Contains(b, want) {
			t.Errorf("the hotel's page lacks %q", want)
		}
	}
	h := ldParts(t, b)["Hotel"]
	if h["telephone"] != "+2348031110001" || h["geo"] == nil {
		t.Errorf("hotel data: %v", h)
	}
	for _, never := range []string{"aggregateRating", "priceRange", "offers", "amenityFeature"} {
		if h[never] != nil {
			t.Errorf("%s was never checked, so it mustn't be claimed", never)
		}
	}
	if strings.Contains(b, "photos and") {
		t.Error("the page promises photos it doesn't have")
	}
	// Only a name and a town: offered to search engines too (T136), so a
	// search for the hotel's name can find it...
	bare := get(s, "/directory/hotel/7/lekki-stay-13")
	if b := bare.Body.String(); bare.Code != 200 || strings.Contains(b, "noindex") || !strings.Contains(b, `rel="canonical" href="https://ghms.ng/directory/hotel/7/lekki-stay-13"`) {
		t.Errorf("a bare record: %d", bare.Code)
	}
	// ...unless a super admin keeps such hotels back.
	s.siteNow.Store(&SiteSettings{KeepBare: true})
	bare = get(s, "/directory/hotel/7/lekki-stay-13")
	if bare.Code != 200 || !strings.Contains(bare.Body.String(), "noindex") {
		t.Errorf("a bare record kept back: %d", bare.Code)
	}
}

func TestSiteMaps(t *testing.T) {
	s := bigGuide(t)
	type urls struct {
		Loc []string `xml:"url>loc"`
		Mod []string `xml:"url>lastmod"`
		Map []string `xml:"sitemap>loc"`
	}
	read := func(path string) (u urls) {
		t.Helper()
		w := get(s, path)
		if err := xml.Unmarshal(w.Body.Bytes(), &u); w.Code != 200 || err != nil {
			t.Fatalf("%s: %d %v", path, w.Code, err)
		}
		return u
	}
	maps := read("/sitemap.xml").Map
	if len(maps) != 2 {
		t.Fatalf("site maps: %v", maps)
	}
	var all []string
	for _, m := range maps {
		u := read(strings.TrimPrefix(m, "https://ghms.ng"))
		all = append(all, u.Loc...)
		for _, d := range u.Mod {
			if _, err := time.Parse(time.RFC3339, d); err != nil {
				t.Errorf("bad date %q", d)
			}
		}
	}
	text := strings.Join(all, " ")
	for _, want := range []string{"/directory/Lagos ", "/directory/Lagos/Lekki ", "/directory/hotel/1/palm-court-hotel"} {
		if !strings.Contains(text+" ", want) {
			t.Errorf("the site map lacks %s", want)
		}
	}
	for _, never := range []string{"Ikeja", "Kano", "secret"} {
		if strings.Contains(text, never) {
			t.Errorf("the site map offers %s", never)
		}
	}
	if !strings.Contains(text, "lekki-stay-13") { // a hotel known only by name and town (T136)
		t.Error("every published hotel should be in the site map")
	}
	// Everything offered opens, can be indexed, and is its own address.
	seen := map[string]bool{}
	for _, l := range all {
		w := get(s, strings.TrimPrefix(l, "https://ghms.ng"))
		b := w.Body.String()
		if w.Code != 200 || strings.Contains(b, "noindex") || !strings.Contains(b, `rel="canonical" href="`+l+`"`) {
			t.Errorf("%s: %d, or it tells search engines something else", l, w.Code)
		}
		title := b[strings.Index(b, "<title>"):strings.Index(b, "</title>")]
		_, desc, _ := strings.Cut(b, `name="description" content="`)
		desc, _, _ = strings.Cut(desc, `"`)
		if seen[desc] {
			t.Errorf("%s shares its description: %s", l, desc)
		}
		seen[desc] = true
		if seen[title] {
			t.Errorf("%s shares its title: %s", l, title)
		}
		seen[title] = true
	}
	// Kept back in the admin console: the bare hotel leaves the site map.
	s.siteNow.Store(&SiteSettings{KeepBare: true})
	var kept []string
	for _, m := range maps {
		kept = append(kept, read(strings.TrimPrefix(m, "https://ghms.ng")).Loc...)
	}
	if strings.Contains(strings.Join(kept, " "), "lekki-stay-13") {
		t.Error("a bare hotel kept back is still in the site map")
	}
}

// TestRobotsLetSearchEnginesSeeNoindex: pages that carry noindex aren't
// blocked, or search engines can't see it and list them as "Blocked by
// robots.txt"; claim links aren't followed; a hotel's own address has a
// robots.txt that points to the site map (T136).
func TestRobotsLetSearchEnginesSeeNoindex(t *testing.T) {
	s := bigGuide(t)
	b := get(s, "/robots.txt").Body.String()
	for _, never := range []string{"/claim/", "/stop/"} {
		if strings.Contains(b, never) {
			t.Errorf("robots.txt blocks %s, whose pages say noindex", never)
		}
	}
	if !strings.Contains(b, "Disallow: /owner/") || !strings.Contains(b, "Sitemap: https://ghms.ng/sitemap.xml") {
		t.Errorf("robots.txt: %s", b)
	}
	if c := get(s, "/claim/1").Body.String(); !strings.Contains(c, "noindex") {
		t.Error("a claim page must say noindex")
	}
	// A registered hotel's own address answers robots.txt itself.
	if _, err := s.control.CreateTenant(context.Background(), SignupInput{Name: "Robots Inn", Slug: "robotsinn", Email: "r@robots.ng", Password: "long-password", Mode: "cloud"}); err != nil {
		t.Fatal(err)
	}
	if w := get(s, "/h/robotsinn/robots.txt"); w.Code != 200 || !strings.Contains(w.Body.String(), "Allow: /") || !strings.Contains(w.Body.String(), "Sitemap: https://ghms.ng/sitemap.xml") {
		t.Errorf("a hotel's robots.txt: %d %s", w.Code, w.Body.String())
	}
	if h := get(s, "/directory/hotel/1/palm-court-hotel").Body.String(); strings.Contains(h, `href="/claim/1"`) && !strings.Contains(h, `href="/claim/1" rel="nofollow"`) {
		t.Error("claim links should not be followed")
	}
}

func TestEmptyPlacesAreNotOffered(t *testing.T) {
	t.Setenv("HMS_DIRECTORY", "")
	s := landingServer(t, 3)
	if b := get(s, "/hotels/Yobe").Body.String(); !strings.Contains(b, "noindex") {
		t.Error("a place with no hotels must not be offered to search engines")
	}
	if b := get(s, "/sitemap.xml").Body.String(); strings.Contains(b, "Yobe") || !strings.Contains(b, "/for-hotels") {
		t.Error("the site map should leave empty places out")
	}
	home := ldParts(t, get(s, "/").Body.String())
	if home["WebSite"]["name"] != Brand() || home["Organization"] == nil {
		t.Errorf("the home page should say who we are: %v", home)
	}
	for _, p := range []string{"/saved", "/find?q=inn"} {
		if !strings.Contains(get(s, p).Body.String(), `content="noindex"`) {
			t.Errorf("%s isn't a page for search engines", p)
		}
	}
}

func TestSearchEnginesAreToldOfChanges(t *testing.T) {
	var got []struct {
		Host, Key, KeyLocation string
		URLList                []string
	}
	status := 500
	f := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, struct {
			Host, Key, KeyLocation string
			URLList                []string
		}{})
		json.Unmarshal(b, &got[len(got)-1])
		w.WriteHeader(status)
	}))
	defer f.Close()
	s := bigGuide(t)
	s.cfg.IndexNowURL = f.URL
	ctx := context.Background()
	again := func() { s.indexNow.next.Store(0); s.tellSearch(ctx) }
	if again(); len(got) != 0 {
		t.Fatal("nothing may be sent until HMS_INDEXNOW=1")
	}
	t.Setenv("HMS_INDEXNOW", "1")
	again()
	status = 200
	again() // the first try failed, so the same pages go again
	// Every published hotel, also those known only by name and town (T136).
	if len(got) != 2 || len(got[0].URLList) != 6 || len(got[1].URLList) != 6 || got[1].Host != "ghms.ng" {
		t.Fatalf("told: %+v", got)
	}
	if text := strings.Join(got[1].URLList, " "); strings.Contains(text, "secret") || !strings.Contains(text, "stay-13") {
		t.Error("a draft was sent out, or a bare record wasn't")
	}
	u, _ := url.Parse(got[1].KeyLocation)
	if w := get(s, u.Path); w.Body.String() != got[1].Key || strings.Contains(s.cfg.Secret, got[1].Key) {
		t.Error("the key's file must hold the key, and not the secret")
	}
	again()
	if len(got) != 2 {
		t.Error("nothing changed, so nothing should be sent")
	}
}

// TestNewHotelsAreOfferedAtOnce: a hotel that has just signed up, with no
// rooms yet, is in the site map at its own address and search engines are
// told about it once, from its own host, which serves the key (T136).
func TestNewHotelsAreOfferedAtOnce(t *testing.T) {
	var got []struct {
		Host, Key, KeyLocation string
		URLList                []string
	}
	f := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, struct {
			Host, Key, KeyLocation string
			URLList                []string
		}{})
		json.Unmarshal(b, &got[len(got)-1])
	}))
	defer f.Close()
	s := bigGuide(t)
	s.cfg.IndexNowURL = f.URL
	ctx := context.Background()
	for _, slug := range []string{"newinn", "goneinn"} {
		if _, err := s.control.CreateTenant(ctx, SignupInput{Name: slug, Slug: slug, Email: slug + "@example.com", Password: "long-password", Mode: "cloud"}); err != nil {
			t.Fatal(err)
		}
	}
	s.control.db.Exec(`UPDATE tenants SET suspended=1 WHERE slug='goneinn'`)

	sm := get(s, "/sitemap-pages.xml").Body.String()
	if !strings.Contains(sm, "<loc>https://newinn.ghms.ng/</loc><lastmod>") || strings.Contains(sm, "goneinn") {
		t.Errorf("site map: %s", sm)
	}

	t.Setenv("HMS_INDEXNOW", "1")
	again := func() { s.indexNow.next.Store(0); s.tellSearch(ctx) }
	again()
	var hotel []string
	for _, g := range got {
		if g.Host == "newinn.ghms.ng" {
			hotel = append(hotel, g.URLList...)
			if g.KeyLocation != "https://newinn.ghms.ng/indexnow-"+g.Key+".txt" {
				t.Errorf("key location %s", g.KeyLocation)
			}
		}
		if strings.Contains(strings.Join(g.URLList, " "), "goneinn") {
			t.Error("a suspended hotel was offered")
		}
	}
	if len(hotel) != 1 || hotel[0] != "https://newinn.ghms.ng/" {
		t.Fatalf("told: %+v", got)
	}
	if w := get(s, "/h/newinn/indexnow-"+s.indexNowKey()+".txt"); w.Code != 200 || w.Body.String() != s.indexNowKey() {
		t.Errorf("the hotel's address must serve the key: %d", w.Code)
	}
	n := len(got)
	again()
	if len(got) != n {
		t.Error("nothing changed, so nothing should be sent again")
	}
}

// TestHotelTitlesFitGoogle: a hotel page's title stays within what Google
// shows; what the page has comes only when it fits (T154).
func TestHotelTitlesFitGoogle(t *testing.T) {
	long := guide.Detail{Card: guide.Card{Name: "Harmony Crest Hotel and Suites", City: "Victoria Island", State: "Lagos", Phone: "+2348031234567", Address: "1 Test Street"}}
	if title, _ := hotelWords(long, false); title != "Harmony Crest Hotel and Suites, Victoria Island, Lagos" {
		t.Errorf("a long name: %q", title)
	}
	short := guide.Detail{Card: guide.Card{Name: "Palm Inn", City: "Ikeja", State: "Lagos", Phone: "+2348031234567", Address: "1 Test Street"}}
	if title, _ := hotelWords(short, false); title != "Palm Inn, Ikeja, Lagos: phone and address" {
		t.Errorf("a short name: %q", title)
	}
	// Two of one name in one town: the street tells them apart (T157).
	twin := guide.Detail{Card: guide.Card{Name: "Transit Inn", City: "Ikeja", State: "Lagos", Address: "12 Allen Avenue, Ikeja"}}
	if title, _ := hotelWords(twin, true); title != "Transit Inn, 12 Allen Avenue, Ikeja, Lagos: address" {
		t.Errorf("a twin: %q", title)
	}
}

// TestSearchEnginesMayReadFaster: a real search engine, confirmed by looking
// its address up both ways, isn't turned away after 90 pages a minute; one
// that only says it is Googlebot is (T154).
func TestSearchEnginesMayReadFaster(t *testing.T) {
	s := bigGuide(t)
	s.crawlers.lookupAddr = func(_ context.Context, ip string) ([]string, error) {
		if ip == "192.0.2.1" {
			return []string{"crawl-192-0-2-1.googlebot.com."}, nil
		}
		return []string{"evil.example."}, nil
	}
	s.crawlers.lookupHost = func(context.Context, string) ([]string, error) { return []string{"192.0.2.1"}, nil }
	read := func(ip, agent string) int {
		refused := 0
		for i := 0; i < 150; i++ {
			r := httptest.NewRequest("GET", "/directory/Lagos", nil)
			r.RemoteAddr, r.Host = ip+":1234", "ghms.ng"
			r.Header.Set("User-Agent", agent)
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			if w.Code == 429 {
				refused++
			}
		}
		return refused
	}
	bot := "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"
	if n := read("192.0.2.1", bot); n != 0 {
		t.Errorf("real Googlebot was refused %d times", n)
	}
	if n := read("198.51.100.7", bot); n == 0 {
		t.Error("an address only calling itself Googlebot should keep the usual limit")
	}
	if n := read("203.0.113.9", "Mozilla/5.0"); n == 0 {
		t.Error("a person reading 150 pages a minute keeps the usual limit")
	}
}

// TestVisitorBehindCloudflare: with Cloudflare's proxy on, each visitor
// keeps their own address; a CF-Connecting-IP from anyone else is ignored
// (T157).
func TestVisitorBehindCloudflare(t *testing.T) {
	s := &Server{cfg: Config{TrustProxy: true}}
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("X-Forwarded-For", "104.16.5.9") // what Caddy saw: a Cloudflare address
	r.Header.Set("CF-Connecting-IP", "41.58.1.2")
	if ip := s.clientIP(r); ip != "41.58.1.2" {
		t.Errorf("behind Cloudflare: %s", ip)
	}
	r.Header.Set("X-Forwarded-For", "41.58.9.9") // a visitor straight to the server, faking the header
	if ip := s.clientIP(r); ip != "41.58.9.9" {
		t.Errorf("a faked header was believed: %s", ip)
	}
	r = httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "[2606:4700::1]:443"
	r.Header.Set("CF-Connecting-IP", "2c0f:f5c0::7")
	if ip := (&Server{}).clientIP(r); ip != "2c0f:f5c0::7" {
		t.Errorf("IPv6 from Cloudflare: %s", ip)
	}
}

// TestTwinHotelsGetTheirStreet: two published hotels of one name in one town
// get titles that differ (T157).
func TestTwinHotelsGetTheirStreet(t *testing.T) {
	s := bigGuide(t)
	s.guide.DB.Exec(`UPDATE hotels SET name='Lekki Stay 10', name_key=(SELECT name_key FROM hotels WHERE name='Lekki Stay 10') WHERE name='Lekki Stay 11'`)
	var a, b int64
	var key string
	s.guide.DB.QueryRow(`SELECT min(id),max(id),replace(name_key,' ','-') FROM hotels WHERE name='Lekki Stay 10'`).Scan(&a, &b, &key)
	title := regexp.MustCompile(`<title>([^<]*)</title>`)
	one := title.FindStringSubmatch(get(s, fmt.Sprintf("/directory/hotel/%d/%s", a, key)).Body.String())
	two := title.FindStringSubmatch(get(s, fmt.Sprintf("/directory/hotel/%d/%s", b, key)).Body.String())
	if one == nil || two == nil || one[1] == two[1] || !strings.Contains(one[1], "Example Street") {
		t.Errorf("twins: %v / %v", one, two)
	}
}
