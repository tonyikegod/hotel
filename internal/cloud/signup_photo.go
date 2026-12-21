package cloud

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"hms/internal/auth"
	"hms/internal/imageutil"
)

// The cover photo during sign-up (T116). The hotel doesn't exist yet, so the
// photo waits in data/signup-photos as one 1600 px JPEG (made afresh, so
// nothing from the camera such as where it was taken is kept), then becomes
// the hotel's cover when it is created. Room photos come later, with the
// rooms. Photos of sign-ups never finished are removed after two days.

var signupPhotoName = regexp.MustCompile(`^[A-Za-z0-9_-]{20,60}\.jpg$`)

func (s *Server) signupPhotos() string { return filepath.Join(s.cfg.DataDir, "signup-photos") }

// photoDraft is the sign-up at its photo step (or, to look, at the review
// after it), from its cookie.
func (s *Server) photoDraft(r *http.Request) (id, raw string, d draft, ok bool) {
	steps := "'photo'"
	if r.Method == "GET" {
		steps = "'photo','review'"
	}
	c, err := r.Cookie("ah_signup")
	if err != nil {
		return "", "", d, false
	}
	if s.control.db.QueryRowContext(r.Context(), `SELECT id,data FROM signups WHERE id=? AND purpose='signup' AND step IN (`+steps+`) AND tenant_id IS NULL AND verified_at>?`, c.Value, stamp(s.now().Add(-24*time.Hour))).Scan(&id, &raw) != nil {
		return "", "", d, false
	}
	return id, raw, d, json.Unmarshal([]byte(raw), &d) == nil
}

func (s *Server) signupPhotoUpload(w http.ResponseWriter, r *http.Request) {
	if site := r.Header.Get("Sec-Fetch-Site"); site == "cross-site" || site == "same-site" || !s.limiter.allow("signup-photo|"+s.clientIP(r)) {
		http.Error(w, "Try again later", http.StatusTooManyRequests)
		return
	}
	id, raw, d, ok := s.photoDraft(r)
	if !ok {
		http.Redirect(w, r, "/signup", http.StatusSeeOther)
		return
	}
	back := func(msg string) { // to the photo step, with what went wrong if anything
		u := "/signup"
		if msg != "" {
			u += "?photo=" + msg
		}
		http.Redirect(w, r, u, http.StatusSeeOther)
	}
	r.Body = http.MaxBytesReader(w, r.Body, MaxPhotoUpload+64<<10)
	name := ""
	if r.FormValue("remove") != "yes" {
		f, _, err := r.FormFile("photo")
		if err != nil {
			back("big")
			return
		}
		data, err := io.ReadAll(f)
		f.Close()
		if err != nil || len(data) == 0 {
			back("big")
			return
		}
		select { // one big photo at a time on the small VPS, as in savePhoto
		case photoSlot <- struct{}{}:
		case <-r.Context().Done():
			return
		}
		sizes, err := imageutil.Photo(data, 1600)
		<-photoSlot
		if err != nil {
			back("bad")
			return
		}
		if err := os.MkdirAll(s.signupPhotos(), 0o750); err != nil {
			s.writeErr(w, err)
			return
		}
		name = auth.RandomToken(24) + ".jpg"
		if err := writeFile(filepath.Join(s.signupPhotos(), name), sizes[0].JPEG); err != nil {
			s.writeErr(w, err)
			return
		}
	}
	old := d.Photo
	d.Photo = name
	b, _ := json.Marshal(d)
	res, err := s.control.db.ExecContext(r.Context(), `UPDATE signups SET data=?,updated_at=? WHERE id=? AND step='photo' AND data=?`, string(b), stamp(s.now()), id, raw)
	if n, _ := res.RowsAffected(); err != nil || n != 1 { // changed in another tab meanwhile: keep that one
		s.dropSignupPhoto(name)
		back("")
		return
	}
	s.dropSignupPhoto(old)
	back("")
}

// signupPhotoShow shows the waiting photo to the person signing up only.
func (s *Server) signupPhotoShow(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	_, _, d, ok := s.photoDraft(r)
	if !ok || !signupPhotoName.MatchString(d.Photo) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	http.ServeFile(w, r, filepath.Join(s.signupPhotos(), d.Photo))
}

func (s *Server) dropSignupPhoto(name string) {
	if signupPhotoName.MatchString(name) {
		os.Remove(filepath.Join(s.signupPhotos(), name))
	}
}

// keepSignupPhoto makes the waiting photo the new hotel's cover.
func (s *Server) keepSignupPhoto(ctx context.Context, t Tenant, name string) error {
	if !signupPhotoName.MatchString(name) {
		return nil
	}
	path := filepath.Join(s.signupPhotos(), name)
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if _, err = s.savePhoto(ctx, t, "cover", 0, data); err == nil {
		os.Remove(path)
		s.control.db.ExecContext(ctx, `UPDATE listings SET dirty=dirty+1 WHERE tenant_id=?`, t.ID)
	}
	return err
}

// purgeSignupPhotos removes photos of sign-ups that never finished.
func (s *Server) purgeSignupPhotos() {
	list, _ := os.ReadDir(s.signupPhotos())
	for _, f := range list {
		if info, err := f.Info(); err == nil && strings.HasSuffix(f.Name(), ".jpg") && s.now().Sub(info.ModTime()) > 48*time.Hour {
			os.Remove(filepath.Join(s.signupPhotos(), f.Name()))
		}
	}
}
