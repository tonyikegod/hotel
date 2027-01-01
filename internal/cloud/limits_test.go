package cloud

import (
	"context"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"hms/internal/auth"
)

// One visitor has billions of IPv6 addresses; together they get one
// visitor's tries (T241).
func TestManyAddressesOfOneVisitorCountAsOne(t *testing.T) {
	s, _ := outboxServer(t, nil, nil)
	allowed := 0
	for i := range 50 {
		r := httptest.NewRequest("POST", "/owner/api/login", nil)
		r.RemoteAddr = fmt.Sprintf("[2001:db8:1:2::%x]:443", i+1)
		if s.limiter.allow("login|" + s.network(r)) {
			allowed++
		}
	}
	if allowed != s.limiter.n {
		t.Errorf("%d tries from one network, want %d", allowed, s.limiter.n)
	}
	r := httptest.NewRequest("POST", "/", nil)
	r.RemoteAddr = "[2001:db8:1:3::1]:443"
	if !s.limiter.allow("login|" + s.network(r)) {
		t.Error("the neighbour is locked out too")
	}
}

// Many new visitors at once neither fill the memory nor slow each other down.
func TestLimiterUnderAFlood(t *testing.T) {
	l := newRateLimiter(8, time.Minute)
	for i := range limiterMost {
		l.allow(fmt.Sprint("x|", i))
	}
	began := time.Now()
	const more = 2000
	for i := range more {
		l.allow(fmt.Sprint("y|", i))
	}
	took := time.Since(began)
	t.Logf("%v a request with %d visitors remembered", took/more, limiterMost)
	if took > 2*time.Second {
		t.Errorf("%d requests took %v", more, took)
	}
	if len(l.hits) > limiterMost {
		t.Errorf("%d remembered", len(l.hits))
	}
}

// The time a wrong sign-in takes doesn't say whether the login exists.
func TestSignInTimeSaysNothing(t *testing.T) {
	was := auth.Iterations
	auth.Iterations = 200_000
	defer func() { auth.Iterations = was }()
	s, _ := outboxServer(t, nil, nil)
	ctx := context.Background()
	hash, err := auth.HashPassword("right-password")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.control.db.Exec(`INSERT INTO owners(tenant_id,email,pass_hash,created_at) VALUES(7,'real@x.example',?,?)`, hash, stamp(time.Now())); err != nil {
		t.Fatal(err)
	}
	admin(t, s, "boss@x.example", "super")
	auth.CheckNobody("x")                                    // made once
	s.control.db.Exec(`UPDATE admins SET pass_hash=?`, hash) // as strong as in real life
	least := func(f func()) time.Duration {
		best := time.Hour
		for range 5 {
			a := time.Now()
			f()
			best = min(best, time.Since(a))
		}
		return best
	}
	for name, f := range map[string]func(string){
		"owner": func(who string) { s.control.CheckOwner(ctx, who, "wrong-password") },
		"admin": func(who string) { s.control.CheckAdmin(ctx, who, "wrong-password") },
	} {
		real := map[string]string{"owner": "real@x.example", "admin": "boss@x.example"}[name]
		known, unknown := least(func() { f(real) }), least(func() { f("nobody@x.example") })
		t.Log(name, known, unknown)
		if unknown < known/2 {
			t.Errorf("%s: %v for a login that exists, %v for one that doesn't", name, known, unknown)
		}
	}
}
