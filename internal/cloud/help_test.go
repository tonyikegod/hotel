package cloud

import (
	"io/fs"
	"strings"
	"testing"
	"unicode/utf8"
)

// Every guide opens, is small, and shows a picture that exists at each step;
// every page's foot leads to all of them (T158).
func TestHelpGuides(t *testing.T) {
	s := landingServer(t, 1)
	index, home, sm := get(s, "/help").Body.String(), get(s, "/").Body.String(), get(s, "/sitemap-pages.xml").Body.String()
	if !strings.Contains(home, `href="/help"`) {
		t.Error("the home page doesn't lead to the help centre")
	}
	used := map[string]bool{}
	for _, g := range helpGuides(BillingSettings{TrialDays: 365}) {
		for name, page := range map[string]string{"help": index, "home": home} {
			if !strings.Contains(page, `href="`+g.URL()+`"`) {
				t.Errorf("the %s page doesn't lead to %s", name, g.URL())
			}
		}
		if !strings.Contains(sm, "https://ghms.ng"+g.URL()+"</loc>") {
			t.Errorf("%s isn't in the site map", g.URL())
		}
		w := get(s, g.URL())
		b := w.Body.String()
		if w.Code != 200 || strings.Count(b, `class="hb-shot"`) != len(g.Steps) || !strings.Contains(b, "<h1>"+g.Name+"</h1>") || !strings.Contains(b, "BreadcrumbList") {
			t.Errorf("%s: %d, or a step without its picture", g.URL(), w.Code)
		}
		if len(b) > 50<<10 {
			t.Errorf("%s is %d bytes", g.URL(), len(b))
		}
		if strings.Contains(b, "**") {
			t.Errorf("%s shows its marks", g.URL())
		}
		if d := get(s, g.DoURL); d.Code != 200 {
			t.Errorf("%s starts at %s, which answers %d", g.URL(), g.DoURL, d.Code)
		}
		for _, x := range g.Steps {
			if used[x.Shot] || shotSize(x.Shot)[0] != 780 || shotSize(x.Shot)[1] < 600 || x.Alt == "" {
				t.Errorf("%s: picture %q is missing, used twice or has no words", g.URL(), x.Shot)
			}
			used[x.Shot] = true
			if utf8.RuneCountInString(x.Text) > 330 {
				t.Errorf("%s: %q is too long", g.URL(), x.Title)
			}
		}
	}
	fs.WalkDir(platform, "platform_web/help", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !used[strings.TrimSuffix(d.Name(), ".webp")] {
			t.Errorf("no guide shows %s", p)
		}
		return nil
	})
	if get(s, "/help/nothing").Code != 404 {
		t.Error("an unknown guide should not be found")
	}
}
