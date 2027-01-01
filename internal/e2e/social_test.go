package e2e

import (
	"strings"
	"testing"
)

// The owner fills in the hotel's social pages; guests see them on the hotel's
// page, and nobody else's page changes (T239).
func TestSocialLinksOnTheHotelPage(t *testing.T) {
	ts, _, _ := startCloudAt(t, t.TempDir(), "")
	signup(t, ts.URL, "palmview", "cloud")
	signup(t, ts.URL, "otherinn", "edge") // a hotel PC that never connected can set them too
	owner, other := ownerLogin(t, ts.URL, "palmview"), ownerLogin(t, ts.URL, "otherinn")
	page := func(slug string) string { _, b := send(t, "GET", ts.URL+"/h/"+slug+"/", "", "", "", nil); return b }
	if strings.Contains(page("palmview"), "Follow us") {
		t.Error("a hotel with no links shows the heading")
	}
	if status, _ := send(t, "GET", ts.URL+"/owner/api/social", "", "", "", nil); status.StatusCode != 401 {
		t.Error("without a login:", status.StatusCode)
	}
	v := owner.must("POST", "/owner/api/social", map[string]any{"links": map[string]string{"facebook": "palmviewng", "instagram": "https://instagram.com/palmview?igsh=1", "myspace": "x"}})
	if n := v["networks"].([]any); len(n) != 10 || n[0].(map[string]any)["link"] != "https://www.facebook.com/palmviewng" {
		t.Fatal(v)
	}
	b := page("palmview")
	for _, want := range []string{"Follow us", `<a href="https://www.facebook.com/palmviewng" rel="noopener"><svg class="ic"`, `<a href="https://instagram.com/palmview" rel="noopener"><svg class="ic"`, "<span>Instagram</span>", `"sameAs":["https://www.facebook.com/palmviewng","https://instagram.com/palmview"]`} {
		if !strings.Contains(b, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
	for _, never := range []string{"TikTok", "YouTube", "Snapchat"} { // not added: not shown
		if strings.Contains(b, never) {
			t.Error("the page shows", never)
		}
	}
	// One wrong link is refused, and nothing changes.
	if status, r := owner.call("POST", "/owner/api/social", map[string]any{"links": map[string]string{"facebook": "https://evil.example/x"}}); status != 400 || !strings.Contains(r["error"].(string), "Facebook") {
		t.Error(status, r)
	}
	// Saving the page's words keeps the links.
	owner.must("POST", "/owner/api/page", map[string]any{"description": "By the lagoon."})
	if b := page("palmview"); !strings.Contains(b, "palmviewng") || !strings.Contains(b, "By the lagoon.") {
		t.Error("saving the page lost the links")
	}
	if strings.Contains(page("otherinn"), "Follow us") {
		t.Error("another hotel shows them")
	}
	all := map[string]string{}
	for _, n := range v["networks"].([]any) {
		all[n.(map[string]any)["key"].(string)] = "otherinn"
	}
	other.must("POST", "/owner/api/social", map[string]any{"links": all})
	if n := strings.Count(page("otherinn"), `rel="noopener">`); n < 10 {
		t.Error("ten links, saw", n)
	}
	owner.must("POST", "/owner/api/social", map[string]any{"links": map[string]string{}})
	if strings.Contains(page("palmview"), "Follow us") {
		t.Error("links that were taken off still show")
	}
}
