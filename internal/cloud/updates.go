package cloud

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"hms/internal/update"
)

// releaseDownloads is how many hotels may download a release at the same
// time. Others wait their turn; waiting costs no memory.
const releaseDownloads = 16

// releaseInfo remembers the verified build of each cached release file, so
// a check for updates never reads the file again.
type releaseInfo struct {
	version uint64
	checked time.Time
}

// release serves the signed release file to a paired hotel PC.
//
// The file is checked against the signing key once, when the VPS fetches it,
// and then streamed from disk. Holding a ~25 MB file in memory per hotel would
// exhaust a 2 GB VPS when many hotels update on the same night over slow
// connections.
func (s *Server) release(w http.ResponseWriter, r *http.Request, _ Tenant) {
	target := r.PathValue("target")
	key := update.Key()
	if !update.Supported(target) || s.cfg.ReleaseSource == "" || key == nil {
		http.NotFound(w, r)
		return
	}
	after, err := strconv.ParseUint(r.URL.Query().Get("after"), 10, 64)
	if err != nil {
		http.Error(w, "invalid build", 400)
		return
	}
	version, path := s.releaseFile(r.Context(), target)
	if version == 0 {
		http.Error(w, "release unavailable", 503)
		return
	}
	if version <= after {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	select {
	case s.releaseSlots <- struct{}{}:
		defer func() { <-s.releaseSlots }()
	case <-r.Context().Done():
		return
	}
	// A refresh replaces the file by renaming, so this handle keeps the
	// complete file it opened. The hotel PC verifies whatever it receives.
	f, err := os.Open(path)
	if err != nil {
		http.Error(w, "release unavailable", 503)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		http.Error(w, "release unavailable", 503)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

// releaseFile returns the verified build and path of the cached release,
// refreshing it from the release source at most once an hour. The first
// request after an hour fetches; others wait for it.
func (s *Server) releaseFile(ctx context.Context, target string) (uint64, string) {
	key := update.Key()
	cache := filepath.Join(s.cfg.DataDir, "releases", target+".signed")
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()
	if s.releases == nil {
		s.releases = map[string]releaseInfo{}
	}
	info := s.releases[target]
	if time.Since(info.checked) < time.Hour {
		return info.version, cache
	}
	// Don't retry a failing source on every request.
	info.checked = time.Now()
	fetch, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	src := strings.TrimRight(s.cfg.ReleaseSource, "/") + "/" + target + ".signed"
	if b, err := update.Fetch(fetch, &http.Client{}, src, ""); err == nil {
		if v, _, err := update.Verify(key, target, b); err == nil && v >= info.version {
			if update.Write(cache, b, 0600) == nil {
				info.version = v
			}
		}
	}
	if info.version == 0 {
		// After a restart: trust a cached file only once it verifies.
		if b, err := os.ReadFile(cache); err == nil {
			if v, _, err := update.Verify(key, target, b); err == nil {
				info.version = v
			}
		}
	}
	s.releases[target] = info
	return info.version, cache
}
