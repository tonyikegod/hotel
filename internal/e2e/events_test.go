package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"hms/internal/cloud"
	"hms/internal/link"
)

// internet sits between a hotel PC and the VPS and can be cut, so the hotel
// PC keeps running while its connection is down.
type internet struct {
	up     atomic.Bool
	target atomic.Pointer[url.URL]
	srv    *httptest.Server
}

func newInternet(t *testing.T, cloudURL string) *internet {
	n := &internet{}
	n.up.Store(true)
	n.point(cloudURL)
	n.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !n.up.Load() {
			http.Error(w, "no internet", http.StatusBadGateway)
			return
		}
		httputil.NewSingleHostReverseProxy(n.target.Load()).ServeHTTP(w, r)
	}))
	t.Cleanup(n.srv.Close)
	return n
}

func (n *internet) point(cloudURL string) { u, _ := url.Parse(cloudURL); n.target.Store(u) }

// eventDelayedAfter is the age at which tests expect an alert to be marked
// as delayed. Event times are saved to the whole second, so it must be well
// over a second: at 500 ms, an alert sent at once was marked "Delayed"
// whenever its check-in fell late in a second.
const eventDelayedAfter = 2500 * time.Millisecond

func startEventsCloud(t *testing.T, data string, tg *fakeTelegram, maxAge time.Duration) (*httptest.Server, *cloud.Server, func()) {
	t.Helper()
	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	s, err := cloud.New(cloud.Config{OTP: fakeCodes(t), DataDir: data, PublicURL: ts.URL, Secret: strings.Repeat("s", 40),
		Lease: lease, PollWait: pollWait, RPCTimeout: 3 * time.Second,
		Telegram: &cloud.Telegram{Token: "TOKEN", BaseURL: tg.srv.URL}, AlertEvery: time.Hour, SummaryAt: 23 * time.Hour,
		EventDelayedAfter: eventDelayedAfter, EventMaxAge: maxAge})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = s
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	stop := func() { cancel(); ts.Close(); s.Close() }
	t.Cleanup(stop)
	return ts, s, stop
}

// newCheckIn books a room for today at the desk and checks the guest in.
func newCheckIn(t *testing.T, desk *client, roomID any, guest string) string {
	t.Helper()
	today := time.Now().In(lagosLoc()).Format("2006-01-02")
	tomorrow := time.Now().In(lagosLoc()).AddDate(0, 0, 1).Format("2006-01-02")
	b := desk.must("POST", "/api/v1/bookings", map[string]any{"room_id": roomID, "check_in": today, "check_out": tomorrow,
		"guest": map[string]any{"name": guest, "phone": "+2348000000009"}})
	ref := b["ref"].(string)
	desk.must("POST", "/api/v1/bookings/"+ref+"/check-in", map[string]any{})
	return ref
}

func lagosLoc() *time.Location { l, _ := time.LoadLocation("Africa/Lagos"); return l }

func uploaded(desk *client) func() bool {
	return func() bool {
		st := desk.must("GET", "/api/v1/status", nil)
		return st["online"] == true && st["changes_waiting_upload"] == float64(0)
	}
}

