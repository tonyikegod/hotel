package cloud

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// The owner's Alerts card (T29): a switch for each kind of alert, quiet
// hours, and "Send a test message" for email, SMS and Telegram (the test
// buttons come from T25).

func (s *Server) ownerAlertRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /owner/api/alerts", s.ownerAuth(s.ownerAlerts))
	m.HandleFunc("POST /owner/api/alerts", s.ownerAuth(s.ownerSetAlerts))
	m.HandleFunc("POST /owner/api/test-email", s.ownerAuth(s.ownerTestEmail))
	m.HandleFunc("POST /owner/api/test-sms", s.ownerAuth(s.ownerTestSMS))
}

func (s *Server) ownerAlerts(w http.ResponseWriter, r *http.Request, t Tenant) {
	prefs, err := s.control.AlertPrefs(r.Context(), t.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	type kindView struct {
		alertKind
		Enabled bool `json:"on"`
	}
	kinds := make([]kindView, len(alertKinds))
	for i, k := range alertKinds {
		kinds[i] = kindView{k, prefs.on(k.Key)}
	}
	email, _ := s.control.OwnerEmail(r.Context(), t.ID)
	missed, waiting := s.alerts.missed(r.Context(), t)
	writeJSON(w, http.StatusOK, map[string]any{
		"missed": missed, "waiting": waiting,
		"kinds": kinds, "quiet_from": prefs.QuietFrom, "quiet_to": prefs.QuietTo,
		"telegram": s.bot().enabled(), "telegram_chat": t.TelegramChatID != "",
		"email": s.emailProvider().enabled(), "owner_email": email,
		"sms": s.smsProvider().enabled(), "phone": t.Phone, "sms_ok": NigerianNumber(t.Phone) != "",
	})
}

func (s *Server) ownerSetAlerts(w http.ResponseWriter, r *http.Request, t Tenant) {
	var req AlertPrefs
	if err := readJSON(w, r, &req, 8<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	if err := s.control.SetAlertPrefs(r.Context(), t.ID, req); err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// testAllowed limits test messages (each SMS costs money).
func (s *Server) testAllowed(w http.ResponseWriter, t Tenant, channel string) bool {
	if !s.limiter.allow("test-" + channel + "|" + t.Slug) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many test messages; try again in a minute"})
		return false
	}
	return true
}

func (s *Server) ownerTestEmail(w http.ResponseWriter, r *http.Request, t Tenant) {
	if !s.emailProvider().enabled() {
		s.writeErr(w, bad("email is not set up on this platform yet"))
		return
	}
	email, err := s.control.OwnerEmail(r.Context(), t.ID)
	if err != nil || !strings.Contains(email, "@") {
		s.writeErr(w, bad("there is no email address for this hotel's owner"))
		return
	}
	if !s.testAllowed(w, t, "email") {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := s.track(t.ID, "email", "owner_test", s.emailProvider().Send(ctx, email, "HMS", t.Name+": test email",
		"This is a test email from HMS for "+t.Name+". Email is working.")); err != nil {
		s.log.Error("test email", "hotel", t.Slug, "err", err)
		s.writeErr(w, bad("the email could not be sent: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "to": email})
}

func (s *Server) ownerTestSMS(w http.ResponseWriter, r *http.Request, t Tenant) {
	if !s.smsProvider().enabled() {
		s.writeErr(w, bad("SMS is not set up on this platform yet"))
		return
	}
	to := NigerianNumber(t.Phone)
	if to == "" {
		s.writeErr(w, bad("the hotel's phone number is not a Nigerian mobile number"))
		return
	}
	if !s.testAllowed(w, t, "sms") {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	// Plain characters only, so it is one SMS part.
	if err := s.track(t.ID, "sms", "owner_test", s.smsProvider().Send(ctx, to, fitSMSName("HMS test SMS for {hotel}. SMS is working.", t.Name))); err != nil {
		s.log.Error("test sms", "hotel", t.Slug, "err", err)
		s.writeErr(w, bad("the SMS could not be sent: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "to": to})
}

// fitSMSName puts the hotel name into tmpl at {hotel}, in plain characters,
// keeping the message to one 160-character SMS part.
func fitSMSName(tmpl, name string) string {
	name = strings.Map(func(r rune) rune {
		if r > 127 {
			return -1
		}
		return r
	}, name)
	if room := 160 - (len(tmpl) - len("{hotel}")); len(name) > room {
		name = strings.TrimSpace(name[:max(room, 0)])
	}
	return strings.Replace(tmpl, "{hotel}", name, 1)
}
