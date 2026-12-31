package e2e

import (
	"net/http"
	"strings"
	"testing"
)

// An owner answers guests' questions, for a hotel with or without its own PC;
// guests see it at once, another hotel can't touch it, and an old screen is
// told to look again (T194).
func TestOwnerAnswersGuestsQuestions(t *testing.T) {
	ts, _ := startCloudWith(t, t.TempDir(), nil)
	owner, _, _ := cloudHotel(t, ts, "palmcourt")
	signup(t, ts.URL, "lagoon", "edge")
	pc := ownerLogin(t, ts.URL, "lagoon") // its PC has never been on: the answers don't need it
	for _, x := range []struct {
		c    *client
		slug string
	}{{owner, "palmcourt"}, {pc, "lagoon"}} {
		x.c.must("POST", "/owner/api/facts", map[string]any{"code": "power", "answer": "yes", "note": "Solar and a generator"})
		if p := getPage(t, ts.URL+"/h/"+x.slug+"/questions"); !strings.Contains(p, "Solar and a generator") {
			t.Error(x.slug, "guests don't see the answer")
		}
	}
	if c, _ := owner.call("POST", "/owner/api/facts", map[string]any{"code": "power", "answer": "no", "rev": 7}); c != http.StatusConflict {
		t.Error("an old screen", c)
	}
	owner.must("POST", "/owner/api/facts", map[string]any{"code": "power", "answer": "", "rev": 1})
	if p := getPage(t, ts.URL+"/h/palmcourt/questions"); strings.Contains(p, "Solar") || !strings.Contains(getPage(t, ts.URL+"/h/lagoon/questions"), "Solar") {
		t.Error("taking an answer back, at one hotel only")
	}
	pc.must("POST", "/owner/api/facts", map[string]any{"still": true})
	owner.must("POST", "/owner/api/questions", map[string]any{"question": "Is there a garden?", "answer": "Yes, behind the hotel."})
	if c, _ := pc.call("POST", "/owner/api/questions", map[string]any{"id": 1, "delete": true}); c != 400 {
		t.Error("another hotel deleted it", c)
	}
	if !strings.Contains(getPage(t, ts.URL+"/h/palmcourt/questions"), "behind the hotel") {
		t.Error("the hotel's own question")
	}
	res, err := http.Post(ts.URL+"/owner/api/facts", "application/json", strings.NewReader(`{"code":"lift","answer":"yes"}`))
	if err != nil || res.StatusCode != http.StatusUnauthorized {
		t.Error("without signing in", res.StatusCode)
	}
}
