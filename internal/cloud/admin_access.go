package cloud

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"hms/internal/auth"
	"hms/internal/hotel"
	"hms/internal/websec"
)

// Who may do what in the admin console (T88). A role is a set of areas. The
// server checks the area on every request; the menu only follows it.

// adminRoles gives each role its areas. super has every area, also ones added
// later.
var adminRoles = map[string][]string{
	"super":     nil,
	"reviewer":  {"guide"},                        // checks directory records, photos and reports
	"support":   {"hotels", "support", "health"},  // helps registered hotels
	"finance":   {"hotels", "money"},              // subscriptions and payments
	"marketing": {"hotels", "guide", "marketing"}, // directory, follow-up of new hotels, featured places, adverts
}

// may says whether an admin has an area. "" is for anyone signed in, "all"
// for super admins only.
func (a Admin) may(area string) bool {
	if a.Role == "super" || area == "" {
		return true
	}
	for _, x := range adminRoles[a.Role] {
		if x == area {
			return true
		}
	}
	return false
}

func (a Admin) areas() map[string]bool {
	out := map[string]bool{}
	for _, x := range []string{"hotels", "support", "money", "guide", "marketing", "health", "all"} {
		if a.may(x) {
			out[x] = true
		}
	}
	return out
}

const (
	adminSession = 8 * time.Hour
	// A change that could do real harm needs the person to have proved it is
	// them this recently: at sign-in, or with a fresh code or password.
	confirmedFor = 10 * time.Minute
)

// adminAuth is for super admins only.
func (s *Server) adminAuth(next func(http.ResponseWriter, *http.Request, Admin)) http.HandlerFunc {
	return s.adminMay("all", next)
}

// reviewerAuth also lets in admins who check hotel guide records (T77).
func (s *Server) reviewerAuth(next func(http.ResponseWriter, *http.Request, Admin)) http.HandlerFunc {
	return s.adminMay("guide", next)
}

// adminMay checks the token, that its session hasn't been ended, that the
// admin is still allowed in, and the area, on every request (rule 11).
func (s *Server) adminMay(area string, next func(http.ResponseWriter, *http.Request, Admin)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		c, err := s.signer.Verify(auth.BearerToken(r.Header.Get("Authorization")))
		var a Admin
		if err == nil && c.Kind == "admin" {
			a, err = s.control.adminBySession(r.Context(), c.UserID, c.Version)
		}
		if err != nil || c.Kind != "admin" {
			if err != nil && !errors.Is(err, hotel.ErrNotFound) && c.Kind == "admin" {
				s.writeErr(w, err)
				return
			}
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "please log in"})
			return
		}
		if !a.may(area) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "your account can't do this"})
			return
		}
		if now := s.now(); a.seen < stamp(now.Add(-5*time.Minute)) {
			s.control.db.ExecContext(r.Context(), `UPDATE admin_sessions SET seen_at=? WHERE id=?`, stamp(now), a.Session)
		}
		next(w, r, a)
	}
}

// sure wraps a change that could do real harm: see confirmedFor.
func (s *Server) sure(next func(http.ResponseWriter, *http.Request, Admin)) func(http.ResponseWriter, *http.Request, Admin) {
	return func(w http.ResponseWriter, r *http.Request, a Admin) {
		if a.confirmed < stamp(s.now().Add(-confirmedFor)) {
			msg := "type your password again to do this"
			if a.MFA {
				msg = "type a new code from your authenticator app to do this"
			}
			writeJSON(w, http.StatusForbidden, map[string]any{"error": msg, "confirm": true})
			return
		}
		next(w, r, a)
	}
}

func (c *Control) adminBySession(ctx context.Context, id, session int64) (Admin, error) {
	a := Admin{Session: session}
	err := c.db.QueryRowContext(ctx, `SELECT a.id,a.email,a.role,a.totp_on,s.confirmed_at,s.seen_at FROM admin_sessions s JOIN admins a ON a.id=s.admin_id
	 WHERE s.id=? AND a.id=? AND s.ended_at='' AND a.off_at=''`, session, id).Scan(&a.ID, &a.Email, &a.Role, &a.MFA, &a.confirmed, &a.seen)
	if errors.Is(err, sql.ErrNoRows) {
		return a, hotel.ErrNotFound
	}
	return a, err
}

// signInDevice names a browser the way its owner would.
func signInDevice(agent string) string {
	system, browser := "another device", "a browser"
	for _, x := range [][2]string{{"Android", "Android"}, {"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Windows", "Windows"}, {"Macintosh", "Mac"}, {"Linux", "Linux"}} {
		if strings.Contains(agent, x[0]) {
			system = x[1]
			break
		}
	}
	for _, x := range [][2]string{{"Edg", "Edge"}, {"OPR", "Opera"}, {"SamsungBrowser", "Samsung browser"}, {"Firefox", "Firefox"}, {"Chrome", "Chrome"}, {"Safari", "Safari"}} {
		if strings.Contains(agent, x[0]) {
			browser = x[1]
			break
		}
	}
	return browser + " on " + system
}

