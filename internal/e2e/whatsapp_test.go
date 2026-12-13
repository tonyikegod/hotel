package e2e

import (
	"encoding/json"
	"hms/internal/cloud"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWhatsAppAndFallback(t *testing.T) {
	calls := make(chan string, 8)
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var v map[string]any
		json.NewDecoder(r.Body).Decode(&v)
		switch r.URL.Path {
		case "/api/send/template":
			if v["device_id"] != "approved" || v["template_id"] != "hotel-template" || v["data"].(map[string]any)["reference"] == "" {
				t.Error("wrong template")
			}
			calls <- "WhatsApp"
			if v["phone_number"] == "2348030000002" {
				w.WriteHeader(422)
				return
			}
		case "/api/sms/send":
			msg := v["sms"].(string)
			if len(msg) > 160 || strings.Contains(msg, "₦") || !strings.Contains(msg, "BK-") {
				t.Errorf("bad SMS %q", msg)
			}
			calls <- "SMS"
		default:
			t.Error(r.URL.Path)
		}
		w.Write([]byte(`{"message_id":"1"}`))
	}))
	defer fake.Close()
	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	s, err := cloud.New(cloud.Config{OTP: fakeCodes(t), DataDir: t.TempDir(), PublicURL: ts.URL, Secret: strings.Repeat("x", 40), SMS: &cloud.Termii{APIKey: "key", Sender: "Demo", BaseURL: fake.URL, WhatsAppDevice: "approved", WhatsAppTemplates: "stay=hotel-template"}})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = s
	defer func() { ts.Close(); s.Close() }()
	signup(t, ts.URL, "wademo", "cloud")
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "wademo@example.com", "password": "owner-password"})["token"].(string)
	staff := &client{t: t, base: ts.URL + "/h/wademo/staff"}
	staff.token = staff.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "owner-password"})["token"].(string)
	rt := staff.must("POST", "/api/v1/room-types", map[string]any{"name": "Suite", "rate_kobo": 2500000, "sell_online": true})
	staff.must("POST", "/api/v1/rooms", map[string]any{"number": "1", "room_type_id": rt["id"], "active": true})
	public := &client{t: t, base: ts.URL + "/h/wademo"}
	owner.must("POST", "/owner/api/settings", map[string]any{"whatsapp": true, "whatsapp_template": "stay"})
	for i, phone := range []string{"08030000001", "08030000002"} {
		date := time.Now().AddDate(0, 0, 5+i)
		public.must("POST", "/api/book", map[string]any{"room_type_id": rt["id"], "check_in": date.Format("2006-01-02"), "check_out": date.AddDate(0, 0, 1).Format("2006-01-02"), "guest": map[string]string{"name": "Tolu", "phone": phone}})
	}
	for _, want := range []string{"WhatsApp", "WhatsApp", "SMS"} {
		select {
		case got := <-calls:
			if got != want {
				t.Fatal(got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatal(want)
		}
	}
}
