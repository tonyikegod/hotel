package cloud

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// People type and share place addresses in small letters with hyphens. They
// were "404 page not found" (T238).
func TestPlaceAddressesPeopleType(t *testing.T) {
	s, _ := guideServer(t)
	s.guide.DB.Exec(`INSERT INTO hotels(id,source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,lifecycle,created_at,updated_at)
 VALUES(901,'t','901','Kudu One','kudu one','Rivers','Port Harcourt','1 Aba Road',1,'',0,'published','x','2026-12-30T10:00:00Z'),
 (902,'t','902','Kudu Two','kudu two','Rivers','Port Harcourt','2 Aba Road',1,'',0,'published','x','2026-12-30T10:00:00Z'),
 (903,'t','903','Kudu Three','kudu three','Rivers','Port Harcourt','3 Aba Road',1,'',0,'published','x','2026-12-30T10:00:00Z')`)
	s.guide.DB.Exec(`UPDATE meta SET v=v+1 WHERE k='rev'`)
	for p, want := range map[string]string{
		"/hotels/lagos":                                "/directory/Lagos",
		"/hotels/lagos-state":                          "/directory/Lagos",
		"/hotels/port-harcourt":                        "/directory/Rivers/Port%20Harcourt",
		"/hotels/rivers/port-harcourt":                 "/directory/Rivers/Port%20Harcourt",
		"/directory/rivers/port-harcourt":              "/directory/Rivers/Port%20Harcourt",
		"/directory/port-harcourt":                     "/directory/Rivers/Port%20Harcourt",
		"/hotels/akwa-ibom":                            "/hotels/Akwa%20Ibom", // nothing listed: no directory page to name
		"/hotels/ado-ekiti":                            "/hotels/Ekiti/Ado-Ekiti",
		"/hotels/abuja":                                "/hotels/FCT",
		"/hotels/lagos?check_in=2027-01-02&adults=2":   "/hotels/Lagos?check_in=2027-01-02&adults=2",
		"/hotels/Lagos/ikeja?check_out=2027-01-02&q=a": "/hotels/Lagos/Ikeja?check_out=2027-01-02&q=a",
	} {
		w := get(s, p)
		if w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != want {
			t.Errorf("%s: %d %q, want %q", p, w.Code, w.Header().Get("Location"), want)
		}
		// One step, never a loop.
		if next := get(s, want); next.Code != 200 {
			t.Errorf("%s then %s: %d %s", p, want, next.Code, next.Header().Get("Location"))
		}
	}
	w := get(s, "/hotels/near/abuja-airport")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/find?q=hotels+near+abuja+airport" {
		t.Errorf("near a place: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := get(s, "/hotels"); w.Code != http.StatusFound || w.Header().Get("Location") != "/directory" {
		t.Errorf("/hotels: %d %q", w.Code, w.Header().Get("Location"))
	}
	for _, p := range []string{"/hotels/atlantis", "/hotels/near", "/hotels/atlantis/ikeja", "/hotels/%2F%2Fevil.example", "/hotels/-"} {
		w := get(s, p)
		b := w.Body.String()
		if w.Code != 404 || !strings.Contains(b, "<h1>Page not found</h1>") || !strings.Contains(b, `action="/find"`) || !strings.Contains(b, "noindex") {
			t.Errorf("%s: %d, want our own page with a search box", p, w.Code)
		}
	}
	// A name in two states is asked about, never chosen for the guest.
	s.guide.DB.Exec(`INSERT INTO hotels(source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,lifecycle,created_at,updated_at)
 SELECT 't','x'||n||st,'Twin '||n,'twin '||n,st,'Oke Twin','1 Road',1,'',0,'published','x','x' FROM (SELECT 1 n UNION SELECT 2 UNION SELECT 3),(SELECT 'Oyo' st UNION SELECT 'Ogun')`)
	s.guide.DB.Exec(`UPDATE meta SET v=v+1 WHERE k='rev'`)
	if w := get(s, "/hotels/oke-twin"); w.Code != http.StatusFound || w.Header().Get("Location") != "/find?q=Oke+Twin" {
		t.Errorf("a town of two states: %d %q", w.Code, w.Header().Get("Location"))
	}
}

// Without the directory the same addresses lead to the hotels that take bookings.
func TestPlaceAddressesWithoutDirectory(t *testing.T) {
	s, _ := guideServer(t)
	t.Setenv("HMS_DIRECTORY", "")
	for p, want := range map[string]string{"/hotels/lagos": "/hotels/Lagos", "/hotels/port-harcourt": "/hotels/Rivers/Port%20Harcourt", "/hotels": "/find"} {
		if w := get(s, p); w.Header().Get("Location") != want {
			t.Errorf("%s: %d %q, want %q", p, w.Code, w.Header().Get("Location"), want)
		}
	}
}