// openSession records a sign-in and returns its token.
func (s *Server) openSession(ctx context.Context, r *http.Request, a Admin) (string, error) {
	now := s.now()
	res, err := s.control.db.ExecContext(ctx, `INSERT INTO admin_sessions(admin_id,ip,device,created_at,seen_at,confirmed_at) VALUES(?,?,?,?,?,?)`, a.ID, s.clientIP(r), signInDevice(r.UserAgent()), stamp(now), stamp(now), stamp(now))
	if err != nil {
		return "", err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return "", err
	}
	s.control.db.ExecContext(ctx, `DELETE FROM admin_sessions WHERE created_at<?`, stamp(now.AddDate(0, 0, -90)))
	return s.signer.Sign(auth.Claims{Kind: "admin", UserID: a.ID, Version: id}, adminSession), nil
}

func (s *Server) accessRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /admin/api/logout", s.adminMay("", func(w http.ResponseWriter, r *http.Request, a Admin) {
		_, err := s.control.db.ExecContext(r.Context(), `UPDATE admin_sessions SET ended_at=? WHERE id=?`, stamp(s.now()), a.Session)
		s.done(w, err)
	}))
	m.HandleFunc("POST /admin/api/confirm", s.adminMay("", s.adminConfirm))
	m.HandleFunc("GET /admin/api/sessions", s.adminMay("", s.adminSessions))
	m.HandleFunc("POST /admin/api/sessions/end", s.adminMay("", s.endSessions))
	m.HandleFunc("GET /admin/api/admins", s.adminAuth(s.adminList))
	m.HandleFunc("POST /admin/api/admins", s.adminAuth(s.sure(s.adminAdd)))
	m.HandleFunc("POST /admin/api/admins/{id}", s.adminAuth(s.sure(s.adminChange)))
	m.HandleFunc("GET /reset/{token}", s.resetPage)
	m.HandleFunc("POST /reset/{token}", s.resetPage)
}

