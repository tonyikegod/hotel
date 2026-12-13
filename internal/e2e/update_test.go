package e2e

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
