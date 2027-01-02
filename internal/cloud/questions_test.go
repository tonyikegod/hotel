package cloud

import (
	"context"
	"crypto/sha256"
	"fmt"
	"html"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"hms/internal/guide"
	"hms/internal/guide/made"
	"hms/internal/store"
)

// The frozen question set (T210, made/questions.txt), asked of the real
// results page: the address is opened, a redirect is followed, and what the
// page shows is judged against the directory. Half of the questions are for
// finding faults; the other half is only ever counted.

type frozenQ struct {
	kind, ask string
	want      map[string]string
	holdout   bool
}

func parseQuestions(t testing.TB, text string) (out []frozenQ) {
	for _, line := range strings.Split(text, "\n") {
		if line == "" || line[0] == '#' {
			continue
		}
		x := strings.Split(line, "|")
		if len(x) != 3 {
			t.Fatalf("bad line %q", line)
		}
		q := frozenQ{kind: x[0], ask: x[1], want: map[string]string{}, holdout: sha256.Sum256([]byte(x[1]))[0]%2 == 1}
		for _, w := range strings.Split(x[2], ";") {
			k, v, _ := strings.Cut(w, "=")
			q.want[k] = v
		}
		out = append(out, q)
	}
	return out
}

// questionServer is the platform with 8,000 made-up hotels, on Wednesday
// 30 December 2026.
func questionServer(t testing.TB, n int) *Server {
	t.Setenv("HMS_DIRECTORY", "1")
	s, err := New(Config{DataDir: t.TempDir(), PublicURL: "https://ghms.ng", BaseDomain: "ghms.ng", Secret: strings.Repeat("x", 40),
		Now: func() time.Time { return time.Date(2026, 12, 30, 9, 0, 0, 0, lagos()) }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	places := []made.Place{}
	for _, p := range guide.Places {
		places = append(places, made.Place(p))
	}
	if err := made.Fill(s.guide.DB, 11, n, guide.Key, places); err != nil {
		t.Fatal(err)
	}
	if err := made.FillNamed(s.guide.DB, n, guide.Key); err != nil {
		t.Fatal(err)
	}
	if err := store.Count(context.Background(), s.guide.DB); err != nil {
		t.Fatal(err)
	}
	return s
}

var (
	cardAt  = regexp.MustCompile(`<li class="g-card[^>]*data-path="/directory/hotel/(\d+)/`)
	pageTag = regexp.MustCompile(`<[^>]+>`)
	telling = regexp.MustCompile(`Nothing for|No hotel|No hotels match|don’t know|didn’t understand|don’t say whether|No directory matches|We don’t have|Which (airport|university|hospital|market|stadium|mall)\?`)
)

// judge opens the page for a question and says what is wrong with it.
func judge(s *Server, q frozenQ) (wrong []string, took time.Duration, at string) {
	at = "/find?q=" + url.QueryEscape(q.ask)
	start := time.Now()
	w := get(s, at)
	for hop := 0; w.Code == 302 && hop < 3; hop++ {
		at = w.Header().Get("Location")
		w = get(s, at)
	}
	took = time.Since(start)
	if w.Code != 200 {
		return []string{fmt.Sprint("status ", w.Code)}, took, at
	}
	page := w.Body.String()
	if i := strings.Index(page, `<div id="results">`); i >= 0 {
		page = page[i:]
	}
	page, _, _ = strings.Cut(page, `<footer`)
	u, _ := url.Parse(at)
	asked := u.Query()
	text := html.UnescapeString(pageTag.ReplaceAllString(page, " "))
	bad := func(f string, a ...any) { wrong = append(wrong, fmt.Sprintf(f, a...)) }
	type row struct {
		name, state, city, address string
		has                        int
	}
	var shown []row
	for _, m := range cardAt.FindAllStringSubmatch(page, -1) {
		var x row
		s.guide.DB.QueryRow(`SELECT name,state,city,address,facilities FROM hotels WHERE id=?`, m[1]).Scan(&x.name, &x.state, &x.city, &x.address, &x.has)
		shown = append(shown, x)
	}
	for k, v := range q.want {
		switch k {
		case "at":
			state, town, _ := strings.Cut(v, "/")
			if len(shown) == 0 {
				bad("empty")
			}
			for _, x := range shown {
				if x.state != state || town != "" && !strings.Contains(guide.ExpandPlaces(x.city+" "+x.address), guide.ExpandPlaces(town)) {
					bad("place: %s, %s, %s", x.name, x.address, x.state)
					break
				}
			}
		case "not":
			for _, x := range shown {
				if x.state == v {
					bad("place: %s in %s", x.name, v)
					break
				}
			}
		case "has":
			bits, _ := guide.Wanted(strings.Split(v, ","))
			for _, x := range shown {
				if x.has&bits != bits {
					bad("lacks: %s", x.name)
					break
				}
			}
			if got, _ := guide.Wanted(asked["has"]); got != bits && len(shown) == 0 {
				bad("has not read")
			}
		case "in", "out", "adults", "children", "rooms", "min", "max":
			key := map[string]string{"in": "check_in", "out": "check_out"}[k]
			if key == "" {
				key = k
			}
			if got := asked.Get(key); got != v && !(k == "adults" && v == "1" && got == "") {
				bad("%s: %q, want %q", k, got, v)
			}
		case "nodate":
			if asked.Get("check_in") != "" {
				bad("made up a date: %s", asked.Get("check_in"))
			}
		case "first":
			if len(shown) == 0 || shown[0].name != v {
				bad("first: %+v", shown[:min(1, len(shown))])
			}
		case "no": // what somebody doesn't want isn't what to look for
			no, _ := guide.Wanted(strings.Split(v, ","))
			if got, _ := guide.Wanted(asked["has"]); got&no != 0 {
				bad("looks for what was not wanted: %s", asked.Get("has"))
			}
		case "ask":
			if !strings.Contains(page, `class="which"`) {
				bad("did not ask which place")
			}
		case "near":
			if !strings.Contains(text, "closest to you") {
				bad("did not offer my position")
			}
		case "tell":
			if !telling.MatchString(text) {
				bad("did not say it wasn't found")
			}
		default:
			bad("the set says %q", k)
		}
	}
	return wrong, took, at
}

// TestProbe asks what is in HMS_PROBE, one line each in the set's own form.
func TestProbe(t *testing.T) {
	raw, err := os.ReadFile(os.Getenv("HMS_PROBE"))
	if err != nil {
		t.Skip("set HMS_PROBE to a file")
	}
	s := questionServer(t, 8000)
	for _, q := range parseQuestions(t, string(raw)) {
		wrong, _, at := judge(s, q)
		t.Logf("%-5v %-50q %s [%s]", len(wrong) == 0, q.ask, strings.Join(wrong, "; "), at)
	}
}

// TestQuestions counts the whole set. HMS_QUESTIONS=1 prints the score by kind
// and what is wrong with the half that is for finding faults; 20000 does so
// with that many hotels.
func TestQuestions(t *testing.T) {
	size, _ := strconv.Atoi(os.Getenv("HMS_QUESTIONS")) // 1, or how many hotels
	s := questionServer(t, max(size, 8000))
	show := os.Getenv("HMS_QUESTIONS") != ""
	type score struct {
		n, right, hn, hright, place int
		took                        []time.Duration
	}
	kinds, all := map[string]*score{}, score{}
	get(s, "/find?q=warm+up")
	for _, q := range parseQuestions(t, made.Questions) {
		wrong, d, at := judge(s, q)
		k := kinds[q.kind]
		if k == nil {
			k = &score{}
			kinds[q.kind] = k
		}
		for _, x := range []*score{k, &all} {
			x.took = append(x.took, d)
			if strings.Contains(strings.Join(wrong, " "), "place: ") {
				x.place++
			}
			if q.holdout {
				x.hn++
			} else {
				x.n++
			}
			if len(wrong) == 0 && q.holdout {
				x.hright++
			} else if len(wrong) == 0 {
				x.right++
			}
		}
		if show && len(wrong) > 0 && !q.holdout {
			t.Logf("%-6s %-46q %s   [%s]", q.kind, q.ask, strings.Join(wrong, "; "), at)
		}
	}
	names := []string{}
	for k := range kinds {
		names = append(names, k)
	}
	sort.Strings(names)
	pc := func(a, b int) string {
		lo, hi := guide.Between(a, b)
		return fmt.Sprintf("%3d/%-3d %5.1f%% (%.1f to %.1f)", a, b, 100*float64(a)/float64(max(b, 1)), 100*lo, 100*hi)
	}
	line := func(name string, x *score) {
		sort.Slice(x.took, func(i, j int) bool { return x.took[i] < x.took[j] })
		at := func(part int) float64 { return float64(x.took[len(x.took)*part/100].Microseconds()) / 1000 }
		t.Logf("%-7s faults half %s   sealed half %s   wrong place %d   page p50 %.1f p95 %.1f p99 %.1f ms", name, pc(x.right, x.n), pc(x.hright, x.hn), x.place, at(50), at(95), at(99))
	}
	if show {
		for _, k := range names {
			line(k, kinds[k])
		}
	}
	line("all", &all)
	if all.n+all.hn != 390 || all.right+all.hright < 387 { // the frozen set; a change that loses more than three is looked at
		t.Errorf("%d of %d right", all.right+all.hright, all.n+all.hn)
	}
}

// TestLaterQuestions keeps the second and the third set right. Their first
// scores, before anything in them was put right, were 53 of 60 (T210) and 115
// of 124 (T233); the fourth set's was 53 of 67 (T243), the
// fifth's 78 of 89 and the sixth's 38 of 40 (T249).
func TestLaterQuestions(t *testing.T) {
	s := questionServer(t, 8000)
	for _, set := range []struct {
		name, text string
		n, least   int
	}{{"second", made.Fresh, 60, 59}, {"third", made.Third, 124, 123}, {"fourth", made.Fourth, 67, 67}, {"fifth", made.Fifth, 89, 88}, {"sixth", made.Sixth, 40, 40}} {
		right, n := 0, 0
		for _, q := range parseQuestions(t, set.text) {
			wrong, _, at := judge(s, q)
			if n++; len(wrong) == 0 {
				right++
			} else {
				t.Logf("%q %s [%s]", q.ask, strings.Join(wrong, "; "), at)
			}
		}
		if n != set.n || right < set.least {
			t.Errorf("the %s set: %d of %d right", set.name, right, n)
		}
	}
}
