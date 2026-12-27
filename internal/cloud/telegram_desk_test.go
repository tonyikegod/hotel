package cloud

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"hms/internal/auth"
)

func TestTelegramSignupCodeScope(t *testing.T) {
	t.Setenv("HMS_SIGNUP_TEST", "1")
	ctx := context.Background()
	now := time.Now()
	s, err := New(Config{DataDir: t.TempDir(), Secret: strings.Repeat("x", 40), Now: func() time.Time { return now },
		Telegram: &Telegram{Token: "test"}, TelegramBot: "@testbot", OTP: &codeCapture{}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	phone := "+2348031234567"
	if _, _, err := s.sendSignupCode(ctx, phone, "", "ip", "signup", true); err == nil {
		t.Fatal("Telegram must be opt-in")
	}
	if _, err := s.control.db.Exec(`UPDATE signup_checks SET sms=1,email=1,telegram=1`); err != nil {
		t.Fatal(err)
	}
	for _, purpose := range []string{"reset", "link4"} {
		if _, _, err := s.sendSignupCode(ctx, phone, "", "ip", purpose, true); err == nil {
			t.Fatal("unexpected Telegram delivery", purpose)
		}
	}
	send := func() (string, string) {
		t.Helper()
		id, shown, err := s.sendSignupCode(ctx, phone, "owner@example.com", "ip", "signup", true)
		if err != nil || shown[0] != "" || shown[1] == "" {
			t.Fatal("expected only a test email code", err)
		}
		return id, shown[1]
	}
	id, email := send()
	if s.verifyCode(ctx, id, "123456", email, "signup") == nil {
		t.Fatal("pending code verified")
	}
	code := func(p string) string {
		return regexp.MustCompile(`\b[0-9]{6}\b`).FindString(s.telegramSignupCode(ctx, p))
	}
	if code("08031234568") != "" {
		t.Fatal("another number got a code")
	}
	otp := code("2348031234567")
	if otp == "" || code(phone) != "" {
		t.Fatal("delivery should be single use")
	}
	if s.verifyCode(ctx, id, otp, "", "signup") == nil {
		t.Fatal("skipped email verification")
	}
	if err := s.verifyCode(ctx, id, otp, email, "signup"); err != nil {
		t.Fatal(err)
	}
	if s.verifyCode(ctx, id, otp, email, "signup") == nil {
		t.Fatal("replayed code")
	}
	now = now.Add(2 * time.Minute)
	send()
	now = now.Add(11 * time.Minute)
	if code(phone) != "" {
		t.Fatal("issued code after expiry")
	}
}

func TestTelegramReportGrantAndDelivery(t *testing.T) {
	ctx := context.Background()
	var sends atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Chat    string `json:"chat_id"`
			Text    string `json:"text"`
			Protect bool   `json:"protect_content"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Chat != "100" || !body.Protect || !strings.Contains(body.Text, "Room revenue") {
			t.Error("invalid private report", err)
		}
		if sends.Add(1) == 1 {
			http.Error(w, "offline", 503)
			return
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer api.Close()
	now := time.Date(2026, 12, 21, 6, 30, 0, 0, lagos())
	s, err := New(Config{DataDir: t.TempDir(), Secret: strings.Repeat("x", 40), Now: func() time.Time { return now },
		Telegram: &Telegram{Token: "test", BaseURL: api.URL}, TelegramBot: "@testbot"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.control.now = func() time.Time { return now.AddDate(0, 0, -20) }
	in := SignupInput{Name: "Inn", Slug: "westinn", Mode: "cloud", Email: "inn@example.com", Password: "long-password"}
	hotel, err := s.control.CreateTenant(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	user, id, version, err := s.control.CheckOwner(ctx, in.Email, in.Password)
	if err != nil {
		t.Fatal(err)
	}
	owner := auth.Claims{Kind: "owner", UserID: user, TenantID: id, Version: version}
	bot := s.bot()
	pair := func() string {
		t.Helper()
		code, err := s.newTelegramPair(ctx, bot, "100")
		if err != nil {
			t.Fatal(err)
		}
		return code
	}
	stale := pair()
	now = now.Add(11 * time.Minute)
	if s.pairTelegram(ctx, bot, hotel, owner, stale) == nil {
		t.Fatal("expired pairing accepted")
	}
	code := pair()
	if err := s.pairTelegram(ctx, bot, hotel, owner, code); err != nil {
		t.Fatal(err)
	}
	if s.pairTelegram(ctx, bot, hotel, owner, code) == nil {
		t.Fatal("replayed pairing")
	}
	key := s.telegramKey(bot)
	if s.telegramAuthorized(ctx, key, "101", id) || s.telegramAuthorized(ctx, key, "100", id+1) || s.telegramAuthorized(ctx, "different", "100", id) {
		t.Fatal("wrong chat, tenant or bot admitted")
	}
	if _, err := s.control.db.Exec(`UPDATE telegram_reports SET daily=1,weekly=1 WHERE tenant_id=?`, id); err != nil {
		t.Fatal(err)
	}
	run := func(want int32) {
		t.Helper()
		if err := s.runTelegramReports(ctx); err != nil || sends.Load() != want {
			t.Fatalf("got %d sends, want %d, err %v", sends.Load(), want, err)
		}
	}
	run(0)
	now = now.Add(time.Hour)
	run(2)
	run(3) // only the failed daily report
	run(3)
	if _, err := s.control.db.Exec(`UPDATE owners SET version=version+1 WHERE id=?`, user); err != nil {
		t.Fatal(err)
	}
	if s.telegramAuthorized(ctx, key, "100", id) {
		t.Fatal("owner password change did not revoke reports")
	}
	now = now.AddDate(0, 0, 7)
	run(3)
}

func TestTelegramButtonsRequireHTTPS(t *testing.T) {
	if deskButtons(deskButton{"Bad", "http://example.test"}, deskButton{"Bad", "javascript:alert(1)"}) != nil {
		t.Fatal("unsafe button")
	}
	out, _ := json.Marshal(deskButtons(deskButton{"Staff", "https://inn.example.test/staff/?desk=setup/staff"}))
	if !strings.Contains(string(out), "web_app") || !strings.Contains(string(out), "setup/staff") {
		t.Fatal(string(out))
	}
}
