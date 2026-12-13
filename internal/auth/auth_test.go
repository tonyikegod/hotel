package auth

import (
	"strings"
	"testing"
	"time"
)

func TestRotatingTheSecret(t *testing.T) {
	oldKey, newKey := strings.Repeat("o", 32), strings.Repeat("n", 32)
	before, _ := NewSigner(oldKey)
	token := before.Sign(Claims{Kind: "owner", TenantID: 7, UserID: 1}, time.Hour)

	// During the rotation the old session still works and new ones use the new key.
	during, err := NewSigner(newKey, oldKey)
	if err != nil {
		t.Fatal(err)
	}
	if c, err := during.Verify(token); err != nil || c.TenantID != 7 {
		t.Fatalf("old session during rotation: %v %+v", err, c)
	}
	fresh := during.Sign(Claims{Kind: "owner", TenantID: 7, UserID: 1}, time.Hour)
	if _, err := before.Verify(fresh); err == nil {
		t.Fatal("a new token was signed with the old secret")
	}
	// After the old secret is removed, old sessions end.
	after, _ := NewSigner(newKey)
	if _, err := after.Verify(token); err == nil {
		t.Fatal("old session still works after the rotation finished")
	}
	if _, err := after.Verify(fresh); err != nil {
		t.Fatalf("new session: %v", err)
	}
	if _, err := NewSigner(newKey, "short"); err == nil {
		t.Fatal("a short previous secret was accepted")
	}
	// A tampered token fails against every key.
	if _, err := during.Verify(strings.Replace(token, ".", "x.", 1)); err == nil {
		t.Fatal("tampered token accepted")
	}
}

func TestThrottle(t *testing.T) {
	now := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
	th := NewThrottle(3, 10*time.Minute)
	th.SetClock(func() time.Time { return now })
	for i := 0; i < 3; i++ {
		if w := th.Wait("ip|1.2.3.4"); w != 0 {
			t.Fatalf("blocked after %d failures", i)
		}
		th.Fail("ip|1.2.3.4")
	}
	if w := th.Wait("ip|1.2.3.4"); w != 10*time.Minute {
		t.Fatalf("wait after 3 failures: %v", w)
	}
	if w := th.Wait("ip|5.6.7.8"); w != 0 {
		t.Fatal("another address was blocked")
	}
	now = now.Add(4 * time.Minute)
	if w := th.Wait("ip|1.2.3.4"); w != 6*time.Minute {
		t.Fatalf("wait 4 minutes later: %v", w)
	}
	now = now.Add(6*time.Minute + time.Second)
	if w := th.Wait("ip|1.2.3.4"); w != 0 {
		t.Fatalf("still blocked after the window: %v", w)
	}
	th.Fail("user|ada")
	th.Clear("user|ada")
	if th.keys["user|ada"] != nil {
		t.Fatal("clear kept the key")
	}
}
