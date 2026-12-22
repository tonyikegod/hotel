package cloud

import (
	"bufio"
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// smtpStub is a mail server for these tests. refuse makes it answer one
// command with an error, as a real server would.
type smtpStub struct {
	mu     sync.Mutex
	addr   string
	hello  string
	msgs   []string
	refuse map[string]string // "AUTH" → "535 5.7.8 Username and Password not accepted"
}

func newSMTPStub(t *testing.T, refuse map[string]string) *smtpStub {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	f := &smtpStub{addr: ln.Addr().String(), refuse: refuse}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f
}

func (f *smtpStub) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	say := func(s string) { io.WriteString(c, s+"\r\n") }
	say("220 stub ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		verb := strings.Fields(cmd + " ")[0]
		if no, ok := f.refuse[verb]; ok {
			say(no)
			continue
		}
		switch verb {
		case "EHLO", "HELO":
			f.mu.Lock()
			f.hello = strings.TrimSpace(line[5:])
			f.mu.Unlock()
			say("250-stub\r\n250 AUTH PLAIN")
		case "AUTH":
			say("235 ok")
		case "MAIL", "RCPT", "RSET", "NOOP":
			say("250 ok")
		case "DATA":
			say("354 go on")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil || l == ".\r\n" {
					break
				}
				b.WriteString(strings.TrimPrefix(l, "."))
			}
			f.mu.Lock()
			f.msgs = append(f.msgs, b.String())
			f.mu.Unlock()
			say("250 queued")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("502 no")
		}
	}
}

func (f *smtpStub) mailer() *Mailer {
	host, port, _ := net.SplitHostPort(f.addr)
	return &Mailer{Host: host, Port: port, User: "bookings@ghms.ng", Pass: "secret", From: "bookings@ghms.ng"}
}

// parts reads a sent email into its headers and its text and HTML parts.
func parts(t *testing.T, raw string) (mail.Header, string, string, []string) {
	t.Helper()
	m, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var text, html string
	var kinds []string
	var walk func(r io.Reader, ctype string)
	walk = func(r io.Reader, ctype string) {
		kind, params, _ := mime.ParseMediaType(ctype)
		kinds = append(kinds, kind)
		if !strings.HasPrefix(kind, "multipart/") {
			b, _ := io.ReadAll(r)
			switch kind {
			case "text/plain":
				text = string(b)
			case "text/html":
				html = string(b)
			}
			return
		}
		mr := multipart.NewReader(r, params["boundary"])
		for {
			p, err := mr.NextPart()
			if err != nil {
				return
			}
			walk(p, p.Header.Get("Content-Type")) // multipart decodes quoted-printable
		}
	}
	walk(m.Body, m.Header.Get("Content-Type"))
	return m.Header, text, html, kinds
}

func TestEmailsCarryTextAndCleanHTML(t *testing.T) {
	f := newSMTPStub(t, nil)
	m := f.mailer()
	v := mailView{Subject: "123456 is your ghms.ng code", Preheader: "It expires in 10 minutes.", Code: "123456",
		Text: "Your ghms.ng code is 123456.\n\nIt expires in 10 minutes.\n\nIf you didn't ask, ignore this <script>alert(1)</script>."}
	if err := m.SendView(context.Background(), "owner@gmail.com", "ghms.ng", v); err != nil {
		t.Fatal(err)
	}
	h, text, html, kinds := parts(t, f.msgs[0])
	if f.hello != "ghms.ng" {
		t.Errorf("introduced itself as %q: mail servers count \"localhost\" against a sender", f.hello)
	}
	if h.Get("Auto-Submitted") != "auto-generated" || h.Get("Message-Id") == "" || h.Get("Date") == "" {
		t.Errorf("headers %v", h)
	}
	if strings.Join(kinds, " ") != "multipart/alternative text/plain text/html" {
		t.Errorf("parts %v", kinds)
	}
	if !strings.Contains(text, "code is 123456.") {
		t.Errorf("text part %q", text)
	}
	for _, want := range []string{"letter-spacing:8px;color:#1d4ed8\">123456</td>", "It expires in 10 minutes.", "&lt;script&gt;", "max-width:560px", `name="color-scheme"`} {
		if !strings.Contains(html, want) {
			t.Errorf("the HTML lacks %q", want)
		}
	}
	if strings.Contains(html, "<script>") || strings.Contains(html, "http://") && !strings.Contains(v.Text, "http://") {
		t.Error("the HTML must carry no script and nothing from outside")
	}
}

