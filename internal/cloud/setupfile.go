package cloud

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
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
		go s.renewSetup(st.file)
	}
	return st.file, st.file.Version > 0
}

// renewSetup puts a newer setup file on offer, but only once it is checked
// and safely on disk. Until then, and if anything at all goes wrong, the one
// on offer stays (T243).
func (s *Server) renewSetup(old setupFile) {
	f, err := s.fetchSetup(old.Version)
	st := &s.setup
	st.mu.Lock()
	st.asking = false
	if err != nil {
		st.mu.Unlock()
		s.log.Warn("Windows setup file: no newer one could be put in place", "err", err, "still_offering", old.Version)
		return
	}
	if f.Version <= st.file.Version {
		st.mu.Unlock()
		return
	}
	st.file = f
	st.mu.Unlock()
	s.log.Info("Windows setup file ready", "version", f.Version, "bytes", f.Size)
	// The one before stays: for downloads about to open it, and to fall back
	// on if this one is found damaged after a restart.
	tidySetups(s.releasesDir(), f.Version, old.Version)
}

// setupGone is told that the file on offer can't be opened. The next request
// looks at the disk again, and at the release source.
func (s *Server) setupGone(f setupFile, err error) {
	st := &s.setup
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.file.path == f.path {
		s.log.Error("Windows setup file can't be opened", "version", f.Version, "err", err)
		st.file, st.opened, st.asked = setupFile{}, false, time.Time{}
	}
}

func (s *Server) releasesDir() string { return filepath.Join(s.cfg.DataDir, "releases") }

func setupPath(dir string, version uint64) string {
	return filepath.Join(dir, update.Setup+"-"+strconv.FormatUint(version, 10)+".signed")
}

// setupsOnDisk is the versions the names say are there, newest first.
func setupsOnDisk(dir string) (versions []uint64) {
	names, _ := filepath.Glob(filepath.Join(dir, update.Setup+"-*.signed"))
	for _, name := range names {
		v := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(name), update.Setup+"-"), ".signed")
		if n, err := strconv.ParseUint(v, 10, 64); err == nil && setupPath(dir, n) == name {
			versions = append(versions, n)
		}
	}
	slices.SortFunc(versions, func(a, b uint64) int { return cmp.Compare(b, a) })
	return versions
}

// newestSetup is the newest copy on disk that checks out, after a restart.
// One that doesn't is never offered, and the one before it is.
func newestSetup(dir string) setupFile {
	for _, v := range setupsOnDisk(dir) {
		path := setupPath(dir, v)
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if f, err := checkSetup(path, b); err == nil && f.Version == v {
			return f
		}
	}
	return setupFile{}
}

// tidySetups deletes copies older than the ones kept, and pieces a power cut
// left of a file that was being written.
func tidySetups(dir string, newest, before uint64) {
	for _, v := range setupsOnDisk(dir) {
		if v != newest && v != before && v < newest {
			os.Remove(setupPath(dir, v))
		}
	}
	pieces, _ := filepath.Glob(filepath.Join(dir, update.TempPrefix+"*"))
	for _, p := range pieces {
		if fi, err := os.Stat(p); err == nil && time.Since(fi.ModTime()) > 24*time.Hour {
			os.Remove(p)
		}
	}
}

func checkSetup(path string, b []byte) (setupFile, error) {
	v, program, err := update.Verify(update.Key(), update.Setup, b)
	if err != nil {
		return setupFile{}, err
	}
	return setupFile{Version: v, Size: int64(len(program)), at: int64(update.HeaderSize(update.Setup)), path: path, made: time.Now()}, nil
}

// fetchSetup brings a newer setup file and returns it once it is checked and
// on disk. No newer one is a zero setupFile; an error never comes with one.
func (s *Server) fetchSetup(have uint64) (setupFile, error) {
	ctx, cancel := context.WithTimeout(s.life, 10*time.Minute)
	defer cancel()
	src := strings.TrimRight(s.cfg.ReleaseSource, "/") + "/" + update.Setup + ".signed"
	if have > 0 { // a look at the first bytes saves fetching the same one again
		if newer, err := update.Newer(ctx, http.DefaultClient, src, update.Setup, have); err != nil || !newer {
			return setupFile{}, err
		}
	}

	b, err := update.Fetch(ctx, http.DefaultClient, src, "")
	if err != nil {
		return setupFile{}, err
	}
	f, err := checkSetup("", b)
	if err != nil || f.Version <= have {
		return setupFile{}, err
	}
	f.path = setupPath(s.releasesDir(), f.Version)
	if err := s.releaseDisk.Put(f.path, b, 0o600); err != nil {
		return setupFile{}, fmt.Errorf("saving version %d: %w", f.Version, err)
	}
	if err := sameOnDisk(f.path, b); err != nil {
		os.Remove(f.path)
		return setupFile{}, fmt.Errorf("version %d was not saved whole: %w", f.Version, err)
	}
	return f, nil
}

// sameOnDisk reads a saved file back, piece by piece.
func sameOnDisk(path string, want []byte) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	piece := make([]byte, 64<<10)
	for {
		n, err := io.ReadFull(in, piece)
		if n > len(want) || !bytes.Equal(piece[:n], want[:n]) {
			return errors.New("the disk gave back something else")
		}
		want = want[n:]
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			if len(want) > 0 {
				return io.ErrUnexpectedEOF
			}
			return nil
		}
		if err != nil {
			return err
		}
	}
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
		s.setupGone(f, err)
		for _, k := range []string{"ETag", "Content-Disposition", "Cache-Control"} {
			w.Header().Del(k)
		}
		w.Header().Set("Retry-After", "60")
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