func (s *Server) done(w http.ResponseWriter, err error) {
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// adminConfirm proves it is still the same person: the app's code, or the
// password for an admin without the app.
func (s *Server) adminConfirm(w http.ResponseWriter, r *http.Request, a Admin) {
	var in struct {
		Code, Password string
	}
	if err := readJSON(w, r, &in, 4<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	if a.MFA {
		if err := s.useTOTP(r.Context(), a, in.Code); err != nil {
			s.writeErr(w, err)
			return
		}
	} else {
		account := accountKey("admin", a.Email)
		if s.loginBlocked(w, r, account) {
			return
		}
		if _, err := s.control.CheckAdmin(r.Context(), a.Email, in.Password); err != nil {
			s.loginFailed(r, account)
			s.writeErr(w, bad("that password isn't right"))
			return
		}
		s.accountFails.Clear(account)
	}
	_, err := s.control.db.ExecContext(r.Context(), `UPDATE admin_sessions SET confirmed_at=? WHERE id=?`, stamp(s.now()), a.Session)
	s.done(w, err)
}

// adminSessions lists where an admin is signed in. A super admin may look at
// anybody's.
func (s *Server) adminSessions(w http.ResponseWriter, r *http.Request, a Admin) {
	who := a.ID
	if id, _ := strconv.ParseInt(r.URL.Query().Get("admin"), 10, 64); id != 0 && a.may("all") {
		who = id
	}
	rows, err := s.control.db.QueryContext(r.Context(), `SELECT id,ip,device,created_at,seen_at,id=? this FROM admin_sessions WHERE admin_id=? AND ended_at='' AND created_at>? ORDER BY id DESC LIMIT 50`, a.Session, who, stamp(s.now().Add(-adminSession)))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	defer rows.Close()
	list, err := anyRows(rows)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// endSessions signs one device out, or every other one.
func (s *Server) endSessions(w http.ResponseWriter, r *http.Request, a Admin) {
	var in struct {
		ID     int64
		Others bool
	}
	if err := readJSON(w, r, &in, 4<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	query, args := `UPDATE admin_sessions SET ended_at=? WHERE ended_at='' AND admin_id=? AND id=?`, []any{stamp(s.now()), a.ID, in.ID}
	if in.Others {
		query, args = `UPDATE admin_sessions SET ended_at=? WHERE ended_at='' AND admin_id=? AND id!=?`, []any{stamp(s.now()), a.ID, a.Session}
	} else if a.may("all") {
		query, args = `UPDATE admin_sessions SET ended_at=? WHERE ended_at='' AND id=?`, []any{stamp(s.now()), in.ID}
	}
	res, err := s.control.db.ExecContext(r.Context(), query, args...)
	if err == nil {
		n, _ := res.RowsAffected()
		err = s.control.RecordAdmin(r.Context(), a, "sessions_ended", 0, strconv.FormatInt(n, 10))
	}
	s.done(w, err)
}

func (s *Server) adminList(w http.ResponseWriter, r *http.Request, a Admin) {
	rows, err := s.control.db.QueryContext(r.Context(), `SELECT id,email,role,totp_on mfa,off_at,created_at,id=? me,
	 coalesce((SELECT max(seen_at) FROM admin_sessions WHERE admin_id=admins.id),'') seen_at,
	 (SELECT count(*) FROM admin_sessions WHERE admin_id=admins.id AND ended_at='' AND created_at>?) sessions FROM admins ORDER BY off_at!='',email`, a.ID, stamp(s.now().Add(-adminSession)))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	defer rows.Close()
	list, err := anyRows(rows)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// adminAdd makes an account nobody can sign in to yet, and a link with which
// its owner chooses the password.
func (s *Server) adminAdd(w http.ResponseWriter, r *http.Request, a Admin) {
	var in struct{ Email, Role string }
	if err := readJSON(w, r, &in, 4<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if x, err := mail.ParseAddress(email); err != nil || x.Address != email {
		s.writeErr(w, bad("enter a valid email address"))
		return
	}
	if _, ok := adminRoles[in.Role]; !ok {
		s.writeErr(w, bad("choose what this person does"))
		return
	}
	hash, err := auth.HashPassword(randomToken())
	if err != nil {
		s.writeErr(w, err)
		return
	}
	res, err := s.control.db.ExecContext(r.Context(), `INSERT INTO admins(email,pass_hash,role,created_at) VALUES(?,?,?,?) ON CONFLICT(email) DO NOTHING`, email, hash, in.Role, stamp(s.now()))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		s.writeErr(w, bad("somebody already has that email"))
		return
	}
	id, _ := res.LastInsertId()
	link, err := s.resetLink(r.Context(), a, "admin", id, 24*time.Hour)
	if err == nil {
		err = s.control.RecordAdmin(r.Context(), a, "admin_added", 0, email+" as "+in.Role)
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"link": link, "hours": 24})
}

// adminChange changes one admin's role, switches them off or on, signs them
// out everywhere, or makes a link for a new password.
func (s *Server) adminChange(w http.ResponseWriter, r *http.Request, a Admin) {
	ctx := r.Context()
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in struct{ Action, Role string }
	if err := readJSON(w, r, &in, 4<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	if id == a.ID && in.Action != "reset" {
		s.writeErr(w, bad("another super admin must change your account"))
		return
	}
	var email string
	if err := s.control.db.QueryRowContext(ctx, `SELECT email FROM admins WHERE id=?`, id).Scan(&email); err != nil {
		s.writeErr(w, hotel.ErrNotFound)
		return
	}
	out := map[string]any{"ok": true}
	tx, err := s.control.db.BeginTx(ctx, nil)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	defer tx.Rollback()
	details := email
	switch in.Action {
	case "role":
		if _, ok := adminRoles[in.Role]; !ok {
			err = bad("choose what this person does")
			break
		}
		details += " to " + in.Role
		_, err = tx.Exec(`UPDATE admins SET role=? WHERE id=?`, in.Role, id)
	case "off":
		_, err = tx.Exec(`UPDATE admins SET off_at=? WHERE id=?`, stamp(s.now()), id)
	case "on":
		_, err = tx.Exec(`UPDATE admins SET off_at='' WHERE id=?`, id)
	case "signout", "reset":
	default:
		err = bad("unknown action")
	}
	if err == nil && in.Action != "reset" {
		_, err = tx.Exec(`UPDATE admin_sessions SET ended_at=? WHERE admin_id=? AND ended_at=''`, stamp(s.now()), id)
	}
	if err == nil {
		_, err = tx.Exec(`INSERT INTO admin_audit(admin_id,admin_email,action,tenant_id,details,created_at) VALUES(?,?,?,0,?,?)`, a.ID, a.Email, "admin_"+in.Action, details, stamp(s.now()))
	}
	if err == nil {
		err = tx.Commit()
	}
	if err == nil && in.Action == "reset" {
		out["link"], err = s.resetLink(ctx, a, "admin", id, time.Hour)
		out["hours"] = 1
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ---- links to choose a new password ----

func randomToken() string {
	b := make([]byte, 24)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// resetLink makes a link that lets one account choose a new password, once.
// Older unused links for that account stop working.
func (s *Server) resetLink(ctx context.Context, a Admin, kind string, subject int64, valid time.Duration) (string, error) {
	token, now := randomToken(), s.now()
	tx, err := s.control.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM reset_links WHERE (kind=? AND subject_id=? AND used_at='') OR expires_at<?`, kind, subject, stamp(now.AddDate(0, 0, -30))); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`INSERT INTO reset_links(kind,subject_id,token_hash,made_by,expires_at,created_at) VALUES(?,?,?,?,?,?)`, kind, subject, auth.HashToken(token), a.Email, stamp(now.Add(valid)), stamp(now)); err != nil {
		return "", err
	}
	return s.cfg.PublicURL + "/reset/" + token, tx.Commit()
}

// resetPage lets the person who has the link choose a password.
func (s *Server) resetPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	if !s.limiter.allow("reset|" + s.clientIP(r)) {
		websec.TooMany(w, time.Minute)
		return
	}
	var id, subject int64
	var kind string
	err := s.control.db.QueryRowContext(r.Context(), `SELECT id,kind,subject_id FROM reset_links WHERE token_hash=? AND used_at='' AND expires_at>?`, auth.HashToken(r.PathValue("token")), stamp(s.now())).Scan(&id, &kind, &subject)
	if err != nil {
		s.page(w, http.StatusNotFound, "message", map[string]any{"Title": "This link has ended", "Text": "It works once, for a short time. Ask for a new one, or reset your password with your phone number."})
		return
	}
	show := func(status int, msg string) {
		s.page(w, status, "newpass", map[string]any{"Title": "Choose a new password", "Err": msg, "Here": r.URL.Path})
	}
	if r.Method == http.MethodGet {
		show(http.StatusOK, "")
		return
	}
	if !httpSize(w, r) {
		return
	}
	pw := r.PostForm.Get("password")
	switch {
	case len([]rune(pw)) < 10:
		show(http.StatusBadRequest, "That password is too short. Use 10 or more letters and numbers.")
		return
	case pw != r.PostForm.Get("again"):
		show(http.StatusBadRequest, "The two passwords are not the same.")
		return
	}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	tx, err := s.control.db.BeginTx(r.Context(), nil)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE reset_links SET used_at=? WHERE id=? AND used_at=''`, stamp(s.now()), id)
	if err == nil {
		if n, _ := res.RowsAffected(); n != 1 {
			err = bad("this link has been used")
		}
	}
	next := "/owner/"
	if err == nil && kind == "owner" {
		_, err = tx.Exec(`UPDATE owners SET pass_hash=?,version=version+1 WHERE id=?`, hash, subject)
	} else if err == nil {
		next = "/admin/"
		if _, err = tx.Exec(`UPDATE admins SET pass_hash=? WHERE id=?`, hash, subject); err == nil {
			_, err = tx.Exec(`UPDATE admin_sessions SET ended_at=? WHERE admin_id=? AND ended_at=''`, stamp(s.now()), subject)
		}
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// adminResetOwner sends the hotel's owner a link to choose a new password, to
// the phone they proved is theirs. No admin ever sees a password, and the old
// one works until the owner uses the link. Only when no message can be sent
// is the link shown, to read out on a call.
func (s *Server) adminResetOwner(w http.ResponseWriter, r *http.Request, a Admin) {
	ctx := r.Context()
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	var id int64
	var email, phone string
	var proved bool
	err := s.control.db.QueryRowContext(ctx, `SELECT id,coalesce(email,''),coalesce(phone,''),phone_verified_at IS NOT NULL FROM owners WHERE tenant_id=? ORDER BY id LIMIT 1`, t.ID).Scan(&id, &email, &phone, &proved)
	if err != nil {
		s.writeErr(w, hotel.ErrNotFound)
		return
	}
	link, err := s.resetLink(ctx, a, "owner", id, time.Hour)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	out := map[string]any{"minutes": 60}
	sent := ""
	if sms := s.smsProvider(); proved && phone != "" && sms.enabled() {
		if s.track(t.ID, "sms", "password_link", sms.Send(ctx, strings.TrimPrefix(phone, "+"), Brand()+": choose a new password for your hotel within 1 hour: "+link)) == nil {
			sent = "SMS to the number ending " + phone[max(0, len(phone)-4):]
		}
	}
	if m := s.emailProvider(); sent == "" && email != "" && m.enabled() {
		if s.track(t.ID, "email", "password_link", m.SendView(ctx, email, Brand(), mailView{Subject: "Choose a new password", Button: "Choose a new password", Preheader: "The link works for 1 hour.",
			Text: "Open this link within 1 hour to choose a new password for " + t.Name + ".\n\n" + link + "\n\nIf you didn't ask for it, leave it alone: your password hasn't changed."})) == nil {
			sent = "email to " + email
		}
	}
	if sent != "" {
		out["sent"] = sent
	} else {
		out["link"] = link
	}
	if err := s.control.RecordAdmin(ctx, a, "reset_owner_link", t.ID, map[bool]string{true: "shown to the admin", false: "sent by " + sent}[sent == ""]); err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
