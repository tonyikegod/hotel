package update

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestInstallAndRollback(t *testing.T) {
	oldKey, oldBuild := PublicKey, Build
	t.Cleanup(func() { PublicKey, Build = oldKey, oldBuild })
	pub, secret, _ := ed25519.GenerateKey(nil)
	PublicKey = base64.StdEncoding.EncodeToString(pub)
	Build = "1"
	dir := t.TempDir()
	next := filepath.Join(dir, "pending")
	binary := func(version uint64, data string) []byte { return Sign(secret, Target(), version, []byte(data)) }
	damaged := binary(2, "new")
	damaged[len(damaged)-1] ^= 1
	for _, test := range []struct {
		bundle []byte
		want   string
	}{
		{damaged, "original"}, {binary(2, "new"), "new"}, {binary(3, "bad startup"), "bad startup,new"}, {binary(1, "old"), "new"}, {binary(4, "newer"), "newer"},
	} {
		if err := Write(next, test.bundle, 0600); err != nil {
			t.Fatal(err)
		}
		got := ""
		err := launch(dir, "original", func(path string, start func() error) error {
			if path == "original" {
				got += "original"
				return start()
			}
			data, _ := os.ReadFile(path)
			got += string(data)
			if string(data) == "bad startup" {
				got += ","
				return errors.New("failed")
			}
			return start()
		})
		if err != nil || got != test.want {
			t.Fatalf("want %s got %s err %v", test.want, got, err)
		}
	}
	b, _ := os.ReadFile(filepath.Join(dir, "previous"))
	if version, _, err := Verify(pub, Target(), b); err != nil || version != 2 {
		t.Fatal("previous missing")
	}
}

func TestFetchOfflineOrRedirect(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			t.Error("followed redirect")
		}
		http.Redirect(w, r, "/other", 302)
	}))
	for range 2 {
		if _, err := Fetch(context.Background(), s.Client(), s.URL, "example"); err == nil {
			t.Fatal("expected waiting")
		}
		s.Close()
	}
}
