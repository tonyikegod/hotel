package cloud

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

var (
	pageLD    = regexp.MustCompile(`(?s)<script type="application/ld\+json">(.*?)</script>`)
	canonical = regexp.MustCompile(`<link rel="canonical" href="([^"]+)"`)
	siteLoc   = regexp.MustCompile(`<loc>([^<]+)</loc>`)
)

// types lists the @type of every part of a page's schema.org data.
func types(t *testing.T, page string) (map[string]map[string]any, bool) {
	t.Helper()
	m := pageLD.FindStringSubmatch(page)
	if m == nil {
		return nil, false
	}
	var g struct {
		Graph []map[string]any `json:"@graph"`
	}
	if err := json.Unmarshal([]byte(m[1]), &g); err != nil {
		t.Fatalf("schema.org data is not valid JSON: %v\n%s", err, m[1])
	}
	out := map[string]map[string]any{}
	for _, p := range g.Graph {
		out[p["@type"].(string)] = p
	}
	return out, true
}

// T107: every page in the site map opens (200), may be indexed, names
// itself as its canonical address, and says what it is in schema.org data.
// A page that failed any of these would show as an error in Search Console.
func TestEveryPageInTheSiteMapIsReady(t *testing.T) {
	s := landingServer(t, 3)
	w := get(s, "/sitemap-pages.xml")
	if w.Code != 200 {
		t.Fatalf("site map: %d", w.Code)
	}
	locs := siteLoc.FindAllStringSubmatch(w.Body.String(), -1)
	if len(locs) < 8 {
		t.Fatalf("only %d addresses in the site map", len(locs))
	}
	for _, l := range locs {
		addr := l[1]
		if !strings.HasPrefix(addr, "https://ghms.ng/") {
			continue // a hotel's own address is checked by its own tests
		}
		w := get(s, strings.TrimPrefix(addr, "https://ghms.ng"))
		page := w.Body.String()
		switch {
		case w.Code != 200:
			t.Errorf("%s: %d", addr, w.Code)
		case strings.Contains(page, `name="robots" content="noindex"`):
			t.Errorf("%s is in the site map but asks not to be indexed", addr)
		}
		if c := canonical.FindStringSubmatch(page); c == nil || c[1] != addr {
			t.Errorf("%s: canonical %v", addr, c)
		}
		if _, ok := types(t, page); !ok {
			t.Errorf("%s has no schema.org data", addr)
		}
	}
}

// T107: what each page says it is, and that the questions page lists the
// same questions and answers it shows.
func TestPagesSayWhatTheyAre(t *testing.T) {
	s := landingServer(t, 3)
	for path, want := range map[string]string{"/find": "WebPage", "/for-hotels": "WebPage", "/questions": "FAQPage", "/demo": "WebPage",
		"/contact": "ContactPage", "/privacy": "WebPage", "/terms": "WebPage"} {
		page := get(s, path).Body.String()
		ts, ok := types(t, page)
		if !ok || ts[want] == nil || ts["BreadcrumbList"] == nil {
			t.Errorf("%s: want %s and a breadcrumb, got %v", path, want, ts)
			continue
		}
		if ts[want]["url"] != "https://ghms.ng"+path {
			t.Errorf("%s: url %v", path, ts[want]["url"])
		}
		switch path {
		case "/questions":
			// Count the FAQ accordions, not the navigation menu. Allow HTML attributes
			// and whitespace to change without losing the schema/content parity check.
			shown := len(regexp.MustCompile(`<details\b[^>]*\sdata-faq-item(?:\s[^>]*)?>\s*<summary(?:\s[^>]*)?>`).FindAllString(page, -1))
			qs, _ := ts[want]["mainEntity"].([]any)
			if shown == 0 || len(qs) != shown {
				t.Errorf("questions: %d in the data, %d on the page", len(qs), shown)
			}
			for _, q := range qs {
				q := q.(map[string]any)
				name, ans := q["name"].(string), q["acceptedAnswer"].(map[string]any)["text"].(string)
				if !strings.Contains(page, htmlText(name)) || !strings.Contains(page, htmlText(ans)) {
					t.Errorf("question not shown as given: %q", name)
				}
			}
		case "/contact":
			if ts["Organization"] == nil {
				t.Error("contact page doesn't say who we are")
			}
		}
	}
	// Pages kept out of search engines get none.
	if _, ok := types(t, get(s, "/saved").Body.String()); ok {
		t.Error("the saved hotels page (noindex) has schema.org data")
	}
}

func htmlText(s string) string {
	return strings.NewReplacer("&", "&amp;", "'", "&#39;", `"`, "&#34;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// T107: www.ghms.ng sends people and search engines to ghms.ng, keeping
// the rest of the address; the main address and hotels' own are untouched.
func TestWWWGoesToTheMainAddress(t *testing.T) {
	s := landingServer(t, 1)
	req := func(method, host, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://"+host+path, nil)
		r.Host = host
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	if w := req("GET", "www.ghms.ng", "/find?q=ikeja"); w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != "https://ghms.ng/find?q=ikeja" {
		t.Fatalf("www: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := req("HEAD", "WWW.ghms.ng:443", "/"); w.Code != http.StatusMovedPermanently {
		t.Fatalf("www with a port: %d", w.Code)
	}
	if w := req("GET", "ghms.ng", "/find"); w.Code != 200 {
		t.Fatalf("main address: %d", w.Code)
	}
	if w := req("POST", "www.ghms.ng", "/contact"); w.Code == http.StatusMovedPermanently {
		t.Fatal("a form sent to www was redirected (its contents would be lost)")
	}
}
