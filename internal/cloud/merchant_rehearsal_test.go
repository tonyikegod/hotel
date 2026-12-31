package cloud

import (
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

type rehearsalFake struct {
	calls atomic.Int32
	reply rehearsalEvidence
}

func (f *rehearsalFake) begin(context.Context, rehearsalRoute) error {
	f.calls.Add(1)
	return context.DeadlineExceeded
}

func (f *rehearsalFake) verify(context.Context, rehearsalRoute) (rehearsalEvidence, error) {
	return f.reply, nil
}

func TestFrozenMerchantRehearsal(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "rehearsal.db")
	c, err := openControl(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if c != nil {
			c.close()
		}
	}()
	if _, err := c.db.Exec(rehearsalSchema); err != nil {
		t.Fatal(err)
	}
	r := rehearsalRoute{1, "hotel", "stay", "ref", "intent", "paystack", "merchant", "v1", "test", "NGN", 1001, "2026-12-31T00:00:00Z"}
	active, revoked := "v1", false
	f := &rehearsalFake{}
	m := merchantRehearsal{c.db, func(x rehearsalRoute, start bool) bool {
		return x.tenant == r.tenant && x.account == r.account && !revoked && (!start || x.version == active)
	}, f}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if m.start(ctx, r) == nil {
				t.Error("timeout reported success")
			}
		}()
	}
	wg.Wait()
	if f.calls.Load() != 1 {
		t.Fatal("checkout count", f.calls.Load())
	}
	c.close()
	c, err = openControl(path)
	if err != nil {
		t.Fatal(err)
	}
	m.db = c.db
	active = "v2"
	if m.start(ctx, r) == nil || m.check(ctx, 2, r.ref) == nil {
		t.Fatal("retired start or cross-tenant lookup")
	}
	for _, change := range []func(*rehearsalEvidence){
		func(e *rehearsalEvidence) { e.route.tenant++ },
		func(e *rehearsalEvidence) { e.route.kobo++ },
		func(e *rehearsalEvidence) { e.route.account = "platform" },
		func(e *rehearsalEvidence) { e.route.ref = "different" },
		func(e *rehearsalEvidence) { e.route.version = active },
		func(e *rehearsalEvidence) { e.route.currency = "USD" },
		func(e *rehearsalEvidence) { e.status = "pending" },
		func(e *rehearsalEvidence) { e.status = "failed" },
		func(e *rehearsalEvidence) { e.fee = 1002 },
	} {
		f.reply = rehearsalEvidence{r, "success", 10}
		change(&f.reply)
		if m.check(ctx, 1, r.ref) == nil {
			t.Fatal("accepted inconsistent evidence")
		}
	}
	var n int
	if err := m.db.QueryRow("SELECT count(*) FROM rehearsal_verified").Scan(&n); err != nil || n != 0 {
		t.Fatal("unverified observation persisted", err)
	}
	f.reply = rehearsalEvidence{r, "success", 10}
	for range 2 {
		if err := m.check(ctx, 1, r.ref); err != nil {
			t.Fatal(err)
		}
	}
	f.reply.fee++
	if m.check(ctx, 1, r.ref) == nil {
		t.Fatal("fee changed")
	}
	revoked = true
	f.reply.fee--
	if m.check(ctx, 1, r.ref) == nil || f.calls.Load() != 1 {
		t.Fatal("revoked version accepted or new charge attempted")
	}
	if _, err := m.db.Exec("UPDATE rehearsal_attempt SET version='v2'"); err == nil {
		t.Fatal("changed frozen route")
	}
}
