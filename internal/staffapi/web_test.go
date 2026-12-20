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

// T101: the kitchen and the bar show a dish's state in plain words
// ("Cooking", not "preparing"), and a dish button pressed again while its
// first press is on the way sends nothing (a repeated Recall was refused
// and showed "This dish has changed" twice).
func TestKitchenWordsAndOnePressOneChange(t *testing.T) {
	page, _ := webFS.ReadFile("web/index.html")
	app, _ := webFS.ReadFile("web/app.js")
	for _, raw := range []string{`x-text="l.kitchen_status"`, `(l.kitchen_status==='none'?'':l.kitchen_status)`, `Nothing here yet.`} {
		if strings.Contains(string(page), raw) {
			t.Errorf("index.html still shows a raw kitchen state or a bare empty message: %s", raw)
		}
	}
	for _, want := range []string{"dishWord(s)", "if (!to || this.kPending[l.id]) return;", "delete this.kPending[l.id]"} {
		if !strings.Contains(string(app), want) {
			t.Errorf("app.js lacks %q", want)
		}
	}
	if n := strings.Count(string(page), `:disabled="!!(busy || kPending[l.id])"`); n != 4 {
		t.Errorf("%d of 4 dish buttons are locked while their press is on the way", n)
	}
}