// The site map's index says when each piece last changed.
func TestSiteMapIndexDates(t *testing.T) {
	s, _ := guideServer(t)
	s.guide.DB.Exec(`UPDATE hotels SET updated_at='2026-12-30T10:00:00Z'`)
	if b := get(s, "/sitemap.xml").Body.String(); !strings.Contains(b, "/sitemap-directory/0.xml</loc><lastmod>2026-12-30T10:00:00Z</lastmod>") {
		t.Error(b)
	}
	s.guide.DB.Exec(`UPDATE hotels SET updated_at='2026-12-31T10:00:00Z' WHERE id=1`)
	if b := get(s, "/sitemap.xml").Body.String(); !strings.Contains(b, "<lastmod>2026-12-31T10:00:00Z</lastmod>") {
		t.Error("the date must follow a change:", b)
	}
}

// The results page is sent in its final shape: the script only makes the bar
// work. Built by the script, it moved the whole list as people reached for it
// (a layout shift of 0.3 to 0.6).
func TestSearchBarComesWhole(t *testing.T) {
	s, _ := guideServer(t)
	asked := "q=lagos&check_in=2027-02-01&check_out=2027-02-03&adults=2&children=1&has=pool"
	b := get(s, "/find?"+asked).Body.String()
	v, _ := url.ParseQuery(asked)
	line := stayLine(v, s.now()) // names the year only when it isn't this one
	head, _, _ := strings.Cut(b, "</head>")
	for _, need := range []string{`class="sbar trip-ready asked"`, ">" + line + "</button>", `data-has="pool" aria-pressed="true"`, `data-has="wifi" aria-pressed="false"`, `/nojs.css"></noscript>`} {
		if !strings.Contains(b, need) {
			t.Errorf("the page lacks %s", need)
		}
	}
	if !strings.Contains(head, "/near.css") {
		t.Error("the bar's styles must come with the page")
	}
	if got := stayLine(v, time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)); got != "1 Feb 2027 – 3 Feb 2027 · 2 adults, 1 child, 1 room" {
		t.Error("in another year:", got)
	}
	now := time.Date(2027, 1, 5, 9, 0, 0, 0, time.UTC)
	for q, want := range map[string]string{
		"":                               "Any dates · 1 adult, 1 room",
		"adults=3&rooms=2&children=0":    "Any dates · 3 adults, 2 rooms",
		"check_in=2027-02-01":            "Any dates · 1 adult, 1 room",
		"adults=x&rooms=-4&children=<b>": "Any dates · 1 adult, 1 room",
		"check_in=2027-02-01&check_out=2027-02-03": "1 Feb – 3 Feb · 1 adult, 1 room",
	} {
		v, _ := url.ParseQuery(q)
		if got := stayLine(v, now); got != want {
			t.Errorf("%q: %q, want %q", q, got, want)
		}
	}
}

func TestLessData(t *testing.T) {
	s, _ := guideServer(t)
	for name, x := range map[string]struct {
		head []string
		lite bool
	}{
		"plain": {nil, false}, "browser asks": {[]string{"Save-Data", "on"}, true}, "chosen": {[]string{"Cookie", "lite=1"}, true},
		"said no": {[]string{"Cookie", "lite=0", "Save-Data", "on"}, false}, "nonsense": {[]string{"Cookie", "lite=<x>"}, false},
	} {
		b := get(s, "/", x.head...).Body.String()
		if strings.Contains(b, `<body class="lite"`) != x.lite || strings.Contains(b, "images/land-") == x.lite {
			t.Errorf("%s: less data should be %v", name, x.lite)
		}
		if on := strings.Contains(get(s, "/saved", x.head...).Body.String(), `id="lite" checked`); on != x.lite {
			t.Errorf("%s: the tick on the Saved page is %v", name, on)
		}
	}
}

