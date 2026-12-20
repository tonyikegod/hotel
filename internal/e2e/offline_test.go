package e2e

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// T99: a hotel's internet goes down for a long spell. The desk keeps
// working: bookings, check-ins and payments, then the hotel PC is restarted
// while still offline, and more work is done. When the internet returns,
// every change reaches the VPS copy once: the owner sees the same bookings
// and the same money as the hotel PC, to the kobo, with nothing doubled.
func TestLongOutageThenSyncOnce(t *testing.T) {
	ts, _ := startCloud(t)
	code := signup(t, ts.URL, "outage", "edge")

	// The hotel's internet: a line that can be cut.
	var down atomic.Bool
	target, _ := url.Parse(ts.URL)
	rp := httputil.NewSingleHostReverseProxy(target)
	line := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			hj, ok := w.(http.Hijacker)
			if ok {
				if c, _, err := hj.Hijack(); err == nil {
					c.Close() // the connection just drops, as when the router loses its signal
					return
				}
			}
			http.Error(w, "no route", http.StatusBadGateway)
			return
		}
		rp.ServeHTTP(w, r)
	}))
	defer line.Close()

	dir := t.TempDir()
	pc := startEdge(t, dir, line.URL, code)
	login := func(base string) *client {
		c := &client{t: t, base: base}
		c.token = c.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "admin-password"})["token"].(string)
		return c
	}
	desk := login(pc.http.URL)
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000, "capacity": 2})
	rooms := []any{}
	for i := range 6 {
		rooms = append(rooms, desk.must("POST", "/api/v1/rooms", map[string]any{"number": fmt.Sprint(101 + i), "room_type_id": rt["id"], "active": true})["id"])
	}
	today := desk.must("GET", "/api/v1/me", nil)["today"].(string)
	owner := ownerLogin(t, ts.URL, "outage")
	eventually(t, "hotel online", func() bool { _, st := owner.call("GET", "/owner/api/status", nil); return st["online"] == true })

	work := func(c *client, from, to int, tag string) int64 {
		var sum int64
		for i := from; i < to; i++ {
			b := c.must("POST", "/api/v1/bookings", map[string]any{"room_id": rooms[i], "check_in": today, "check_out": addDate(t, today, 1),
				"check_in_now": true, "guest": map[string]any{"name": fmt.Sprintf("Offline guest %d", i), "phone": fmt.Sprintf("0803222000%d", i)}})
			kobo := int64(1000000 + 111*i)
			for range 2 { // tapped twice on a slow screen
				c.must("POST", "/api/v1/bookings/"+b["ref"].(string)+"/folio", map[string]any{"kind": "payment", "method": "cash",
					"amount_kobo": kobo, "request_id": fmt.Sprintf("%s-%d", tag, i)})
			}
			sum += kobo
		}
		return sum
	}

	// The line is cut. The desk keeps working.
	down.Store(true)
	eventually(t, "hotel shown offline", func() bool { _, st := owner.call("GET", "/owner/api/status", nil); return st["online"] == false })
	sum := work(desk, 0, 3, "a")
	// Power cut: the hotel PC restarts, still without internet.
	pc.stop()
	pc = startEdge(t, dir, "", "")
	desk = login(pc.http.URL)
	sum += work(desk, 3, 6, "b")
	if st := desk.must("GET", "/api/v1/status", nil); st["online"] == true {
		t.Fatalf("hotel PC thinks it is online with the line cut: %v", st)
	}

	// The line comes back, but flaps on and off while the changes are being
	// sent (an unstable connection cuts pushes in the middle).
	for i := range 20 {
		down.Store(i%2 == 1)
		time.Sleep(30 * time.Millisecond)
	}
	down.Store(false)
	from, to := today, addDate(t, today, 1)
	eventually(t, "owner sees all offline payments", func() bool {
		_, rep := owner.call("GET", "/owner/api/report?from="+from+"&to="+to, nil)
		p, _ := rep["payments"].(map[string]any)
		cash, _ := p["cash"].(float64)
		return int64(cash) == sum
	})
	deskRep := desk.must("GET", "/api/v1/reports/payments?from="+from+"&to="+to, nil)
	if int64(deskRep["total_kobo"].(float64)) != sum {
		t.Fatalf("hotel PC payments %v, meant %d", deskRep["total_kobo"], sum)
	}
	ob := owner.callList(t, "/owner/api/bookings?from="+from+"&to="+to)
	if len(ob) != 6 {
		t.Fatalf("owner sees %d bookings, want 6", len(ob))
	}
	for _, b := range ob {
		if !strings.HasPrefix(b.(map[string]any)["guest"].(map[string]any)["name"].(string), "Offline guest") {
			t.Fatalf("unexpected booking %v", b)
		}
	}
	// And it stays right: nothing applied twice after more polling.
	eventually(t, "hotel online again", func() bool { _, st := owner.call("GET", "/owner/api/status", nil); return st["online"] == true })
	_, rep := owner.call("GET", "/owner/api/report?from="+from+"&to="+to, nil)
	if int64(rep["payments"].(map[string]any)["cash"].(float64)) != sum {
		t.Fatalf("after reconnecting the owner sees %v, meant %d", rep["payments"], sum)
	}
}
