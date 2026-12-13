package backup

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Job runs the nightly backup for one server (the VPS or a hotel PC) from a
// single goroutine, however many databases there are (rule 13), and lets
// staff run one by hand.
type Job struct {
	// Dir is where nightly backups go; each night is Dir/YYYY-MM-DD/.
	Dir string
	// Sources lists the databases to copy. It is called at every run, so a
	// hotel that signed up today is included tonight.
	Sources func() ([]Source, error)
	// Daily and Weekly copies to keep (default 7 and 4).
	Daily, Weekly int
	// At is the time after local midnight to run (default 03:00).
	At time.Duration
	// Loc is the local time zone (default Africa/Lagos).
	Loc *time.Location
	// CatchUp is how long after start to run a backup that was missed
	// because the machine was off at night (default 2 minutes).
	CatchUp time.Duration
	// Now is the clock (tests replace it).
	Now func() time.Time
	Log *slog.Logger
	// MediaDir, if set, is a folder of booking-page photos copied into
	// Dir/media at each nightly backup, new files only (see SyncMedia).
	MediaDir string
	// MediaKeep is how many days deleted photos stay in Dir/media-trash
	// (default 30).
	MediaKeep int
	// After runs after each successful nightly backup, for example to
	// upload it off the machine. Its error is reported but does not undo
	// the local backup.
	After func(ctx context.Context, r Result) error

	once sync.Once
	run  sync.Mutex // one backup at a time: nightly and "Back up now" never overlap

	mu   sync.Mutex
	last Status
}

// Status is shown to staff in Setup.
type Status struct {
	Dir       string    `json:"dir"`
	LastOK    time.Time `json:"last_ok,omitzero"`
	LastDir   string    `json:"last_dir,omitempty"`
	LastBytes int64     `json:"last_bytes,omitempty"`
	LastError string    `json:"last_error,omitempty"`
	ErrorAt   time.Time `json:"error_at,omitzero"`
	Next      time.Time `json:"next,omitzero"`
	// UploadError is set when the off-site copy of the last backup failed.
	UploadError string `json:"upload_error,omitempty"`
	// MediaError is set when some photos could not be copied last night.
	MediaError string `json:"media_error,omitempty"`
	Nightly    bool   `json:"nightly"`
}

// defaults fills in unset fields once, however many goroutines use the job.
func (j *Job) defaults() { j.once.Do(j.setDefaults) }

func (j *Job) setDefaults() {
	if j.Daily == 0 {
		j.Daily = 7
	}
	if j.Weekly == 0 {
		j.Weekly = 4
	}
	if j.At == 0 {
		j.At = 3 * time.Hour
	}
	if j.Loc == nil {
		if loc, err := time.LoadLocation("Africa/Lagos"); err == nil {
			j.Loc = loc
		} else {
			j.Loc = time.FixedZone("WAT", 3600)
		}
	}
	if j.CatchUp == 0 {
		j.CatchUp = 2 * time.Minute
	}
	if j.Now == nil {
		j.Now = time.Now
	}
	if j.Log == nil {
		j.Log = slog.Default()
	}
}

// Status returns the latest backup state.
func (j *Job) Status() Status {
	j.mu.Lock()
	defer j.mu.Unlock()
	st := j.last
	st.Dir = j.Dir
	if st.LastOK.IsZero() {
		// After a restart, report the newest backup already on disk.
		if days, _ := Days(j.Dir); len(days) > 0 {
			st.LastDir = filepath.Join(j.Dir, days[0])
			if fi, err := os.Stat(st.LastDir); err == nil {
				st.LastOK = fi.ModTime().UTC()
			}
		}
	}
	return st
}

// Nightly makes tonight's backup into Dir and prunes old ones. Old backups
// are only deleted after a backup that fully succeeded, so a failing disk
// never eats the history.
func (j *Job) Nightly(ctx context.Context) (Result, error) {
	j.defaults()
	return j.write(ctx, j.Dir, true)
}

// Into makes a backup now into dir (for example a USB drive), without
// deleting anything there.
func (j *Job) Into(ctx context.Context, dir string) (Result, error) {
	j.defaults()
	return j.write(ctx, dir, false)
}