func TestQuickLinksSayWhereYouAre(t *testing.T) {
	s, _ := guideServer(t)
	tabs := regexp.MustCompile(`(?s)<nav class="tabs".*?</nav>`)
	here := regexp.MustCompile(`aria-current="page"><svg.*?</svg>(\w+)</a>`)
	for p, want := range map[string]string{"/": "Home", "/find": "Explore", "/find?q=palm": "Explore", "/directory": "Explore", "/directory/Lagos": "Explore", "/directory/hotel/1/palm-court-hotel": "Explore", "/hotels/Lagos": "Explore", "/saved": "Saved", "/contact": ""} {
		nav := tabs.FindString(get(s, p).Body.String())
		got := here.FindAllStringSubmatch(nav, -1)
		if want == "" && len(got) != 0 || want != "" && (len(got) != 1 || got[0][1] != want) {
			t.Errorf("%s: %v, want %q", p, got, want)
		}
		if strings.Count(nav, "<a ") != 5 || !strings.Contains(nav, `href="/directory#hotel-map"`) || !strings.Contains(nav, `href="#more"`) {
			t.Errorf("%s: the five quick links: %s", p, nav)
		}
	}
}

// What a first visit downloads, packed as Caddy packs it. The limits are the
// owner's: a change that breaks one is found here, not on a guest's phone.
func TestFirstVisitStaysSmall(t *testing.T) {
	s, _ := guideServer(t)
	packed := func(b []byte) int {
		var out bytes.Buffer
		z := gzip.NewWriter(&out)
		z.Write(b)
		z.Close()
		return out.Len()
	}
	files := regexp.MustCompile(`(?:src|href)="(/platform_web/v/[0-9a-f]+/([a-z.-]+\.(?:js|css)))"`)
	for _, p := range []string{"/", "/find?q=lagos", "/directory", "/directory/Lagos", "/directory/hotel/1/palm-court-hotel", "/saved"} {
		page := get(s, p)
		if page.Code != 200 || page.Body.Len() > 50<<10 {
			t.Errorf("%s: %d, %d bytes of HTML, at most 50 KB", p, page.Code, page.Body.Len())
		}
		js, css := 0, 0
		for _, m := range files.FindAllStringSubmatch(page.Body.String(), -1) {
			if n := packed(get(s, m[1]).Body.Bytes()); strings.HasSuffix(m[2], ".js") {
				js += n
			} else {
				css += n
			}
		}
		if js == 0 || js > 50<<10 || css > 30<<10 {
			t.Errorf("%s: %d bytes of script and %d of styles, at most 50 KB and 30 KB", p, js, css)
		}
		t.Logf("%-40s html %5d (%5d packed)  js %5d  css %5d", p, page.Body.Len(), packed(page.Body.Bytes()), js, css)
	}
	pics, _ := filepath.Glob("platform_web/images/land-*.webp")
	for _, f := range pics {
		if i, err := os.Stat(f); err != nil || i.Size() > 70<<10 {
			t.Errorf("%s is over 70 KB", f)
		}
	}
}

// Somebody who comes from another site gets the styles inside the page (T249):
// no wait for a second trip, and page and styles together are no more than the
// two were apart.
func TestPageFromAnotherSiteCarriesItsStyles(t *testing.T) {
	s, _ := guideServer(t)
	open := func(p string, more ...string) string {
		r := httptest.NewRequest("GET", p, nil)
		for i := 0; i < len(more); i += 2 {
			r.Header.Set(more[i], more[i+1])
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Body.String()
	}
	for _, p := range []string{"/find?q=lagos", "/directory", "/directory/Lagos", "/directory/hotel/1/palm-court-hotel"} {
		b := open(p, "Sec-Fetch-Mode", "navigate", "Sec-Fetch-Site", "cross-site")
		if open(p, "Sec-Fetch-Mode", "navigate", "Sec-Fetch-Site", "none") != b {
			t.Errorf("%s from a link in WhatsApp is another page", p)
		}
		if strings.Contains(b, asset("app.css")) || strings.Contains(b, asset("near.css")) || !strings.Contains(b, ".g-card{") {
			t.Errorf("%s from another site still waits for its styles", p)
		}
		var out bytes.Buffer
		z := gzip.NewWriter(&out)
		z.Write([]byte(b))
		z.Close()
		if out.Len() > 30<<10 {
			t.Errorf("%s: %d bytes packed, at most 30 KB with its styles", p, out.Len())
		}
		t.Logf("%-40s %d packed, styles and all", p, out.Len())
		for _, more := range [][]string{nil, {"Sec-Fetch-Mode", "navigate", "Sec-Fetch-Site", "same-origin"}, {"Sec-Fetch-Mode", "navigate", "Sec-Fetch-Site", "cross-site", "Service-Worker-Navigation-Preload", "true"}} {
			if !strings.Contains(open(p, more...), asset("app.css")) {
				t.Errorf("%s with %v: the styles again, though the browser keeps them", p, more)
			}
		}
	}
}
