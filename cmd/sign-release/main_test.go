package main

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestSigningSecretStaysPrivate(t *testing.T) {
	seed := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", 32)))
	for _, secret := range []string{seed, "bad-seed-value"} {
		if err := sign(secret, "invalid", "1", t.TempDir()); err == nil || strings.Contains(err.Error(), secret) {
			t.Fatalf("signer should reject input with a generic message")
		}
	}
}
