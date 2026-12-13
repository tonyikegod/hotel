package cloud

import (
	"context"
	"errors"
	"path/filepath"

	"hms/internal/backup"
)

// startBackups runs the nightly VPS backup (control.db and every hotel copy)
// from one goroutine, if a backup folder is configured.
func (s *Server) startBackups(ctx context.Context) {
	if s.cfg.BackupDir == "" {
		return
	}
	s.backups = &backup.Job{
		Dir:     s.cfg.BackupDir,
		Sources: func() ([]backup.Source, error) { return backup.CloudSources(s.cfg.DataDir) },
		At:      s.cfg.BackupAt,
		Log:     s.log,
		// Booking-page photos: only new ones are copied each night, and
		// deleted ones are kept 30 days (docs/decisions.md, decision 6).
		MediaDir: filepath.Join(s.cfg.DataDir, "media"),
	}
	if up := s.cfg.BackupS3; up != nil {
		s.backups.After = func(ctx context.Context, r backup.Result) error {
			n, err := up.UploadDir(ctx, r.Dir)
			if err == nil {
				s.log.Info("backup uploaded off-site", "bucket", up.Bucket, "files", n)
			}
			// New photos go to <prefix>/media/, each only once.
			root := filepath.Dir(r.Dir)
			m, merr := up.UploadNew(ctx, filepath.Join(root, backup.MediaFolder), backup.MediaFolder,
				filepath.Join(root, "media-uploaded.txt"))
			if merr == nil && m > 0 {
				s.log.Info("photos uploaded off-site", "bucket", up.Bucket, "files", m)
			}
			return errors.Join(err, merr)
		}
	}
	go s.backups.Loop(ctx)
}

// Backup runs the nightly VPS backup now (tests, and later the platform
// admin console). It needs a backup folder and Start to have been called.
func (s *Server) Backup(ctx context.Context) (backup.Result, error) {
	if s.backups == nil {
		return backup.Result{}, errors.New("backups are off (no backup folder)")
	}
	return s.backups.Nightly(ctx)
}
