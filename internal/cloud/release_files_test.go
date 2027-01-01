package cloud

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"hms/internal/update"
)

// A failed save of a newer setup file used to put it on offer all the same
// and delete the good one (T243). Every step of saving is broken here in turn.

type releaseSource struct {
	*httptest.Server
	body  atomic.Value // []byte
	how   atomic.Value // func(w, r, body) bool: true when it answered
	asked atomic.Int32
}

func releaseTest(t *testing.T) (src *releaseSource, sign func(target string, v uint64, b []byte) []byte, start func(dir string) *Server) {
	t.Helper()
	key, secret, _ := ed25519.GenerateKey(nil)
	old := update.PublicKey
	t.Cleanup(func() { update.PublicKey = old })
	update.PublicKey = base64.StdEncoding.EncodeToString(key)
	src = &releaseSource{}
	src.body.Store([]byte(nil))
	src.how.Store(func(http.ResponseWriter, *http.Request, []byte) bool { return false })
	src.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := src.body.Load().([]byte)
		src.asked.Add(1)
		if src.how.Load().(func(http.ResponseWriter, *http.Request, []byte) bool)(w, r, b) {
			return
		}
		if b == nil {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
	}))
	t.Cleanup(src.Close)
	return src, func(target string, v uint64, b []byte) []byte { return update.Sign(secret, target, v, b) }, func(dir string) *Server {
		s, err := New(Config{DataDir: dir, PublicURL: "https://ghms.test", BaseDomain: "ghms.test", Secret: strings.Repeat("s", 40), ReleaseSource: src.URL})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
}

// look makes the server ask the source now, and waits for the outcome.
func lookForSetup(t *testing.T, s *Server) {
	t.Helper()
	s.setup.mu.Lock()
	s.setup.asked = time.Time{}
	s.setup.mu.Unlock()
	s.setupReady()
	for range 500 {
		s.setup.mu.Lock()
		busy := s.setup.asking
		s.setup.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the look for a newer setup file never ended")
}

func offered(t *testing.T, s *Server, want string, program []byte) {
	t.Helper()
	w := httptest.NewRecorder()
	s.downloadSetup(w, httptest.NewRequest("GET", "/download/windows", nil))
	if w.Code != 200 || w.Header().Get("ETag") != want || !bytes.Equal(w.Body.Bytes(), program) {
		t.Fatalf("on offer: %d %s, %d bytes; want %s", w.Code, w.Header().Get("ETag"), w.Body.Len(), want)
	}
}

// brokenDisks is each way saving can go wrong.
func brokenDisks() map[string]update.Disk {
	out := map[string]update.Disk{}
	with := func(name string, change func(*update.Disk)) {
		d := update.RealDisk
		change(&d)
		out[name] = d
	}
	for name, e := range map[string]error{"disk full": syscall.ENOSPC, "read-only": syscall.EROFS, "no permission": syscall.EACCES} {
		with(name+" opening", func(d *update.Disk) {
			d.Temp = func(string, string) (*os.File, error) { return nil, e }
		})
	}
	with("disk full half way", func(d *update.Disk) {
		d.Write = func(f *os.File, b []byte) (int, error) { n, _ := f.Write(b[:len(b)/2]); return n, syscall.ENOSPC }
	})
	with("a short write nobody reports", func(d *update.Disk) {
		d.Write = func(f *os.File, b []byte) (int, error) { return f.Write(b[:len(b)/2]) }
	})
	with("other bytes than were sent", func(d *update.Disk) {
		d.Write = func(f *os.File, b []byte) (int, error) {
			b = bytes.Clone(b)
			b[len(b)/2] ^= 1
			return f.Write(b)
		}
	})
	with("sync fails", func(d *update.Disk) { d.Sync = func(*os.File) error { return syscall.EIO } })
	with("rename fails", func(d *update.Disk) { d.Rename = func(string, string) error { return syscall.EIO } })
	with("folder sync fails", func(d *update.Disk) { d.SyncDir = func(string) error { return syscall.EIO } })
	return out
}

func TestSetupFileSurvivesEveryFailedSave(t *testing.T) {
	five, six := bytes.Repeat([]byte("five "), 60_000), bytes.Repeat([]byte("six "), 70_000)
	src, sign, start := releaseTest(t)
	for name, disk := range brokenDisks() {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s := start(dir)
			src.body.Store(sign(update.Setup, 5, five))
			lookForSetup(t, s)
			offered(t, s, `"ghms-setup-5"`, five)
			src.body.Store(sign(update.Setup, 6, six))
			s.releaseDisk = disk
			lookForSetup(t, s)
			offered(t, s, `"ghms-setup-5"`, five)
			if left, _ := filepath.Glob(filepath.Join(dir, "releases", update.TempPrefix+"*")); len(left) != 0 {
				t.Error("pieces left behind", left)
			}
			// A restart right then has a good file too, and no other kind.
			if f := newestSetup(s.releasesDir()); f.Version < 5 {
				t.Errorf("after a restart: version %d", f.Version)
			}
			s.releaseDisk = update.RealDisk
			lookForSetup(t, s)
			offered(t, s, `"ghms-setup-6"`, six)
		})
	}
}

