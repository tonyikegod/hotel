package cloud

import (
	"context"
	"net/http"
	"net/mail"
	"os"
	"strings"
)

// Sign-up checks (T116). The platform admin chooses how a new hotel proves
// who it is: a code by SMS, a code by email, or both. With both, both are
// needed. Password resets use SMS while it is on, else email.

type signupChecks struct {
	SMS   bool `json:"sms"`
	Email bool `json:"email"`
	TG    bool `json:"telegram"`
}

// signupChecks reads the choice. If it can't be read, SMS alone, as before.
func (s *Server) signupChecks(ctx context.Context) signupChecks {
	c := signupChecks{SMS: true}
	if err := s.control.db.QueryRowContext(ctx, `SELECT sms!=0,email!=0,telegram!=0 FROM signup_checks WHERE id=1`).Scan(&c.SMS, &c.Email, &c.TG); err != nil || !c.SMS && !c.Email {
		return signupChecks{SMS: true}
	}
	return c
}

// needs is which codes a purpose takes, as stored in signups.needs.
func (c signupChecks) needs(purpose string) string {
	switch {
	case purpose == "reset" && c.SMS, strings.HasPrefix(purpose, "link"):
		return "sms"
	case purpose == "reset":
		return "email"
	case c.SMS && c.Email:
		return "sms,email"
	case c.Email:
		return "email"
	}
	return "sms"
}

// testMode is HMS_SIGNUP_TEST=1: a channel with no provider then shows its
// sign-up code on screen instead (T70).
func testMode() bool { return os.Getenv("HMS_SIGNUP_TEST") == "1" }

// smsShown and emailShown say whether that channel's sign-up code is shown
// on screen rather than sent, because it isn't set up yet.
func (s *Server) smsShown() bool   { return testMode() && s.otpVia() == nil }
func (s *Server) emailShown() bool { return testMode() && !s.emailProvider().enabled() }

// signupTesting is whether a sign-up now runs in test mode: some code it
// needs would be shown on screen. Hotels that join then are free (T70).
func (s *Server) signupTesting() bool {
	return s.testingFor(s.signupChecks(context.Background()).needs("signup"))
}

func (s *Server) testingFor(needs string) bool {
	return strings.Contains(needs, "sms") && s.smsShown() || strings.Contains(needs, "email") && s.emailShown()
}

func cleanEmail(e string) (string, bool) {
	e = strings.ToLower(strings.TrimSpace(e))
	a, err := mail.ParseAddress(e)
	return e, err == nil && a.Address == e && len(e) <= 160 && strings.Contains(e[strings.LastIndexByte(e, '@')+1:], ".")
}

// adminSignupChecks shows and changes the choice (platform admins only).
func (s *Server) adminSignupChecks(w http.ResponseWriter, r *http.Request, a Admin) {
	ctx := r.Context()
	if r.Method == "POST" {
		var in signupChecks
		if err := readJSON(w, r, &in, 1024); err != nil {
			s.writeErr(w, bad("invalid settings"))
			return
		}
		switch {
		case !in.SMS && !in.Email:
			s.writeErr(w, bad("Keep at least one check on, or anybody could join with somebody else's number"))
			return
		case in.TG && (!in.SMS || !s.bot().enabled() || s.bot().username == ""):
			s.writeErr(w, bad("Enable phone checks and connect a Telegram bot first"))
			return
		case in.SMS && s.otpVia() == nil && !testMode() && !in.TG:
			s.writeErr(w, bad("SMS isn't set up yet. Connect Termii above first, or use email"))
			return
		case in.Email && !s.emailProvider().enabled() && !testMode():
			s.writeErr(w, bad("Email isn't set up yet. Connect a mail server above first"))
			return
		}
		what := "sms=" + onOff(in.SMS) + " email=" + onOff(in.Email) + " telegram=" + onOff(in.TG)
		if _, err := s.control.db.ExecContext(ctx, `UPDATE signup_checks SET sms=?,email=?,telegram=?,updated_at=?,updated_by=? WHERE id=1`, in.SMS, in.Email, in.TG, stamp(s.now()), a.Email); err != nil {
			s.writeErr(w, err)
			return
		}
		if err := s.control.RecordAdmin(ctx, a, "signup_checks", 0, what); err != nil {
			s.writeErr(w, err)
			return
		}
	}
	c := s.signupChecks(ctx)
	var at, by string
	s.control.db.QueryRowContext(ctx, `SELECT updated_at,updated_by FROM signup_checks WHERE id=1`).Scan(&at, &by)
	writeJSON(w, 200, map[string]any{"sms": c.SMS, "email": c.Email, "telegram": c.TG, "telegram_ready": s.bot().enabled() && s.bot().username != "", "sms_ready": s.otpVia() != nil, "email_ready": s.emailProvider().enabled(),
		"test": testMode(), "sms_shown": s.smsShown(), "email_shown": s.emailShown(), "updated_at": at, "updated_by": by})
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}
