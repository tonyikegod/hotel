package cloud

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
)

func TestTelegramRegistrationViaWizard(t *testing.T) {
	var received atomic.Value
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		received.Store(body.Text)
		w.Write([]byte(`{"ok":true}`))
	}))
	defer api.Close()
	sms := &codeCapture{}
	s, err := New(Config{DataDir: t.TempDir(), Secret: strings.Repeat("x", 40), OTP: sms,
		Telegram: &Telegram{Token: "test", BaseURL: api.URL}, TelegramBot: "@testbot"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.control.db.Exec(`UPDATE signup_checks SET sms=1,email=0,telegram=1`); err != nil {
		t.Fatal(err)
	}
	var session *http.Cookie
	wizard := func(v url.Values) string {
		t.Helper()
		r := httptest.NewRequest("POST", "https://example.test/signup/step", strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if session != nil {
			r.AddCookie(session)
		}
		w := httptest.NewRecorder()
		s.wizard(w, r)
		for _, c := range w.Result().Cookies() {
			if c.Name == "ah_signup" {
				session = c
			}
		}
		return w.Body.String()
	}
	page := wizard(url.Values{"step": {"phone"}, "phone": {"08031234567"}, "consent": {"yes"}, "delivery": {"telegram"}})
	if session == nil || !strings.Contains(page, "t.me/testbot?start=code") || sms.code != "" {
		t.Fatal("expected private Telegram handoff without SMS")
	}
	var update tgUpdate
	if err := json.Unmarshal([]byte(`{"message":{"from":{"id":100},"chat":{"id":100,"type":"private"},"contact":{"user_id":101,"phone_number":"2348031234567"}}}`), &update); err != nil {
		t.Fatal(err)
	}
	send := func() string {
		received.Store("")
		s.hotelCommand(context.Background(), s.bot(), "100", update)
		return regexp.MustCompile(`\b[0-9]{6}\b`).FindString(received.Load().(string))
	}
	if send() != "" {
		t.Fatal("accepted somebody else's contact")
	}
	update.Message.Contact.User = 100
	update.Message.Forward = json.RawMessage(`{}`)
	if send() != "" {
		t.Fatal("accepted a forwarded contact")
	}
	update.Message.Forward = nil
	update.Message.Chat.Type = "group"
	if send() != "" {
		t.Fatal("accepted a group contact")
	}
	update.Message.Chat.Type = "private"
	code := send()
	if code == "" || strings.Contains(page, `name="code" required value="`+code+`"`) {
		t.Fatal("code was missing or exposed on the page")
	}
	wizard(url.Values{"step": {"code"}, "code": {code}})
	var step string
	if err := s.control.db.QueryRow(`SELECT step FROM signups WHERE id=?`, session.Value).Scan(&step); err != nil || step != "hotel" {
		t.Fatal("wizard did not advance", step, err)
	}
}
