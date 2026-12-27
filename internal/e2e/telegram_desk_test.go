package e2e

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"hms/internal/cloud"
)

// Exercise getUpdates, the real authenticated owner API, and sendMessage
// together. Only the bot transport is fake.
func TestTelegramHotelDesk(t *testing.T) {
	tg := newFakeTelegram(t)
	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	s, err := cloud.New(cloud.Config{OTP: fakeCodes(t), DataDir: t.TempDir(), PublicURL: ts.URL,
		Secret: strings.Repeat("s", 40), Lease: lease, PollWait: pollWait, RPCTimeout: 3 * time.Second,
		Telegram: &cloud.Telegram{Token: "TOKEN", BaseURL: tg.srv.URL}, TelegramBot: "@TestHMSBot",
		TelegramWait: time.Second, ReportEvery: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = s
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	t.Cleanup(func() { cancel(); ts.Close(); s.Close() })
	signup(t, ts.URL, "citylodge", "cloud")
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "citylodge@example.com", "password": "owner-password"})["token"].(string)
	owner.must("POST", "/owner/api/settings", map[string]any{"telegram_chat_id": "5550001"})
	say := func(typ, text string) {
		tg.mu.Lock()
		defer tg.mu.Unlock()
		tg.nextID++
		tg.inbox = append(tg.inbox, map[string]any{"update_id": tg.nextID, "message": map[string]any{
			"text": text, "from": map[string]any{"id": 5550001}, "chat": map[string]any{"id": 5550001, "type": typ},
		}})
	}
	wait := func(substr string, n int) {
		t.Helper()
		eventually(t, substr, func() bool { return tg.count(substr) == n })
	}
	say("private", "/daily")
	wait("Use /link in this chat", 1)
	say("private", "/link")
	wait("Owner pairing code", 1)
	var code string
	tg.mu.Lock()
	for _, msg := range tg.msgs {
		if strings.HasPrefix(msg, "Owner pairing code\n") {
			code = strings.Split(msg, "\n")[1]
		}
	}
	tg.mu.Unlock()
	path := "/owner/api/telegram-reports"
	r := owner.must("POST", path, map[string]string{"action": "link", "code": code})
	if r["chat"] != "5550001" || r["daily"] != false || r["weekly"] != false {
		t.Fatal("unexpected grant", r)
	}
	owner.must("POST", path, map[string]any{"action": "save", "daily": true})
	if owner.must("GET", path, nil)["daily"] != true {
		t.Fatal("preference lost")
	}
	say("group", "/daily")
	say("private", "/daily otherhotel")
	wait("Use /link in this chat", 2)
	if tg.count("Room revenue") != 0 {
		t.Fatal("group, wrong hotel, or alert-only chat received a report")
	}
	say("private", "/today")
	wait("Today so far", 1)
	say("private", "/staff")
	wait("To add a colleague", 1)
	say("private", "/register")
	wait("Register a hotel", 1)
	say("private", "/schedule both")
	wait("Report schedule saved", 1)
	if owner.must("GET", path, nil)["weekly"] != true {
		t.Fatal("chat schedule not applied")
	}
	say("private", "/unlink")
	wait("Disconnected reports", 1)
	if owner.must("GET", path, nil)["chat"] != "" {
		t.Fatal("report access still active")
	}
}
