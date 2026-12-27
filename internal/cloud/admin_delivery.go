package cloud

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Each send uses an immutable provider snapshot. Restoring the VPS defaults
// does not interrupt messages already in flight.
type providers struct {
	mu    sync.Mutex
	bot   atomic.Pointer[botSettings]
	wa    atomic.Pointer[deliveryInput]
	sms   atomic.Pointer[Termii]
	email atomic.Pointer[Mailer]
	// google tells Google's Indexing API about job pages (T154).
	google   atomic.Pointer[googleIndexer]
	jobsBusy atomic.Bool // one round of job notices at a time
}

func (s *Server) smsProvider() *Termii {
	t := s.delivery.sms.Load()
	if t == nil {
		t = s.cfg.SMS
	}
	if t == nil {
		t = &Termii{}
	}
	if w := s.delivery.wa.Load(); w != nil {
		v := *t
		v.WhatsAppDevice, v.WhatsAppTemplates = w.Device, w.Templates
		return &v
	}
	return t
}
func (s *Server) emailProvider() *Mailer {
	if v := s.delivery.email.Load(); v != nil {
		return v
	}
	if s.cfg.Mail != nil {
		return s.cfg.Mail
	}
	return &Mailer{}
}

type deliveryInput struct {
	Device, Templates, Bot, Chat                                  string
	Channel, Sender, Route, Key, Host, Port, User, Password, From string
	Kind                                                          string // how email is sent (T118): gmail, workspace, custom…
	Reset                                                         bool
}

func providerCipher(secret string) (cipher.AEAD, error) {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("allhotel.ng/delivery-settings/v1")) // a fixed label: changing it would make saved settings unreadable
	block, e := aes.NewCipher(mac.Sum(nil))
	if e != nil {
		return nil, e
	}
	return cipher.NewGCM(block)
}

func (s *Server) applyDelivery(d deliveryInput) {
	if d.Channel == "google" {
		if k, err := parseGoogleKey(d.Key); d.Reset || err != nil {
			s.delivery.google.Store(nil)
		} else {
			s.delivery.google.Store(&googleIndexer{k: k})
		}
		return
	}
	if d.Channel == "telegram" {
		if d.Reset {
			s.delivery.bot.Store(nil)
		} else {
			s.delivery.bot.Store(&botSettings{s.telegramWithToken(d.Key), d.Bot, d.Chat})
		}
		return
	}
	if d.Channel == "whatsapp" {
		if d.Reset {
			s.delivery.wa.Store(nil)
		} else {
			s.delivery.wa.Store(&d)
		}
		return
	}
	if d.Channel == "sms" {
		if d.Reset {
			s.delivery.sms.Store(nil)
			return
		}
		t := Termii{}
		if s.cfg.SMS != nil {
			t = *s.cfg.SMS
		}
		t.APIKey, t.Sender, t.Channel = d.Key, d.Sender, d.Route
		s.delivery.sms.Store(&t)
	} else {
		if d.Reset {
			s.delivery.email.Store(nil)
			return
		}
		s.delivery.email.Store(&Mailer{Host: d.Host, Port: d.Port, User: d.User, Pass: d.Password, From: d.From, Kind: d.Kind,
			PublicOnly: d.Kind == "custom" && !s.operatorHost(d.Host)})
	}
}

func sealDelivery(secret string, d deliveryInput) ([]byte, error) {
	box, err := providerCipher(secret)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, box.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return nil, err
	}
	data, err := json.Marshal(d)
	if err != nil {
		return nil, err
	}
	return box.Seal(nonce, nonce, data, []byte(d.Channel)), nil
}

