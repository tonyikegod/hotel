package e2e

import (
	"strings"
	"testing"
)

func TestPlatform(t *testing.T) {
	ts, _ := startCloud(t)
	for path, part := range map[string]string{"/": "Use my location", "/for-hotels": "even when the internet is down", "/manifest.webmanifest": "standalone", "/sw.js": "offline.html", "/platform_web/app.css": "design tokens", "/fonts/outfit-latin-400-normal.woff2": "wOF2"} {
		res, body := send(t, "GET", ts.URL+path, "", "", "", nil)
		if res.StatusCode != 200 || !strings.Contains(body, part) || path == "/" && len(body) > 50000 {
			t.Errorf("%s %d %d", path, res.StatusCode, len(body))
		}
	}
}
