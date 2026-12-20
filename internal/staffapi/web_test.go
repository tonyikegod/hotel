package staffapi

import (
	"regexp"
	"strings"
	"testing"
)

// The Setup screen's tabs must all sit side by side. A stray </div> once
// closed the Bar & restaurant menu tab early, so its new cards showed on
// every tab and the tabs after it fell out of the Setup screen.
func TestSetupTabsAreSiblings(t *testing.T) {
	page, err := webFS.ReadFile("web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	opens, closes := regexp.MustCompile(`<div\b`), regexp.MustCompile(`</div>`)
	tab := regexp.MustCompile(`<div x-show="tab===`)
	depth, want, tabs := 0, -1, 0
	for i, line := range strings.Split(string(page), "\n") {
		if tab.MatchString(line) {
			tabs++
			if want == -1 {
				want = depth
			} else if depth != want {
				t.Errorf("line %d: Setup tab at depth %d, the first one is at %d: %.80s", i+1, depth, want, strings.TrimSpace(line))
			}
		}
		depth += len(opens.FindAllString(line, -1)) - len(closes.FindAllString(line, -1))
	}
	if depth != 0 {
		t.Errorf("index.html opens %d more <div> than it closes", depth)
	}
	if tabs < 8 {
		t.Fatalf("found only %d Setup tabs", tabs)
	}
}

// Times reach the app as UTC like 2026-12-13T13:57:14Z. Staff must see them
// as local times ("13 Dec, 14:57"), so the page always formats them.
func TestParkingShowsLocalTimes(t *testing.T) {
	page, err := webFS.ReadFile("web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"'In '+v.in", "'Out '+v.out"} {
		if strings.Contains(string(page), raw) {
			t.Errorf("parking shows a raw timestamp: %s", raw)
		}
	}
	for _, want := range []string{"fmtTime(v.in)", "fmtTime(v.out)"} {
		if !strings.Contains(string(page), want) {
			t.Errorf("parking should use %s", want)
		}
	}
}

// Alpine.js 3 calls a component's init() by itself. Calling it again with
// x-init="init()" started the app twice: two hashchange listeners, so every
// screen asked the hotel computer for its data twice, and two status
// timers (T97, recovering #69). Measured: 14 requests for three screens
// before, 7 after.
func TestStaffAppStartsOnce(t *testing.T) {
	page, err := webFS.ReadFile("web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(page), `x-init="init()"`) {
		t.Fatal(`index.html calls init() through x-init as well; Alpine already calls it once`)
	}
	app, _ := webFS.ReadFile("web/app.js")
	if !strings.Contains(string(app), "async init()") {
		t.Fatal("app() has no init(): check how the app starts")
	}
}
