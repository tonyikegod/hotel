package cloud

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestDeliverySettingsAndUsage(t *testing.T) {
	ctx := context.Background()
	cfg := Config{DataDir: t.TempDir(), Secret: strings.Repeat("P", 40), SMS: &Termii{APIKey: "from-env", Sender: "Default"}, Now: func() time.Time { return time.Date(2026, 12, 4, 23, 25, 0, 0, time.UTC) }}
	open := func() *Server {
		s, e := New(cfg)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	s := open()
	a := Admin{ID: 40, Email: "ops@example.test"}
	for _, v := range []deliveryInput{{Channel: "sms", Sender: "Cloud", Key: "opaque-api-key", Route: "dnd"}, {Channel: "email", Host: "smtp.gmail.com", Port: "587", User: "ops@example.test", From: "ops@example.test", Password: "opaque-mail-pass"}} {
		if e := s.saveDelivery(ctx, a, v); e != nil {
			t.Fatal(e)
		}
	}
	var leaks int
	if e := s.control.db.QueryRow(`SELECT (SELECT count(*) FROM delivery_settings WHERE instr(sealed,'opaque')>0)+(SELECT count(*) FROM admin_audit WHERE instr(details,'opaque')>0)`).Scan(&leaks); e != nil || leaks != 0 {
		t.Fatal(e, leaks)
	}
	s.Close()
	cfg.PreviousSecrets = []string{cfg.Secret}
	cfg.Secret = strings.Repeat("Z", 40)
	s = open()
	s.Close()
	cfg.PreviousSecrets = nil
	s = open()
	defer s.Close()
	if s.smsProvider().APIKey != "opaque-api-key" || s.emailProvider().Pass != "opaque-mail-pass" {
		t.Fatal("lost delivery settings after secret rotation")
	}
	if e := s.saveDelivery(ctx, a, deliveryInput{Channel: "sms", Reset: true}); e != nil || s.smsProvider().APIKey != "from-env" {
		t.Fatal("restore")
	}
	failed := errors.New("refused")
	s.track(3, "sms", "confirmed", failed)
	s.track(3, "sms", "confirmed", nil)
	s.track(3, "sms", "confirmed", nil)
	var ok, n int
	if e := s.control.db.QueryRow("SELECT accepted,failed FROM message_usage WHERE day='2026-12-05' AND tenant_id=3 AND channel='sms'").Scan(&ok, &n); e != nil || ok != 2 || n != 1 {
		t.Fatal(ok, n, e)
	}
}
