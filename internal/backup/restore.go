package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Restored says what Restore put back.
type Restored struct {
	// Kind is "hotel" (a hotel PC's hotel.db) or "cloud" (the VPS:
	// control.db plus every hotel copy).
	Kind  string
	Files []string
	// Media is how many booking-page photo files were copied back (VPS).
	Media int
}

// Restore copies a backup into dataDir, which must be empty or missing.
//
//   - from is a .db file: it becomes dataDir/hotel.db (a hotel PC).
//   - from is a backup folder of the VPS (it has control.db): control.db
//     and tenants/*.db are copied into dataDir, and the booking-page
//     photos kept beside it (../media and ../media-trash) into
//     dataDir/media.
//   - from is a backup folder of a hotel PC (it has hotel.db): as a file.
//
// Every database is checked before anything is written, and files are
// written under a temporary name and renamed, so a failed restore leaves no
// half-copied database behind.
func Restore(ctx context.Context, from, dataDir string) (Restored, error) {
	var out Restored
	if err := mustBeEmpty(dataDir); err != nil {
		return out, err
	}
	fi, err := os.Stat(from)
	if err != nil {
		return out, err
	}
	type pair struct{ src, dst string }
	var plan []pair
	switch {
	case !fi.IsDir():
		out.Kind = "hotel"
		plan = append(plan, pair{from, "hotel.db"})
	case exists(filepath.Join(from, "control.db")):
		out.Kind = "cloud"
		plan = append(plan, pair{filepath.Join(from, "control.db"), "control.db"})
		if g := filepath.Join(from, "guide.db"); exists(g) {
			plan = append(plan, pair{g, filepath.Join("guide", "guide.db")})
		}
		tenants, _ := filepath.Glob(filepath.Join(from, "tenants", "*.db"))
		for _, t := range tenants {
			plan = append(plan, pair{t, filepath.Join("tenants", filepath.Base(t))})
		}
	case exists(filepath.Join(from, "hotel.db")):
		out.Kind = "hotel"
		plan = append(plan, pair{filepath.Join(from, "hotel.db"), "hotel.db"})
	default:
		return out, fmt.Errorf("%s has no control.db or hotel.db: give a backup file or a backup folder", from)
	}
	for _, p := range plan {
		if err := Check(ctx, p.src); err != nil {
			return out, err
		}
	}
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return out, err
	}
	for _, p := range plan {
		dst := filepath.Join(dataDir, p.dst)
		if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
			return out, err
		}
		if err := copyFile(p.src, dst); err != nil {
			return out, err
		}
		out.Files = append(out.Files, p.dst)
	}
	if out.Kind == "cloud" {
		n, err := restoreMedia(ctx, filepath.Dir(filepath.Clean(from)), dataDir)
		out.Media = n
		if err != nil {
			return out, fmt.Errorf("databases restored, but copying photos back failed: %w", err)
		}
	}
	return out, nil
}

// mustBeEmpty refuses a data folder that already has anything in it, so a
// restore can never overwrite a live hotel's data.
func mustBeEmpty(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		names := make([]string, 0, 3)
		for i, e := range entries {
			if i == 3 {
				names = append(names, "…")
				break
			}
			names = append(names, e.Name())
		}
		return fmt.Errorf("%s already has data (%s). Restore only into a new, empty folder; "+
			"move the old folder aside first if you really mean to replace it", dir, strings.Join(names, ", "))
	}
	return nil
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// copyFile copies src to dst (0600) through a temporary file, synced to disk
// before it is renamed into place.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".restoring"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, filePerm)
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
