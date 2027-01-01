package edge

import (
	"strconv"
	"strings"
	"sync"
	"time"

	"hms/internal/disk"
	"hms/internal/link"
)

// What this computer tells ghms.ng about its own health, with the poll it
// sends anyway (T241). The owner then hears of a stopped copy, a missing
// backup or a full disk while it can still be mended. Only the word goes,
// never a folder, a file name or an error's text.

const (
	copyLate   = 10 * time.Minute // changes waiting, and none getting through
	backupLate = 49 * time.Hour   // two nights missed
	diskLow    = 2 << 30
	diskEnough = 3 << 30 // well again above this, so it doesn't come and go
	lookEvery  = time.Minute
)

type troubles struct {
	mu      sync.Mutex
	started time.Time
	looked  time.Time // disk and backup: once a minute is enough
	backup  bool
	disk    bool

	pushed  int64     // how far the copy had got when it last moved
	waiting time.Time // since when nothing gets through
}

// facts is what the troubles are worked out from.
type facts struct {
	blocked        bool
	last, pushed   int64
	backups        bool // nightly backups are on
	backedUp       time.Time
	free           uint64
	freeKnown      bool
	checkDiskAgain bool
}

// find says what is wrong now, as the words for the poll.
func (t *troubles) find(now time.Time, f facts) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.started.IsZero() {
		t.started = now
	}
	if f.pushed >= f.last {
		t.waiting = time.Time{}
	} else if t.waiting.IsZero() || f.pushed != t.pushed {
		t.waiting = now
	}
	t.pushed = f.pushed
	if f.checkDiskAgain {
		last := f.backedUp
		if last.IsZero() {
			last = t.started // give a new computer its two nights
		}
		t.backup = f.backups && now.Sub(last) > backupLate
		if f.freeKnown {
			t.disk = f.free < diskLow || t.disk && f.free < diskEnough
		}
	}
	var out []string
	if f.blocked || !t.waiting.IsZero() && now.Sub(t.waiting) > copyLate {
		out = append(out, link.TroubleCopy)
	}
	if t.backup {
		out = append(out, link.TroubleBackup)
	}
	if t.disk {
		out = append(out, link.TroubleDisk)
	}
	return strings.Join(out, ",")
}

// due says whether to look at the disk and the backups again.
func (t *troubles) due(now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.looked.IsZero() && now.Sub(t.looked) < lookEvery {
		return false
	}
	t.looked = now
	return true
}

// pollPath is the question a poll asks: how far this hotel's records go, and
// what is wrong with the computer, if anything.
func (s *Server) pollPath(last string) string {
	now := time.Now()
	seq, err := strconv.ParseInt(last, 10, 64)
	s.mu.Lock()
	f := facts{blocked: err != nil, last: seq, pushed: s.pushedSeq}
	s.mu.Unlock()
	if f.checkDiskAgain = s.troubles.due(now); f.checkDiskAgain {
		st := s.backup.job.Status()
		f.backups, f.backedUp = st.Dir != "", st.LastOK
		f.free, f.freeKnown = disk.Free(s.cfg.DataDir)
	}
	path := link.PathPoll + "?" + link.PollSeq + "=" + last
	if said := s.troubles.find(now, f); said != "" {
		path += "&" + link.PollTrouble + "=" + said
	}
	return path
}
