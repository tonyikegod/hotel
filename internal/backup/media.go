package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Booking-page photos are kept apart from the nightly database folders. A
// photo never changes once saved (its name is random and never reused), so
// one copy is enough however many nights there are:
//
//	backups/media/<hotel>/<photo>.jpg              every photo in use
//	backups/media-trash/YYYY-MM-DD/<hotel>/...     photos deleted that day
//
// Deleted photos stay in the trash for MediaKeepDays, so restoring a backup
// from a few weeks ago still finds the photos it used.
const (
	MediaFolder   = "media"
	TrashFolder   = "media-trash"
	MediaKeepDays = 30
)

// MediaResult says what SyncMedia did.
type MediaResult struct {
	Copied  int   `json:"copied"`  // new photos copied tonight
	Bytes   int64 `json:"bytes"`   // their size
	Trashed int   `json:"trashed"` // copies moved to the trash because the photo was deleted
	Purged  int   `json:"purged"`  // trash days older than the keep period, removed
	Files   int   `json:"files"`   // photos in the copy after tonight
}

// SyncMedia keeps root/media a copy of src (the data folder's media):
//   - a file not copied yet is copied (through a temporary name, so a power
//     cut never leaves half a photo that looks complete);
//   - a copy whose photo is gone from src moves to root/media-trash/<day>/;
//   - trash days more than keepDays before day are removed.
//
// If src does not exist, nothing is touched: a missing folder means a
// wrong path or a lost disk, not that every hotel deleted its photos.
func SyncMedia(ctx context.Context, src, root, day string, keepDays int) (MediaResult, error) {
	var res MediaResult
	today, err := time.Parse(DayLayout, day)
	if err != nil {
		return res, fmt.Errorf("bad backup day %q", day)
	}
	if keepDays <= 0 {
		keepDays = MediaKeepDays
	}
	if fi, err := os.Stat(src); err != nil || !fi.IsDir() {
		if errors.Is(err, fs.ErrNotExist) {
			return res, nil
		}
		if err == nil {
			err = fmt.Errorf("%s is not a folder", src)
		}
		return res, err
	}
	have, err := mediaFiles(src)
	if err != nil {
		return res, err
	}
	dst := filepath.Join(root, MediaFolder)
	copied, err := mediaFiles(dst)
	if err != nil {
		return res, err
	}
	var failed []string
	for rel, size := range have {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		if s, ok := copied[rel]; ok && s == size {
			continue
		}
		err := copyInto(filepath.Join(src, filepath.FromSlash(rel)), filepath.Join(dst, filepath.FromSlash(rel)))
		if errors.Is(err, fs.ErrNotExist) {
			continue // deleted while we worked: tomorrow's run trashes nothing, as nothing was copied
		}
		if err != nil {
			failed = append(failed, rel+": "+err.Error())
			continue
		}
		res.Copied++
		res.Bytes += size
	}
	trash := filepath.Join(root, TrashFolder, day)
	for rel := range copied {
		if _, ok := have[rel]; ok {
			continue
		}
		to := filepath.Join(trash, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(to), dirPerm); err != nil {
			failed = append(failed, rel+": "+err.Error())
			continue
		}
		if err := os.Rename(filepath.Join(dst, filepath.FromSlash(rel)), to); err != nil {
			failed = append(failed, rel+": "+err.Error())
			continue
		}
		res.Trashed++
	}
	removeEmptyDirs(dst)
	res.Purged, err = purgeTrash(filepath.Join(root, TrashFolder), today.AddDate(0, 0, -keepDays).Format(DayLayout))
	if err != nil {
		failed = append(failed, err.Error())
	}
	res.Files = len(have)
	if len(failed) > 0 {
		sort.Strings(failed)
		return res, fmt.Errorf("%d photo file(s) not backed up: %s", len(failed), strings.Join(failed, "; "))
	}
	return res, nil
}

// mediaFiles lists the photo files under dir by their path inside it
// ("12/abc…-800.jpg"), with their sizes. Only <hotel number>/<file> is
// looked at, and files still being written (.tmp) are skipped.
func mediaFiles(dir string) (map[string]int64, error) {
	out := map[string]int64{}
	hotels, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, h := range hotels {
		if !h.IsDir() || !allDigits(h.Name()) {
			continue
		}
		files, err := os.ReadDir(filepath.Join(dir, h.Name()))
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			name := f.Name()
			if !f.Type().IsRegular() || strings.HasSuffix(name, ".tmp") || strings.HasPrefix(name, ".") {
				continue
			}
			info, err := f.Info()
			if err != nil {
				continue // deleted since the folder was read
			}
			out[h.Name()+"/"+name] = info.Size()
		}
	}
	return out, nil
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// copyInto copies src to dst through dst.tmp, replacing any leftover of an
// interrupted copy.
func copyInto(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), dirPerm); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, filePerm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

// removeEmptyDirs removes hotel folders left empty in the copy.
func removeEmptyDirs(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() {
			os.Remove(filepath.Join(dir, e.Name())) // fails, harmlessly, unless empty
		}
	}
}

// purgeTrash removes trash days before cutoff. Folders that are not named
// like a day are never touched.
func purgeTrash(trash, cutoff string) (int, error) {
	days, err := Days(trash)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, d := range days {
		if d >= cutoff {
			continue
		}
		if err := os.RemoveAll(filepath.Join(trash, d)); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// restoreMedia copies the photos kept next to a VPS backup folder into
// dataDir/media: every photo in use, then any deleted in the trash period
// that are not there yet (newest first), so an older backup still finds
// its photos. The VPS removes the ones no photo uses an hour after it
// starts. It returns how many files it copied.
func restoreMedia(ctx context.Context, backupRoot, dataDir string) (int, error) {
	sources := []string{filepath.Join(backupRoot, MediaFolder)}
	days, err := Days(filepath.Join(backupRoot, TrashFolder))
	if err != nil {
		return 0, err
	}
	for _, d := range days {
		sources = append(sources, filepath.Join(backupRoot, TrashFolder, d))
	}
	dst := filepath.Join(dataDir, MediaFolder)
	done := map[string]bool{}
	n := 0
	for _, src := range sources {
		files, err := mediaFiles(src)
		if err != nil {
			return n, err
		}
		names := make([]string, 0, len(files))
		for rel := range files {
			names = append(names, rel)
		}
		sort.Strings(names)
		for _, rel := range names {
			if done[rel] {
				continue
			}
			if ctx.Err() != nil {
				return n, ctx.Err()
			}
			to := filepath.Join(dst, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(to), 0o750); err != nil {
				return n, err
			}
			if err := copyInto(filepath.Join(src, filepath.FromSlash(rel)), to); err != nil {
				return n, err
			}
			done[rel] = true
			n++
		}
	}
	return n, nil
}
