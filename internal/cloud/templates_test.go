package cloud

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// Browsers now read pattern="…" attributes with the stricter "v" rules, where
// a bare "-" inside [...] (except first) is an error and the whole check is
// ignored. The sign-up form's web address check had exactly that bug.
func TestFormPatternsAreValidInBrowsers(t *testing.T) {
	files, _ := filepath.Glob("templates/*.html")
	more, _ := filepath.Glob("*_web/index.html")
	pattern := regexp.MustCompile(`pattern="([^"]*)"`)
	class := regexp.MustCompile(`\[([^\]]*)\]`)
	checked := 0
	for _, f := range append(files, more...) {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range pattern.FindAllStringSubmatch(string(b), -1) {
			checked++
			if _, err := regexp.Compile("^(?:" + m[1] + ")$"); err != nil {
				t.Errorf("%s: pattern %q doesn't compile: %v", f, m[1], err)
			}
			for _, c := range class.FindAllStringSubmatch(m[1], -1) {
				body := c[1]
				if len(body) > 1 && body[len(body)-1] == '-' && body[len(body)-2] != '\\' {
					t.Errorf("%s: pattern %q has an unescaped - at the end of [%s]; write \\-", f, m[1], body)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no pattern attributes found; the file paths are wrong")
	}
}
