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
	id := t.templateID(j.Template)
	if id == "" || t.WhatsAppDevice == "" {
		return fmt.Errorf("WhatsApp template unavailable")
	}
	body, _ := json.Marshal(map[string]any{"api_key": t.APIKey, "phone_number": to, "device_id": t.WhatsAppDevice, "template_id": id, "data": map[string]string{"hotel": j.Hotel, "reference": j.Code, "message": j.SMS}})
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

// Embed the QR locally so a guest can show it without loading remote images.
func (m *Mailer) sendGuest(ctx context.Context, j guestJob) error {
	if j.Code == "" {
		return m.Send(ctx, j.Email, j.Hotel, j.Subject, j.Mail)
	}
	var png bytes.Buffer
	if err := qr.PNG(&png, j.Code); err != nil {
		return m.Send(ctx, j.Email, j.Hotel, j.Subject, j.Mail)
	}
	boundary := "hms-" + auth.RandomToken(12)
	var body strings.Builder
	fmt.Fprintf(&body, "Content-Type: multipart/related; boundary=\"%s\"\r\n\r\n--%s\r\nContent-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n", boundary, boundary)
	body.WriteString(quotedPrintable(strings.ReplaceAll(html.EscapeString(j.Mail), "\n", "<br>\n") + `<img src="cid:booking@hms" alt="Booking QR code">`))
	fmt.Fprintf(&body, "\r\n--%s\r\nContent-Type: image/png\r\nContent-ID: <booking@hms>\r\nContent-Disposition: inline\r\nContent-Transfer-Encoding: base64\r\n\r\n", boundary)
	for s := base64.StdEncoding.EncodeToString(png.Bytes()); s != ""; {
		n := min(len(s), 76)
		body.WriteString(s[:n] + "\r\n")
		s = s[n:]
	}
	body.WriteString("--" + boundary + "--\r\n")
	return m.send(ctx, j.Email, j.Hotel, j.Subject, body.String())
}

func shortDate(d string) string {
	t, err := time.Parse("2006-01-02", d)
	if err != nil {
		return d
	}
	return t.Format("2 Jan")
}

// smsMoney writes an amount for an SMS: "N" keeps it in the plain GSM
// alphabet, so a message fits one 160-character part.
func smsMoney(kobo int64) string { return strings.Replace(Naira(kobo), "₦", "N", 1) }

// tellGuest queues a message about an online booking. Calling it again for
// the same booking and kind sends nothing more.
func (s *Server) tellGuest(t Tenant, b hotel.Booking, kind string) error {
	return s.tellGuestPaid(t, b, kind, 0)
}

// tellGuestPaid is tellGuest with the amount that arrived, when it can be
// less than the total (a bank transfer, T73).
func (s *Server) tellGuestPaid(t Tenant, b hotel.Booking, kind string, received int64) error {
	return s.tellGuestAgain(t, b, kind, received, "")
}

// tellGuestAgain names a repeat the owner asked for ("" the first time).
func (s *Server) tellGuestAgain(t Tenant, b hotel.Booking, kind string, received int64, again string) error {
	if !s.canTell(t) {
		return nil
	}
	total := b.GrandTotalKobo
	if total == 0 {
		total = b.TotalKobo
	}
	if received == 0 {
		received = total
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
	j := guestJob{tenant: t.ID, purpose: kind, booking: b.Ref, Phone: b.Guest.Phone, Email: b.Guest.Email, Hotel: t.Name,
		dedupe: fmt.Sprintf("booking|%d|%s|%s", t.ID, b.Ref, kind) + again}
	switch kind {
	case "confirmed", "paid":
		j.Code = b.Ref
		if t.WhatsApp {
			j.Template = t.WhatsAppTemplate
		}
		stay := fmt.Sprintf("%s, %s-%s. ", b.RoomType, shortDate(b.CheckIn), shortDate(b.CheckOut))
		pay, short, receipt := "Pay at the hotel: "+Naira(total)+".", "Pay at hotel "+smsMoney(total)+".", ""
		if kind == "paid" {
			pay, short = "Paid: "+Naira(received)+". Thank you.", "Paid "+smsMoney(received)+"."
			if left := total - received; left > 0 {
				pay = "Paid: " + Naira(received) + ". Left to pay at the hotel: " + Naira(left) + "."
				short = "Paid " + smsMoney(received) + ", " + smsMoney(left) + " left to pay."
			}
			if link := s.receiptLink(context.Background(), t.ID, b.Ref); link != "" {
				receipt = " Receipt: " + link
				pay += "\nYour receipt: " + link
			}
		}
		head := "{hotel}: booking " + b.Ref + " confirmed. "
		j.SMS = fitBest(t.Name, head+stay+short+receipt+phone, head+stay+short+receipt, head+short+receipt)
		j.Subject = "Your booking at " + t.Name + " (" + b.Ref + ")"
		j.Mail = fmt.Sprintf("Dear %s,\n\nYour booking is confirmed.\n\nReference: %s\nRoom: %s\nCheck-in: %s\nCheck-out: %s\n%s\n%s\n"+
			"Please show your reference at the front desk.\n\n%s\n%s\n%s\n", b.Guest.Name, b.Ref, b.RoomType,
			prettyDate(b.CheckIn), prettyDate(b.CheckOut), pay, times, t.Name, c.Address, c.Phone)
	case "refund":
		j.SMS = fitBest(t.Name, "{hotel}: your payment of "+smsMoney(total)+" arrived after the room was taken. The hotel will refund you or offer another room."+phone,
			"{hotel}: your payment of "+smsMoney(total)+" arrived after the room was taken. The hotel will refund you or offer another room.")
		j.Subject = "About your payment to " + t.Name
		j.Mail = fmt.Sprintf("Dear %s,\n\nYour payment of %s reached us after the room you chose had been taken.\n"+
			"%s has been told and will refund you or offer another room.\n\n%s %s\n", b.Guest.Name, Naira(total), t.Name, t.Name, c.Phone)
	default:
		return nil
	}
	return s.guests.add(j)
}

// canTell says whether this hotel's guests get messages at all.
func (s *Server) canTell(t Tenant) bool {
	return t.NotifyGuests && !billingSuspended(t) && (s.smsProvider().enabled() || s.emailProvider().enabled())
}

// fitBest picks the fullest wording that fits one SMS with the hotel's whole
// name. When none does, the shortest wording is kept whole and the hotel's
// name is cut, so a booking code, amount or link is never broken.
func fitBest(hotelName string, wordings ...string) string {
	name := strings.Join(strings.Fields(plainSMS(hotelName)), " ")
	for _, w := range wordings {
		if text := strings.Replace(plainSMS(w), "(hotel)", name, 1); len(text) <= 160 {
			return text
		}
	}
	last := wordings[len(wordings)-1]
	return fitSMS(strings.Replace(plainSMS(last), "(hotel)", "{hotel}", 1), name)
}

// plainSMS keeps to characters that take one place in an SMS. The hotel
// placeholder's braces become brackets.
func plainSMS(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '₦':
			return 'N'
		case r == '{':
			return '('
		case r == '}':
			return ')'
		case r == '’':
			return '\''
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || strings.ContainsRune(" .,:;!?@#%&'()+-/=", r):
			return r
		}
		return ' '
	}, s)
}
