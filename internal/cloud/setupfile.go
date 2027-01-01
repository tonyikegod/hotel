package cloud

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"hms/internal/update"
)

// The Windows setup file on ghms.ng (T240). Each release has a
// GHMS-Setup.exe.signed beside the update files. The VPS keeps a copy, checks
// its signature before anyone is offered it, and streams it from disk.

// setupAddress never changes, whatever the version.
const setupAddress = "/download/windows"

const (
	setupDownloads = 12               // at the same time, for everyone
	setupPerPlace  = 4                // from one address: a hotel's phones and PCs share one
	setupWait      = 8 * time.Second  // for a turn, before asking to come back
	setupEvery     = time.Hour        // between looks at the release source
	stallLimit     = 90 * time.Second // a download that takes nothing for this long is dropped
)

// setupFile is a checked copy on disk: the program lies inside the signed
// file, after a short header.
type setupFile struct {
	Version uint64
	Size    int64
	at      int64
	path    string
	made    time.Time
}

type setupStore struct {
	mu     sync.Mutex
	file   setupFile
	opened bool // the copy on disk has been looked for
	asked  time.Time
	asking bool
	slots  chan struct{}
	places map[string]int
}

// setupReady is the setup file on offer, if there is one. It answers at once:
// looking for a newer one happens behind it.
func (s *Server) setupReady() (setupFile, bool) {
	st := &s.setup
	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.opened {
		st.opened = true
		st.file = newestSetup(s.releasesDir())
	}
	if s.cfg.ReleaseSource != "" && update.Key() != nil && !st.asking && time.Since(st.asked) > setupEvery {
		st.asking, st.asked = true, time.Now()
		have := st.file.Version
		go func() {
			f, err := s.fetchSetup(have)
			if err != nil {
				s.log.Warn("Windows setup file", "err", err)
			}
			st.mu.Lock()
			old := st.file
			if f.Version > old.Version {
				st.file = f
			}
			st.asking = false
			st.mu.Unlock()
			if f.Version > old.Version {
				s.log.Info("Windows setup file ready", "version", f.Version, "bytes", f.Size)
				if old.path != "" {
					os.Remove(old.path) // downloads that have it open keep it
				}
			}
		}()
	}
	return st.file, st.file.Version > 0
}

func (s *Server) releasesDir() string { return filepath.Join(s.cfg.DataDir, "releases") }

// newestSetup looks at the copies on disk after a restart. One that doesn't
// check out is never offered.
func newestSetup(dir string) setupFile {
	var best setupFile
	names, _ := filepath.Glob(filepath.Join(dir, update.Setup+"-*.signed"))
	for _, name := range names {
		b, err := os.ReadFile(name)
		if err != nil {
			continue
		}
		if f, err := checkSetup(name, b); err == nil && f.Version > best.Version {
			best = f
		}
	}
	return best
}

func checkSetup(path string, b []byte) (setupFile, error) {
	v, program, err := update.Verify(update.Key(), update.Setup, b)
	if err != nil {
		return setupFile{}, err
	}
	return setupFile{Version: v, Size: int64(len(program)), at: int64(update.HeaderSize(update.Setup)), path: path, made: time.Now()}, nil
}

// fetchSetup brings a newer setup file, or says there is none. It reads the
// first few bytes before the whole: they hold the version.
func (s *Server) fetchSetup(have uint64) (setupFile, error) {
	ctx, cancel := context.WithTimeout(s.life, 10*time.Minute)
	defer cancel()
	src := strings.TrimRight(s.cfg.ReleaseSource, "/") + "/" + update.Setup + ".signed"
	head := update.HeaderSize(update.Setup)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return setupFile{}, err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", head-1))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return setupFile{}, update.ErrUnavailable
	}
	first := make([]byte, head)
	_, err = io.ReadFull(res.Body, first)
	res.Body.Close()
	if err != nil || res.StatusCode/100 != 2 {
		return setupFile{}, fmt.Errorf("%w: %d", update.ErrUnavailable, res.StatusCode)
	}
	if binary.BigEndian.Uint64(first[head-8:]) <= have {
		return setupFile{}, nil
	}
	b, err := update.Fetch(ctx, http.DefaultClient, src, "")
	if err != nil {
		return setupFile{}, err
	}
	f, err := checkSetup("", b)
	if err != nil || f.Version <= have {
		return setupFile{}, err
	}
	f.path = filepath.Join(s.releasesDir(), update.Setup+"-"+strconv.FormatUint(f.Version, 10)+".signed")
	return f, update.Write(f.path, b, 0o600)
}

