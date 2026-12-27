package cloud

import (
	"context"
	"encoding/json"
	"fmt"
	"hms/internal/auth"
	"strings"
	"testing"
	"time"
)

type codeCapture struct{ code string }

func (c *codeCapture) Send(_ context.Context, _, body string) error {
	c.code = strings.Fields(body)[2][:6]
	return nil
}
func TestPinAndPhone(t *testing.T) {
	if mobile("0803 123 4567") != "+2348031234567" || mobile("+2348031234567") != "+2348031234567" || mobile("+447777777777") != "" || mobile("04031234567") != "" || len(states) != 37 {
		t.Fatal("number/state")
	}
	for _, p := range cities {
		if p.Lat < 4 || p.Lat > 14 || p.Lng < 2.6 || p.Lng > 14.7 {
			t.Fatal(p)
		}
	}
	for _, v := range []string{"/@6.5,3.4,12z", "?q=6.5%2C3.4", "?ll=6.5,3.4"} {
		a, b, e := parsePin("", "", "https://maps.google.com"+v)
		if e != nil || a != 6500000 || b != 3400000 {
			t.Fatal(v, a, b, e)
		}
	}
	if _, _, e := parsePin("", "", "https://maps.app.goo.gl/example"); e == nil {
		t.Fatal("short link")
	}
}
func TestDraftLimitsAndFinalSlug(t *testing.T) {
	now := time.Now()
	c := &codeCapture{}
	s, e := New(Config{DataDir: t.TempDir(), Secret: strings.Repeat("x", 40), OTP: c, Now: func() time.Time { return now }})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	ctx := context.Background()
	p := "+2348031234567"
	send := func(phone string, ok bool) string {
		id, _, e := s.sendCode(ctx, phone, "", "ip", "signup")
		if (e == nil) != ok {
			t.Fatal(phone, ok, e)
		}
		return id
	}
	id := send(p, true)
	send(p, false)
	for i := 0; i < 5; i++ {
		if s.verifyCode(ctx, id, "wrong", "", "signup") == nil {
			t.Fatal("bad code")
		}
	}
	if s.verifyCode(ctx, id, c.code, "", "signup") == nil {
		t.Fatal("attempts")
	}
	now = now.Add(time.Minute)
	id = send(p, true)
	now = now.Add(10 * time.Minute)
	if s.verifyCode(ctx, id, c.code, "", "signup") == nil {
		t.Fatal("expired")
	}
	id = send(p, true)
	if e = s.verifyCode(ctx, id, c.code, "", "signup"); e != nil {
		t.Fatal(e)
	}
	now = now.Add(time.Minute)
	send(p, false)
	id2 := send("+2348031234568", true)
	if e = s.verifyCode(ctx, id2, c.code, "", "signup"); e != nil {
		t.Fatal(e)
	}
	// One address may be a whole phone network's, but not without end (T151).
	for i := 0; i < smsCodesPerIP-3; i++ {
		send(fmt.Sprintf("+2348081234%03d", i), i < smsCodesPerIP-4)
	}
	t.Setenv("HMS_OTP_DAILY_CAP", "10")
	if _, _, e = s.sendCode(ctx, "+2348081234569", "", "ip2", "signup"); e == nil {
		t.Fatal("daily cap")
	}
	for _, table := range []string{"tenants", "subscriptions", "listings", "owners"} {
		var count int
		if e = s.control.db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&count); e != nil || count != 0 {
			t.Fatal(table, count, e)
		}
	}
	hash, _ := auth.HashPassword("long-password")
	raw, _ := json.Marshal(draft{Slug: "same", Mode: "cloud", Name: "Inn", Hash: hash, Lat: 6500000, Lng: 3400000, State: "Lagos"})
	if _, e = s.control.db.Exec(`UPDATE signups SET step='review',data=? WHERE verified_at IS NOT NULL`, string(raw)); e != nil {
		t.Fatal(e)
	}
	if _, _, e = s.register(ctx, id); e != nil {
		t.Fatal(e)
	}
	if _, _, e = s.register(ctx, id2); e == nil {
		t.Fatal("slug reused")
	}
	if _, _, _, e = s.control.CheckOwner(ctx, p, "long-password"); e != nil {
		t.Fatal(e)
	}
}
