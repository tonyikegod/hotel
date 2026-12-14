package cloud

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"hms/internal/qr"
	"html"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/smtp"
	"strings"
	"time"

	"hms/internal/auth"
	"hms/internal/hotel"
)

// Termii sends SMS (https://developer.termii.com).
type Termii struct {
	WhatsAppDevice, WhatsAppTemplates string
	APIKey                            string
	Sender                            string // approved sender ID
	Channel                           string // "dnd" (transactional, needs DND approval) or "generic"
	BaseURL                           string // from your Termii dashboard, e.g. https://api.ng.termii.com
	Client                            *http.Client
}

func (t *Termii) enabled() bool { return t != nil && t.APIKey != "" && t.Sender != "" }

// NigerianNumber turns 0803..., +234803... or 234803... into 234803...
func NigerianNumber(p string) string {
	var b strings.Builder
	for _, c := range p {
		if c >= '0' && c <= '9' {
			b.WriteRune(c)
		}
	}
	d := b.String()
	switch {
	case strings.HasPrefix(d, "234") && len(d) == 13:
		return d
	case strings.HasPrefix(d, "0") && len(d) == 11:
		return "234" + d[1:]
	case len(d) == 10 && (d[0] == '7' || d[0] == '8' || d[0] == '9'):
		return "234" + d
	}
	if strings.HasPrefix(p, "+") && len(d) >= 8 { // other countries in full international form
		return d
	}
	return ""
}

func (t *Termii) Send(ctx context.Context, to, text string) error {
	if !t.enabled() {
		return fmt.Errorf("SMS is not configured")
	}
	channel := t.Channel
	if channel == "" {
		channel = "generic"
	}
	body, _ := json.Marshal(map[string]string{"api_key": t.APIKey, "to": to, "from": t.Sender, "sms": text,
		"type": "plain", "channel": channel})
	return t.post(ctx, "/api/sms/send", body)
}

func (t *Termii) templateID(name string) string {
	for _, pair := range strings.Split(t.WhatsAppTemplates, ",") {
		key, id, ok := strings.Cut(pair, "=")
		if ok && name != "" && strings.TrimSpace(key) == name {
			return strings.TrimSpace(id)
		}
	}
	return ""
}

func (t *Termii) whatsapp(ctx context.Context, to string, j guestJob) error {
	id := t.templateID(j.template)
	if id == "" || t.WhatsAppDevice == "" {
		return fmt.Errorf("WhatsApp template unavailable")
	}
	body, _ := json.Marshal(map[string]any{"api_key": t.APIKey, "phone_number": to, "device_id": t.WhatsAppDevice, "template_id": id, "data": map[string]string{"hotel": j.hotel, "reference": j.code, "message": j.sms}})
	return t.post(ctx, "/api/send/template", body)
}

