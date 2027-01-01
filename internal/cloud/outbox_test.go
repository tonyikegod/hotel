package cloud

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// smsDesk is an SMS company that does as each test says.
type smsDesk struct {
	*httptest.Server
	tries  atomic.Int64
	took   atomic.Int64
	mu     sync.Mutex
	answer func(w http.ResponseWriter, r *http.Request) bool // true: it answered itself
}

func newSMSDesk(t *testing.T) *smsDesk {
	d := &smsDesk{}
	d.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.tries.Add(1)
		d.mu.Lock()
		f := d.answer
		d.mu.Unlock()
		if f != nil && f(w, r) {
			return
		}
		d.took.Add(1)
		io.WriteString(w, `{"message_id":"1"}`)
	}))
	t.Cleanup(d.Close)
	return d
}

func (d *smsDesk) set(f func(w http.ResponseWriter, r *http.Request) bool) {
	d.mu.Lock()
	d.answer = f
	d.mu.Unlock()
}

func refuse(code int) func(http.ResponseWriter, *http.Request) bool {
	return func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(code); return true }
}

// outboxServer is a platform whose guest messages go out only when a test
// says so, with one hotel (7).
func outboxServer(t *testing.T, sms *Termii, mail *Mailer) (*Server, *alertBot) {
	t.Helper()
	bot := newAlertBot(t)
	s, err := New(Config{DataDir: t.TempDir(), PublicURL: "https://ghms.ng", Secret: strings.Repeat("x", 40), SMS: sms, Mail: mail,
		Telegram: &Telegram{Token: "test", BaseURL: bot.URL, Client: bot.Client()}})
	if err != nil {
		t.Fatal(err)
	}
	s.guests.stop()
	<-s.guests.done
	t.Cleanup(s.Close)
	if _, err := s.control.db.Exec(`INSERT INTO tenants(id,slug,name,mode,telegram_chat_id,created_at) VALUES(7,'inn','Inn','cloud','owner',?)`, stamp(time.Now())); err != nil {
		t.Fatal(err)
	}
	return s, bot
}

func (s *Server) outboxRow(t *testing.T, dedupe string) (status, lastError string, attempts int, next time.Time) {
	t.Helper()
	var at string
	if err := s.control.db.QueryRow(`SELECT status,last_error,attempts,next_at FROM guest_outbox WHERE dedupe=?`, dedupe).Scan(&status, &lastError, &attempts, &at); err != nil {
		t.Fatal(err)
	}
	next, _ = time.Parse(time.RFC3339, at)
	return
}

func sendNow(t *testing.T, s *Server) int {
	t.Helper()
	n, err := s.guests.sendDue(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func (s *Server) allDue(t *testing.T) {
	t.Helper()
	if _, err := s.control.db.Exec(`UPDATE guest_outbox SET next_at='2000-01-01T00:00:00Z' WHERE status='waiting'`); err != nil {
		t.Fatal(err)
	}
}

// If the database can't note that a message went, the guest must not get it
// again and again: the message is taken before it is sent.
func TestAGuestIsNotTextedAgainAndAgain(t *testing.T) {
	desk := newSMSDesk(t)
	s, _ := outboxServer(t, &Termii{APIKey: "k", Sender: "GHMS", BaseURL: desk.URL}, nil)
	if err := s.guests.add(guestJob{tenant: 7, purpose: "confirmed", booking: "B1", dedupe: "a", Phone: "08031234567", SMS: "Booking B1 confirmed."}); err != nil {
		t.Fatal(err)
	}
	// Sent, but never noted: this is what a full disk or a stop there leaves.
	s.control.db.Exec(`CREATE TRIGGER no_note BEFORE UPDATE OF status ON guest_outbox WHEN NEW.status='sent' BEGIN SELECT raise(ABORT,'disk full'); END`)
	for range 5 {
		s.guests.sendDue(context.Background())
	}
	if n := desk.took.Load(); n != 1 {
		t.Fatalf("the guest got the same SMS %d times within a second", n)
	}
	// A message that can never be noted still ends.
	for range 20 {
		s.allDue(t)
		s.guests.sendDue(context.Background())
	}
	if n := desk.took.Load(); n > int64(len(retryAfter)+1) {
		t.Fatalf("sent %d times in all", n)
	}
	if status, _, _, _ := s.outboxRow(t, "a"); status != "failed" {
		t.Fatalf("still %s", status)
	}
}

// Two senders (an old and a new program for a moment) never send one message
// twice.
func TestTwoSendersTakeAMessageOnce(t *testing.T) {
	desk := newSMSDesk(t)
	s, _ := outboxServer(t, &Termii{APIKey: "k", Sender: "GHMS", BaseURL: desk.URL}, nil)
	desk.set(func(http.ResponseWriter, *http.Request) bool { time.Sleep(50 * time.Millisecond); return false })
	for i := range 20 {
		s.guests.add(guestJob{tenant: 7, purpose: "confirmed", booking: "B", dedupe: fmt.Sprint("m", i), Phone: "08031234567", SMS: "Hello"})
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); s.guests.sendDue(context.Background()) }()
	}
	wg.Wait()
	if n := desk.took.Load(); n != 20 {
		t.Fatalf("20 messages went out %d times", n)
	}
}