func TestGuestEmailLaysOutFactsAndQR(t *testing.T) {
	f := newSMTPStub(t, nil)
	j := guestJob{Email: "guest@gmail.com", Hotel: "Palm Royal", Subject: "Your booking at Palm Royal (AB12)", Code: "AB12",
		Mail: "Dear Ada,\n\nYour booking is confirmed.\n\nReference: AB12\nRoom: Deluxe\nCheck-in: Sat 2 Jan 2027\n\nYour receipt: https://ghms.ng/r/abc\n\nPalm Royal\n0803 000 0000\n"}
	if err := f.mailer().sendGuest(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	_, text, html, kinds := parts(t, f.msgs[0])
	if strings.Join(kinds, " ") != "multipart/alternative text/plain multipart/related text/html image/png" {
		t.Fatalf("parts %v", kinds)
	}
	if !strings.Contains(text, "Reference: AB12") {
		t.Errorf("text %q", text)
	}
	for _, want := range []string{">Reference</td>", ">AB12</td>", ">Check-in</td>", `href="https://ghms.ng/r/abc"`, `src="cid:booking@hms"`, "Sent for Palm Royal by"} {
		if !strings.Contains(html, want) {
			t.Errorf("the HTML lacks %q", want)
		}
	}
	if os.Getenv("HMS_MAIL_PREVIEW") != "" { // write the HTML to look at it in a browser
		os.WriteFile(filepath.Join(os.Getenv("HMS_MAIL_PREVIEW"), "booking.html"), []byte(html), 0o644)
		os.WriteFile(filepath.Join(os.Getenv("HMS_MAIL_PREVIEW"), "code.html"), []byte(mailHTML(mailView{Subject: "123456 is your ghms.ng code", Code: "123456",
			Text: "Your ghms.ng code is 123456.\n\nType it on the ghms.ng page you came from. It expires in 10 minutes.\n\nNever share this code: ghms.ng will never ask you for it.\n\nIf you didn't ask for this code, you can ignore this email."})), 0o644)
		os.WriteFile(filepath.Join(os.Getenv("HMS_MAIL_PREVIEW"), "link.html"), []byte(mailHTML(mailView{Subject: "Choose a new password", Button: "Choose a new password",
			Text: "Open this link within 1 hour to choose a new password for Palm Royal.\n\nhttps://ghms.ng/owner/reset?t=abc123\n\nIf you didn't ask for it, leave it alone: your password hasn't changed."})), 0o644)
	}
}

func TestMailFailuresSayWhy(t *testing.T) {
	for _, c := range []struct {
		refuse map[string]string
		stage  string
		says   string
	}{
		{map[string]string{"AUTH": "535 5.7.8 Username and Password not accepted"}, "login", "app password"},
		{map[string]string{"MAIL": "553 5.7.1 Sender address rejected: not owned by user"}, "sender", "bookings@ghms.ng"},
		{map[string]string{"RCPT": "550 5.1.1 The email account that you tried to reach does not exist"}, "recipient", "nobody@gmail.com"},
	} {
		f := newSMTPStub(t, c.refuse)
		err := f.mailer().Send(context.Background(), "nobody@gmail.com", "ghms.ng", "Test", "Hello")
		var me *MailError
		if err == nil || !errorsAs(err, &me) || me.Stage != c.stage || !strings.Contains(mailWhy(err), c.says) || strings.Contains(mailWhy(err), "secret") {
			t.Errorf("%v: got %v (%s)", c.refuse, err, mailWhy(err))
		}
	}
	m := &Mailer{Host: "127.0.0.1", Port: "1", From: "a@ghms.ng"}
	if err := m.Send(context.Background(), "x@gmail.com", "ghms.ng", "T", "B"); err == nil || !strings.Contains(mailWhy(err), "Couldn't reach the mail server") {
		t.Errorf("a closed port: %v", err)
	}
}

func errorsAs(err error, target **MailError) bool { return errors.As(err, target) }
