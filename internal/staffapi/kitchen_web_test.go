package staffapi

import (
	"strings"
	"testing"
)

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