func (j *Job) write(ctx context.Context, dir string, prune bool) (Result, error) {
	j.run.Lock()
	defer j.run.Unlock()
	srcs, err := j.Sources()
	if err != nil {
		j.fail(err)
		return Result{}, err
	}
	day := j.Now().In(j.Loc).Format(DayLayout)
	res, err := Write(ctx, dir, day, srcs)
	if err != nil {
		j.fail(err)
		if res.Dir != "" {
			j.Log.Error("backup finished with errors", "dir", res.Dir, "err", err)
		}
		return res, err
	}
	if prune {
		removed, perr := Prune(dir, j.Daily, j.Weekly)
		if perr != nil {
			j.Log.Error("pruning old backups", "err", perr)
		} else if len(removed) > 0 {
			j.Log.Info("removed old backups", "days", removed)
		}
	}
	mediaErr := ""
	if prune && j.MediaDir != "" {
		m, merr := SyncMedia(ctx, j.MediaDir, dir, day, j.MediaKeep)
		res.Media = &m
		if merr != nil {
			mediaErr = merr.Error()
			j.Log.Error("photo backup", "err", merr)
		} else if m.Copied > 0 || m.Trashed > 0 {
			j.Log.Info("photos backed up", "new", m.Copied, "bytes", m.Bytes, "deleted", m.Trashed, "kept", m.Files)
		}
	}
	j.mu.Lock()
	if prune && j.MediaDir != "" {
		j.last.MediaError = mediaErr
	}
	j.last.LastOK, j.last.LastDir, j.last.LastBytes = res.At, res.Dir, res.Bytes
	j.last.LastError, j.last.ErrorAt = "", time.Time{}
	j.mu.Unlock()
	if prune && j.After != nil {
		uerr := j.After(ctx, res)
		j.mu.Lock()
		j.last.UploadError = ""
		if uerr != nil {
			j.last.UploadError = uerr.Error()
		}
		j.mu.Unlock()
		if uerr != nil {
			j.Log.Error("off-site backup copy", "err", uerr)
		}
	}
	j.Log.Info("backup done", "dir", res.Dir, "files", res.Files, "bytes", res.Bytes)
	return res, nil
}

func (j *Job) fail(err error) {
	j.mu.Lock()
	j.last.LastError, j.last.ErrorAt = err.Error(), j.Now().UTC()
	j.mu.Unlock()
}

// Next returns when the nightly backup should next run, given the newest
// backup day already on disk ("" if none). If tonight's slot has passed and
// today has no backup yet (the PC was off, or the VPS restarted), it runs
// CatchUp after now instead of waiting a whole day.
func (j *Job) Next(now time.Time, newest string) time.Time {
	j.defaults()
	local := now.In(j.Loc)
	midnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, j.Loc)
	slot := midnight.Add(j.At)
	today := local.Format(DayLayout)
	if !now.Before(slot) {
		if newest < today {
			return now.Add(j.CatchUp)
		}
		slot = midnight.AddDate(0, 0, 1).Add(j.At)
	}
	return slot
}

// Loop runs the nightly backup until ctx ends. Call it in one goroutine.
func (j *Job) Loop(ctx context.Context) {
	j.defaults()
	j.mu.Lock()
	j.last.Nightly = true
	j.mu.Unlock()
	for ctx.Err() == nil {
		newest := ""
		if days, _ := Days(j.Dir); len(days) > 0 {
			newest = days[0]
		}
		now := j.Now()
		next := j.Next(now, newest)
		j.mu.Lock()
		j.last.Next = next.UTC()
		j.mu.Unlock()
		t := time.NewTimer(next.Sub(now))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		// Staff may have pressed "Back up now" while we waited.
		if days, _ := Days(j.Dir); len(days) > 0 && days[0] >= j.Now().In(j.Loc).Format(DayLayout) {
			continue
		}
		if _, err := j.Nightly(ctx); err != nil && !errors.Is(err, context.Canceled) {
			j.Log.Error("nightly backup", "err", err)
			// Do not spin on a persistent error (disk full): try again in an hour.
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Hour):
			}
		}
	}
}
