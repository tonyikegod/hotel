package cloud

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/netip"
	"slices"
	"strings"
	"syscall"
	"time"
)

// How the platform sends email (T118). A super administrator chooses a way
// (a Gmail account, Google Workspace, Microsoft 365, Zoho, a sending service
// or any mail server of their own) and each way checks what it needs. Gmail,
// for one, only signs (DKIM) mail from its own address: an email "from"
// noreply@ghms.ng sent through a Gmail account is blocked by Gmail itself
// (550 5.7.30), so that setup is refused before it is saved.

// mailWay is one way to send.
type mailWay struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Note  string   `json:"note"`
	Host  string   `json:"host,omitempty"`  // its server, when it has one
	Hosts []string `json:"hosts,omitempty"` // servers to choose from
	Ports []string `json:"ports"`
	// From: "user" (the From address is the sign-in address), "domain" (an
	// address on the sign-in address's domain) or "" (any verified address).
	From  string `json:"from"`
	Login string `json:"login"` // what the sign-in is called
	Pass  string `json:"pass"`  // what the password is called
}

var mailWays = []mailWay{
	{ID: "gmail", Name: "Gmail account", Host: "smtp.gmail.com", Ports: []string{"587", "465"}, From: "user", Login: "Gmail address", Pass: "App password",
		Note: "A free @gmail.com address. Emails come from that address, and Gmail signs them. Gmail allows about 500 emails a day. Turn on 2-step verification, then make an app password: Google Account → Security → App passwords."},
	{ID: "workspace", Name: "Google Workspace (your own domain)", Host: "smtp.gmail.com", Ports: []string{"587", "465"}, From: "domain", Login: "Workspace address", Pass: "App password",
		Note: "An address on your own domain at Google, such as bookings@yourdomain. Switch on DKIM in the Google Admin console (Apps → Gmail → Authenticate email), or Gmail inboxes block the emails."},
	{ID: "microsoft", Name: "Microsoft 365 or Outlook", Host: "smtp.office365.com", Ports: []string{"587"}, From: "domain", Login: "Email address", Pass: "Password",
		Note: "Your administrator may need to allow \"SMTP AUTH\" for this mailbox. Switch on DKIM for your domain in Microsoft Defender."},
	{ID: "zoho", Name: "Zoho Mail", Host: "smtp.zoho.com", Ports: []string{"465", "587"}, From: "domain", Login: "Email address", Pass: "Password or app password",
		Note: "Switch on DKIM for your domain in the Zoho Mail admin console."},
	{ID: "service", Name: "Email sending service", Hosts: []string{"smtp-relay.brevo.com", "smtp.sendgrid.net", "smtp.mailgun.org", "smtp.postmarkapp.com"}, Ports: []string{"587", "465", "2525"}, Login: "User name from the service", Pass: "Password or API key",
		Note: "Made for many emails: Brevo, SendGrid, Mailgun or Postmark. Add and verify your domain at the service first; it gives you the DNS records to add."},
	{ID: "custom", Name: "Another mail server (custom SMTP)", Ports: []string{"587", "465", "2525"}, Login: "User name", Pass: "Password",
		Note: "Any SMTP server, such as the one your web host gives you (often mail.yourdomain). Switch on DKIM there, or Gmail inboxes block the emails."},
}

func wayByID(id string) (mailWay, bool) {
	for _, w := range mailWays {
		if w.ID == id {
			return w, true
		}
	}
	return mailWay{}, false
}

// guessWay is the way of a setting saved before ways existed.
func guessWay(host, user string) string {
	switch {
	case host == "smtp.gmail.com" && (strings.HasSuffix(strings.ToLower(user), "@gmail.com") || strings.HasSuffix(strings.ToLower(user), "@googlemail.com")):
		return "gmail"
	case host == "smtp.gmail.com":
		return "workspace"
	case host == "smtp.office365.com":
		return "microsoft"
	case host == "smtp.zoho.com":
		return "zoho"
	}
	w, _ := wayByID("service")
	if slices.Contains(w.Hosts, host) {
		return "service"
	}
	return "custom"
}

// operatorHost is a server the platform's operator chose (the server's own
// settings or HMS_ADMIN_SMTP_HOSTS): it may be on a private network.
func (s *Server) operatorHost(host string) bool {
	return slices.Contains(s.mailHosts(), host) && !slices.Contains([]string{"smtp.gmail.com", "smtp.office365.com", "smtp.zoho.com", "smtp.sendgrid.net", "smtp.postmarkapp.com", "smtp.mailgun.org"}, host)
}

