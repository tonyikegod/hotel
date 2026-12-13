package edge

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"hms/internal/backup"
	"hms/internal/hotel"
)

// BackupSubfolder is created inside a folder that staff choose (for example
// a USB drive), so backups never mix with their other files.
const BackupSubfolder = "HMS-backups"

// backups is the hotel PC's nightly backup plus the "Back up now" button.
type backups struct {
	job *backup.Job
}

func newBackups(s *Server) *backups {
	return &backups{job: &backup.Job{
		Dir:     s.cfg.BackupDir,
		Sources: func() ([]backup.Source, error) { return backup.HotelSources(s.cfg.DataDir), nil },
		At:      s.cfg.BackupAt,
		Log:     s.log,
	}}
}

func (b *backups) loop(ctx context.Context) {
	if b.job.Dir == "" {
		b.job.Log.Info("nightly backups are off (HMS_BACKUP_DIR=off)")
		return
	}
	b.job.Loop(ctx)
}

// BackupStatus is shown in Setup.
func (b *backups) BackupStatus(ctx context.Context) any {
	return b.job.Status()
}

// BackupNow backs up into the nightly folder when folder is empty, or into
// folder/HMS-backups (a USB drive, say). The folder must already exist: a
// typing mistake should not quietly create a new folder on the hotel PC.
func (b *backups) BackupNow(ctx context.Context, folder string) (any, error) {
	folder = strings.TrimSpace(folder)
	if folder == "" {
		if b.job.Dir == "" {
			return nil, &hotel.Error{Code: "invalid", Msg: "nightly backups are off on this PC; type a folder to back up into"}
		}
		res, err := b.job.Nightly(ctx)
		if err != nil {
			return nil, &hotel.Error{Code: "invalid", Msg: "backup failed: " + err.Error()}
		}
		return res, nil
	}
	if !filepath.IsAbs(folder) {
		return nil, &hotel.Error{Code: "invalid", Msg: `type the full folder path, for example E:\ or D:\Backups`}
	}
	fi, err := os.Stat(folder)
	if err != nil || !fi.IsDir() {
		return nil, &hotel.Error{Code: "invalid", Msg: "that folder was not found on the hotel PC. Is the USB drive plugged in?"}
	}
	res, err := b.job.Into(ctx, filepath.Join(folder, BackupSubfolder))
	if err != nil {
		return nil, &hotel.Error{Code: "invalid", Msg: "backup failed: " + err.Error()}
	}
	return res, nil
}

// MetaRestoredBackupSeq is set by "hms restore" to the change-log position
// of the backup that was restored.
const MetaRestoredBackupSeq = "restored_backup_seq"

// checkRestoredBackup stops uploads when this PC was restored from a local
// backup that is older than the cloud copy. Without it, changes made after
// the restore would reuse change numbers the cloud already has: once the
// local count passed the cloud's, the older guard in pushLoop would no
// longer trip, and the cloud would silently skip some changes and keep
// others it should not. If the cloud is not ahead of the backup, the backup
// is a clean continuation and the marker is cleared.
func (s *Server) checkRestoredBackup(ctx context.Context, cloudSeq int64) error {
	v, err := s.Hotel.Meta(ctx, MetaRestoredBackupSeq)
	if err != nil || v == "" {
		return err
	}
	restored, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return s.Hotel.SetMeta(ctx, MetaRestoredBackupSeq, "")
	}
	if cloudSeq > restored {
		return fmt.Errorf("this PC was restored from a backup that is older than the cloud copy (backup %d, cloud %d), "+
			"so new changes are kept on this PC but not uploaded. Contact support", restored, cloudSeq)
	}
	return s.Hotel.SetMeta(ctx, MetaRestoredBackupSeq, "")
}

// RestoreBackup puts a backup into a new, empty data folder (see
// backup.Restore). For a hotel PC backup it also records the backup's
// change-log position, so checkRestoredBackup can refuse to upload on top of
// a newer cloud copy.
func RestoreBackup(ctx context.Context, from, dataDir string) (backup.Restored, error) {
	res, err := backup.Restore(ctx, from, dataDir)
	if err != nil || res.Kind != "hotel" {
		return res, err
	}
	h, err := hotel.Open(filepath.Join(dataDir, "hotel.db"))
	if err != nil {
		return res, err
	}
	defer h.Close()
	seq, err := h.LastChangeSeq(ctx)
	if err != nil {
		return res, err
	}
	return res, h.SetMeta(ctx, MetaRestoredBackupSeq, strconv.FormatInt(seq, 10))
}
