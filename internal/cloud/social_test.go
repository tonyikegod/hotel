package cloud

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestSocialLinks(t *testing.T) {
	by := map[string]socialSite{}
	for _, n := range socialSites {
		by[n.Key] = n
	}
	if len(by) != 10 {
		t.Fatal(len(by), "networks")
	}
	for _, c := range [][3]string{
		{"facebook", "dannywhite", "https://www.facebook.com/dannywhite"},
		{"facebook", "https://m.facebook.com/dannywhite/?mibextid=abc", "https://m.facebook.com/dannywhite/"},
		{"facebook", "https://www.facebook.com/profile.php?id=1000123&sk=about", "https://www.facebook.com/profile.php?id=1000123"},
		{"instagram", " @danny.white ", "https://www.instagram.com/danny.white"},
		{"instagram", "instagram.com/danny?igsh=zz", "https://instagram.com/danny"},
		{"x", "http://twitter.com/danny", "https://twitter.com/danny"},
		{"tiktok", "@danny", "https://www.tiktok.com/@danny"},
		{"youtube", "https://www.youtube.com/channel/UC123", "https://www.youtube.com/channel/UC123"},
		{"linkedin", "danny-white", "https://www.linkedin.com/company/danny-white"},
		{"threads", "https://www.threads.net/@danny", "https://www.threads.net/@danny"},
		{"telegram", "t.me/danny", "https://t.me/danny"},
		{"pinterest", "", ""},
	} {
		if got, err := by[c[0]].link(c[1]); err != nil || got != c[2] {
			t.Errorf("%s %q: %q %v, want %q", c[0], c[1], got, err, c[2])
		}
	}
	for _, c := range [][2]string{
		{"facebook", "javascript:alert(1)"}, {"facebook", "https://facebook.com.evil.example/x"}, {"facebook", "https://evil.example/facebook.com"},
		{"facebook", "https://facebook.com@evil.example/x"}, {"facebook", "https://instagram.com/x"}, {"facebook", "facebook.com"}, {"facebook", "www.facebook.com"},
		{"facebook", "https://www.facebook.com/"}, {"facebook", "https://www.facebook.com/profile.php"}, {"facebook", "https://facebook.com:8443/x"},
		{"x", "//evil.example/x"}, {"x", "data:text/html,x"}, {"tiktok", "Danny White Hotels"}, {"telegram", `"><script>`},
	} {
		if got, err := by[c[0]].link(c[1]); err == nil {
			t.Errorf("%s took %q as %q", c[0], c[1], got)
		}
		if got := socialLinks(map[string]string{c[0]: c[1]}); len(got) != 0 {
			t.Errorf("a guest would see %v", got)
		}
	}
}

// A tag too many closes the dashboard early, and the menu on phones dies with
// it, though the page still opens (T239).
func TestOwnerPageTagsBalance(t *testing.T) {
	b, err := os.ReadFile("owner_web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	b = regexp.MustCompile(`(?s)<!--.*?-->`).ReplaceAll(b, nil)
	for _, tag := range []string{"template", "div", "details", "section", "form"} {
		opened := len(regexp.MustCompile("<"+tag+`[\s>]`).FindAll(b, -1))
		if closed := strings.Count(string(b), "</"+tag+">"); opened != closed {
			t.Errorf("<%s>: %d opened, %d closed", tag, opened, closed)
		}
	}
}