func TestSetupFileSurvivesABadSource(t *testing.T) {
	five, six := bytes.Repeat([]byte("five "), 60_000), bytes.Repeat([]byte("six "), 70_000)
	src, sign, start := releaseTest(t)
	plain := func(http.ResponseWriter, *http.Request, []byte) bool { return false }
	flipped := sign(update.Setup, 6, six)
	flipped[len(flipped)/2] ^= 1
	s := start(t.TempDir())
	src.body.Store(sign(update.Setup, 5, five))
	lookForSetup(t, s)
	whole := func(r *http.Request) bool { return r.Header.Get("Range") == "" }
	for name, x := range map[string]struct {
		body []byte
		how  func(http.ResponseWriter, *http.Request, []byte) bool
	}{
		"nothing there":    {nil, plain},
		"bad signature":    {append(sign(update.Setup, 6, six), 'x'), plain},
		"damaged program":  {flipped, plain},
		"cut short":        {sign(update.Setup, 6, six)[:100_000], plain},
		"an older one":     {sign(update.Setup, 4, six), plain},
		"another program":  {sign("hms.exe", 6, six), plain},
		"a page, not this": {[]byte(strings.Repeat("<html>please sign in</html>", 50)), plain},
		"the line breaks": {sign(update.Setup, 6, six), func(w http.ResponseWriter, r *http.Request, b []byte) bool {
			if !whole(r) {
				return false
			}
			w.Header().Set("Content-Length", fmt.Sprint(len(b)))
			w.Write(b[:len(b)/3])
			panic(http.ErrAbortHandler)
		}},
		"down for a while": {sign(update.Setup, 6, six), func(w http.ResponseWriter, r *http.Request, b []byte) bool {
			w.WriteHeader(502)
			return true
		}},
	} {
		src.body.Store(x.body)
		src.how.Store(x.how)
		lookForSetup(t, s)
		w := httptest.NewRecorder()
		s.downloadSetup(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != 200 || w.Header().Get("ETag") != `"ghms-setup-5"` || !bytes.Equal(w.Body.Bytes(), five) {
			t.Errorf("%s: %d %s", name, w.Code, w.Header().Get("ETag"))
		}
	}
	src.body.Store(sign(update.Setup, 6, six))
	src.how.Store(plain)
	lookForSetup(t, s)
	offered(t, s, `"ghms-setup-6"`, six)
}

// The program can stop at any moment of saving. What a restart finds then:
// pieces, a whole file with a damaged end, or a name that lies.
func TestSetupFileAfterAStopWhileSaving(t *testing.T) {
	five, six := bytes.Repeat([]byte("five "), 60_000), bytes.Repeat([]byte("six "), 70_000)
	src, sign, start := releaseTest(t)
	dir := t.TempDir()
	rel := filepath.Join(dir, "releases")
	os.MkdirAll(rel, 0o700)
	put := func(name string, b []byte) {
		if err := os.WriteFile(filepath.Join(rel, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("GHMS-Setup.exe-5.signed", sign(update.Setup, 5, five))
	put("GHMS-Setup.exe-6.signed", sign(update.Setup, 6, six)[:200_000])
	put("GHMS-Setup.exe-9.signed", sign(update.Setup, 5, five)) // says 9, is 5
	put("GHMS-Setup.exe-x.signed", []byte("x"))
	piece := filepath.Join(rel, update.TempPrefix+"123")
	put(update.TempPrefix+"123", []byte("half"))
	os.Chtimes(piece, time.Now().Add(-48*time.Hour), time.Now().Add(-48*time.Hour))
	s := start(dir) // the source has nothing
	offered(t, s, `"ghms-setup-5"`, five)
	lookForSetup(t, s)
	offered(t, s, `"ghms-setup-5"`, five)
	src.body.Store(sign(update.Setup, 6, six))
	lookForSetup(t, s)
	offered(t, s, `"ghms-setup-6"`, six)
	if _, err := os.Stat(piece); !errors.Is(err, os.ErrNotExist) {
		t.Error("the old piece is still there", err)
	}
	if _, err := os.Stat(filepath.Join(rel, "GHMS-Setup.exe-5.signed")); err != nil {
		t.Error("the one before must stay", err)
	}
	// Someone deletes the file on offer: one answer says so, the next has it.
	os.Remove(filepath.Join(rel, "GHMS-Setup.exe-6.signed"))
	w := httptest.NewRecorder()
	s.downloadSetup(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 503 || w.Header().Get("Retry-After") == "" || w.Header().Get("Content-Disposition") != "" {
		t.Errorf("a file that is gone: %d %v", w.Code, w.Header())
	}
	s.setupReady()
	lookForSetup(t, s)
	offered(t, s, `"ghms-setup-6"`, six)
}

// Downloads in progress while versions change get one version, whole.
func TestSetupDownloadsWhileItChanges(t *testing.T) {
	src, sign, start := releaseTest(t)
	s := start(t.TempDir())
	made := func(v uint64) []byte { return bytes.Repeat([]byte(fmt.Sprintf("%08d", v)), 100_000) }
	src.body.Store(sign(update.Setup, 1, made(1)))
	lookForSetup(t, s)
	srv := httptest.NewServer(http.HandlerFunc(s.downloadSetup))
	defer srv.Close()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	var done atomic.Int32
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				res, err := http.Get(srv.URL)
				if err != nil {
					t.Error(err)
					return
				}
				b, err := io.ReadAll(res.Body)
				res.Body.Close()
				var v uint64
				fmt.Sscanf(res.Header.Get("ETag"), `"ghms-setup-%d"`, &v)
				if err != nil || res.StatusCode != 200 || !bytes.Equal(b, made(v)) {
					t.Errorf("version %d: %d, %d bytes, %v", v, res.StatusCode, len(b), err)
					return
				}
				done.Add(1)
			}
		}()
	}
	for v := uint64(2); v <= 12; v++ {
		src.body.Store(sign(update.Setup, v, made(v)))
		lookForSetup(t, s)
	}
	close(stop)
	wg.Wait()
	if done.Load() == 0 {
		t.Error("nothing was downloaded")
	}
	if left := setupsOnDisk(s.releasesDir()); len(left) != 2 || left[0] != 12 || left[1] != 11 {
		t.Error("kept", left)
	}
}

// The file hotels update from keeps the same promises.
func TestHotelUpdateFileSurvives(t *testing.T) {
	five, six := bytes.Repeat([]byte("five "), 60_000), bytes.Repeat([]byte("six "), 70_000)
	src, sign, start := releaseTest(t)
	dir := t.TempDir()
	s := start(dir)
	look := func(s *Server) (uint64, []byte) {
		s.releaseMu.Lock()
		if i, ok := s.releases["hms.exe"]; ok {
			i.checked = time.Time{}
			s.releases["hms.exe"] = i
		}
		s.releaseMu.Unlock()
		v, path := s.releaseFile(t.Context(), "hms.exe")
		b, _ := os.ReadFile(path)
		return v, b
	}
	want := func(s *Server, what string, v uint64, b []byte) {
		t.Helper()
		if got, file := look(s); got != v || !bytes.Equal(file, b) {
			t.Fatalf("%s: build %d, %d bytes; want %d", what, got, len(file), v)
		}
	}
	a5, a6 := sign("hms.exe", 5, five), sign("hms.exe", 6, six)
	src.body.Store(a5)
	want(s, "first", 5, a5)
	n := src.asked.Load()
	want(s, "nothing newer", 5, a5)
	if src.asked.Load() != n+1 {
		t.Error("the whole file was fetched again to learn nothing is newer")
	}
	src.body.Store(a6)
	for name, disk := range brokenDisks() {
		if name == "folder sync fails" || name == "other bytes than were sent" {
			continue // in place by then; each PC checks what it gets
		}
		s.releaseDisk = disk
		want(s, name, 5, a5)
	}
	s.releaseDisk = update.RealDisk
	want(s, "a good disk again", 6, a6)
	// A source that went back must not take hotels back, not even after a restart.
	src.body.Store(a5)
	want(start(dir), "an older source after a restart", 6, a6)
	os.Remove(filepath.Join(dir, "releases", "hms.exe.signed"))
	src.body.Store(a6)
	want(s, "the file was deleted", 6, a6)
}
