// Package backup makes consistent copies of the SQLite databases, keeps a
// limited history of them, and restores them into an empty data folder.
//
// Copies are made with SQLite's VACUUM INTO through a fresh, short-lived
// connection to each file. That works the same whether or not the server
// currently has the database open (WAL lets the copy read a consistent
// snapshot while staff keep working), and it never opens hotel databases on
// the VPS that are not already open.
//
// Backups hold secrets (staff password hashes, device keys, the hotel's
// link token), so every folder is created 0700 and every file 0600.
package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "hms/internal/sqlitedriver"
)

const (
	dirPerm  = 0o700
	filePerm = 0o600
	// DayLayout names each backup folder: backups/2026-12-12/.
	DayLayout = "2006-01-02"
)

// Source is one database to back up. Name is its path inside the backup
// folder, e.g. "control.db" or "tenants/12.db".
type Source struct {
	Path string
	Name string
}

// CopyDB writes a consistent, compact copy of the SQLite database at src to
// dst, which must not exist yet. The copy is a single self-contained file
// (no -wal) with permission 0600, and it is checked before returning.
func CopyDB(ctx context.Context, src, dst string) error {
	if _, err := os.Stat(src); err != nil {
		return err // never let the driver create an empty database
	}
	db, err := sql.Open("sqlite", src+"?_pragma=busy_timeout(10000)")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, "VACUUM INTO "+quote(dst)); err != nil {
		os.Remove(dst)
		return fmt.Errorf("copy %s: %w", src, err)
	}
	if err := os.Chmod(dst, filePerm); err != nil {
		return err
	}
	return finish(ctx, dst)
}

// finish turns the copy into a stand-alone file (journal_mode=DELETE, so no
// -wal or -shm files appear next to it) and checks it is readable.
func finish(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var mode string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode=DELETE").Scan(&mode); err != nil {
		return fmt.Errorf("check %s: %w", path, err)
	}
	return Check(ctx, path)
}

// Check reports whether path is a readable HMS database.
func Check(ctx context.Context, path string) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var res string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&res); err != nil {
		return fmt.Errorf("%s is not a readable database: %w", path, err)
	}
	if res != "ok" {
		return fmt.Errorf("%s is damaged: %s", path, res)
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'`).Scan(&n); err != nil || n == 0 {
		return fmt.Errorf("%s is not an HMS database", path)
	}
	return nil
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// Result describes one finished backup.
type Result struct {
	Dir   string    `json:"dir"`
	Files int       `json:"files"`
	Bytes int64     `json:"bytes"`
	At    time.Time `json:"at"`
	// Media is what the photo copy did (nightly backups with MediaDir).
	Media *MediaResult `json:"media,omitempty"`
}

// Write copies every source into root/<day>/. The copy is made in a hidden
// temporary folder and renamed into place at the end, so a power cut never
// leaves a half-written backup that looks complete. An existing folder for
// the same day is replaced.
//
// If some sources fail, the others are still kept (one damaged hotel must
// not stop the other 199 being backed up): the folder is written with an
// ERRORS.txt inside and an error is returned.
func Write(ctx context.Context, root, day string, sources []Source) (Result, error) {
	res := Result{At: time.Now().UTC()}
	if _, err := time.Parse(DayLayout, day); err != nil {
		return res, fmt.Errorf("bad backup day %q", day)
	}
	if err := os.MkdirAll(root, dirPerm); err != nil {
		return res, err
	}
	cleanTemp(root)
	tmp, err := os.MkdirTemp(root, ".tmp-"+day+"-")
	if err != nil {
		return res, err
	}
	if err := os.Chmod(tmp, dirPerm); err != nil {
		os.RemoveAll(tmp)
		return res, err
	}
	var failed []string
	for _, s := range sources {
		if ctx.Err() != nil {
			os.RemoveAll(tmp)
			return res, ctx.Err()
		}
		dst := filepath.Join(tmp, filepath.FromSlash(s.Name))
		if err := os.MkdirAll(filepath.Dir(dst), dirPerm); err != nil {
			failed = append(failed, s.Name+": "+err.Error())
			continue
		}
		if err := CopyDB(ctx, s.Path, dst); err != nil {
			failed = append(failed, s.Name+": "+err.Error())
			continue
		}
		if fi, err := os.Stat(dst); err == nil {
			res.Files++
			res.Bytes += fi.Size()
		}
	}
	if res.Files == 0 && len(sources) > 0 {
		os.RemoveAll(tmp)
		return res, fmt.Errorf("backup failed: %s", strings.Join(failed, "; "))
	}
	if len(failed) > 0 {
		os.WriteFile(filepath.Join(tmp, "ERRORS.txt"), []byte(strings.Join(failed, "\n")+"\n"), filePerm)
	}
	final := filepath.Join(root, day)
	old := ""
	if _, err := os.Stat(final); err == nil {
		old = filepath.Join(root, fmt.Sprintf(".old-%s-%d", day, time.Now().UnixNano()))
		if err := os.Rename(final, old); err != nil {
			os.RemoveAll(tmp)
			return res, err
		}
	}
	if err := os.Rename(tmp, final); err != nil {
		if old != "" {
			os.Rename(old, final)
		}
		os.RemoveAll(tmp)
		return res, err
	}
	if old != "" {
		os.RemoveAll(old)
	}
	res.Dir = final
	if len(failed) > 0 {
		return res, fmt.Errorf("%d of %d databases could not be backed up: %s",
			len(failed), len(sources), strings.Join(failed, "; "))
	}
	return res, nil
}

// cleanTemp removes folders left behind by a backup interrupted by a crash
// or power cut.
func cleanTemp(root string) {
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if e.IsDir() && (strings.HasPrefix(e.Name(), ".tmp-") || strings.HasPrefix(e.Name(), ".old-")) {
			os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
}

// Days lists the backup folders under root (named YYYY-MM-DD), newest first.
// Anything else in root is ignored and never touched.
func Days(root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var days []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if t, err := time.Parse(DayLayout, e.Name()); err == nil && t.Format(DayLayout) == e.Name() {
			days = append(days, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(days)))
	return days, nil
}

// Keep decides which backup days to keep, given days newest first:
//   - the newest `daily` backups;
//   - then, going back in time, the newest backup of each of the next
//     `weekly` calendar weeks (ISO weeks, Monday to Sunday) that have one.
//
// With nightly backups and 7/4, that is the last week day by day plus one
// copy a week for the four weeks before it: about five weeks of history.
func Keep(days []string, daily, weekly int) map[string]bool {
	keep := map[string]bool{}
	for i, d := range days {
		if i >= daily {
			break
		}
		keep[d] = true
	}
	seen := map[string]bool{}
	for i := daily; i < len(days) && len(seen) < weekly; i++ {
		if i < 0 {
			continue
		}
		t, _ := time.Parse(DayLayout, days[i])
		y, w := t.ISOWeek()
		wk := fmt.Sprintf("%d-%02d", y, w)
		if seen[wk] {
			continue
		}
		seen[wk] = true
		keep[days[i]] = true
	}
	return keep
}

// Prune deletes the backup folders under root that Keep does not keep, and
// returns the days it removed. Only folders named YYYY-MM-DD are considered.
func Prune(root string, daily, weekly int) ([]string, error) {
	days, err := Days(root)
	if err != nil {
		return nil, err
	}
	keep := Keep(days, daily, weekly)
	var removed []string
	for _, d := range days {
		if keep[d] {
			continue
		}
		if err := os.RemoveAll(filepath.Join(root, d)); err != nil {
			return removed, err
		}
		removed = append(removed, d)
	}
	return removed, nil
}
