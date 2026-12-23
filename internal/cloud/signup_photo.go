package cloud

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"hms/internal/auth"
	"hms/internal/imageutil"
)

// The hotel's photos during sign-up (T116, T121). The hotel doesn't exist
// yet, so each photo waits in data/signup-photos as one 1600 px JPEG (made
// afresh, so nothing from the camera such as where it was taken is kept).
// When the hotel is created, the first becomes its cover and the others its
// hotel photos. The page shrinks photos on the phone before sending them, so
// they go up fast; photos of sign-ups never finished are removed after two
// days.

// signupPhotoMax is how many photos a sign-up can add: the cover and five more.
const signupPhotoMax = 6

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
	have := d.photos()
	prints := s.signupPrints(&d) // fingerprints of the photos already here
	var added []string
	drop := func() { // nothing saved: the new files go
		for _, n := range added {
			s.dropSignupPhoto(n)
		}
	}
	mr, err := r.MultipartReader()
	if err != nil {
		back("big")
		return
	}
	problem, remove := "", ""
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			drop()
			back("big")
			return
		}
		switch part.FormName() {
		case "remove":
			b, _ := io.ReadAll(io.LimitReader(part, 200))
			remove = string(b)
		case "photo":
			if part.FileName() == "" {
				continue
			}
			if len(have)+len(added) >= signupPhotoMax {
				problem = "many"
				io.Copy(io.Discard, part)
				continue
			}
			data, err := io.ReadAll(io.LimitReader(part, MaxPhotoUpload+1))
			if err != nil || len(data) > MaxPhotoUpload {
				problem = "big"
				continue
			}
			if len(data) == 0 {
				continue
			}
			select { // one big photo at a time on the small VPS, as in savePhoto
			case photoSlot <- struct{}{}:
			case <-r.Context().Done():
				drop()
				return
			}
			sizes, err := imageutil.Photo(data, 1600)
			<-photoSlot
			if err != nil {
				problem = "bad"
				continue
			}
			if sameAs(prints, sizes[0].Print) {
				problem = "same"
				continue
			}
			if err := os.MkdirAll(s.signupPhotos(), 0o750); err != nil {
				drop()
				s.writeErr(w, err)
				return
			}
			name := auth.RandomToken(24) + ".jpg"
			if err := writeFile(filepath.Join(s.signupPhotos(), name), sizes[0].JPEG); err != nil {
				drop()
				s.writeErr(w, err)
				return
			}
			added = append(added, name)
			if sizes[0].Print != 0 {
				prints[name] = sizes[0].Print
			}
		}
		part.Close()
	}
	var gone []string
	switch {
	case remove == "yes" || remove == "all": // the older page's "Remove this photo"
		gone, have = have, nil
	case remove != "":
		keep := have[:0:0]
		for _, n := range have {
			if n == remove {
				gone = append(gone, n)
			} else {
				keep = append(keep, n)
			}
		}
		have = keep
	}
	d.setPhotos(append(have, added...))
	d.Prints = map[string]uint64{}
	for _, n := range d.photos() {
		if p := prints[n]; p != 0 {
			d.Prints[n] = p
		}
	}
	b, _ := json.Marshal(d)
	res, err := s.control.db.ExecContext(r.Context(), `UPDATE signups SET data=?,updated_at=? WHERE id=? AND step='photo' AND data=?`, string(b), stamp(s.now()), id, raw)
	if n, _ := res.RowsAffected(); err != nil || n != 1 { // changed in another tab meanwhile: keep that one
		drop()
		back("")
		return
	}
	for _, n := range gone {
		s.dropSignupPhoto(n)
	}
	back(problem)
}

// signupPrints gives the fingerprint of each photo the sign-up has, working
// out any it doesn't know yet (drafts from before T123) from the file.
func (s *Server) signupPrints(d *draft) map[string]uint64 {
	out := map[string]uint64{}
	for _, n := range d.photos() {
		if p := d.Prints[n]; p != 0 {
			out[n] = p
			continue
		}
		if !signupPhotoName.MatchString(n) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(s.signupPhotos(), n))
		if err != nil {
			continue
		}
		if img, err := imageutil.Decode(b); err == nil {
			if p, _ := imageutil.Seen(img); p != 0 {
				out[n] = p
			}
		}
	}
	return out
}

func sameAs(have map[string]uint64, print uint64) bool {
	for _, p := range have {
		if imageutil.SamePicture(p, print) {
			return true
		}
	}
	return false
}

// photos are the sign-up's photos, the cover first.
func (d draft) photos() []string {
	if d.Photo == "" {
		return append([]string(nil), d.Photos...)
	}
	return append([]string{d.Photo}, d.Photos...)
}

func (d *draft) setPhotos(list []string) {
	d.Photo, d.Photos = "", nil
	if len(list) > 0 {
		d.Photo, d.Photos = list[0], list[1:]
	}
}

// signupPhotoShow shows the waiting photo to the person signing up only.
func (s *Server) signupPhotoShow(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	_, _, d, ok := s.photoDraft(r)
	name := r.URL.Query().Get("v")
	if name == "" {
		name = d.Photo
	}
	if !ok || !signupPhotoName.MatchString(name) || !slices.Contains(d.photos(), name) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	http.ServeFile(w, r, filepath.Join(s.signupPhotos(), name))
}

func (s *Server) dropSignupPhoto(name string) {
	if signupPhotoName.MatchString(name) {
		os.Remove(filepath.Join(s.signupPhotos(), name))
	}
}

// keepSignupPhotos gives the new hotel its photos: the first its cover, the
// others its hotel photos. A photo that fails is logged; the hotel exists
// without it.
func (s *Server) keepSignupPhotos(ctx context.Context, t Tenant, d draft) {
	for i, name := range d.photos() {
		kind := "hotel"
		if i == 0 {
			kind = "cover"
		}
		if err := s.keepSignupPhoto(ctx, t, name, kind); err != nil {
			s.log.Error("sign-up photo", "tenant", t.ID, "err", err)
		}
	}
}

// keepSignupPhoto makes one waiting photo the new hotel's.
func (s *Server) keepSignupPhoto(ctx context.Context, t Tenant, name, kind string) error {
	if !signupPhotoName.MatchString(name) {
		return nil
	}
	path := filepath.Join(s.signupPhotos(), name)
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if _, err = s.savePhoto(ctx, t, kind, 0, data); err == nil {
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
