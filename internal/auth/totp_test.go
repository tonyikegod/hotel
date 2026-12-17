package auth

import (
	"testing"
	"time"
)

// The published test values (RFC 6238, appendix B, last six digits).
func TestTOTP(t *testing.T) {
	const secret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	for at, want := range map[int64]string{59: "287082", 1111111109: "081804", 1234567890: "005924", 20000000000: "353130"} {
		if got, err := TOTP(secret, at/30); err != nil || got != want {
			t.Errorf("at %d: %s %v, want %s", at, got, err, want)
		}
	}
	now := time.Unix(59, 0)
	step, ok := CheckTOTP(secret, "287082", now, 0)
	if !ok {
		t.Fatal("a right code was refused")
	}
	if _, ok := CheckTOTP(secret, "287082", now, step); ok {
		t.Error("a code must work only once")
	}
	if _, ok := CheckTOTP(secret, "287082", now.Add(5*time.Minute), 0); ok {
		t.Error("an old code must not work")
	}
}
