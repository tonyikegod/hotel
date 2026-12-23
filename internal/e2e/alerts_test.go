package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"hms/internal/cloud"
)

type fakeTelegram struct {
	mu     sync.Mutex
	msgs   []string
	silent []bool           // per message: sent without a sound (quiet hours)
	inbox  []map[string]any // messages people send the bot, read by getUpdates (T126)
	nextID int64
	srv    *httptest.Server
}

// say is someone sending the bot a message in a private chat.
func (f *fakeTelegram) say(chat int64, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	f.inbox = append(f.inbox, map[string]any{"update_id": f.nextID, "message": map[string]any{"text": text, "chat": map[string]any{"id": chat, "type": "private"}}})
}

func newFakeTelegram(t *testing.T) *fakeTelegram {
	f := &fakeTelegram{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/botTOKEN/getUpdates" {
			var offset int64
			fmt.Sscan(r.URL.Query().Get("offset"), &offset)
			time.Sleep(50 * time.Millisecond)
			f.mu.Lock()
			out := []map[string]any{}
			for _, u := range f.inbox {
				if u["update_id"].(int64) >= offset {
					out = append(out, u)
				}
			}
			f.mu.Unlock()
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": out})
			return
		}
		if r.URL.Path != "/botTOKEN/sendMessage" {
			w.Write([]byte(`{"ok":false,"description":"Unauthorized"}`))
			return
		}
		var m struct {
			ChatID string `json:"chat_id"`
			Text   string `json:"text"`
			Silent bool   `json:"disable_notification"`
		}
		json.NewDecoder(r.Body).Decode(&m)
		if m.ChatID != "5550001" {
			w.Write([]byte(`{"ok":false,"description":"Bad Request: chat not found"}`))
			return
		}
		f.mu.Lock()
		f.msgs = append(f.msgs, m.Text)
		f.silent = append(f.silent, m.Silent)
		f.mu.Unlock()
		w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeTelegram) count(substr string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, m := range f.msgs {
		if strings.Contains(m, substr) {
			n++
		}
	}
	return n
}

func TestTelegramAlerts(t *testing.T) {
	tg := newFakeTelegram(t)
	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	s, err := cloud.New(cloud.Config{OTP: fakeCodes(t),
		DataDir: t.TempDir(), PublicURL: ts.URL, Secret: strings.Repeat("s", 40),
		Lease: lease, PollWait: pollWait, RPCTimeout: 3 * time.Second,
		Telegram: &cloud.Telegram{Token: "TOKEN", BaseURL: tg.srv.URL}, TelegramBot: "@TestHMSBot",
		AlertEvery: 100 * time.Millisecond, OfflineAlertAfter: 300 * time.Millisecond, SummaryAt: time.Nanosecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = s
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	t.Cleanup(func() { cancel(); ts.Close(); s.Close() })

	code := signup(t, ts.URL, "palmgrove", "edge")
	dataDir := t.TempDir()
	hotelPC := startEdge(t, dataDir, ts.URL, code)
	desk := &client{t: t, base: hotelPC.http.URL}
	desk.token = desk.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "admin-password"})["token"].(string)
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2000000, "sell_online": true})
	desk.must("POST", "/api/v1/rooms", map[string]any{"number": "1", "room_type_id": rt["id"], "active": true})

	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "palmgrove@example.com", "password": "owner-password"})["token"].(string)
	if status, _ := owner.call("POST", "/owner/api/settings", map[string]any{"telegram_chat_id": "not-a-number"}); status != http.StatusBadRequest {
		t.Fatal("bad chat id accepted")
	}
	owner.must("POST", "/owner/api/settings", map[string]any{"telegram_chat_id": "5550001"})
	owner.must("POST", "/owner/api/telegram-test", nil)
	if tg.count("Alerts are working") != 1 {
		t.Fatal("no test message")
	}

	// Morning summary: sent once, not on every check.
	eventually(t, "morning summary", func() bool { return tg.count("Morning summary") == 1 })
	time.Sleep(400 * time.Millisecond)
	if n := tg.count("Morning summary"); n != 1 {
		t.Fatalf("summary sent %d times", n)
	}

	// Online booking alert.
	public := &client{t: t, base: ts.URL + "/h/palmgrove"}
	in, out := time.Now().AddDate(0, 0, 4).Format("2006-01-02"), time.Now().AddDate(0, 0, 5).Format("2006-01-02")
	eventually(t, "booking accepted", func() bool {
		status, _ := public.call("POST", "/api/book", map[string]any{"request_id": "tg-1", "room_type_id": rt["id"],
			"check_in": in, "check_out": out, "guest": map[string]string{"name": "Kunle Ade", "phone": "+2348066666666"}})
		return status == http.StatusOK
	})
	eventually(t, "booking alert", func() bool { return tg.count("New online booking") == 1 && tg.count("Kunle Ade") == 1 })

	// Hotel goes offline, then comes back.
	hotelPC.stop()
	eventually(t, "offline alert", func() bool { return tg.count("OFFLINE") == 1 })
	startEdge(t, dataDir, "", "")
	eventually(t, "back online alert", func() bool { return tg.count("back ONLINE") == 1 })
	if n := tg.count("OFFLINE"); n != 1 {
		t.Fatalf("offline alert repeated %d times", n)
	}
	tg.mu.Lock()
	for _, m := range tg.msgs {
		t.Logf("telegram:\n%s\n", m)
	}
	tg.mu.Unlock()
}
