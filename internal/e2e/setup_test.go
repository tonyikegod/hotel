package e2e

import (
	"context"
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
	"sync/atomic"
	"testing"
	"time"

	"hms/internal/cloud"
	"hms/internal/edge"
	"hms/internal/hotel"
	"hms/internal/update"
)

func ownerOf(t *testing.T, base, slug string) *client {
	t.Helper()
	c := &client{t: t, base: base}
	c.token = c.must("POST", "/owner/api/login", map[string]string{"email": slug + "@example.com", "password": "owner-password"})["token"].(string)
	return c
}

// Each thing that can go wrong while connecting says which it was, and
// leaves the folder as it found it (T240).
func TestConnectingSaysWhatWentWrong(t *testing.T) {
	ts, _ := startCloud(t)
	code := signup(t, ts.URL, "setupinn", "edge")
	ctx := context.Background()
	try := func(url, code, password string, restore bool, dir string) error {
		s, err := edge.New(ctx, edge.Config{DataDir: dir, CloudURL: url, PairCode: code, AdminPassword: password, Restore: restore})
		if err == nil {
			s.Close()
		}
		return err
	}
	dir := filepath.Join(t.TempDir(), "new", "data")
	clean := func(what string) {
		t.Helper()
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: something was left behind", what)
		}
	}
	early := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			t.Error("the code was sent although the clock is wrong")
		}
		w.Header().Set("Date", time.Now().Add(-3*time.Hour).UTC().Format(http.TimeFormat))
	}))
	defer early.Close()
	portal := httptest.NewServer(http.NotFoundHandler())
	defer portal.Close()
	for _, x := range []struct{ url, code, password, why string }{
		{ts.URL, "AAAA-AAAA", "admin-password", edge.WhyCodeWrong},
		{ts.URL, code, "short", edge.WhyPassword},
		{early.URL, code, "admin-password", edge.WhyClock},
		{portal.URL, code, "admin-password", edge.WhyUnreachable},
		{"http://127.0.0.1:1", code, "admin-password", edge.WhyUnreachable},
	} {
		if err := try(x.url, x.code, x.password, false, dir); edge.Why(err) != x.why {
			t.Errorf("%s with %s: %q, want %q (%v)", x.url, x.code, edge.Why(err), x.why, err)
		}
		clean(x.why)
	}
	// None of those used the code up. It works however it is typed.
	if err := try(ts.URL, " "+strings.ToLower(strings.Replace(code, "-", " ", 1))+" ", "admin-password", false, dir); err != nil {
		t.Fatal(err)
	}
	found, err := hotel.Look(ctx, filepath.Join(dir, "hotel.db"))
	if err != nil || !found.Linked || found.Restoring || found.Staff != 1 || found.Newer || found.ShiftOpen || found.Hotel != "Hotel setupinn" {
		t.Fatalf("%+v %v", found, err)
	}
	other := filepath.Join(t.TempDir(), "data")
	if err := try(ts.URL, code, "admin-password", false, other); edge.Why(err) != edge.WhyCodeUsed {
		t.Fatalf("a used code: %v", err)
	}
}

