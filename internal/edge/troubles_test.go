package edge

import (
	"testing"
	"time"
)

func TestWhatTheComputerSaysIsWrong(t *testing.T) {
	start := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	well := facts{last: 10, pushed: 10, backups: true, backedUp: start, free: 50 << 30, freeKnown: true, checkDiskAgain: true}
	with := func(f func(*facts)) facts { x := well; f(&x); return x }
	type step struct {
		after time.Duration
		f     facts
		want  string
	}
	for name, steps := range map[string][]step{
		"all well":     {{0, well, ""}, {48 * time.Hour, well, ""}},
		"copy refused": {{0, with(func(f *facts) { f.blocked = true }), "copy"}, {time.Minute, well, ""}},
		"nothing gets through": {{0, with(func(f *facts) { f.last = 20 }), ""}, {9 * time.Minute, with(func(f *facts) { f.last = 20 }), ""},
			{11 * time.Minute, with(func(f *facts) { f.last = 30 }), "copy"}, {12 * time.Minute, with(func(f *facts) { f.last, f.pushed = 30, 30 }), ""}},
		"a long queue that moves": {{0, with(func(f *facts) { f.last = 9000 }), ""}, {9 * time.Minute, with(func(f *facts) { f.last, f.pushed = 9000, 500 }), ""},
			{18 * time.Minute, with(func(f *facts) { f.last, f.pushed = 9000, 1000 }), ""}},
		"no backup":              {{50 * time.Hour, well, "backup"}, {51 * time.Hour, with(func(f *facts) { f.backedUp = start.Add(50 * time.Hour) }), ""}},
		"backups switched off":   {{500 * time.Hour, with(func(f *facts) { f.backups = false }), ""}},
		"a new computer":         {{0, with(func(f *facts) { f.backedUp = time.Time{} }), ""}, {50 * time.Hour, with(func(f *facts) { f.backedUp = time.Time{} }), "backup"}},
		"disk":                   {{0, with(func(f *facts) { f.free = 1 << 30 }), "disk"}, {time.Minute, with(func(f *facts) { f.free = 5 << 29 }), "disk"}, {2 * time.Minute, well, ""}},
		"disk can't be read":     {{0, with(func(f *facts) { f.free, f.freeKnown = 0, false }), ""}},
		"everything":             {{50 * time.Hour, with(func(f *facts) { f.blocked, f.free = true, 1 }), "copy,backup,disk"}},
		"kept between two looks": {{0, with(func(f *facts) { f.free = 1 }), "disk"}, {20 * time.Second, facts{last: 10, pushed: 10}, "disk"}},
	} {
		var tr troubles
		for i, s := range steps {
			if got := tr.find(start.Add(s.after), s.f); got != s.want {
				t.Errorf("%s, step %d: %q, want %q", name, i+1, got, s.want)
			}
		}
	}
	var tr troubles
	if !tr.due(start) || tr.due(start.Add(20*time.Second)) || !tr.due(start.Add(61*time.Second)) {
		t.Error("the disk and the backups are looked at once a minute")
	}
}
