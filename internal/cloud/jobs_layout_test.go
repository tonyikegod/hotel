package cloud

import (
	"regexp"
	"strings"
	"testing"
)

// TestJobsPostFormIsNotSqueezed: the form for people looking for work sits
// in a 520px column, and its side margins were var(--pad), which grows with
// the window (half of what is wider than 1,280px). On a 2,560px screen that
// left the form about 80px wide (owner's screenshot, 28 Dec). Margins inside
// that column must not use --pad (T179).
func TestJobsPostFormIsNotSqueezed(t *testing.T) {
	b, err := platform.ReadFile("platform_web/app.css")
	if err != nil {
		t.Fatal(err)
	}
	rule := regexp.MustCompile(`\.jx-split \.jx-formcard\{margin:([^;]*);`).FindStringSubmatch(string(b))
	if rule == nil {
		t.Fatal("no margin rule for the jobs form")
	}
	if regexp.MustCompile(`^\S+ var\(--pad\)`).MatchString(rule[1]) || rule[1] == "40px var(--pad)" {
		t.Errorf("the form's margins grow with the window: %s", rule[1])
	}
}

// TestJobsPostPhoneSheet (T183): on phones the form is a sheet with big
// fields. Its rules must come after the tablet ones, or they lose to them
// (the first try did).
func TestJobsPostPhoneSheet(t *testing.T) {
	b, _ := platform.ReadFile("platform_web/app.css")
	css := string(b)
	tablet, phone := strings.Index(css, ".jx-split .jx-formcard{margin:-20px"), strings.Index(css, "T183: phones")
	if tablet < 0 || phone < tablet {
		t.Errorf("phone rules at %d, tablet rules at %d", phone, tablet)
	}
}
