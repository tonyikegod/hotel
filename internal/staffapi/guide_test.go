package staffapi

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOfflineHandbook(t *testing.T) {
	a := New(Options{})
	for path, content := range map[string]string{"/help/": "Run your hotel", "/help/guide.css": "../theme.css", "/theme.css": "--brand:", "/staff-sw.js": "theme.css", "/help/kitchen.png": "PNG", "/help/today.png": "PNG", "/help/stock.png": "PNG"} {
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), content) {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}
