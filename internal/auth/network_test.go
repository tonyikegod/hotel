package auth

import (
	"fmt"
	"testing"
	"time"
)

func TestOneNetworkCountsAsOne(t *testing.T) {
	for in, want := range map[string]string{
		"102.89.1.7": "102.89.1.7", "::ffff:102.89.1.7": "102.89.1.7", "not an address": "not an address", "": "",
		"2001:db8:1:2::1": "2001:db8:1:2::/64", "2001:db8:1:2:ffff:ffff:ffff:ffff": "2001:db8:1:2::/64", "2001:db8:1:3::1": "2001:db8:1:3::/64", "fe80::1%eth0": "fe80::/64",
	} {
		if got := Network(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// A flood of made-up names can't use up the memory, and somebody who is
// locked out stays so through an ordinary one.
func TestThrottleHasAnEnd(t *testing.T) {
	th := NewThrottle(3, time.Hour)
	for i := range mostKeys + 5000 {
		th.Fail(fmt.Sprint("name", i))
	}
	if n := len(th.keys); n > mostKeys {
		t.Errorf("%d kept", n)
	}
	now := time.Now().Add(2 * time.Hour)
	th.SetClock(func() time.Time { return now })
	for range 3 {
		th.Fail("locked")
	}
	if len(th.keys) > 2 {
		t.Errorf("old ones are not forgotten: %d", len(th.keys))
	}
	if th.Wait("locked") == 0 {
		t.Error("not locked")
	}
}
