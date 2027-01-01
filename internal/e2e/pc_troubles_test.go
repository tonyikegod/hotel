package e2e

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"hms/internal/cloud"
	"hms/internal/store"
)

// The hotel computer answers every poll, so the hotel is "online", but its
// records have stopped reaching the VPS (T241). Before, nobody at the hotel's
// dashboard was told. Now the owner sees it, is told once, and is told when it
// is over; and when the computer goes off, booking stops and the owner hears.
func TestOwnerHearsWhatIsWrongWithTheHotelComputer(t *testing.T) {
	tg := newFakeTelegram(t)
	dir := t.TempDir()
	const told = 1500 * time.Millisecond // in real life 10 minutes
	ts := httptest.NewServer(nil)
	s, err := cloud.New(cloud.Config{OTP: fakeCodes(t), DataDir: dir, PublicURL: ts.URL, Secret: strings.Repeat("s", 40), Lease: lease, PollWait: pollWait, RPCTimeout: 3 * time.Second,
		Telegram: &cloud.Telegram{Token: "TOKEN", BaseURL: tg.srv.URL}, AlertEvery: 50 * time.Millisecond, OfflineAlertAfter: told, SummaryAt: 23 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = s
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	t.Cleanup(func() { cancel(); ts.Close(); s.Close() })
	code := signup(t, ts.URL, "stuck", "edge")
	signup(t, ts.URL, "nextdoor", "edge")
	owner, other := ownerLogin(t, ts.URL, "stuck"), ownerLogin(t, ts.URL, "nextdoor")
	owner.must("POST", "/owner/api/settings", map[string]any{"telegram_chat_id": "5550001"})
	status := func(c *client) map[string]any { return c.must("GET", "/owner/api/status", nil) }
	troubles := func(c *client) []any { l, _ := status(c)["pc_troubles"].([]any); return l }
	pcDir := t.TempDir()
	pc := startEdge(t, pcDir, ts.URL, code)
	desk := login(t, pc.http.URL, "admin", "admin-password")
	desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2000000})
	seq := func() float64 { n, _ := status(owner)["replica_seq"].(float64); return n }
	eventually(t, "the first copy", func() bool { return seq() > 0 })
	eventually(t, "online", func() bool { return status(owner)["online"] == true })
	if l := troubles(owner); len(l) != 0 {
		t.Fatalf("all is well, yet: %v", l)
	}

	// The VPS copy is ahead of the PC, as when an old PC or an old backup is
	// put back: the PC stops sending, on purpose, to keep both copies safe.
	pc.stop()
	id := int64(status(owner)["tenant"].(map[string]any)["id"].(float64))
	db, err := store.Open(filepath.Join(dir, "tenants", strconv.FormatInt(id, 10)+".db"))
	if err != nil {
		t.Fatal(err)
	}
	was := seq()
	set := func(n string) {
		t.Helper()
		if _, err := db.Exec(`UPDATE meta SET value=? WHERE key='replica_seq'`, n); err != nil {
			t.Fatal(err)
		}
	}
	set("999999")
	pc = startEdge(t, pcDir, ts.URL, "")
	began := time.Now()
	eventually(t, "the owner's dashboard says so", func() bool { return len(troubles(owner)) == 1 })
	shown := time.Since(began)
	if s := status(owner); s["online"] != true {
		t.Fatal("the hotel should be connected, or this proves nothing")
	}
	if l := troubles(other); len(l) != 0 {
		t.Fatalf("another hotel sees it: %v", l)
	}
	eventually(t, "the owner is told", func() bool { return tg.count("not reaching ghms.ng") == 1 })
	said := time.Since(began)

	// Put right (a restart makes the PC look again at once).
	pc.stop()
	set(strconv.FormatInt(int64(was), 10))
	db.Close()
	pc = startEdge(t, pcDir, ts.URL, "")
	eventually(t, "it is over", func() bool { return tg.count("ghms.ng again") == 1 && len(troubles(owner)) == 0 })
	if n := tg.count("not reaching ghms.ng"); n != 1 {
		t.Errorf("told %d times", n)
	}

	// The computer goes off.
	eventually(t, "booking is open", func() bool { return status(owner)["online"] == true })
	pc.stop()
	began = time.Now()
	eventually(t, "booking stops", func() bool { return status(owner)["booking_open"] == false })
	stopped := time.Since(began)
	before := tg.count("Hotel system OFFLINE")
	eventually(t, "the owner hears", func() bool { return tg.count("Hotel system OFFLINE") == before+1 })
	heard := time.Since(began)
	t.Logf("a stopped copy: on the dashboard after %v, told after %v (waits %v first); computer off: booking stopped after %v (lease %v), owner told after %v (waits %v first)",
		shown.Round(10*time.Millisecond), said.Round(10*time.Millisecond), told, stopped.Round(10*time.Millisecond), lease, heard.Round(10*time.Millisecond), told)
	if res, err := http.Get(ts.URL + "/h/stuck/"); err != nil || res.StatusCode != 200 {
		t.Errorf("the hotel's page: %v %v", res, err)
	}
}