// A line that breaks while a replacement computer brings the records costs
// nothing: the next try goes on, without a code, and never starts empty.
func TestRestoreGoesOnAfterACut(t *testing.T) {
	ts, _ := startCloud(t)
	code := signup(t, ts.URL, "cutinn", "edge")
	first := startEdge(t, t.TempDir(), ts.URL, code)
	desk := staffLogin(t, first.http.URL, "admin", "admin-password")
	desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000})
	eventually(t, "uploaded", func() bool {
		return desk.must("GET", "/api/v1/status", nil)["changes_waiting_upload"] == float64(0)
	})
	first.stop()
	code = ownerOf(t, ts.URL, "cutinn").must("POST", "/owner/api/pairing-code", nil)["code"].(string)

	var cut atomic.Bool
	cut.Store(true)
	line := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if cut.Load() && strings.HasSuffix(r.URL.Path, "/snapshot") {
			return nil, errors.New("the line was cut")
		}
		return http.DefaultTransport.RoundTrip(r)
	})}
	dir := t.TempDir()
	cfg := edge.Config{DataDir: dir, CloudURL: ts.URL, PairCode: code, Restore: true, AdminPassword: "first-password", Client: line}
	_, err := edge.New(context.Background(), cfg)
	if edge.Why(err) != edge.WhyRestore {
		t.Fatalf("a cut restore: %v", err)
	}
	// Started as it is, it must not become an empty hotel.
	if s, err := edge.New(context.Background(), edge.Config{DataDir: dir, Client: line}); err == nil {
		s.Close()
		t.Fatal("it started without the hotel's records")
	}
	if f, err := hotel.Look(context.Background(), filepath.Join(dir, "hotel.db")); err != nil || !f.Restoring || !f.Linked {
		t.Fatalf("%+v %v", f, err)
	}
	cut.Store(false)
	cfg.PairCode, cfg.AdminPassword = "", "second-password"
	s, err := edge.New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()
	if s.AdminName != "admin" {
		t.Fatal(s.AdminName)
	}
	again := staffLogin(t, srv.URL, "admin", "second-password")
	if raw := again.must("GET", "/api/v1/room-types", nil)["raw"].(string); !strings.Contains(raw, "Standard") {
		t.Fatal("the records did not come", raw)
	}
	if code, _ := (&client{t: t, base: srv.URL}).call("GET", "/healthz", nil); code != 200 {
		t.Fatal("setup can't tell that this is our program", code)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The setup file on ghms.ng: checked first, resumable, limited, and swapped
// without cutting anyone off.
func TestWindowsSetupDownload(t *testing.T) {
	key, secret, _ := ed25519.GenerateKey(nil)
	beforeKey := update.PublicKey
	t.Cleanup(func() { update.PublicKey = beforeKey })
	update.PublicKey = base64.StdEncoding.EncodeToString(key)
	program := []byte(strings.Repeat("the setup program ", 1_500_000)) // 27 MB: more than the line holds
	var serve atomic.Value
	serve.Store([]byte(nil))
	var asked atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := serve.Load().([]byte)
		if r.URL.Path != "/GHMS-Setup.exe.signed" || b == nil {
			http.NotFound(w, r)
			return
		}
		asked.Add(1)
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(string(b)))
	}))
	defer origin.Close()
	data := t.TempDir()
	start := func() (*httptest.Server, func()) {
		c, err := cloud.New(cloud.Config{DataDir: data, PublicURL: "https://ghms.ng", BaseDomain: "ghms.ng", Secret: strings.Repeat("s", 40), OTP: fakeCodes(t), ReleaseSource: origin.URL})
		if err != nil {
			t.Fatal(err)
		}
		ts := httptest.NewServer(c)
		return ts, func() { ts.Close(); c.Close() }
	}
	get := func(base, rng, tag string) (*http.Response, string) {
		t.Helper()
		req, _ := http.NewRequest("GET", base+"/download/windows", nil)
		if rng != "" {
			req.Header.Set("Range", rng)
			req.Header.Set("If-Range", tag)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res, string(b)
	}
	ready := func(base string, version int) {
		t.Helper()
		eventually(t, fmt.Sprint("version ", version, " on offer"), func() bool {
			res, _ := get(base, "", "")
			return res.StatusCode == 200 && res.Header.Get("ETag") == fmt.Sprintf(`"ghms-setup-%d"`, version)
		})
	}

	// Nothing released, then something with a bad signature: no file, and a
	// sentence that says what to do.
	for _, bad := range [][]byte{nil, append(update.Sign(secret, update.Setup, 5, program), 'x'), update.Sign(secret, "hms.exe", 5, program)} {
		serve.Store(bad)
		ts, stop := start()
		get(ts.URL, "", "")
		time.Sleep(150 * time.Millisecond)
		res, body := get(ts.URL, "", "")
		if res.StatusCode != 503 || !strings.Contains(body, "The Windows setup is not ready yet. Contact us and we will help you.") || res.Header.Get("Content-Disposition") != "" {
			t.Fatalf("no release: %d %s", res.StatusCode, body)
		}
		stop()
	}
	serve.Store(update.Sign(secret, update.Setup, 5, program))
	ts, stop := start()
	ready(ts.URL, 5)
	res, body := get(ts.URL, "", "")
	if body != string(program) || !strings.Contains(res.Header.Get("Content-Disposition"), "GHMS-Setup.exe") || res.ContentLength != int64(len(program)) {
		t.Fatalf("%d bytes of %d", len(body), len(program))
	}
	tag := res.Header.Get("ETag")
	if res, body = get(ts.URL, "bytes=1000000-", tag); res.StatusCode != 206 || body != string(program[1_000_000:]) {
		t.Fatalf("going on where it stopped: %d, %d bytes", res.StatusCode, len(body))
	}
	// Many at once from one address wait their turn, and a slow one keeps its place.
	var slow []*http.Response
	for range 4 {
		res, err := http.Get(ts.URL + "/download/windows")
		if err != nil {
			t.Fatal(err)
		}
		slow = append(slow, res)
	}
	if res, body = get(ts.URL, "", ""); res.StatusCode != 503 || res.Header.Get("Retry-After") == "" || !strings.Contains(body, "few minutes") {
		t.Fatalf("a fifth at once: %d", res.StatusCode)
	}
	stop2 := func() {
		for _, r := range slow {
			r.Body.Close()
		}
	}
	defer stop2()
	n := asked.Load()
	stop2()
	stop()

	// After a restart the checked copy is there at once, without the source.
	serve.Store([]byte(nil))
	ts, stop = start()
	if res, body = get(ts.URL, "", ""); res.StatusCode != 200 || body != string(program) || asked.Load() != n {
		t.Fatalf("after a restart: %d", res.StatusCode)
	}
	stop()
	// A newer one takes over; asking for the rest of the old one starts again.
	newer := []byte("newer " + string(program))
	serve.Store(update.Sign(secret, update.Setup, 6, newer))
	ts, stop = start()
	defer stop()
	ready(ts.URL, 6)
	if res, body = get(ts.URL, "bytes=1000000-", tag); res.StatusCode != 200 || body != string(newer) {
		t.Fatalf("the rest of an older version: %d", res.StatusCode)
	}
	// The one before is kept to fall back on (T241); anything older goes.
	eventually(t, "two copies kept", func() bool {
		left, _ := filepath.Glob(filepath.Join(data, "releases", "GHMS-Setup.exe-*.signed"))
		return len(left) == 2
	})
}

