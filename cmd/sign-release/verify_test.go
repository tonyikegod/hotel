package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"hms/internal/update"
)

func TestArtifactVerification(t *testing.T) {
	target := update.Target()
	if !update.Supported(target) {
		t.Skip("test binary is not on a supported release target")
	}
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	bundle := update.Sign(key, target, 42, raw)
	if err := verifyArtifact(pub, target, 42, raw, bundle); err != nil {
		t.Fatal(err)
	}
	changed := append([]byte(nil), raw...)
	changed[len(changed)/2] ^= 1
	other := "hms-linux-arm64"
	if target == other {
		other = "hms.exe"
	}
	wrongKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		key    ed25519.PublicKey
		target string
		build  uint64
		raw    []byte
		bundle []byte
	}{
		{"raw mismatch", pub, target, 42, changed, bundle},
		{"wrong key", wrongKey, target, 42, raw, bundle},
		{"wrong build", pub, target, 43, raw, bundle},
		{"wrong architecture even when signed", pub, other, 42, raw, update.Sign(key, other, 42, raw)},
		{"invalid binary even when signed", pub, target, 42, []byte("not a binary"), update.Sign(key, target, 42, []byte("not a binary"))},
		{"truncated signature", pub, target, 42, raw, bundle[:len(bundle)-1]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := verifyArtifact(tc.key, tc.target, tc.build, tc.raw, tc.bundle); err == nil {
				t.Fatal("invalid release accepted")
			}
		})
	}
}

func TestOversizedReleaseRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "oversized")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(update.MaxSize + 1); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := readRelease(path); err == nil {
		t.Fatal("oversized artifact accepted")
	}
}

// A release without the Windows setup file is not a whole one (T240).
func TestReleaseNeedsTheSetupFile(t *testing.T) {
	if err := verifyArtifact(make([]byte, 32), update.Setup, 1, nil, nil); err == nil {
		t.Fatal("an unsigned setup file was accepted")
	}
	dir := t.TempDir()
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	if err := verifyRelease(base64.StdEncoding.EncodeToString(pub), "1", dir, update.Setup); err == nil {
		t.Fatal("an empty release was accepted")
	}
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	raw := []byte("MZ the hotel program")
	if _, _, err := update.Verify(pub, update.Setup, update.Sign(key, "hms.exe", 1, raw)); err == nil {
		t.Fatal("a program passed for the setup file")
	}
	if v, got, err := update.Verify(pub, update.Setup, update.Sign(key, update.Setup, 7, raw)); err != nil || v != 7 || !bytes.Equal(got, raw) {
		t.Fatal(v, err)
	}
}

// Only the isolated PR rehearsal supplies cross-built binaries. The ephemeral
// test key is never printed, exported, published or reused by a release.
func TestReleaseRehearsal(t *testing.T) {
	dir := os.Getenv("HMS_RELEASE_REHEARSAL_DIR")
	if dir == "" {
		t.Skip("cross-built rehearsal artifacts not supplied")
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	public := base64.StdEncoding.EncodeToString(pub)
	secret := base64.StdEncoding.EncodeToString(key.Seed())
	if err := sign(secret, public, "42", dir); err != nil {
		t.Fatal(err)
	}
	if err := verifyRelease(public, "42", dir); err != nil {
		t.Fatal(err)
	}
}
