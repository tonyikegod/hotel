package cloud

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"hms/internal/update"
)

// The first paired PC to check for a platform refreshes that one file.
// Keep one download in flight across all hotels on the small VPS.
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
	s.releaseMu.Lock()

	cache := filepath.Join(s.cfg.DataDir, "releases", target+".signed")
	if fi, err := os.Stat(cache); err != nil || time.Since(fi.ModTime()) >= time.Hour {
		b, err := update.Fetch(r.Context(), &http.Client{Timeout: 35 * time.Second}, strings.TrimRight(s.cfg.ReleaseSource, "/")+"/"+target+".signed", "")
		if err == nil {
			if _, _, err := update.Verify(key, target, b); err == nil {
				_ = update.Write(cache, b, 0600)
			}
		}
	}
	s.releaseMu.Unlock()
	b, err := os.ReadFile(cache)
	if err != nil {
		http.Error(w, "release unavailable", 503)
		return
	}
	version, _, err := update.Verify(key, target, b)
	if err != nil {
		http.Error(w, "release unavailable", 503)
		return
	}
	if version <= after {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(b)
}
