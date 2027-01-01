package staffapi

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func asset(t *testing.T, url string, head map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("GET", url, nil)
	for k, v := range head {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	Assets().ServeHTTP(w, r)
	return w
}

// A new page must never run last week's scripts, and a phone on slow hotel
// Wi-Fi should download each file once, compressed.
func TestAppFilesAreVersionedAndSmall(t *testing.T) {
	page := asset(t, "/", nil)
	if cc := page.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("the page: Cache-Control %q", cc)
	}
	refs := regexp.MustCompile(`(?:src|href)="([a-z0-9_.]+\.(?:js|css))(\?v=[0-9a-f]{12})?"`).FindAllStringSubmatch(page.Body.String(), -1)
	if len(refs) < 10 {
		t.Fatalf("found %d scripts and styles", len(refs))
	}
	sw := asset(t, "/staff-sw.js", nil).Body.String()
	total := 0
	gz := map[string]string{"Accept-Encoding": "gzip"}
	for _, u := range append([]string{"", "icons.svg"}, func() (out []string) {
		for _, m := range refs {
			if m[2] == "" {
				t.Errorf("%s has no version", m[1])
			}
			if !strings.Contains(sw, "'"+m[1]+m[2]+"'") {
				t.Errorf("the offline copy is missing %s", m[1]+m[2])
			}
			out = append(out, m[1]+m[2])
		}
		return
	}()...) {
		w := asset(t, "/"+u, gz)
		if w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" || w.Header().Get("Vary") == "" {
			t.Errorf("%q: %d, encoding %q", u, w.Code, w.Header().Get("Content-Encoding"))
			continue
		}
		total += w.Body.Len()
		z, err := gzip.NewReader(w.Body)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(z)
		if plain := asset(t, "/"+u, nil).Body.String(); plain != string(b) {
			t.Errorf("%q: the compressed copy differs", u)
		}
		if strings.Contains(u, "?v=") && !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("%q is not kept by the browser: %q", u, w.Header().Get("Cache-Control"))
		}
		if again := asset(t, "/"+u, map[string]string{"Accept-Encoding": "gzip", "If-None-Match": w.Header().Get("ETag")}); again.Code != http.StatusNotModified || again.Body.Len() != 0 {
			t.Errorf("%q asked again: %d with %d bytes", u, again.Code, again.Body.Len())
		}
	}
	if total > 150<<10 {
		t.Errorf("the first visit downloads %d KB of code, the limit is 150", total>>10)
	}
	t.Logf("first visit: %d KB of code, compressed", total>>10)
	// Accounts brings these when it is opened: they must be there, also offline.
	for _, name := range []string{"accounts.js", "accounts.css", "accounts.html", "power2.js", "power.css", "power.html"} {
		if v := refs[0][2]; !strings.Contains(sw, "'"+name+v+"'") || asset(t, "/"+name+v, nil).Code != 200 {
			t.Errorf("%s is missing", name)
		}
	}
	if strings.Contains(sw, "BUILD") {
		t.Error("the offline copy has no version")
	}
	if w := asset(t, "/../staffapi.go", nil); w.Code != 404 {
		t.Errorf("a file outside the app: %d", w.Code)
	}
}

// Every list that can grow has pages: a loop over paged(…) and its pager.
func TestListsHavePagers(t *testing.T) {
	b, err := webFS.ReadFile("web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	more, err := webFS.ReadFile("web/accounts.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(b) + string(more)
	loops := regexp.MustCompile(`in paged\(('\w+'(?: \+ [\w.\[\]]+)?), ([^"]+)\)"`).FindAllStringSubmatch(html, -1)
	if len(loops) < 50 {
		t.Fatalf("only %d lists with pages", len(loops))
	}
	for _, m := range loops {
		if !strings.Contains(html, "["+m[1]+", "+m[2]+"]") {
			t.Errorf("list %s (%s) has no pager with the same list and size", m[1], m[2])
		}
	}
}

// Dark mode keeps its own colours. The premium look (T128) set the light ones
// again further down the sheet, where they won over the dark ones: dark ink on
// dark cards. Any colour a :root block sets must be set for dark after it.
func TestDarkModeComesLast(t *testing.T) {
	b, err := webFS.ReadFile("web/app.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	last := func(block, name string) int {
		at := -1
		for _, m := range regexp.MustCompile(`(?s)(?:^|\n)`+block+`\{(.*?)\n?\}`).FindAllStringSubmatchIndex(css, -1) {
			if regexp.MustCompile(`(?:^|[;\s])` + name + `:`).MatchString(css[m[2]:m[3]]) {
				at = m[0]
			}
		}
		return at
	}
	for _, name := range []string{"--bg", "--surface", "--surface-2", "--line", "--line-2", "--text", "--text-2", "--shadow", "--night", "--brass"} {
		if light, dark := last(`:root`, name), last(`\[data-theme=dark\]`, name); dark < light {
			t.Errorf("%s: the light colour comes after the dark one, so dark mode loses it", name)
		}
	}
}

func TestScriptsAreSentWithoutNotes(t *testing.T) {
	for in, want := range map[string]string{
		"// why\na(); // kept\n  // more\nb('// not a note');\n": "a(); // kept\nb('// not a note');\n",
		"x = `one\n// two\n`;\n":                                 "x = `one\n// two\n`;\n",
	} {
		if got := string(withoutNotes("a.js", []byte(in))); got != want {
			t.Errorf("%q became %q", in, got)
		}
	}
	if w := asset(t, "/desk.js", nil); w.Code != 200 || strings.Contains(w.Body.String(), "\n// The desk") || !strings.Contains(w.Body.String(), "function deskPage()") {
		t.Error("desk.js", w.Code)
	}
}

// Leaving out our notes and the indentation changes nothing a person sees.
func TestPagesKeepTheirWords(t *testing.T) {
	got := string(withoutIndent([]byte("<p>one\n    <!-- a note\n over lines -->\n\t two</p>\n\n  <pre>a  b</pre>\n")))
	if got != "<p>one\ntwo</p>\n<pre>a  b</pre>\n" {
		t.Errorf("%q", got)
	}
	for _, whole := range []string{"<pre>a\n   b</pre>\n  <p>", "<textarea>\n  x</textarea>"} {
		if got := string(withoutIndent([]byte(whole))); got != whole {
			t.Errorf("%q became %q", whole, got)
		}
	}
	plain, page := webFS, webFiles()["index.html"]
	b, _ := plain.ReadFile("web/index.html")
	words := func(b []byte) string { return strings.Join(strings.Fields(string(htmlNote.ReplaceAll(b, nil))), " ") }
	if got := regexp.MustCompile(`\?v=[0-9a-f]{12}`).ReplaceAll(page.body, nil); words(got) != words(b) || len(got) == len(b) {
		t.Errorf("the page lost some of its words, or kept its notes: %d and %d", len(got), len(b))
	}
}
