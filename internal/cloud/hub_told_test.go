package cloud

import (
	"testing"
	"time"
)

// A hotel says with each poll how far its own records go (T187).
func TestHubKnowsWhenOurCopyIsBehind(t *testing.T) {
	now := time.Now()
	h := newHub(30 * time.Second)
	h.now = func() time.Time { return now }
	want := func(what string, seq int64, behind bool) {
		t.Helper()
		if h.Behind(1, seq) != behind {
			t.Errorf("%s: at %d, behind=%v", what, seq, !behind)
		}
	}
	want("never heard from", 0, false) // a hotel without a PC of its own
	h.Told(1, "")
	h.Touch(1)
	want("a PC from before, which can't say", 5, false)
	h.Told(1, "12")
	h.Touch(1)
	want("we have less", 11, true)
	want("we have it all", 12, false)
	want("more came since its poll", 14, false)
	h.Told(1, "stuck")
	want("it can't send", 1<<40, true)
	h.Told(1, "nonsense")
	want("not a number", 1<<40, true)
	h.Told(1, "12")
	want("sending again", 12, false)
	now = now.Add(20 * time.Second)
	h.Touch(1)
	want("a short gap", 12, false)
	now = now.Add(2 * time.Hour)
	h.Touch(1) // back after two hours, before its first poll
	want("away for hours", 12, true)
	h.Told(1, "340")
	want("it sold rooms meanwhile", 12, true)
	want("they arrived", 340, false)
}
