package cloud

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"hms/internal/auth"
)

// T116: what each check proves, and what it never opens.
func TestSignupChecksProveOnlyWhatTheyChecked(t *testing.T) {
	t.Setenv("HMS_SIGNUP_TEST", "1") // no SMS or mail server: the codes are shown
	now := time.Now()
	s, err := New(Config{DataDir: t.TempDir(), Secret: strings.Repeat("x", 40), Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	set := func(sms, email int) {
		if _, err := s.control.db.Exec(`UPDATE signup_checks SET sms=?,email=?`, sms, email); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		sms, email int
		want       string
	}{{1, 0, "sms"}, {0, 1, "email"}, {1, 1, "sms,email"}, {0, 0, "sms"}} {
		set(c.sms, c.email)
		if got := s.signupChecks(ctx).needs("signup"); got != c.want {
			t.Errorf("sms=%d email=%d: %s, want %s", c.sms, c.email, got, c.want)
		}
	}
	if (signupChecks{SMS: true, Email: true}).needs("reset") != "sms" || (signupChecks{Email: true}).needs("reset") != "email" || (signupChecks{Email: true}).needs("link3") != "sms" {
		t.Error("resets use SMS while it is on; adding a phone is always by SMS")
	}

	// A draft whose phone was proved by SMS.
	set(1, 0)
	p := "+2348031230000"
	id, shown, err := s.sendCode(ctx, p, "", "ip1", "signup")
	if err != nil || shown[0] == "" || shown[1] != "" {
		t.Fatal(err, shown)
	}
	if err := s.verifyCode(ctx, id, shown[0], "", "signup"); err != nil {
		t.Fatal(err)
	}
	secret, _ := json.Marshal(draft{Name: "Somebody's Inn", Hash: "secret", PhoneOK: true})
	s.control.db.Exec(`UPDATE signups SET step='review',data=? WHERE id=?`, string(secret), id)

	// Email only, with that same phone typed in: it proves the email, not the
	// phone, so it never opens that draft.
	set(0, 1)
	now = now.Add(2 * time.Minute)
	id2, shown, err := s.sendCode(ctx, p, "New@Owner.test", "ip2", "signup")
	if err != nil || shown[0] != "" || shown[1] == "" {
		t.Fatal(err, shown)
	}
	if s.verifyCode(ctx, id2, "", "000000", "signup") == nil {
		t.Fatal("a wrong email code")
	}
	if err := s.verifyCode(ctx, id2, "", shown[1], "signup"); err != nil {
		t.Fatal(err)
	}
	var step, raw string
	s.control.db.QueryRow(`SELECT step,data FROM signups WHERE id=?`, id2).Scan(&step, &raw)
	var d draft
	json.Unmarshal([]byte(raw), &d)
	if step != "hotel" || d.Name != "" || d.PhoneOK || !d.EmailOK || d.Email != "new@owner.test" {
		t.Fatalf("somebody else's draft was opened: %s %+v", step, d)
	}
	hash, _ := auth.HashPassword("long-password")
	d.Slug, d.Mode, d.Name, d.Hash, d.Lat, d.Lng, d.State = "emailinn", "cloud", "Email Inn", hash, 6500000, 3400000, "Lagos"
	b, _ := json.Marshal(d)
	s.control.db.Exec(`UPDATE signups SET step='review',data=? WHERE id=?`, string(b), id2)
	if _, _, err := s.register(ctx, id2); err != nil {
		t.Fatal(err)
	}
	var phoneAt, emailAt *string
	s.control.db.QueryRow(`SELECT phone_verified_at,email_verified_at FROM owners WHERE email='new@owner.test'`).Scan(&phoneAt, &emailAt)
	if phoneAt != nil || emailAt == nil {
		t.Errorf("only the email was proved: phone %v, email %v", phoneAt, emailAt)
	}

	// Both on: both codes are needed.
	set(1, 1)
	now = now.Add(2 * time.Minute)
	id3, shown, err := s.sendCode(ctx, "+2348031239999", "both@x.test", "ip3", "signup")
	if err != nil || shown[0] == "" || shown[1] == "" {
		t.Fatal(err, shown)
	}
	if s.verifyCode(ctx, id3, shown[0], "", "signup") == nil || s.verifyCode(ctx, id3, "", shown[1], "signup") == nil {
		t.Fatal("one code is not enough")
	}
	if err := s.verifyCode(ctx, id3, shown[0], shown[1], "signup"); err != nil {
		t.Fatal(err)
	}
}
