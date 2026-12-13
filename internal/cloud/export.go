package cloud

import (
	"archive/zip"
	"fmt"
	"hms/internal/auth"
	"io"
	"net/http"
	"os"
	"path/filepath"
)

func (s *Server) ownerExport(w http.ResponseWriter, r *http.Request, t Tenant) {
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	// Keep the owner's audit event on the VPS. Never write to the hotel's replica.
	claims, err := s.signer.Verify(auth.BearerToken(r.Header.Get("Authorization")))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if err := s.control.RecordAdmin(r.Context(), Admin{Email: fmt.Sprintf("owner #%d", claims.UserID)}, "owner_data_export", t.ID, "Guest and operational records requested"); err != nil {
		s.writeErr(w, err)
		return
	}
	photos, err := s.control.Photos(r.Context(), t.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="hotel.zip"`)
	w.Header().Set("Cache-Control", "private, no-store")
	err = h.ExportData(r.Context(), w, func(z *zip.Writer) error {
		for _, p := range photos {
			name := p.Large()
			if filepath.Base(name) != name {
				return fmt.Errorf("invalid media name")
			}
			path := filepath.Join(s.mediaDir(t.ID), name)
			if s.cfg.BackupDir != "" {
				path = filepath.Join(s.cfg.BackupDir, "media", fmt.Sprint(t.ID), name)
			}
			f, err := os.Open(path)
			if os.IsNotExist(err) && s.cfg.BackupDir != "" {
				f, err = os.Open(filepath.Join(s.mediaDir(t.ID), name))
			}
			if err != nil {
				return err
			}
			out, err := z.Create("photos/" + name)
			if err == nil {
				_, err = io.Copy(out, f)
			}
			f.Close()
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		panic(http.ErrAbortHandler)
	}
}
