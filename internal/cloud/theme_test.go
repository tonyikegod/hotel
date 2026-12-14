package cloud

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSharedTheme(t *testing.T) {
	s, err := New(Config{DataDir: t.TempDir(), Secret: strings.Repeat("x", 40), BaseDomain: "example.test"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var css string
	for _, path := range []string{"example.test/theme.css", "hotel.example.test/theme.css", "example.test/owner/assets/theme.css", "example.test/admin/assets/theme.css", "hotel.example.test/fonts/outfit-latin-400-normal.woff2"} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("GET", "http://"+path, nil))
		if w.Code != 200 {
			t.Errorf("%s: %d", path, w.Code)
			continue
		}
		body := w.Body.String()
		if strings.HasSuffix(path, "woff2") {
			if !strings.HasPrefix(body, "wOF2") {
				t.Errorf("%s: expected font", path)
			}
			continue
		}
		if css == "" {
			css = body
		}
		if body != css || !strings.Contains(body, "--brand:") {
			t.Errorf("%s: expected shared palette", path)
		}
	}
}
