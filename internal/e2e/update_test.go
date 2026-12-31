package e2e

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"hms/internal/cloud"
	"hms/internal/edge"
	"hms/internal/update"
)

func TestPairedPCUpdatesFromVPS(t *testing.T) {
	key, secret, _ := ed25519.GenerateKey(nil)
	beforeKey, beforeBuild := update.PublicKey, update.Build
	t.Cleanup(func() { update.PublicKey, update.Build = beforeKey, beforeBuild })
	update.PublicKey = base64.StdEncoding.EncodeToString(key)
	update.Build = "2"
	var hits atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/"+update.Setup+".signed" && r.Header.Get("Authorization") == "" {
			http.NotFound(w, r) // the Windows setup file is looked for too (T240)
			return
		}
		if r.URL.Path != "/"+update.Target()+".signed" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected source request")
		}
		hits.Add(1)
		w.Write(update.Sign(secret, update.Target(), 3, []byte("release")))
	}))
	defer origin.Close()
	c, err := cloud.New(cloud.Config{DataDir: t.TempDir(), Secret: strings.Repeat("s", 40), OTP: fakeCodes(t), ReleaseSource: origin.URL})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ts := httptest.NewServer(c)
	defer ts.Close()
	for _, name := range []string{"rosewater", "springwater"} {
		dir := t.TempDir()
		var restarted atomic.Bool
		pc, err := edge.New(context.Background(), edge.Config{DataDir: dir, AdminPassword: "admin-password", CloudURL: ts.URL, PairCode: signup(t, ts.URL, name, "edge"), Restart: func() { restarted.Store(true) }})
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(pc)
		desk := staffLogin(t, srv.URL, "admin", "admin-password")
		desk.must("POST", "/api/v1/computer/update", map[string]string{})
		srv.Close()
		pc.Close()
		bundle, err := os.ReadFile(filepath.Join(update.Folder(dir), "pending"))
		if err != nil || !restarted.Load() {
			t.Fatal("update not staged", err)
		}
		id, _, err := update.Verify(key, update.Target(), bundle)
		if err != nil || id != 3 {
			t.Fatal("wrong version")
		}
	}
	if hits.Load() != 1 {
		t.Fatal("VPS did not cache the signed release")
	}
}

// A release is about 25 MB and up to 200 hotels may fetch it on the same
// night. The VPS must stream it from disk, not load it per hotel.
func TestReleaseDownloadsStreamFromDisk(t *testing.T) {
	key, secret, _ := ed25519.GenerateKey(nil)
	beforeKey, beforeBuild := update.PublicKey, update.Build
	t.Cleanup(func() { update.PublicKey, update.Build = beforeKey, beforeBuild })
	update.PublicKey = base64.StdEncoding.EncodeToString(key)
	update.Build = "2"
	const size = 8 << 20
	bundle := update.Sign(secret, update.Target(), 3, make([]byte, size))
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(bundle) }))
	defer origin.Close()
	c, err := cloud.New(cloud.Config{DataDir: t.TempDir(), Secret: strings.Repeat("s", 40), OTP: fakeCodes(t), ReleaseSource: origin.URL})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ts := httptest.NewServer(c)
	defer ts.Close()
	pc, err := edge.New(context.Background(), edge.Config{DataDir: t.TempDir(), AdminPassword: "admin-password", CloudURL: ts.URL, PairCode: signup(t, ts.URL, "streamhotel", "edge")})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	token, err := pc.Hotel.Meta(context.Background(), "edge_token")
	if err != nil || token == "" {
		t.Fatal("not paired", err)
	}
	get := func(after string) (int, int64) {
		t.Helper()
		req, _ := http.NewRequest("GET", ts.URL+update.Path+update.Target()+"?after="+after, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		n, _ := io.Copy(io.Discard, res.Body)
		return res.StatusCode, n
	}
	if code, n := get("0"); code != 200 || n != int64(len(bundle)) { // first request fetches and caches
		t.Fatal(code, n)
	}
	if code, _ := get("3"); code != http.StatusNoContent {
		t.Fatal("up-to-date hotel should get 204, got", code)
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for range 10 {
		if code, n := get("2"); code != 200 || n != int64(len(bundle)) {
			t.Fatal(code, n)
		}
		get("3")
	}
	runtime.ReadMemStats(&after)
	if used := after.TotalAlloc - before.TotalAlloc; used > 2*size {
		t.Fatalf("10 downloads and 10 checks allocated %d MB; the release must be streamed from disk", used>>20)
	}
}
