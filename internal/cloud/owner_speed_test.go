package cloud

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// T129: the owner dashboard's scripts and styles are asked for by their
// fingerprint and kept for a year; the page itself answers 304 when
// nothing changed, and everything goes compressed.
func TestOwnerDashboardIsCached(t *testing.T) {
	s, _, _ := mediaServer(t)
	m := http.NewServeMux()
	m.HandleFunc("GET /owner/{$}", s.ownerPage)
	s.ownerScriptRoutes(m)
	get := func(path string, hdr ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		return w
	}
	page := get("/owner/")
	body := page.Body.String()
	if page.Code != 200 || page.Header().Get("Content-Security-Policy") == "" || page.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("page: %d %v", page.Code, page.Header())
	}
	refs := regexp.MustCompile(`(?:src|href)="((?:assets/)?[a-z_.]+\.(?:js|css))(\?v=[0-9a-f]{12})?"`).FindAllStringSubmatch(body, -1)
	if len(refs) < 8 {
		t.Fatalf("only %d scripts and styles found", len(refs))
	}
	for _, x := range refs {
		if x[2] == "" {
			t.Errorf("%s has no fingerprint", x[1])
		}
	}
	if strings.Contains(body, `<script src="owner`) {
		t.Error("the dashboard's scripts should be deferred, not hold up the page")
	}
	if again := get("/owner/", "If-None-Match", page.Header().Get("ETag")); again.Code != http.StatusNotModified {
		t.Fatalf("an unchanged page: %d", again.Code)
	}
	js := get("/owner/owner.js?v=x", "Accept-Encoding", "gzip")
	if js.Code != 200 || js.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" || js.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("owner.js: %d %v", js.Code, js.Header())
	}
}
