package cloud

import (
	"html"
	"io/fs"
	"strings"
	"testing"
)

// T161: every landmark photo is there, light enough for a slow phone, and
// credited as its licence asks; no photo is on the site without a credit.
func TestLandmarkPhotosAreCredited(t *testing.T) {
	s := landingServer(t, 3)
	terms, home := html.UnescapeString(get(s, "/terms").Body.String()), get(s, "/").Body.String()
	known := map[string]bool{}
	for _, l := range landmarks {
		file := "platform_web/images/land-" + l.Pic + ".webp"
		known[file] = true
		if _, ok := scenes[l.State]; !ok {
			t.Errorf("%s is not a state we know", l.State)
		}
		if w := get(s, scene(l.State, "")); w.Code != 200 || w.Header().Get("Content-Type") != "image/webp" || w.Body.Len() > 62000 {
			t.Errorf("%s: %d, %s, %d bytes", file, w.Code, w.Header().Get("Content-Type"), w.Body.Len())
		}
		for _, want := range []string{l.Name, "by " + l.By, l.Source(), l.LicenceURL(), l.LicenceName()} {
			if !strings.Contains(terms, want) {
				t.Errorf("the credits for %s lack %q", l.State, want)
			}
		}
	}
	files, _ := fs.Glob(platform, "platform_web/images/land-*")
	for _, f := range files {
		if !known[f] {
			t.Errorf("%s is on the site without a credit", f)
		}
	}
	if !strings.Contains(home, "images/land-lagos.webp") || !strings.Contains(home, `alt="Lekki-Ikoyi Link Bridge, Lagos"`) || !strings.Contains(home, `href="/terms#photos"`) || strings.Contains(home, "images/place-") {
		t.Error("the home page should show landmark photos and link to their credits")
	}
}

// Four different pictures, photos first, biggest first.
func TestTilesShowDifferentLandmarks(t *testing.T) {
	got := ""
	for _, p := range tiles([]town{{Name: "Uyo", State: "Akwa Ibom", N: 90}, {Name: "Ikeja", State: "Lagos", N: 80}, {Name: "Lekki", State: "Lagos", N: 70}, {Name: "Ibadan", State: "Oyo", N: 60}, {Name: "Wuse", State: "FCT", N: 50}, {Name: "Port Harcourt", State: "Rivers", N: 40}}, 4) {
		got += p.Name + " "
	}
	if got != "Ikeja Ibadan Wuse Port Harcourt " {
		t.Error(got)
	}
	// With too few photos the tiles are still filled.
	if few := tiles([]town{{Name: "Uyo", State: "Akwa Ibom", N: 9}, {Name: "Ikeja", State: "Lagos", N: 8}, {Name: "Lekki", State: "Lagos", N: 7}}, 4); len(few) != 3 || few[0].Name != "Uyo" {
		t.Error(few)
	}
}