func TestHotelEventsReachTheOwner(t *testing.T) {
	tg := newFakeTelegram(t)
	data := t.TempDir()
	ts, _, stopCloud := startEventsCloud(t, data, tg, 6*time.Hour)
	net := newInternet(t, ts.URL)
	code := signup(t, ts.URL, "palmview", "edge")
	pcDir := t.TempDir()
	pc := startEdge(t, pcDir, net.srv.URL, code)
	desk := login(t, pc.http.URL, "admin", "admin-password")
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2000000})
	var rooms []any
	for i := 1; i <= 4; i++ {
		rooms = append(rooms, desk.must("POST", "/api/v1/rooms", map[string]any{"number": fmt.Sprint(i), "room_type_id": rt["id"], "active": true})["id"])
	}
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "palmview@example.com", "password": "owner-password"})["token"].(string)
	owner.must("POST", "/owner/api/settings", map[string]any{"telegram_chat_id": "5550001"})

	// 1. Online: one check-in, one message.
	ref1 := newCheckIn(t, desk, rooms[0], "Ada Obi")
	eventually(t, "check-in alert", func() bool { return tg.count("Check-in ("+ref1+")") == 1 })
	if msg := tg.last(); !strings.Contains(msg, "Room 1: Ada Obi") || strings.Contains(msg, "Delayed") {
		t.Fatalf("alert: %q", msg)
	}

	// 2. The internet drops; the hotel works on. The event is sent when the
	// hotel reconnects, marked as delayed.
	net.up.Store(false)
	time.Sleep(3 * lease)
	ref2 := newCheckIn(t, desk, rooms[1], "Bayo Ade")
	time.Sleep(eventDelayedAfter + time.Second) // offline long enough to count as delayed
	if tg.count("Check-in ("+ref2) != 0 {
		t.Fatal("an alert went out while the hotel was offline")
	}
	net.up.Store(true)
	eventually(t, "delayed check-in alert", func() bool { return tg.count("Check-in ("+ref2+")") == 1 })
	if msg := tg.last(); !strings.Contains(msg, "Delayed: this happened at") {
		t.Fatalf("delayed alert not marked: %q", msg)
	}

	// 3. Repeated pushes: the same batch again, by hand, sends nothing new.
	token, _ := pc.srv.Hotel.Meta(context.Background(), "edge_token")
	changes, err := pc.srv.Hotel.ChangesAfter(context.Background(), 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(link.ChangeBatch{Changes: changes})
	for range 3 {
		req, _ := http.NewRequest("POST", ts.URL+link.PathChanges, strings.NewReader(string(body)))
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("re-push: %v %v", err, resp)
		}
		resp.Body.Close()
	}

	// 4. The VPS restarts; new work at the hotel is pushed. Nothing is resent.
	eventually(t, "uploaded", uploaded(desk))
	stopCloud()
	ts2, _, _ := startEventsCloud(t, data, tg, 6*time.Hour)
	net.point(ts2.URL)
	desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Suite", "rate_kobo": 5000000})
	eventually(t, "uploaded after the VPS restart", uploaded(desk))
	time.Sleep(300 * time.Millisecond)
	if tg.count("Check-in ("+ref1+")") != 1 || tg.count("Check-in ("+ref2+")") != 1 {
		t.Fatalf("alerts sent twice: %v", tg.all())
	}
	ref3 := newCheckIn(t, desk, rooms[2], "Chidi Eze")
	eventually(t, "alert after the VPS restart", func() bool { return tg.count("Check-in ("+ref3+")") == 1 })
}

func TestOldHotelEventsAreDropped(t *testing.T) {
	tg := newFakeTelegram(t)
	ts, _, _ := startEventsCloud(t, t.TempDir(), tg, 1500*time.Millisecond)
	net := newInternet(t, ts.URL)
	code := signup(t, ts.URL, "palmview", "edge")
	pc := startEdge(t, t.TempDir(), net.srv.URL, code)
	desk := login(t, pc.http.URL, "admin", "admin-password")
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2000000})
	r1 := desk.must("POST", "/api/v1/rooms", map[string]any{"number": "1", "room_type_id": rt["id"], "active": true})["id"]
	r2 := desk.must("POST", "/api/v1/rooms", map[string]any{"number": "2", "room_type_id": rt["id"], "active": true})["id"]
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "palmview@example.com", "password": "owner-password"})["token"].(string)
	owner.must("POST", "/owner/api/settings", map[string]any{"telegram_chat_id": "5550001"})
	eventually(t, "uploaded", uploaded(desk))

	// A long outage: the check-in made then is too old to send by the time
	// the hotel reconnects.
	net.up.Store(false)
	old := newCheckIn(t, desk, r1, "Ada Obi")
	time.Sleep(2 * time.Second)
	net.up.Store(true)
	eventually(t, "uploaded after the outage", uploaded(desk))
	fresh := newCheckIn(t, desk, r2, "Bayo Ade")
	eventually(t, "fresh alert", func() bool { return tg.count("Check-in ("+fresh) == 1 })
	if tg.count(old) != 0 {
		t.Fatal("an event older than the limit was sent")
	}
}

func TestCloudOnlyHotelEvents(t *testing.T) {
	tg := newFakeTelegram(t)
	ts, _, _ := startEventsCloud(t, t.TempDir(), tg, 6*time.Hour)
	signup(t, ts.URL, "citylodge", "cloud")
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "citylodge@example.com", "password": "owner-password"})["token"].(string)
	owner.must("POST", "/owner/api/settings", map[string]any{"telegram_chat_id": "5550001"})
	staff := login(t, ts.URL+"/h/citylodge/staff", "admin", "owner-password")
	rt := staff.must("POST", "/api/v1/room-types", map[string]any{"name": "Single", "rate_kobo": 1500000})
	room := staff.must("POST", "/api/v1/rooms", map[string]any{"number": "7", "room_type_id": rt["id"], "active": true})["id"]
	ref := newCheckIn(t, staff, room, "Ngozi Eze")
	eventually(t, "cloud-only check-in alert", func() bool { return tg.count("Check-in ("+ref+")") == 1 })
	time.Sleep(200 * time.Millisecond)
	if tg.count("Check-in ("+ref) != 1 {
		t.Fatal("alert sent twice")
	}
}

func (f *fakeTelegram) last() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.msgs) == 0 {
		return ""
	}
	return f.msgs[len(f.msgs)-1]
}

func (f *fakeTelegram) all() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.msgs...)
}