// "Sent" is said only when a company took the message.
func TestNothingSentIsNeverCalledSent(t *testing.T) {
	desk := newSMSDesk(t)
	s, bot := outboxServer(t, &Termii{APIKey: "k", Sender: "GHMS", BaseURL: desk.URL}, nil)
	s.guests.add(guestJob{tenant: 7, purpose: "confirmed", booking: "BAD", dedupe: "bad", Phone: "12345", SMS: "Booking BAD confirmed."})
	s.guests.add(guestJob{tenant: 7, purpose: "confirmed", booking: "MAIL", dedupe: "mail", Email: "guest@example.com", Mail: "Booking MAIL confirmed."})
	sendNow(t, s)
	if got := s.messageState(context.Background(), 7, "BAD", "confirmed"); got != "failed" {
		t.Errorf("a phone number that can't be texted: %q", got)
	}
	if got := s.messageState(context.Background(), 7, "MAIL", "confirmed"); got == "sent" {
		t.Error("email isn't set up, yet the message is called sent")
	}
	if got := bot.wait(t, "the hotel is told at once", 1); !strings.Contains(got[0], "BAD") {
		t.Error(got)
	}
	if desk.tries.Load() != 0 {
		t.Error("nothing should have been tried")
	}
}

// A guest who got the SMS has been reached, even if the email never goes.
func TestTheHotelIsNotAskedToCallAGuestWhoGotTheSMS(t *testing.T) {
	desk := newSMSDesk(t)
	s, bot := outboxServer(t, &Termii{APIKey: "k", Sender: "GHMS", BaseURL: desk.URL}, &Mailer{Host: "127.0.0.1", Port: "1", From: "a@x.example"})
	s.guests.add(guestJob{tenant: 7, purpose: "confirmed", booking: "B1", dedupe: "a", Phone: "08031234567", SMS: "Hi", Email: "g@example.com", Mail: "Hi"})
	for range len(retryAfter) + 2 {
		s.allDue(t)
		s.guests.rested()
		sendNow(t, s)
	}
	status, why, _, _ := s.outboxRow(t, "a")
	if status != "sent" || !strings.Contains(why, "email") || strings.Contains(why, "g@example.com") {
		t.Errorf("%s, %q", status, why)
	}
	if desk.took.Load() != 1 {
		t.Errorf("SMS sent %d times", desk.took.Load())
	}
	time.Sleep(100 * time.Millisecond)
	if got := bot.list(); len(got) != 0 {
		t.Errorf("false alarm: %v", got)
	}
}

