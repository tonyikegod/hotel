package cloud

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// The owner's settings for the daily email and weekly digest (T30), shown in
// the Alerts tab, and "Send me today's report now".

func (s *Server) ownerReportRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /owner/api/telegram-reports", s.ownerAuth(s.ownerTelegramReports))
	m.HandleFunc("POST /owner/api/telegram-reports", s.ownerAuth(s.ownerTelegramReports))
	m.HandleFunc("GET /owner/api/reports", s.ownerAuth(s.ownerReports))
	m.HandleFunc("POST /owner/api/reports", s.ownerAuth(s.ownerSetReports))
	m.HandleFunc("POST /owner/api/reports/test", s.ownerAuth(s.ownerTestReport))
}

func (s *Server) ownerReports(w http.ResponseWriter, r *http.Request, t Tenant) {
	p, err := s.control.ReportPrefs(r.Context(), t.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	email, _ := s.control.OwnerEmail(r.Context(), t.ID)
	writeJSON(w, http.StatusOK, map[string]any{"prefs": p, "email": s.emailProvider().enabled(), "owner_email": email})
}

func (s *Server) ownerSetReports(w http.ResponseWriter, r *http.Request, t Tenant) {
	var p ReportPrefs
	if err := readJSON(w, r, &p, 4<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	if err := s.control.SetReportPrefs(r.Context(), t.ID, p); err != nil {
		s.writeErr(w, err)
		return
	}
	s.ownerReports(w, r, t)
}

// ownerTestReport sends today's daily report to the owner straight away, so
// they can see what it looks like. It does not count as today's email.
func (s *Server) ownerTestReport(w http.ResponseWriter, r *http.Request, t Tenant) {
	if !s.emailProvider().enabled() {
		s.writeErr(w, bad("email is not set up on this platform yet"))
		return
	}
	to, err := s.control.OwnerEmail(r.Context(), t.ID)
	if err != nil || !strings.Contains(to, "@") {
		s.writeErr(w, bad("there is no email address for this hotel's owner"))
		return
	}
	if !s.testAllowed(w, t, "report") {
		return
	}
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	today, _ := reportWindow(s.now().In(lagos()))
	v, err := s.dailyReport(ctx, t, h, today)
	if err == nil {
		var text, html string
		if text, html, err = renderReport(v); err == nil {
			err = s.track(t.ID, "email", "report_test", s.emailProvider().SendHTML(ctx, to, "HMS", v.Subject, text, html))
		}
	}
	if err != nil {
		s.log.Error("test report", "hotel", t.Slug, "err", err)
		s.writeErr(w, bad("the report could not be sent: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "to": to})
}