// setupTurn waits a little for a free place, and gives it back with done.
func (s *Server) setupTurn(ctx context.Context, place string) (done func(), ok bool) {
	st := &s.setup
	st.mu.Lock()
	if st.places == nil {
		st.places = map[string]int{}
	}
	if st.places[place] >= setupPerPlace {
		st.mu.Unlock()
		return nil, false
	}
	st.places[place]++
	st.mu.Unlock()
	leave := func() {
		st.mu.Lock()
		if st.places[place]--; st.places[place] <= 0 {
			delete(st.places, place)
		}
		st.mu.Unlock()
	}
	wait := time.NewTimer(setupWait)
	defer wait.Stop()
	select {
	case st.slots <- struct{}{}:
		return func() { <-st.slots; leave() }, true
	case <-wait.C:
	case <-ctx.Done():
	}
	leave()
	return nil, false
}

// downloadSetup sends GHMS-Setup.exe. A browser that lost the line asks for
// the rest with Range and the version's own ETag, so it goes on where it
// stopped, or starts again if there is a newer version meanwhile.
func (s *Server) downloadSetup(w http.ResponseWriter, r *http.Request) {
	f, ok := s.setupReady()
	if !ok {
		s.page(w, http.StatusServiceUnavailable, "message", map[string]any{"Title": "Not ready yet", "Text": setupNotReady, "Link": strings.TrimRight(s.cfg.PublicURL, "/") + "/contact", "LinkText": "Contact us"})
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"ghms-setup-%d"`, f.Version))
	w.Header().Set("Cache-Control", "public, no-cache")
	w.Header().Set("Content-Type", "application/vnd.microsoft.portable-executable")
	w.Header().Set("Content-Disposition", `attachment; filename="`+update.Setup+`"`)
	if r.Method != http.MethodHead {
		done, ok := s.setupTurn(r.Context(), s.clientIP(r))
		if !ok {
			for _, k := range []string{"ETag", "Content-Disposition"} {
				w.Header().Del(k)
			}
			w.Header().Set("Retry-After", "120")
			s.page(w, http.StatusServiceUnavailable, "message", map[string]any{"Title": "Please try again in a few minutes",
				"Text": "Many hotels are downloading right now. A download that has already started goes on by itself."})
			return
		}
		defer done()
	}
	in, err := os.Open(f.path)
	if err != nil {
		http.Error(w, "please try again", http.StatusServiceUnavailable)
		return
	}
	defer in.Close()
	http.ServeContent(patient(w), r, "", f.made, io.NewSectionReader(in, f.at, f.Size))
}

const setupNotReady = "The Windows setup is not ready yet. Contact us and we will help you."

// patient lets a big file go out over a slow line. The server gives every
// answer a minute, which cut off a download on weak internet; here each piece
// that arrives gives it more time, and one that stands still is dropped.
func patient(w http.ResponseWriter) http.ResponseWriter {
	return &patientWriter{w, http.NewResponseController(w)}
}

type patientWriter struct {
	http.ResponseWriter
	c *http.ResponseController
}

func (p *patientWriter) Write(b []byte) (int, error) {
	p.c.SetWriteDeadline(time.Now().Add(stallLimit))
	return p.ResponseWriter.Write(b)
}

// setupState is what the owner's pages say about it.
func (s *Server) setupState() map[string]any {
	f, ok := s.setupReady()
	return map[string]any{"ready": ok, "version": f.Version, "size": f.Size, "url": strings.TrimRight(s.cfg.PublicURL, "/") + setupAddress, "sorry": setupNotReady}
}

// onWindows is a request from a Windows computer, where the file can be used.
func onWindows(r *http.Request) bool {
	return strings.Contains(r.UserAgent(), "Windows NT")
}