// An SMS company that hangs doesn't use up the email's time.
func TestASlowSMSCompanyDoesNotStopTheEmail(t *testing.T) {
	desk := newSMSDesk(t)
	over := make(chan struct{})
	t.Cleanup(func() { close(over) })
	desk.set(func(_ http.ResponseWriter, r *http.Request) bool {
		select {
		case <-over:
		case <-r.Context().Done():
		}
		return true
	})
	was := smsTime
	smsTime = 200 * time.Millisecond
	defer func() { smsTime = was }()
	s, _ := outboxServer(t, &Termii{APIKey: "k", Sender: "GHMS", BaseURL: desk.URL}, &Mailer{Host: "127.0.0.1", Port: "1", From: "a@x.example"})
	s.guests.add(guestJob{tenant: 7, purpose: "confirmed", booking: "B1", dedupe: "a", Phone: "08031234567", SMS: "Hi", Email: "g@example.com", Mail: "Hi"})
	sendNow(t, s)
	if _, why, _, _ := s.outboxRow(t, "a"); !strings.Contains(why, "sms: no answer") || !strings.Contains(why, "email: connect") {
		t.Errorf("%q", why)
	}
}

// While a company is down, messages wait without being used up, and it isn't
// hammered; when it is back, all go.
func TestMessagesWaitOutAnSMSOutage(t *testing.T) {
	desk := newSMSDesk(t)
	s, bot := outboxServer(t, &Termii{APIKey: "k", Sender: "GHMS", BaseURL: desk.URL}, nil)
	desk.set(refuse(503))
	const all = 100
	for i := range all {
		s.guests.add(guestJob{tenant: 7, purpose: "confirmed", booking: fmt.Sprint("B", i), dedupe: fmt.Sprint("m", i), Phone: "08031234567", SMS: "Hi"})
	}
	for range 10 {
		s.allDue(t)
		sendNow(t, s)
	}
	if n := desk.tries.Load(); n > outageAfter+sendersAtOnce {
		t.Errorf("a company that is down was asked %d times", n)
	}
	var used int
	s.control.db.QueryRow(`SELECT max(attempts) FROM guest_outbox`).Scan(&used)
	if used > 2 {
		t.Errorf("waiting used up %d of the tries", used)
	}
	c := s.guests.check(context.Background(), time.Now())
	if c.State == "ok" || !strings.Contains(c.Text, "SMS company") {
		t.Errorf("health says %+v", c)
	}
	desk.set(nil)
	s.guests.rested()
	for range 10 {
		s.allDue(t)
		sendNow(t, s)
	}
	if n := desk.took.Load(); n != all {
		t.Errorf("%d of %d went", n, all)
	}
	if c := s.guests.check(context.Background(), time.Now()); c.State != "ok" {
		t.Errorf("health after it is back: %+v", c)
	}
	if got := bot.list(); len(got) != 0 {
		t.Error(got)
	}
}

// A wrong number is one guest's trouble, not the company's.
func TestAWrongNumberDoesNotPauseEverybody(t *testing.T) {
	desk := newSMSDesk(t)
	desk.set(func(w http.ResponseWriter, r *http.Request) bool {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), "2348030000000") {
			w.WriteHeader(400)
			return true
		}
		return false
	})
	s, _ := outboxServer(t, &Termii{APIKey: "k", Sender: "GHMS", BaseURL: desk.URL}, nil)
	for i := range 12 {
		phone := "08030000000"
		if i >= 8 {
			phone = "08031234567"
		}
		s.guests.add(guestJob{tenant: 7, purpose: "confirmed", booking: fmt.Sprint("B", i), dedupe: fmt.Sprint("m", i), Phone: phone, SMS: "Hi"})
	}
	sendNow(t, s)
	if n := desk.took.Load(); n != 4 {
		t.Errorf("%d of 4 good numbers were texted", n)
	}
}

// Messages don't wait for ever behind a company that never comes back.
func TestAnOldMessageIsGivenUp(t *testing.T) {
	desk := newSMSDesk(t)
	desk.set(refuse(503))
	s, bot := outboxServer(t, &Termii{APIKey: "k", Sender: "GHMS", BaseURL: desk.URL}, nil)
	s.guests.add(guestJob{tenant: 7, purpose: "confirmed", booking: "OLD", dedupe: "a", Phone: "08031234567", SMS: "Hi"})
	s.control.db.Exec(`UPDATE guest_outbox SET created_at=?`, stamp(time.Now().Add(-messageUseful-time.Minute)))
	sendNow(t, s)
	if status, _, _, _ := s.outboxRow(t, "a"); status != "failed" {
		t.Error(status)
	}
	bot.wait(t, "the hotel is told", 1)
}