// checkMail turns what the admin typed into settings that can work, or says
// what is wrong in plain words.
func (s *Server) checkMail(d deliveryInput) (deliveryInput, error) {
	d.Host, d.User, d.From = strings.ToLower(strings.TrimSpace(d.Host)), strings.TrimSpace(d.User), strings.TrimSpace(d.From)
	if d.Kind == "" {
		d.Kind = guessWay(d.Host, d.User)
	}
	w, ok := wayByID(d.Kind)
	if !ok {
		return d, bad("choose how to send email")
	}
	switch {
	case w.Host != "":
		d.Host = w.Host
	case len(w.Hosts) > 0 && !slices.Contains(w.Hosts, d.Host):
		return d, bad("choose the sending service")
	case len(w.Hosts) == 0 && !s.operatorHost(d.Host):
		if err := publicMailHost(d.Host); err != nil {
			return d, err
		}
	}
	if !slices.Contains(w.Ports, d.Port) {
		return d, bad("choose port %s", strings.Join(w.Ports, " or "))
	}
	if d.User == "" {
		return d, bad("enter the %s", strings.ToLower(w.Login))
	}
	if d.Kind == "gmail" || d.Kind == "workspace" {
		// Google shows app passwords in four groups of four letters.
		d.Password = strings.ReplaceAll(d.Password, " ", "")
	}
	login := ""
	if a, err := mail.ParseAddress(d.User); err == nil && a.Address == d.User {
		login = strings.ToLower(a.Address)
	}
	if w.From != "" && login == "" {
		return d, bad("the %s must be an email address", strings.ToLower(w.Login))
	}
	if d.Kind == "gmail" {
		if !strings.HasSuffix(login, "@gmail.com") && !strings.HasSuffix(login, "@googlemail.com") {
			return d, bad("a Gmail account ends in @gmail.com. For an address on your own domain, choose Google Workspace")
		}
		if d.From == "" {
			d.From = d.User
		}
	}
	from, err := mail.ParseAddress(d.From)
	if err != nil || from.Address != d.From {
		return d, bad("enter the From address, such as bookings@yourdomain")
	}
	switch {
	case w.From == "user" && !strings.EqualFold(d.From, login):
		return d, bad("with a Gmail account the From address must be the Gmail address itself (%s). Gmail blocks emails sent through it from any other address, as it can't sign them. To send from your own domain, choose Google Workspace or another way", d.User)
	case w.From == "domain" && !strings.EqualFold(domainOf(d.From), domainOf(login)):
		return d, bad("the From address must be on %s, the domain you sign in with: the email can only be signed for that domain", domainOf(login))
	}
	return d, nil
}

var hostName = func(h string) bool {
	if len(h) > 253 || !strings.Contains(h, ".") {
		return false
	}
	for _, label := range strings.Split(h, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

// publicMailHost refuses a server name that isn't a real name on the
// internet, so the settings can't be used to reach the VPS's own services.
func publicMailHost(h string) error {
	if ip, err := netip.ParseAddr(h); err == nil {
		if !publicIP(ip) {
			return bad("use the mail server's public name or address")
		}
		return nil
	}
	if !hostName(h) || h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") {
		return bad("enter the mail server's name, such as mail.yourdomain.com")
	}
	return nil
}

func publicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsValid() && !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsLinkLocalUnicast() && !ip.IsLinkLocalMulticast() &&
		!ip.IsMulticast() && !ip.IsUnspecified() && !netip.MustParsePrefix("100.64.0.0/10").Contains(ip)
}

// publicOnly is a dialer check: the connection may only go to a public
// address, whatever the name turns out to point to.
func publicOnly(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil || !publicIP(ap.Addr()) {
		return errors.New("the mail server's name points to a private address")
	}
	return nil
}

// ---- is the From domain trusted by Gmail? ----

// lookupTXT is the DNS lookup; tests replace it.
var lookupTXT = func(ctx context.Context, name string) ([]string, error) {
	return net.DefaultResolver.LookupTXT(ctx, name)
}

// dkimSelectors are the names mail services put their DKIM keys under.
var dkimSelectors = []string{"google", "default", "selector1", "selector2", "s1", "s2", "k1", "k2", "zoho", "zmail", "mail", "dkim", "brevo", "mailo", "smtp", "mx", "pm", "x"}

// MailDNS says which of the records mail inboxes check the From domain has.
type MailDNS struct {
	Domain string   `json:"domain"`
	SPF    string   `json:"spf"`
	DMARC  string   `json:"dmarc"`
	DKIM   []string `json:"dkim"` // the selectors that have a key
	Note   string   `json:"note"`
}

func checkMailDNS(ctx context.Context, from string) MailDNS {
	out := MailDNS{Domain: domainOf(from), DKIM: []string{}}
	if out.Domain == "gmail.com" || out.Domain == "googlemail.com" {
		out.Note = "Gmail addresses are signed by Google: nothing to add."
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	first := func(name, prefix string) string {
		recs, _ := lookupTXT(ctx, name)
		for _, r := range recs {
			if strings.HasPrefix(strings.ToLower(r), prefix) {
				return r
			}
		}
		return ""
	}
	out.SPF = first(out.Domain, "v=spf1")
	out.DMARC = first("_dmarc."+out.Domain, "v=dmarc1")
	for _, sel := range dkimSelectors {
		if r := first(sel+"._domainkey."+out.Domain, ""); strings.Contains(strings.ToLower(r), "p=") {
			out.DKIM = append(out.DKIM, sel)
		}
	}
	var missing []string
	if out.SPF == "" {
		missing = append(missing, "SPF")
	}
	if len(out.DKIM) == 0 {
		missing = append(missing, "DKIM")
	}
	if out.DMARC == "" {
		missing = append(missing, "DMARC")
	}
	if len(missing) == 0 {
		out.Note = "All three records are there."
	} else {
		out.Note = fmt.Sprintf("Missing: %s. Gmail blocks emails from %s without DKIM. Switch it on where you send from, and add DMARC (a TXT record named _dmarc with v=DMARC1; p=none).", strings.Join(missing, ", "), out.Domain)
		if len(out.DKIM) == 0 {
			out.Note += " Not every DKIM name can be checked from here: if your mail service set one up under another name, it may still be there."
		}
	}
	return out
}
