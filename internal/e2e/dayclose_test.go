package e2e

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"hms/internal/cloud"
	"hms/internal/edge"
)

// Closing the day by hand, over the staff API, with its permissions.
func TestDayCloseOverAPI(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv, err := edge.New(ctx, edge.Config{DataDir: t.TempDir(), AdminPassword: "admin-password"})
	if err != nil {
		t.Fatal(err)
	}
	srv.Start(ctx)
	web := httptest.NewServer(srv)
	defer web.Close()
	defer srv.Close()

	admin := &client{t: t, base: web.URL}
	admin.token = admin.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "admin-password"})["token"].(string)
	login := func(user, role string) *client {
		admin.must("POST", "/api/v1/staff", map[string]any{"username": user, "password": "pass-" + user, "role": role})
		c := &client{t: t, base: web.URL}
		c.token = c.must("POST", "/api/v1/auth/login", map[string]string{"username": user, "password": "pass-" + user})["token"].(string)
		return c
	}
	desk, bar := login("amaka", "frontdesk"), login("emeka", "pos")
	today := admin.must("GET", "/api/v1/me", nil)["today"].(string)
	yesterday := addDate(t, today, -1)

	page := desk.must("GET", "/api/v1/day-close", nil)
	if page["date"] != yesterday || page["ready"] != true || page["settings"].(map[string]any)["auto"] != false {
		t.Fatalf("close page: %v", page)
	}
	if status, _ := bar.call("GET", "/api/v1/day-close", nil); status != http.StatusForbidden {
		t.Fatalf("bar staff opened the day close: %d", status)
	}
	if status, _ := desk.call("POST", "/api/v1/settings/day-close", map[string]any{"auto": true, "time": "02:00"}); status != http.StatusForbidden {
		t.Fatalf("front desk changed the automatic close: %d", status)
	}
	if status, _ := admin.call("POST", "/api/v1/settings/day-close", map[string]any{"auto": true, "time": "14:00"}); status != http.StatusBadRequest {
		t.Fatalf("afternoon close time accepted: %d", status)
	}
	if status, body := desk.call("POST", "/api/v1/day-close", map[string]any{"date": yesterday, "no_shows": []string{"BK-NOPE"}}); status != http.StatusConflict {
		t.Fatalf("unknown no-show: %d %v", status, body)
	}
	if status, _ := desk.call("POST", "/api/v1/day-close", map[string]any{"date": today}); status != http.StatusConflict {
		t.Fatalf("today closed before it was over: %d", status)
	}

	closed := desk.must("POST", "/api/v1/day-close", map[string]any{"date": yesterday})
	if closed["date"] != yesterday || closed["automatic"] != false || !strings.Contains(closed["closed_by"].(string), "amaka") {
		t.Fatalf("close: %v", closed)
	}
	if status, _ := desk.call("POST", "/api/v1/day-close", map[string]any{"date": yesterday}); status != http.StatusConflict {
		t.Fatalf("closed twice: %d", status)
	}
	if got := desk.must("GET", "/api/v1/day-closes/"+yesterday, nil); got["id"] != closed["id"] {
		t.Fatalf("closed day: %v", got)
	}
	if status, _ := desk.call("GET", "/api/v1/day-closes/"+today, nil); status != http.StatusNotFound {
		t.Fatalf("open day found: %d", status)
	}
	page = desk.must("GET", "/api/v1/day-close", nil)
	if page["last_closed"] != yesterday || page["ready"] != false || len(page["recent"].([]any)) != 1 {
		t.Fatalf("page after close: %v", page)
	}
	if audit := jsonText(admin.callList(t, "/api/v1/audit?limit=20")); !strings.Contains(audit, "day_closed") {
		t.Fatalf("audit log: %s", audit)
	}
}

// The automatic close runs on the hotel's own PC for a hotel with one, and
// on the VPS for a hotel without; the owner's morning summary reports it.
func TestAutomaticDayCloseReachesOwner(t *testing.T) {
	tg := newFakeTelegram(t)
	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	s, err := cloud.New(cloud.Config{OTP: fakeCodes(t),
		DataDir: t.TempDir(), PublicURL: ts.URL, Secret: strings.Repeat("s", 40),
		Lease: lease, PollWait: pollWait, RPCTimeout: 3 * time.Second,
		Telegram: &cloud.Telegram{Token: "TOKEN", BaseURL: tg.srv.URL}, TelegramBot: "@TestHMSBot",
		AlertEvery: 100 * time.Millisecond, SummaryAt: time.Nanosecond, CloseEvery: 100 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = s
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	t.Cleanup(func() { cancel(); ts.Close(); s.Close() })

	// A hotel with its own PC.
	code := signup(t, ts.URL, "harbourview", "edge")
	hotelPC := startEdge(t, t.TempDir(), ts.URL, code)
	desk := &client{t: t, base: hotelPC.http.URL}
	desk.token = desk.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "admin-password"})["token"].(string)
	yesterday := addDate(t, desk.must("GET", "/api/v1/me", nil)["today"].(string), -1)
	desk.must("POST", "/api/v1/settings/day-close", map[string]any{"auto": true, "time": "00:00"})
	eventually(t, "automatic close on the hotel PC", func() bool {
		return desk.must("GET", "/api/v1/day-close", nil)["last_closed"] == yesterday
	})
	eventually(t, "close sent to the VPS", func() bool {
		return desk.must("GET", "/api/v1/status", nil)["changes_waiting_upload"] == float64(0)
	})
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "harbourview@example.com", "password": "owner-password"})["token"].(string)
	owner.must("POST", "/owner/api/settings", map[string]any{"telegram_chat_id": "5550001"})
	eventually(t, "summary with the close", func() bool {
		return tg.count("Morning summary") == 1 && tg.count("Day closed automatically at") == 1
	})
	tg.mu.Lock()
	for _, m := range tg.msgs {
		t.Logf("telegram:\n%s", m)
	}
	tg.mu.Unlock()

	// A hotel without a PC: the VPS closes its day.
	signup(t, ts.URL, "citylodge", "cloud")
	staff := &client{t: t, base: ts.URL + "/h/citylodge/staff"}
	staff.token = staff.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "owner-password"})["token"].(string)
	if page := staff.must("GET", "/api/v1/day-close", nil); page["last_closed"] != "" {
		t.Fatalf("closed before it was switched on: %v", page)
	}
	staff.must("POST", "/api/v1/settings/day-close", map[string]any{"auto": true, "time": "00:00"})
	eventually(t, "automatic close on the VPS", func() bool {
		page := staff.must("GET", "/api/v1/day-close", nil)
		recent := page["recent"].([]any)
		return page["last_closed"] == yesterday && len(recent) == 1 && recent[0].(map[string]any)["closed_by"] == "system"
	})
}
