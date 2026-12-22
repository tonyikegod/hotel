package cloud

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// The ways of sending email check what each needs (T118). The first case is
// the one that bounced: a Gmail account sending "from" ghms.ng.
func TestEmailSetupIsCheckedByHowItSends(t *testing.T) {
	s := &Server{cfg: Config{}}
	for _, c := range []struct {
		in   deliveryInput
		says string // "" when it is accepted
	}{
		{deliveryInput{Kind: "gmail", User: "ghmsbookings@gmail.com", From: "noreply@ghms.ng", Port: "587", Password: "abcd efgh ijkl mnop"}, "must be the Gmail address itself"},
		{deliveryInput{Kind: "gmail", User: "bookings@ghms.ng", Port: "587"}, "ends in @gmail.com"},
		{deliveryInput{Kind: "gmail", User: "ghmsbookings@gmail.com", Port: "25"}, "port 587 or 465"},
		{deliveryInput{Kind: "gmail", User: "ghmsbookings@gmail.com", Port: "587", Password: "abcd efgh ijkl mnop"}, ""},
		{deliveryInput{Kind: "workspace", User: "admin@ghms.ng", From: "noreply@ghms.ng", Port: "587"}, ""},
		{deliveryInput{Kind: "workspace", User: "admin@ghms.ng", From: "noreply@other.ng", Port: "587"}, "must be on ghms.ng"},
		{deliveryInput{Kind: "service", Host: "smtp.evil.example", User: "apikey", From: "noreply@ghms.ng", Port: "587"}, "choose the sending service"},
		{deliveryInput{Kind: "service", Host: "smtp-relay.brevo.com", User: "8a1b2c@smtp-brevo.com", From: "noreply@ghms.ng", Port: "2525"}, ""},
		{deliveryInput{Kind: "custom", Host: "mail.ghms.ng", User: "noreply@ghms.ng", From: "noreply@ghms.ng", Port: "465"}, ""},
		{deliveryInput{Kind: "custom", Host: "localhost", User: "x", From: "noreply@ghms.ng", Port: "587"}, "mail server's name"},
		{deliveryInput{Kind: "custom", Host: "10.0.0.5", User: "x", From: "noreply@ghms.ng", Port: "587"}, "public name or address"},
		{deliveryInput{Kind: "custom", Host: "127.0.0.1", User: "x", From: "noreply@ghms.ng", Port: "587"}, "public name or address"},
		{deliveryInput{Kind: "custom", Host: "metadata.google.internal", User: "x", From: "noreply@ghms.ng", Port: "587"}, "mail server's name"},
		{deliveryInput{Kind: "custom", Host: "mail.ghms.ng", User: "x", From: "noreply@ghms.ng", Port: "25"}, "choose port"},
		{deliveryInput{Kind: "fax", Host: "mail.ghms.ng"}, "choose how to send"},
	} {
		got, err := s.checkMail(c.in)
		switch {
		case c.says == "" && err != nil:
			t.Errorf("%+v refused: %v", c.in, err)
		case c.says != "" && (err == nil || !strings.Contains(err.Error(), c.says)):
			t.Errorf("%+v: %v, want %q", c.in, err, c.says)
		}
		if c.says == "" && c.in.Kind == "gmail" && (got.From != c.in.User || got.Password != "abcdefghijklmnop" || got.Host != "smtp.gmail.com") {
			t.Errorf("a Gmail account sends from itself, with the app password's spaces gone: %+v", got)
		}
	}
	// Settings saved before ways existed get one.
	if guessWay("smtp.gmail.com", "x@gmail.com") != "gmail" || guessWay("smtp.gmail.com", "x@ghms.ng") != "workspace" || guessWay("mail.ghms.ng", "x") != "custom" {
		t.Fatal("old settings are given the wrong way")
	}
}

func TestCustomMailServerCantReachPrivateAddresses(t *testing.T) {
	f := newSMTPStub(t, nil) // listens on 127.0.0.1
	m := f.mailer()
	m.PublicOnly = true
	err := m.Send(context.Background(), "x@gmail.com", "ghms.ng", "T", "B")
	var me *MailError
	if err == nil || !errors.As(err, &me) || me.Stage != "connect" || !strings.Contains(err.Error(), "private address") {
		t.Fatalf("a name pointing at this machine was reached: %v", err)
	}
	if len(f.msgs) != 0 {
		t.Fatal("the email went through")
	}
}

func TestMailDNSCheck(t *testing.T) {
	old := lookupTXT
	t.Cleanup(func() { lookupTXT = old })
	records := map[string][]string{
		"ghms.ng":                  {"google-site-verification=x", "v=spf1 +a +mx ~all"},
		"default._domainkey.ok.ng": {"v=DKIM1; k=rsa; p=MIGf"},
		"ok.ng":                    {"v=spf1 include:_spf.google.com ~all"},
		"_dmarc.ok.ng":             {"v=DMARC1; p=none"},
	}
	lookupTXT = func(_ context.Context, name string) ([]string, error) { return records[name], nil }
	d := checkMailDNS(context.Background(), "noreply@ghms.ng")
	if d.SPF == "" || d.DMARC != "" || len(d.DKIM) != 0 || !strings.Contains(d.Note, "Missing: DKIM, DMARC") {
		t.Fatalf("%+v", d)
	}
	if d := checkMailDNS(context.Background(), "noreply@ok.ng"); d.SPF == "" || d.DMARC == "" || len(d.DKIM) != 1 || d.DKIM[0] != "default" || d.Note != "All three records are there." {
		t.Fatalf("%+v", d)
	}
	if d := checkMailDNS(context.Background(), "me@gmail.com"); !strings.HasPrefix(d.Note, "Gmail addresses are signed by Google") {
		t.Fatalf("%+v", d)
	}
}

// From the console: the Gmail mismatch is refused with the reason, and a
// saved password is kept when only the From address changes.
func TestEmailSettingsFromTheConsole(t *testing.T) {
	s, boss := consoleServer(t)
	code, r := call(s, boss, "POST", "/delivery", map[string]any{"channel": "email", "kind": "gmail", "user": "ghmsbookings@gmail.com", "from": "noreply@ghms.ng", "port": "587", "password": "abcd efgh ijkl mnop"})
	if code != 400 || !strings.Contains(r["error"].(string), "must be the Gmail address itself") {
		t.Fatal(code, r)
	}
	if code, r := call(s, boss, "POST", "/delivery", map[string]any{"channel": "email", "kind": "workspace", "user": "admin@ghms.ng", "from": "noreply@ghms.ng", "port": "587", "password": "abcd efgh ijkl mnop"}); code != 200 || r["kind"] != "workspace" || r["user"] != "admin@ghms.ng" || r["ways"] == nil {
		t.Fatal(code, r)
	}
	if code, r := call(s, boss, "POST", "/delivery", map[string]any{"channel": "email", "kind": "workspace", "user": "admin@ghms.ng", "from": "bookings@ghms.ng", "port": "465"}); code != 200 || r["from"] != "bookings@ghms.ng" {
		t.Fatal("changing only the From address needs no password again:", code, r)
	}
	if m := s.emailProvider(); m.Pass != "abcdefghijklmnop" || m.Port != "465" {
		t.Fatalf("%+v", m)
	}
	if code, _ := call(s, boss, "POST", "/delivery", map[string]any{"channel": "email", "kind": "custom", "host": "mail.ghms.ng", "user": "noreply@ghms.ng", "from": "noreply@ghms.ng", "port": "587"}); code != 400 {
		t.Fatal("a new server needs its password:", code)
	}
}