// Only a hotel with its own computer sees the download, and the logo opens
// on a hotel's own address (T240).
func TestWhoSeesTheSetup(t *testing.T) {
	s, err := cloud.New(cloud.Config{DataDir: t.TempDir(), PublicURL: "https://ghms.test", BaseDomain: "ghms.test", Secret: strings.Repeat("s", 40), OTP: fakeCodes(t)})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s)
	t.Cleanup(func() { ts.Close(); s.Close() })
	signup(t, ts.URL, "ownpc", "edge")
	signup(t, ts.URL, "nopc", "cloud")
	st := ownerOf(t, ts.URL, "ownpc").must("GET", "/owner/api/status", nil)["setup"].(map[string]any)
	if st["ready"] != false || st["paired"] != false || !strings.HasSuffix(st["url"].(string), "/download/windows") {
		t.Fatal(st)
	}
	if st := ownerOf(t, ts.URL, "nopc").must("GET", "/owner/api/status", nil)["setup"]; st != nil {
		t.Fatal("a cloud-only hotel is told about it", st)
	}
	for path, want := range map[string]bool{"/platform_web/logo.svg": true, "/platform_web/app.css": false, "/admin/": false, "/download/windows": false} {
		req, _ := http.NewRequest("GET", ts.URL+path, nil)
		req.Host = "ownpc.ghms.test"
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if (res.StatusCode == 200) != want {
			t.Errorf("%s on a hotel's address: %d", path, res.StatusCode)
		}
	}
}