func (s *Server) loadDelivery() error {
	var rotate []deliveryInput
	rows, e := s.control.db.Query("SELECT channel,sealed FROM delivery_settings")
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var channel string
		var box []byte
		if e = rows.Scan(&channel, &box); e != nil {
			return e
		}
		var d deliveryInput
		for i, key := range append([]string{s.cfg.Secret}, s.cfg.PreviousSecrets...) {
			a, e := providerCipher(key)
			if e != nil {
				return e
			}
			n := a.NonceSize()
			if len(box) <= n {
				break
			}
			data, err := a.Open(nil, box[:n], box[n:], []byte(channel))
			if err == nil && json.Unmarshal(data, &d) == nil && d.Channel == channel {
				if i > 0 {
					rotate = append(rotate, d)
				}
				break
			}
		}
		if d.Channel != channel {
			return errors.New("cannot open delivery settings: restore the previous HMS secret before restarting")
		}
		s.applyDelivery(d)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	// Rewrap during a staged key change, before the previous key is retired.
	for _, d := range rotate {
		sealed, err := sealDelivery(s.cfg.Secret, d)
		if err != nil {
			return err
		}
		if _, err = s.control.db.Exec("UPDATE delivery_settings SET sealed=? WHERE channel=?", sealed, d.Channel); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) mailHosts() []string {
	out := []string{"smtp.gmail.com", "smtp.office365.com", "smtp.zoho.com", "smtp.sendgrid.net", "smtp.postmarkapp.com", "smtp.mailgun.org"}
	hosts := os.Getenv("HMS_ADMIN_SMTP_HOSTS")
	if s.cfg.Mail != nil {
		hosts += "," + s.cfg.Mail.Host
	}
	for _, h := range strings.Split(hosts, ",") {
		if h = strings.TrimSpace(h); h != "" {
			out = append(out, h)
		}
	}
	return out
}

func (s *Server) saveDelivery(ctx context.Context, a Admin, d deliveryInput) error {
	chat := d.Channel == "whatsapp" || d.Channel == "telegram"
	if !chat && d.Channel != "sms" && d.Channel != "email" && d.Channel != "google" {
		return bad("choose a supported provider")
	}
	if !d.Reset {
		if d.Channel == "google" {
			if _, err := parseGoogleKey(d.Key); err != nil {
				return err
			}
			d = deliveryInput{Channel: "google", Key: strings.TrimSpace(d.Key)}
		} else if chat {
			var err error
			d, err = s.chatInput(ctx, d)
			if err != nil {
				return err
			}
		} else if d.Channel == "email" {
			checked, err := s.checkMail(d)
			if err != nil {
				return err
			}
			if checked.Password == "" { // kept when the server and sign-in stay the same
				if old := s.delivery.email.Load(); old != nil && old.Host == checked.Host && strings.EqualFold(old.User, checked.User) {
					checked.Password = old.Pass
				}
			}
			if checked.Password == "" {
				return bad("enter the password")
			}
			d = deliveryInput{Channel: "email", Kind: checked.Kind, Host: checked.Host, Port: checked.Port, From: checked.From, User: checked.User, Password: checked.Password}
		} else {
			d.Sender = strings.TrimSpace(d.Sender)
			if d.Sender == "" || len(d.Sender) > 32 || strings.TrimSpace(d.Key) == "" || (d.Route != "generic" && d.Route != "dnd") {
				return bad("enter the approved sender, channel and Termii API key")
			}
			d = deliveryInput{Channel: "sms", Sender: d.Sender, Route: d.Route, Key: d.Key}
		}
	}
	s.delivery.mu.Lock()
	defer s.delivery.mu.Unlock()
	tx, e := s.control.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	action := "delivery_updated"
	if d.Reset {
		action = "delivery_restored"
		_, e = tx.Exec("DELETE FROM delivery_settings WHERE channel=?", d.Channel)
	} else {
		sealed, err := sealDelivery(s.cfg.Secret, d)
		if err != nil {
			return err
		}
		_, e = tx.Exec(`INSERT INTO delivery_settings(channel,sealed,updated_at) VALUES(?,?,?) ON CONFLICT(channel) DO UPDATE SET sealed=excluded.sealed,updated_at=excluded.updated_at`, d.Channel, sealed, stamp(s.now()))
	}
	if e != nil {
		return e
	}
	if _, e = tx.Exec("INSERT INTO admin_audit(admin_id,admin_email,action,details,created_at) VALUES(?,?,?,?,?)", a.ID, a.Email, action, d.Channel, stamp(s.now())); e != nil {
		return e
	}
	if e = tx.Commit(); e != nil {
		return e
	}
	s.applyDelivery(d)
	return nil
}

func (s *Server) adminDelivery(w http.ResponseWriter, r *http.Request, a Admin) {
	if r.Method == "POST" {
		var d deliveryInput
		if e := readJSON(w, r, &d, 24<<10); e != nil { // a Google JSON key is about 2.4 KB
			s.writeErr(w, bad("invalid provider settings"))
			return
		}
		if e := s.saveDelivery(r.Context(), a, d); e != nil {
			s.writeErr(w, e)
			return
		}
	}
	t, m := s.smsProvider(), s.emailProvider()
	bot := s.bot()
	route := t.Channel
	if route == "" {
		route = "generic"
	}
	port := m.Port
	if port == "" {
		port = "587"
	}
	otp := os.Getenv("HMS_OTP_SMS_CHANNEL")
	if otp == "" {
		otp = route
	}
	if s.cfg.OTP != nil {
		otp = "custom"
	}
	out := map[string]any{
		"sms": t.enabled(), "sender": t.Sender, "route": route, "otp": otp, "sms_custom": s.delivery.sms.Load() != nil,
		"email": m.enabled(), "host": m.Host, "port": port, "from": m.From, "hosts": s.mailHosts(), "email_custom": s.delivery.email.Load() != nil,
		"kind": mailKind(m), "user": m.User, "ways": mailWays,
		"whatsapp": len(t.templateNames()) > 0, "whatsapp_custom": s.delivery.wa.Load() != nil, "device": t.WhatsAppDevice, "templates": t.WhatsAppTemplates, "names": t.templateNames(),
		"paystack": s.cfg.Paystack.enabled(), "telegram": bot.enabled(), "bot": bot.username, "chat": bot.chat, "telegram_custom": s.delivery.bot.Load() != nil,
	}
	for k, v := range s.googleStatus(r.Context()) { // T154: job notices to Google
		out[k] = v
	}
	writeJSON(w, 200, out)
}

// mailKind is how the email in use is sent.
func mailKind(m *Mailer) string {
	if m.Kind != "" {
		return m.Kind
	}
	if m.Host == "" {
		return "gmail"
	}
	return guessWay(m.Host, m.User)
}

// adminMailDNS says whether the From domain has the records Gmail checks.
func (s *Server) adminMailDNS(w http.ResponseWriter, r *http.Request, a Admin) {
	m := s.emailProvider()
	from := r.URL.Query().Get("from")
	if from == "" {
		from = m.From
	}
	if a, err := mail.ParseAddress(from); err != nil || a.Address != from {
		s.writeErr(w, bad("enter a From address first"))
		return
	}
	writeJSON(w, 200, checkMailDNS(r.Context(), from))
}

func (s *Server) adminDeliveryTest(w http.ResponseWriter, r *http.Request, a Admin) {
	var in struct{ Channel, To, Template string }
	if e := readJSON(w, r, &in, 1024); e != nil {
		s.writeErr(w, bad("invalid test request"))
		return
	}
	sms, m := s.smsProvider(), s.emailProvider()
	phone := NigerianNumber(in.To)
	bot := s.bot()
	if !(in.Channel == "telegram" && bot.enabled() && bot.chat != "" || in.Channel == "whatsapp" && phone != "" && sms.enabled() && sms.WhatsAppDevice != "" && sms.templateID(in.Template) != "" || in.Channel == "sms" && phone != "" && sms.enabled() || in.Channel == "email" && m.enabled()) {
		s.writeErr(w, bad("check the provider and test destination"))
		return
	}
	if !s.limiter.allow(fmt.Sprintf("delivery-test/%d", a.ID)) {
		writeJSON(w, 429, map[string]string{"error": "Wait a minute before testing again"})
		return
	}
	if e := s.control.RecordAdmin(r.Context(), a, "delivery_test", 0, in.Channel); e != nil {
		s.writeErr(w, e)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	var e error
	if in.Channel == "telegram" {
		e = bot.Send(ctx, bot.chat, "ghms.ng · Telegram administrator alerts are connected.")
	} else if in.Channel == "whatsapp" {
		e = sms.whatsapp(ctx, phone, guestJob{Template: in.Template, Hotel: "ghms.ng", Code: "TEST", SMS: "WhatsApp delivery test"})
	} else if in.Channel == "sms" {
		e = sms.Send(ctx, phone, Brand()+": This is your platform administrator SMS test.")
	} else {
		e = m.Send(ctx, a.Email, Brand(), "Email delivery test", "Your "+Brand()+" email works.\n\nThis test reached your inbox. If it landed in Spam, mark it \"Not spam\" and ask your host to switch on DKIM and DMARC for "+domainOf(m.From)+".\n\nMail server: "+m.Host+"\nFrom: "+m.From)
	}
	if s.track(0, in.Channel, "admin_test", e) != nil {
		why := "test failed, check the provider settings"
		if in.Channel == "email" {
			why = "The test email wasn't sent. " + mailWhy(e)
		}
		s.log.Warn("delivery test failed", "channel", in.Channel, "why", why)
		s.writeErr(w, bad("%s", why))
		return
	}
	writeJSON(w, 200, map[string]bool{"accepted": true})
}

// Codes one internet address may ask for in a day.
const (
	smsCodesPerIP   = 40
	emailCodesPerIP = 150
)

// emailCodeLimit is how many sign-up emails may go out in a day.
func emailCodeLimit() int {
	if n, e := strconv.Atoi(os.Getenv("HMS_OTP_EMAIL_DAILY_CAP")); e == nil && n >= 0 {
		return n
	}
	return 1000
}

func otpLimit() int {
	if n, e := strconv.Atoi(os.Getenv("HMS_OTP_DAILY_CAP")); e == nil && n >= 0 {
		return n
	}
	return 300
}

// Never retry a successful send just because the counter write failed.
func (s *Server) track(id int64, channel, purpose string, deliveryErr error) error {
	ok, fail := 1, 0
	if deliveryErr != nil {
		ok, fail = 0, 1
	}
	now := s.now()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, e := s.control.db.ExecContext(ctx, `INSERT INTO message_usage(day,tenant_id,channel,purpose,accepted,failed,last_at)
 VALUES(?,?,?,?,?,?,?) ON CONFLICT(day,tenant_id,channel,purpose) DO UPDATE SET accepted=accepted+excluded.accepted,failed=failed+excluded.failed,last_at=max(last_at,excluded.last_at)`, lagosDate(now), id, channel, purpose, ok, fail, stamp(now))
	if e != nil {
		s.log.Warn("could not count message", "channel", channel)
	}
	return deliveryErr
}
