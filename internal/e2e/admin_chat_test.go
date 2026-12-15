package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"hms/internal/cloud"
)

func TestAdminChatProviders(t *testing.T) {
	const token = "10555:mock_token_for_bot"
	var wa, tg atomic.Int32
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		json.NewDecoder(r.Body).Decode(&payload)
		switch r.URL.Path {
		case "/bot" + token + "/getMe":
			fmt.Fprint(w, `{"ok":true,"result":{"username":"hotel_bot"}}`)
		case "/bot" + token + "/sendMessage":
			if payload["chat_id"] != "-123" {
				t.Error("wrong platform chat")
			}
			tg.Add(1)
			fmt.Fprint(w, `{"ok":true,"result":{"message_id":3}}`)
		case "/api/send/template":
			if payload["api_key"] != "termii-test-key" || payload["template_id"] != "id-12" || payload["device_id"] != "WA-2" || payload["phone_number"] != "2348031234567" {
				t.Error("wrong WhatsApp configuration")
			}
			wa.Add(1)
			fmt.Fprint(w, `{"message_id":"sent"}`)
		default:
			http.Error(w, "rejected", 400)
		}
	}))
	defer fake.Close()
	cfg := cloud.Config{OTP: fakeCodes(t), DataDir: t.TempDir(), Secret: strings.Repeat("z", 40), SMS: &cloud.Termii{BaseURL: fake.URL}, Telegram: &cloud.Telegram{BaseURL: fake.URL}}
	if _, _, e := cloud.CreateAdminAccount(t.Context(), cfg.DataDir, adminEmail, adminPassword); e != nil {
		t.Fatal(e)
	}
	start := func() (*client, func()) {
		s, e := cloud.New(cfg)
		if e != nil {
			t.Fatal(e)
		}
		ts := httptest.NewServer(s)
		return adminLogin(t, ts.URL), func() { ts.Close(); s.Close() }
	}
	a, stop := start()
	defer func() { stop() }()
	signup(t, a.base, "sunbeach", "cloud")
	const route = "/admin/api/delivery"
	save := func(d map[string]string) { t.Helper(); a.must("POST", route, d) }
	reject := func(d map[string]string) {
		t.Helper()
		if status, _ := a.call("POST", route, d); status != 400 {
			t.Fatalf("invalid settings accepted: %d", status)
		}
	}
	w := map[string]string{"channel": "whatsapp", "device": "WA-2", "templates": "booking=id-12\narrival=id-13"}
	reject(w)
	save(map[string]string{"channel": "sms", "sender": "GHMS", "key": "termii-test-key", "route": "generic"})
	reject(map[string]string{"channel": "whatsapp", "device": "WA-2", "templates": "booking=id-1,booking=id-2"})
	save(w)
	save(map[string]string{"channel": "telegram", "key": token, "chat": "-123"})
	reject(map[string]string{"channel": "telegram", "key": token + "bad", "chat": "-123"})
	for i := 0; i < 2; i++ {
		if i == 1 {
			stop()
			a, stop = start()
		}
		d := a.must("GET", route, nil)
		if d["telegram"] != true || d["whatsapp"] != true || d["bot"] != "@hotel_bot" {
			t.Fatal("configuration missing")
		}
		a.must("POST", route+"/test", map[string]string{"channel": "telegram"})
		a.must("POST", route+"/test", map[string]string{"channel": "whatsapp", "template": "booking", "to": "08031234567"})
		owner := ownerLogin(t, a.base, "sunbeach")
		status := owner.must("GET", "/owner/api/status", nil)
		if status["telegram_bot"] != "@hotel_bot" || len(status["whatsapp_names"].([]any)) != 2 {
			t.Fatal("owner settings not updated")
		}
		if code, _ := owner.call("POST", route, w); code == 200 {
			t.Fatal("owner changed platform settings")
		}
		for _, data := range []any{status, d, a.must("GET", "/admin/api/audit", nil)} {
			b, _ := json.Marshal(data)
			if strings.Contains(string(b), token) || strings.Contains(string(b), "termii-test-key") {
				t.Fatal("secret exposed")
			}
		}
	}
	signup(t, a.base, "sundunes", "cloud")
	eventually(t, "one registration notice", func() bool { return tg.Load() == 3 })
	if wa.Load() != 2 || tg.Load() != 3 {
		t.Fatal("wrong number of test deliveries")
	}
	if status, _ := a.call("POST", route+"/test", map[string]string{"channel": "whatsapp", "template": "unknown", "to": "08031234567"}); status != 400 {
		t.Fatal("unknown template")
	}
	for _, ch := range []string{"whatsapp", "telegram"} {
		d := a.must("POST", route, map[string]any{"channel": ch, "reset": true})
		if d[ch] != false || d["sms"] != true {
			t.Fatal("reset affected another provider")
		}
	}
}
