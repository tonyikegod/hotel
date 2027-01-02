package cloud

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hms/internal/update"
)

func TestPublicDownloadsUnavailable(t *testing.T) {
	s := landingServer(t, 0)
	home := get(s, "/")
	if home.Code != http.StatusOK || strings.Count(home.Body.String(), `href="/downloads"`) < 3 {
		t.Fatal("Downloads must be discoverable in the desktop navigation, mobile menu and footer")
	}
	w := get(s, "/downloads")
	b := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(b, "<h1>Downloads</h1>") ||
		!strings.Contains(b, "installer is not available yet") ||
		strings.Contains(b, `href="/download/windows"`) {
		t.Fatalf("unavailable downloads page: %d", w.Code)
	}
	if w := get(s, "/download/windows"); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("unavailable executable: %d", w.Code)
	}
}

func TestPublicDownloadsVerifiedRelease(t *testing.T) {
	src, sign, start := releaseTest(t)
	s := start(t.TempDir())
	program := bytes.Repeat([]byte("test setup"), 120000)
	src.body.Store(sign(update.Setup, 7, program))
	lookForSetup(t, s)
	request := func(method, path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, "https://ghms.test"+path, nil))
		return w
	}
	w := request(http.MethodGet, "/downloads")
	b := w.Body.String()
	for _, want := range []string{`href="/download/windows" download="GHMS-Setup.exe"`, "Build 7", "1.1 MB", "/help/hotel-computer", "/owner/"} {
		if w.Code != http.StatusOK || !strings.Contains(b, want) {
			t.Errorf("downloads page: %d, missing %q", w.Code, want)
		}
	}
	w = request(http.MethodGet, "/download/windows")
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), program) ||
		w.Header().Get("Content-Disposition") != `attachment; filename="GHMS-Setup.exe"` {
		t.Fatalf("verified installer: %d, %d bytes", w.Code, w.Body.Len())
	}
}