func (t *Termii) post(ctx context.Context, path string, body []byte) error {
	base := t.BaseURL
	if base == "" {
		base = "https://api.ng.termii.com"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := t.Client
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("termii: %w", err)
	}
	defer resp.Body.Close()
	var out struct {
		MessageID string `json:"message_id"`
		Message   string `json:"message"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out)
	if resp.StatusCode >= 300 || out.MessageID == "" {
		return fmt.Errorf("termii: request rejected (%d)", resp.StatusCode)
	}
	return nil
}

// Mailer sends email over SMTP (port 587 STARTTLS, or 465 TLS).
type Mailer struct {
	Host, Port, User, Pass string
	From                   string // bookings@yourdomain.com
}

func (m *Mailer) enabled() bool { return m != nil && m.Host != "" && m.From != "" }

func (m *Mailer) Send(ctx context.Context, to, fromName, subject, body string) error {
	return m.send(ctx, to, fromName, subject,
		"Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n"+crlf(body)+"\r\n")
}

// SendHTML sends an email with an HTML part and a plain-text part, so mail
// apps that can't show HTML (and spam filters, which prefer both) still get
// the whole message.
func (m *Mailer) SendHTML(ctx context.Context, to, fromName, subject, text, html string) error {
	b := "hms-" + auth.RandomToken(12)
	body := "Content-Type: multipart/alternative; boundary=\"" + b + "\"\r\n\r\n" +
		"--" + b + "\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n" +
		quotedPrintable(text) + "\r\n" +
		"--" + b + "\r\nContent-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n" +
		quotedPrintable(html) + "\r\n" +
		"--" + b + "--\r\n"
	return m.send(ctx, to, fromName, subject, body)
}

// quotedPrintable keeps lines short (SMTP allows 998 characters) whatever
// the content, which matters for HTML written on few lines.
func quotedPrintable(s string) string {
	var b strings.Builder
	w := quotedprintable.NewWriter(&b)
	w.Write([]byte(crlf(s)))
	w.Close()
	return b.String()
}

func crlf(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")
}

func (m *Mailer) send(ctx context.Context, to, fromName, subject, content string) error {
	if !m.enabled() {
		return fmt.Errorf("email is not configured")
	}
	port := m.Port
	if port == "" {
		port = "587"
	}
	addr := net.JoinHostPort(m.Host, port)
	msg := "From: " + mime.QEncoding.Encode("utf-8", fromName) + " <" + m.From + ">\r\n" +
		"To: <" + to + ">\r\n" +
		"Subject: " + mime.QEncoding.Encode("utf-8", subject) + "\r\n" +
		"Date: " + time.Now().Format(time.RFC1123Z) + "\r\n" +
		"Message-ID: <" + auth.RandomToken(12) + "@" + domainOf(m.From) + ">\r\n" +
		"MIME-Version: 1.0\r\n" + content
	var a smtp.Auth
	if m.User != "" {
		a = smtp.PlainAuth("", m.User, m.Pass, m.Host)
	}
	tlsConfig := &tls.Config{ServerName: m.Host, MinVersion: tls.VersionTLS12}
	dial := net.Dialer{Timeout: 15 * time.Second}
	var conn net.Conn
	var err error
	if port == "465" {
		d := tls.Dialer{NetDialer: &dial, Config: tlsConfig}
		conn, err = d.DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dial.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return err
	}
	defer conn.Close()
	deadline := time.Now().Add(30 * time.Second)
	if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
		deadline = end
	}
	if err = conn.SetDeadline(deadline); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	c, err := smtp.NewClient(conn, m.Host)
	if err != nil {
		return err
	}
	defer c.Close()
	if port != "465" {
		if offered, _ := c.Extension("STARTTLS"); offered {
			if err := c.StartTLS(tlsConfig); err != nil {
				return err
			}
		} else if port == "587" {
			return fmt.Errorf("SMTP submission requires STARTTLS")
		}
	}
	if a != nil {
		if err := c.Auth(a); err != nil {
			return err
		}
	}
	if err := c.Mail(m.From); err != nil {
		return err
	}
	if err := c.Rcpt(to); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte(msg)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

func domainOf(addr string) string {
	if i := strings.LastIndex(addr, "@"); i >= 0 {
		return addr[i+1:]
	}
	return "localhost"
}

// guestJob is one message to a guest.
type guestJob struct {
	tenant                                        int64
	purpose                                       string
	template                                      string
	phone, email, hotel, subject, sms, mail, code string
}

type guestSender struct {
	server *Server
	q      chan guestJob
	done   chan struct{}
	stop   func()
}

func newGuestSender(s *Server) *guestSender {
	ctx, cancel := context.WithCancel(context.Background())
	g := &guestSender{server: s, q: make(chan guestJob, 500), done: make(chan struct{}), stop: cancel}
	go g.run(ctx)
	return g
}

// Embed the QR locally so a guest can show it without loading remote images.
func (m *Mailer) sendGuest(ctx context.Context, j guestJob) error {
	if j.code == "" {
		return m.Send(ctx, j.email, j.hotel, j.subject, j.mail)
	}
	var png bytes.Buffer
	if err := qr.PNG(&png, j.code); err != nil {
		return m.Send(ctx, j.email, j.hotel, j.subject, j.mail)
	}
	boundary := "hms-" + auth.RandomToken(12)
	var body strings.Builder
	fmt.Fprintf(&body, "Content-Type: multipart/related; boundary=\"%s\"\r\n\r\n--%s\r\nContent-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n", boundary, boundary)
	body.WriteString(quotedPrintable(strings.ReplaceAll(html.EscapeString(j.mail), "\n", "<br>\n") + `<img src="cid:booking@hms" alt="Booking QR code">`))
	fmt.Fprintf(&body, "\r\n--%s\r\nContent-Type: image/png\r\nContent-ID: <booking@hms>\r\nContent-Disposition: inline\r\nContent-Transfer-Encoding: base64\r\n\r\n", boundary)
	for s := base64.StdEncoding.EncodeToString(png.Bytes()); s != ""; {
		n := min(len(s), 76)
		body.WriteString(s[:n] + "\r\n")
		s = s[n:]
	}
	body.WriteString("--" + boundary + "--\r\n")
	return m.send(ctx, j.email, j.hotel, j.subject, body.String())
}

func (g *guestSender) run(parent context.Context) {
	defer close(g.done)
	for {
		var j guestJob
		select {
		case <-parent.Done():
			return
		case j = <-g.q:
		}
		sms, mail := g.server.smsProvider(), g.server.emailProvider()
		track := func(channel string, e error) error { return g.server.track(j.tenant, channel, j.purpose, e) }
		for attempt := 1; attempt <= 3; attempt++ {
			ctx, cancel := context.WithTimeout(parent, 30*time.Second)
			var errs []string
			if to := NigerianNumber(j.phone); to != "" && sms.enabled() && j.sms != "" {
				sent := false
				if j.template != "" {
					wa, cancelWA := context.WithTimeout(ctx, 8*time.Second)
					sent = track("whatsapp", sms.whatsapp(wa, to, j)) == nil
					cancelWA()
					j.template = "" // subsequent attempts retry only SMS
				}
				if sent {
					j.sms = ""
				} else if err := track("sms", sms.Send(ctx, to, j.sms)); err != nil {
					errs = append(errs, err.Error())
				} else {
					j.sms = "" // do not resend on retry
				}
			}
			if strings.Contains(j.email, "@") && mail.enabled() && j.mail != "" {
				if err := track("email", mail.sendGuest(ctx, j)); err != nil {
					errs = append(errs, err.Error())
				} else {
					j.mail = ""
				}
			}
			cancel()
			if len(errs) == 0 {
				break
			}
			g.server.log.Warn("guest message failed", "attempt", attempt)
			if attempt < 3 {
				select {
				case <-parent.Done():
					return
				case <-time.After(time.Duration(attempt) * 5 * time.Second):
				}
			}
		}
	}
}

func shortDate(d string) string {
	t, err := time.Parse("2006-01-02", d)
	if err != nil {
		return d
	}
	return t.Format("2 Jan")
}

// tellGuest queues a confirmation for an online booking.
func (s *Server) tellGuest(t Tenant, b hotel.Booking, kind string) {
	if !t.NotifyGuests || billingSuspended(t) || (!s.smsProvider().enabled() && !s.emailProvider().enabled()) {
		return
	}
	total := b.GrandTotalKobo
	if total == 0 {
		total = b.TotalKobo
	}
	c := s.contactFor(context.Background(), t)
	phone := ""
	if c.Phone != "" {
		phone = " Questions: " + c.Phone
	}
	times := ""
	if c.CheckInTime != "" {
		times = "Check-in from " + c.CheckInTime + ", check-out by " + c.CheckoutTime + ".\n"
	}
	// SMS stays in the plain GSM alphabet ("N" not "₦") so it fits one
	// 160-character part instead of several 70-character Unicode parts.
	smsMoney := strings.Replace(Naira(total), "₦", "N", 1)
	var sms, subject, mail, code string
	switch kind {
	case "confirmed", "paid":
		code = b.Ref
		pay := "Pay at the hotel: " + Naira(total) + "."
		smsPay := "Pay at hotel " + smsMoney + "."
		if kind == "paid" {
			pay = "Paid online: " + Naira(total) + ". Thank you."
			smsPay = "Paid " + smsMoney + ". Thank you."
		}
		sms = fmt.Sprintf("%s: booking %s confirmed. %s, %s-%s. %s%s", t.Name, b.Ref, b.RoomType,
			shortDate(b.CheckIn), shortDate(b.CheckOut), smsPay, phone)
		subject = "Your booking at " + t.Name + " (" + b.Ref + ")"
		mail = fmt.Sprintf("Dear %s,\n\nYour booking is confirmed.\n\nReference: %s\nRoom: %s\nCheck-in: %s\nCheck-out: %s\n%s\n%s\n"+
			"Please show your reference at the front desk.\n\n%s\n%s\n%s\n", b.Guest.Name, b.Ref, b.RoomType,
			prettyDate(b.CheckIn), prettyDate(b.CheckOut), pay, times, t.Name, c.Address, c.Phone)
	case "refund":
		sms = fmt.Sprintf("%s: your payment of %s arrived after the room was taken. The hotel will refund you or offer another room.%s",
			t.Name, smsMoney, phone)
		subject = "About your payment to " + t.Name
		mail = fmt.Sprintf("Dear %s,\n\nYour payment of %s reached us after the room you chose had been taken.\n"+
			"%s has been told and will refund you or offer another room.\n\n%s %s\n", b.Guest.Name, Naira(total), t.Name, t.Name, c.Phone)
	default:
		return
	}
	template := ""
	if code != "" && t.WhatsApp {
		template = t.WhatsAppTemplate
	}
	sms = onePart(sms, code, smsMoney)
	select {
	case s.guests.q <- guestJob{tenant: t.ID, purpose: kind, template: template, code: code, phone: b.Guest.Phone, email: b.Guest.Email, hotel: t.Name, subject: subject, sms: sms, mail: mail}:
	default:
		s.log.Warn("guest message queue full")
	}
}

// Restrict to single-septet GSM characters. Keep the reference and amount
// even when the hotel or room type has an unusually long name.
func onePart(s, code, amount string) string {
	s = strings.Map(func(r rune) rune {
		if r == '₦' {
			return 'N'
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || strings.ContainsRune(" .,:;!?@#%&'()+-/=", r) {
			return r
		}
		return ' '
	}, s)
	if len(s) > 160 && code != "" {
		return "Booking " + code + " confirmed. Total " + amount + ". Please show your code at reception."
	}
	if len(s) > 160 {
		return "Your payment of " + amount + " arrived after the room was taken. The hotel will refund you or offer another room."
	}
	return s
}
