package e2e

import (
	"bufio"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"hms/internal/cloud"
)

// fakeSMTP accepts mail without TLS (allowed for 127.0.0.1) and keeps it.
type fakeSMTP struct {
	mu   sync.Mutex
	mail []string
	addr string
	down bool // refuse every message, like a mail server that is down
}

func newFakeSMTP(t *testing.T) *fakeSMTP {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSMTP{addr: ln.Addr().String()}
	t.Cleanup(func() { ln.Close() })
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

func (f *fakeSMTP) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	say := func(s string) { c.Write([]byte(s + "\r\n")) }
	say("220 fake ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			say("250-fake\r\n250 AUTH PLAIN")
		case strings.HasPrefix(cmd, "AUTH"):
			say("235 ok")
		case strings.HasPrefix(cmd, "MAIL"), strings.HasPrefix(cmd, "RCPT"):
			f.mu.Lock()
			down := f.down
			f.mu.Unlock()
			if down {
				say("451 try again later")
				continue
			}
			say("250 ok")
		case cmd == "DATA":
			say("354 go")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil || l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			f.mu.Lock()
			f.mail = append(f.mail, b.String())
			f.mu.Unlock()
			say("250 queued")
		case cmd == "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func TestGuestConfirmations(t *testing.T) {
	var mu sync.Mutex
	var sms []map[string]string
	termii := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]string
		json.NewDecoder(r.Body).Decode(&m)
		if r.URL.Path != "/api/sms/send" || m["api_key"] != "TK" {
			w.WriteHeader(401)
			w.Write([]byte(`{"message":"bad key"}`))
			return
		}
		mu.Lock()
		sms = append(sms, m)
		mu.Unlock()
		w.Write([]byte(`{"message_id":"123","message":"Successfully Sent"}`))
	}))
	defer termii.Close()
	smtpSrv := newFakeSMTP(t)
	host, port, _ := net.SplitHostPort(smtpSrv.addr)

	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	s, err := cloud.New(cloud.Config{OTP: fakeCodes(t), DataDir: t.TempDir(), PublicURL: ts.URL, Secret: strings.Repeat("s", 40),
		SMS:  &cloud.Termii{APIKey: "TK", Sender: "GrandView", Channel: "dnd", BaseURL: termii.URL},
		Mail: &cloud.Mailer{Host: host, Port: port, User: "u", Pass: "p", From: "bookings@hms.test"}})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = s
	t.Cleanup(func() { ts.Close(); s.Close() })

	signup(t, ts.URL, "lekkisuites", "cloud")
	staff := &client{t: t, base: ts.URL + "/h/lekkisuites/staff"}
	staff.token = staff.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "owner-password"})["token"].(string)
	rt := staff.must("POST", "/api/v1/room-types", map[string]any{"name": "Studio", "rate_kobo": 4000000, "sell_online": true})
	staff.must("POST", "/api/v1/rooms", map[string]any{"number": "A1", "room_type_id": rt["id"], "active": true})
	staff.must("POST", "/api/v1/taxes", map[string]any{"name": "VAT", "rate_bp": 750, "applies_to": "all", "active": true})
	// The hotel profile (T25) gives guests the address, phone and times.
	staff.must("POST", "/api/v1/profile", map[string]any{"address": "5 Admiralty Way, Lekki", "phone": "0812 000 1111"})
	staff.must("POST", "/api/v1/settings/checkout", map[string]any{"check_in_time": "15:00", "checkout_time": "12:00"})

	public := &client{t: t, base: ts.URL + "/h/lekkisuites"}
	in, out := time.Now().AddDate(0, 0, 7).Format("2006-01-02"), time.Now().AddDate(0, 0, 8).Format("2006-01-02")
	_, b := public.call("POST", "/api/book", map[string]any{"room_type_id": rt["id"], "check_in": in, "check_out": out,
		"guest": map[string]string{"name": "Tolu Bakare", "phone": "0803 123 4567", "email": "tolu@example.com"}})
	if b["grand_total_kobo"] != float64(4300000) {
		t.Fatalf("total with VAT: %v", b)
	}
	ref := b["ref"].(string)

	eventually(t, "SMS and email sent", func() bool {
		mu.Lock()
		defer mu.Unlock()
		smtpSrv.mu.Lock()
		defer smtpSrv.mu.Unlock()
		return len(sms) == 1 && len(smtpSrv.mail) == 1
	})
	if m := sms[0]; m["to"] != "2348031234567" || m["from"] != "GrandView" || m["channel"] != "dnd" || !strings.Contains(m["sms"], ref) || !strings.Contains(m["sms"], "N43,000") || len(m["sms"]) > 160 {
		t.Fatalf("sms: %+v", m)
	}
	if !strings.Contains(sms[0]["sms"], "Questions: 0812 000 1111") {
		t.Fatalf("SMS doesn't give the hotel's phone: %s", sms[0]["sms"])
	}
	if mail := smtpSrv.mail[0]; !strings.Contains(mail, "Content-Type: image/png") || !strings.Contains(mail, "cid:booking@hms") || !strings.Contains(mail, ref) || !strings.Contains(mail, "Tolu Bakare") || !strings.Contains(mail, "To: <tolu@example.com>") ||
		!strings.Contains(mail, "5 Admiralty Way, Lekki") || !strings.Contains(mail, "Check-in from 15:00, check-out by 12:00.") {
		t.Fatalf("email:\n%s", mail)
	}
	t.Logf("SMS: %s", sms[0]["sms"])

	// Owner can turn guest messages off.
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "lekkisuites@example.com", "password": "owner-password"})["token"].(string)
	owner.must("POST", "/owner/api/settings", map[string]any{"notify_guests": false})
	public.call("POST", "/api/book", map[string]any{"room_type_id": rt["id"], "check_in": out, "check_out": time.Now().AddDate(0, 0, 9).Format("2006-01-02"),
		"guest": map[string]string{"name": "Quiet Guest", "phone": "08030000000"}})
	time.Sleep(300 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(sms) != 1 {
		t.Fatalf("message sent with guest messages off: %d", len(sms))
	}
}

func TestNigerianNumbers(t *testing.T) {
	for in, want := range map[string]string{"08031234567": "2348031234567", "+234 803 123 4567": "2348031234567",
		"2348031234567": "2348031234567", "8031234567": "2348031234567", "+44 7700 900123": "447700900123", "12345": ""} {
		if got := cloud.NigerianNumber(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
}
