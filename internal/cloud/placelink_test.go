package cloud

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// The link from the console to the hotel's phone and back (T144).
func TestPlaceLinkPage(t *testing.T) {
	s, boss := consoleServer(t)
	rev := admin(t, s, "rev@x.example", "reviewer")
	other := admin(t, s, "money@x.example", "finance")
	if code, _ := call(s, other, "POST", "/guide/hotels/2/place-link", nil); code != 403 {
		t.Fatal("finance has nothing to do with this:", code)
	}
	code, r := call(s, rev, "POST", "/guide/hotels/2/place-link", nil)
	link, _ := r["link"].(string)
	if code != 200 || !strings.HasPrefix(link, "https://ghms.ng/place/") || !strings.Contains(r["text"].(string), link) || !strings.HasPrefix(r["whatsapp"].(string), "https://wa.me/") {
		t.Fatal(code, r)
	}
	path := strings.TrimPrefix(link, "https://ghms.ng")
	w := get(s, path)
	b := w.Body.String()
	if w.Code != 200 || !strings.Contains(b, `id="gps"`) || !strings.Contains(b, "noindex") || !strings.Contains(b, `id="map"`) || strings.Contains(b, "no value") || strings.Contains(b, "tel:") {
		t.Fatal(w.Code, b)
	}
	if w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Header().Get("Permissions-Policy"), "geolocation=(self)") {
		t.Error(w.Header())
	}
	form := url.Values{"lat": {""}, "lng": {""}, "name": {"John <b>Okoro</b>"}, "role": {"Manager"}}
	if w := post(s, path, form); w.Code != 400 || !strings.Contains(w.Body.String(), "Put the pin on your hotel") || strings.Contains(w.Body.String(), "<b>Okoro") {
		t.Fatal("without a position:", w.Code)
	}
	q := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	q.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	q.Header.Set("Origin", "https://evil.example")
	evil := httptest.NewRecorder()
	s.ServeHTTP(evil, q)
	if evil.Code != http.StatusForbidden {
		t.Error("another site sent it:", evil.Code)
	}
	form.Set("lat", "6.6044")
	form.Set("lng", "3.3555")
	form.Set("how", "phone") // T144: the phone's own fix, said by the page, kept as evidence
	form.Set("acc", "11.4")
	if w := post(s, path, form); w.Code != 200 || !strings.Contains(w.Body.String(), "Thank you") {
		t.Fatal(w.Code, w.Body)
	}
	if w := get(s, path); w.Code != 404 || !strings.Contains(w.Body.String(), "no longer works") {
		t.Error("used up:", w.Code)
	}
	if w := get(s, "/place/0000"); w.Code != 404 {
		t.Error(w.Code)
	}
	_, list := call(s, boss, "GET", "/guide/locate/candidates?class=owner", nil)
	if list["total"] != float64(1) {
		t.Error(list)
	}
	if rows, _ := list["rows"].([]any); len(rows) != 1 || !strings.Contains(fmt.Sprint(rows[0].(map[string]any)["evidence"]), "within about 12 m") {
		t.Errorf("how the pin was placed is not in the evidence: %v", list["rows"])
	}
}
