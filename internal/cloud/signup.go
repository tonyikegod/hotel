package cloud

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"hms/internal/auth"
	"hms/internal/guide"
	"math"
	"math/big"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type codeSender interface {
	Send(context.Context, string, string) error
}
type draft struct {
	Name, Slug, Owner, Email, Mode, Hash, Address, Area, City, State, Ref string
	Lat, Lng                                                              int64
}

var ngMobile = regexp.MustCompile(`^(0|\+?234)([789]\d{9})$`)

func mobile(p string) string {
	m := ngMobile.FindStringSubmatch(strings.NewReplacer(" ", "", "-", "").Replace(p))
	if m == nil {
		return ""
	}
	return "+234" + m[2]
}

var mapPair = regexp.MustCompile(`(?:@|[?&](?:ll|q)=)(-?\d+(?:\.\d+)?),\s*(-?\d+(?:\.\d+)?)(?:,|&|$|/)`)

func parsePin(lat, lng, link string) (int64, int64, error) {
	if link != "" {
		u, _ := url.QueryUnescape(link)
		m := mapPair.FindStringSubmatch(u)
		if m == nil {
			return 0, 0, bad("That link doesn’t hold a position. Use your current location, or tap your hotel on the map.")
		}
		lat, lng = m[1], m[2]
	}
	a, e := strconv.ParseFloat(lat, 64)
	b, f := strconv.ParseFloat(lng, 64)
	if e != nil || f != nil || !(math.Abs(a) <= 90 && math.Abs(b) <= 180) {
		return 0, 0, bad("Put the pin on your hotel: use your current location, or tap your hotel on the map.")
	}
	return int64(math.Round(a * 1e6)), int64(math.Round(b * 1e6)), nil
}
func (d *draft) location(v url.Values) error {
	if e := d.address(v); e != nil {
		return e
	}
	return d.pin(v)
}

// address reads the street address, area, city and state.
func (d *draft) address(v url.Values) error {
	d.Address, d.Area, d.City, d.State = strings.TrimSpace(v.Get("address")), strings.TrimSpace(v.Get("area")), strings.TrimSpace(v.Get("city")), v.Get("state")
	if !states[d.State] || d.Address == "" || d.Area == "" || d.City == "" || len(d.City) > 60 || len(d.Area) > 80 || len(d.Address) > 200 {
		return bad("Fill in the address, area, city and state")
	}
	return nil
}

// pin reads the map pin (or a Google Maps link).
func (d *draft) pin(v url.Values) error {
	a, b, e := parsePin(v.Get("lat"), v.Get("lng"), v.Get("link"))
	if e != nil {
		return e
	}
	d.Lat, d.Lng = a, b
	if (a < 4000000 || a > 14000000 || b < 2600000 || b > 14700000) && v.Get("outside") != "yes" {
		return bad("The pin looks outside Nigeria. Check it or confirm below.")
	}
	return nil
}
func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }
func (s *Server) purgeDrafts(ctx context.Context) {
	s.control.db.ExecContext(ctx, `DELETE FROM signups WHERE tenant_id IS NULL AND ((verified_at IS NULL AND created_at<?) OR updated_at<?)`, stamp(s.now().Add(-24*time.Hour)), stamp(s.now().Add(-30*24*time.Hour)))
}
func (s *Server) digest(id, code string) string {
	h := hmac.New(sha256.New, []byte(s.cfg.Secret))
	fmt.Fprint(h, id, ":", code)
	return fmt.Sprintf("%x", h.Sum(nil))
}
func (s *Server) notifyPlatform(ctx context.Context, msg string) {
	if b := s.bot(); b.chat != "" && b.enabled() {
		b.Send(ctx, b.chat, msg)
	}
}

// otpVia is how sign-up codes go out: the configured sender, else Termii
// SMS when set up, else nil.
func (s *Server) otpVia() codeSender {
	sender := s.cfg.OTP
	if sms := s.smsProvider(); sender == nil && sms.enabled() {
		t := *sms
		if v := os.Getenv("HMS_OTP_SMS_CHANNEL"); v != "" {
			t.Channel = v
		}
		sender = &t
	}
	return sender
}

// signupTesting reports sign-up test mode (T70): HMS_SIGNUP_TEST=1 while no
// SMS is set up, for testing before the SMS sender name is approved. The
// sign-up code is then shown on screen instead of sent, so anyone can sign up
// with any number: hotels registered then are free with no end date. It never
// applies to password resets or phone changes, whose codes are never shown.
// Once SMS is set up, codes go by SMS whatever this says.
func (s *Server) signupTesting() bool {
	return os.Getenv("HMS_SIGNUP_TEST") == "1" && s.otpVia() == nil
}

// sendCode makes and sends a code. In sign-up test mode a sign-up code is
// returned as shown, for the page to display; otherwise shown is empty.
func (s *Server) sendCode(ctx context.Context, phone, ip, purpose string) (id, shown string, err error) {
	sender := s.otpVia()
	testing := sender == nil && purpose == "signup" && s.signupTesting()
	if sender == nil && os.Getenv("HMS_DEV_OTP_LOG") != "1" && !testing {
		return "", "", bad("SMS verification is unavailable. Try again later.")
	}
	if phone == "" {
		return "", "", bad("Enter a Nigerian mobile number with 11 digits, like 0803 123 4567")
	}
	now := s.now()
	tx, e := s.control.db.BeginTx(ctx, nil)
	if e != nil {
		return "", "", e
	}
	defer tx.Rollback()
	var exists bool
	if e = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM owners WHERE phone=?)`, phone).Scan(&exists); e != nil {
		return "", "", e
	}
	if exists && purpose != "reset" {
		return "", "", bad("This phone already has an account. Log in or reset your password.")
	}
	if !exists && purpose == "reset" {
		return "", "", bad("Use the verified phone on your account")
	}
	var total, addr, hour, recent int
	e = tx.QueryRow(`SELECT count(*),count(case when ip=? then 1 end),count(case when phone=? and created_at>? then 1 end),count(case when phone=? and created_at>? then 1 end) FROM signups WHERE created_at>?`, ip, phone, stamp(now.Add(-time.Hour)), phone, stamp(now.Add(-time.Minute)), stamp(now.Add(-24*time.Hour))).Scan(&total, &addr, &hour, &recent)
	if e != nil {
		return "", "", e
	}
	cap := otpLimit()
	if total >= cap || addr >= 10 || hour >= 3 {
		return "", "", bad("Too many codes were asked for. Wait an hour, then try again.")
	}
	if recent > 0 {
		return "", "", bad("Please wait 60 seconds before asking for another code")
	}
	id = auth.RandomToken(32)
	n, e := rand.Int(rand.Reader, big.NewInt(1000000))
	if e != nil {
		return "", "", e
	}
	code := fmt.Sprintf("%06d", n)
	if _, e = tx.Exec(`UPDATE signups SET code_hash='' WHERE phone=? AND verified_at IS NULL`, phone); e != nil {
		return "", "", e
	}
	_, e = tx.Exec(`INSERT INTO signups(id,phone,purpose,code_hash,code_expires_at,ip,created_at,updated_at,sends) VALUES(?,?,?,?,?,?,?,?,?)`, id, phone, purpose, s.digest(id, code), stamp(now.Add(10*time.Minute)), ip, stamp(now), stamp(now), hour+1)
	if e != nil {
		return "", "", e
	}
	if e = tx.Commit(); e != nil {
		return "", "", e
	}
	if total+1 == cap {
		s.notifyPlatform(ctx, Brand()+" SMS code limit reached")
	}
	if sender == nil {
		if testing {
			shown = code
		} else {
			s.log.Info("development SMS", "code", code)
		}
	} else {
		var tenant int64
		label := purpose
		if strings.HasPrefix(purpose, "link") {
			tenant, _ = strconv.ParseInt(strings.TrimPrefix(purpose, "link"), 10, 64)
			label = "link"
		}
		if purpose == "reset" {
			s.control.db.QueryRowContext(ctx, "SELECT tenant_id FROM owners WHERE phone=?", phone).Scan(&tenant)
		}
		if s.track(tenant, "sms", label+"_otp", sender.Send(ctx, phone[1:], Brand()+" code: "+code+". It expires in 10 min. Never share it.")) != nil {
			return "", "", bad("We couldn’t send the SMS. Check the number, then try again in a minute.")
		}
	}
	return id, shown, nil
}
func (s *Server) verifyCode(ctx context.Context, id, code, purpose string) error {
	tx, e := s.control.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var hash, phone string
	now := stamp(s.now())
	e = tx.QueryRow(`SELECT code_hash,phone FROM signups WHERE id=? AND purpose=? AND step='code' AND code_tries<5 AND code_expires_at>?`, id, purpose, now).Scan(&hash, &phone)
	if e != nil || hash == "" {
		return bad("This code has expired or was tried too many times. Ask for a new one below.")
	}
	if !hmac.Equal([]byte(hash), []byte(s.digest(id, code))) {
		if _, e = tx.Exec(`UPDATE signups SET code_tries=code_tries+1 WHERE id=?`, id); e != nil {
			return e
		}
		if e = tx.Commit(); e != nil {
			return e
		}
		return bad("That code isn’t right. Check the SMS and type the 6 numbers again.")
	}
	step, data := "hotel", "{}"
	if purpose == "signup" {
		tx.QueryRow(`SELECT step,data FROM signups WHERE purpose='signup' AND phone=? AND tenant_id IS NULL AND verified_at IS NOT NULL AND updated_at>? AND step IN ('hotel','owner','plan','location','address','review') ORDER BY updated_at DESC LIMIT 1`, phone, stamp(s.now().Add(-720*time.Hour))).Scan(&step, &data)
		if _, e = tx.Exec(`UPDATE signups SET step='replaced',data='{}' WHERE purpose='signup' AND phone=? AND verified_at IS NOT NULL AND tenant_id IS NULL`, phone); e != nil {
			return e
		}
	} else {
		step = purpose
	}
	_, e = tx.Exec(`UPDATE signups SET code_hash='',step=?,data=?,verified_at=?,updated_at=? WHERE id=?`, step, data, now, now, id)
	if e != nil {
		return e
	}
	return tx.Commit()
}

// SlugFromName makes a hotel's web address from its name (T65): "First
// Hotel" becomes "firsthotel" (firsthotel.ghms.ng). Letters and digits
// only, accents dropped, at most 40; a very short name gets "hotel" added.
func SlugFromName(name string) string {
	plain := map[rune]rune{'à': 'a', 'á': 'a', 'â': 'a', 'ã': 'a', 'ä': 'a', 'å': 'a', 'è': 'e', 'é': 'e', 'ê': 'e', 'ë': 'e',
		'ì': 'i', 'í': 'i', 'î': 'i', 'ï': 'i', 'ò': 'o', 'ó': 'o', 'ô': 'o', 'õ': 'o', 'ö': 'o', 'ù': 'u', 'ú': 'u',
		'û': 'u', 'ü': 'u', 'ñ': 'n', 'ç': 'c', 'ọ': 'o', 'ẹ': 'e', 'ṣ': 's'}
	var b strings.Builder
	for _, c := range strings.ToLower(name) {
		if p, ok := plain[c]; ok {
			c = p
		}
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			b.WriteRune(c)
		}
	}
	slug := b.String()
	if len(slug) > 40 {
		slug = slug[:40]
	}
	if len(slug) < 3 {
		slug += "hotel"
	}
	return slug
}

// suggestSlug is the first free address from the name: the name itself,
// then with the city, then with a number ("firsthotel2").
func (s *Server) suggestSlug(ctx context.Context, name, city string) string {
	base := SlugFromName(name)
	tries := []string{base}
	if c := SlugFromName(city); city != "" && !strings.HasSuffix(base, c) {
		tries = append(tries, trimSlug(base+c))
	}
	for i := 2; i <= 99; i++ {
		tries = append(tries, trimSlug(base+strconv.Itoa(i)))
	}
	for _, t := range tries {
		if s.available(ctx, t) {
			return t
		}
	}
	return ""
}

func trimSlug(s string) string {
	if len(s) > 40 {
		return s[len(s)-40:]
	}
	return s
}

func (s *Server) available(ctx context.Context, slug string) bool {
	return slugRe.MatchString(slug) && !reservedSlugs[slug] && !strings.Contains(slug, "--") && s.control.db.QueryRowContext(ctx, `SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM tenants WHERE slug=?)`, slug).Scan(new(int)) == nil
}
func (s *Server) register(ctx context.Context, id string) (Tenant, draft, error) {
	var d draft
	var t Tenant
	tx, e := s.control.db.BeginTx(ctx, nil)
	if e != nil {
		return t, d, e
	}
	defer tx.Rollback()
	var raw, phone, verified string
	e = tx.QueryRow(`SELECT data,phone,verified_at FROM signups WHERE id=? AND purpose='signup' AND step='review' AND tenant_id IS NULL AND verified_at>?`, id, stamp(s.now().Add(-24*time.Hour))).Scan(&raw, &phone, &verified)
	if e != nil || json.Unmarshal([]byte(raw), &d) != nil {
		return t, d, bad("Verify your number again")
	}
	now := s.control.ts()
	res, e := tx.Exec(`INSERT INTO tenants(name,slug,phone,city,mode,created_at,address,area,state,lat_e6,lng_e6) VALUES (?,?,?,?,?,?,?,?,?,?,?)`, d.Name, d.Slug, phone, d.City, d.Mode, now, d.Address, d.Area, d.State, d.Lat, d.Lng)
	if e != nil {
		return t, d, bad("That web address is taken. Edit the hotel details.")
	}
	tid, _ := res.LastInsertId()
	_, e = tx.Exec(`INSERT INTO owners(tenant_id,phone,phone_verified_at,email,full_name,pass_hash,created_at) VALUES(?,?,?,nullif(?,''),?,?,?)`, tid, phone, verified, d.Email, d.Owner, d.Hash, now)
	if e != nil {
		return t, d, bad("Phone or email already registered")
	}
	if d.Ref != "" {
		if _, e = tx.Exec(`INSERT INTO referrals(tenant_id,referrer,days) SELECT ?,t.id,b.referral_days FROM tenants t JOIN owners o ON o.tenant_id=t.id CROSS JOIN billing_settings b WHERE t.slug=? AND t.id!=? AND coalesce(o.phone,t.phone)!=? AND t.phone!=? AND b.referral_days>0 LIMIT 1`, tid, d.Ref, tid, phone, phone); e != nil {
			return t, d, e
		}
	}
	if _, e = tx.Exec(`INSERT INTO listings(tenant_id) VALUES(?)`, tid); e != nil {
		return t, d, e
	}
	if s.signupTesting() { // T70: hotels that join in test mode are free, no end date
		today := lagosDate(s.now())
		if _, e = tx.Exec(`INSERT INTO subscriptions(tenant_id,due_date,anchor_day,trial,free,updated_at) VALUES(?,?,?,1,1,?)`, tid, today, dayOf(today), now); e != nil {
			return t, d, e
		}
		if _, e = tx.Exec(`UPDATE tenants SET billing_state='free' WHERE id=?`, tid); e != nil {
			return t, d, e
		}
	}
	if _, e = tx.Exec(`UPDATE signups SET tenant_id=?,step='complete',data='{}',updated_at=? WHERE id=?`, tid, now, id); e != nil {
		return t, d, e
	}
	if e = tx.Commit(); e != nil {
		return t, d, e
	}
	t, e = s.control.TenantByID(ctx, tid)
	return t, d, e
}
func (s *Server) signupRoutes(m *http.ServeMux) {
	for _, path := range []string{"/signup", "/signup/reset"} {
		m.HandleFunc("GET "+path, s.wizard)
		m.HandleFunc("POST "+path+"/step", s.wizard)
	}
	m.HandleFunc("GET /signup/available", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, s.available(r.Context(), r.URL.Query().Get("slug")))
	})
	// T65: the web address made from the hotel's name, free to use.
	m.HandleFunc("GET /signup/suggest", func(w http.ResponseWriter, r *http.Request) {
		slug := s.suggestSlug(r.Context(), r.URL.Query().Get("name"), r.URL.Query().Get("city"))
		writeJSON(w, 200, map[string]string{"slug": slug, "address": slug + "." + Brand()})
	})
	m.HandleFunc("GET /admin/api/drafts", s.adminMay("support", s.draftList))
	m.HandleFunc("POST /owner/api/phone", s.ownerAuth(s.linkPhone))
}
func (s *Server) draftList(w http.ResponseWriter, r *http.Request, a Admin) {
	rows, e := s.control.db.QueryContext(r.Context(), `SELECT phone,data,step,updated_at FROM signups WHERE tenant_id IS NULL AND purpose='signup' AND verified_at IS NOT NULL AND step IN ('hotel','owner','plan','location','address','review') AND updated_at>=? AND NOT EXISTS(SELECT 1 FROM owners o WHERE o.phone=signups.phone) ORDER BY updated_at DESC LIMIT 100`, stamp(s.now().AddDate(0, 0, -30)))
	if e != nil {
		s.writeErr(w, e)
		return
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var p, b, st, at string
		var d draft
		if rows.Scan(&p, &b, &st, &at) == nil {
			json.Unmarshal([]byte(b), &d)
			out = append(out, strings.Join([]string{p, d.Name, st, at}, " · "))
		}
	}
	writeJSON(w, 200, out)
}
func (s *Server) linkPhone(w http.ResponseWriter, r *http.Request, t Tenant) {
	var in struct{ Phone, ID, Code string }
	if readJSON(w, r, &in, 4096) != nil || !s.limiter.allow("otp|"+s.clientIP(r)) {
		http.Error(w, "Try again later", 429)
		return
	}
	kind := fmt.Sprintf("link%d", t.ID)
	if in.ID == "" {
		id, _, e := s.sendCode(r.Context(), mobile(in.Phone), s.clientIP(r), kind)
		if e != nil {
			s.writeErr(w, e)
			return
		}
		writeJSON(w, 200, map[string]string{"id": id})
		return
	}
	if e := s.verifyCode(r.Context(), in.ID, in.Code, kind); e != nil {
		s.writeErr(w, e)
		return
	}
	res, e := s.control.db.ExecContext(r.Context(), `UPDATE owners SET phone=(SELECT phone FROM signups WHERE id=? AND step=?),phone_verified_at=? WHERE tenant_id=? AND phone IS NULL`, in.ID, kind, stamp(s.now()), t.ID)
	if e != nil {
		s.writeErr(w, bad("Phone unavailable"))
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		s.writeErr(w, bad("Already linked"))
		return
	}
	writeJSON(w, 200, true)
}
func (s *Server) wizard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	tile := platformPolicy(w)
	purpose, path := "signup", "/signup"
	if strings.HasPrefix(r.URL.Path, "/signup/reset") {
		purpose, path = "reset", "/signup/reset"
	}
	var id, phone, raw, verified string
	var d draft
	step := "phone"
	cookie := "ah_" + purpose
	if c, e := r.Cookie(cookie); e == nil {
		id = c.Value
		if s.control.db.QueryRowContext(ctx, `SELECT phone,step,data,coalesce(verified_at,'') FROM signups WHERE id=? AND purpose=? AND tenant_id IS NULL AND step NOT IN ('replaced','done') AND (verified_at IS NULL OR verified_at>?)`, id, purpose, stamp(s.now().Add(-24*time.Hour))).Scan(&phone, &step, &raw, &verified) != nil {
			step = "phone"
			id = ""
		} else {
			json.Unmarshal([]byte(raw), &d)
		}
	}
	if r.Method == "GET" && r.URL.Query().Get("restart") == "1" {
		step = "phone"
	}
	if step == "reset" && verified <= stamp(s.now().Add(-10*time.Minute)) {
		step = "phone"
	}
	var shownCode, typed string // typed: the phone as entered, kept when it needs fixing
	show := func(msg string) {
		lat, lng := "", ""
		if d.Lat != 0 || d.Lng != 0 {
			lat = fmt.Sprintf("%.6f", float64(d.Lat)/1e6)
			lng = fmt.Sprintf("%.6f", float64(d.Lng)/1e6)
		}

		if e := platformPages.ExecuteTemplate(w, "wizard.html", map[string]any{"Lat": lat, "Lng": lng, "Step": step, "Num": stepNum(step), "Steps": len(signupSteps), "StepName": stepName(step), "Testing": purpose == "signup" && s.signupTesting(), "ShownCode": shownCode, "Typed": typed, "Title": "Hotel account", "Phone": phone, "D": d, "States": states, "Tile": tile, "Credit": os.Getenv("HMS_MAP_ATTRIBUTION"), "Own": s.ourMap(), "Path": path, "Error": msg, "Ref": r.URL.Query().Get("ref")}); e != nil {
			s.log.Error("wizard", "err", e)
		}
	}
	if r.Method == "GET" {
		show("")
		return
	}
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" || r.Header.Get("Sec-Fetch-Site") == "same-site" || !httpSize(w, r) {
		http.Error(w, "Try again later", 429)
		return
	}
	v := r.PostForm.Get
	act := v("step")
	act0 := act
	if !s.limiter.allow("wizard|" + step + "|" + s.clientIP(r)) {
		w.WriteHeader(http.StatusTooManyRequests)
		show("Too many tries. Wait one minute, then try again. Your details are saved.")
		return
	}
	if act == "phone" || act == "resend" && step == "code" {
		if act == "phone" {
			typed = v("phone")
			phone = mobile(typed)
			if v("consent") != "yes" || v("website") != "" {
				show("Tick the box to agree to get an SMS code, then try again")
				return
			}
		}
		newID, code, e := s.sendCode(ctx, phone, s.clientIP(r), purpose)
		if e != nil {
			show(e.Error())
			return
		}
		shownCode = code
		http.SetCookie(w, &http.Cookie{Name: cookie, Value: newID, Path: "/signup", MaxAge: 2592000, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
		step = "code"
		show("")
		return
	}
	if act != step || id == "" {
		show("This page was out of date. Carry on from here.")
		return
	}
	var next string
	if v("back") == "yes" { // T70: one step back, keeping what was saved
		if prev := prevStep(step); prev != "" {
			next = prev
			step, act = "back", "back"
		}
	}
	switch step {
	case "back":
	case "code":
		if e := s.verifyCode(ctx, id, v("code"), purpose); e != nil {
			show(e.Error())
			return
		}
		s.control.db.QueryRowContext(ctx, `SELECT step,data FROM signups WHERE id=?`, id).Scan(&step, &raw)
		json.Unmarshal([]byte(raw), &d)
		show("")
		return
	case "reset":
		if len([]rune(v("password"))) < 10 {
			show("That password is too short. Use 10 or more letters and numbers.")
			return
		}
		hash, e := auth.HashPassword(v("password"))
		if e != nil {
			show(e.Error())
			return
		}
		tx, e := s.control.db.BeginTx(ctx, nil)
		if e != nil {
			s.writeErr(w, e)
			return
		}
		defer tx.Rollback()
		res, e := tx.Exec(`UPDATE signups SET step='done' WHERE id=? AND step='reset' AND verified_at>?`, id, stamp(s.now().Add(-10*time.Minute)))
		if e != nil {
			s.writeErr(w, e)
			return
		}
		if n, _ := res.RowsAffected(); n != 1 {
			show("Request a fresh code")
			return
		}
		if _, e = tx.Exec(`UPDATE owners SET pass_hash=?,version=version+1 WHERE phone=?`, hash, phone); e != nil {
			s.writeErr(w, e)
			return
		}
		if e = tx.Commit(); e != nil {
			s.writeErr(w, e)
			return
		}
		http.Redirect(w, r, "/owner/", 303)
		return
	case "hotel": // the hotel's name and web address
		d.Name, d.Slug, d.Ref = strings.TrimSpace(v("name")), strings.ToLower(strings.TrimSpace(v("slug"))), v("ref")
		if d.Slug == "" && d.Name != "" { // left empty: made from the name (T65)
			d.Slug = s.suggestSlug(ctx, d.Name, d.City)
		}
		if d.Name == "" || len(d.Name) > 100 {
			show("Enter the hotel's name")
			return
		}
		if !s.available(ctx, d.Slug) {
			show("That web address is taken or not allowed. Try another: letters and numbers only.")
			return
		}
		next = "owner"
	case "plan":
		if d.Mode = v("mode"); d.Mode != "edge" && d.Mode != "cloud" {
			show("Choose a plan")
			return
		}
		next = "location"
	case "owner": // the owner's name, email and password
		d.Owner, d.Email = strings.TrimSpace(v("owner")), strings.ToLower(strings.TrimSpace(v("email")))
		if d.Owner == "" || len(d.Owner) > 100 {
			show("Enter the owner's full name")
			return
		}
		if d.Email != "" {
			if a, e := mail.ParseAddress(d.Email); e != nil || a.Address != d.Email || len(d.Email) > 160 {
				show("That email address doesn’t look right. Fix it, or leave it empty.")
				return
			}
		}
		if len([]rune(v("password"))) < 10 {
			show("That password is too short. Use 10 or more letters and numbers.")
			return
		}
		hash, e := auth.HashPassword(v("password"))
		if e != nil {
			show(e.Error())
			return
		}
		d.Hash = hash
		next = "plan"
	case "location": // the map pin
		if e := d.pin(r.PostForm); e != nil {
			show(e.Error())
			return
		}
		next = "address"
	case "address":
		if e := d.address(r.PostForm); e != nil {
			show(e.Error())
			return
		}
		next = "review"
	case "review":
		if v("edit") == "yes" {
			next = "hotel"
			break
		}
		if v("confirm") != "yes" {
			show("Confirm your details")
			return
		}
		t, in, e := s.register(ctx, id)
		if e != nil {
			show(e.Error())
			return
		}
		s.seenBefore(ctx, t)
		s.signupDone(w, r, s.ownershipCheck(ctx, t, t.Phone, in.State), in)
		return
	default:
		show("Please ask for a new code")
		return
	}
	if step == "back" {
		step = act0
	}
	b, _ := json.Marshal(d)
	res, e := s.control.db.ExecContext(ctx, `UPDATE signups SET step=?,data=?,updated_at=? WHERE id=? AND step=? AND data=? AND tenant_id IS NULL`, next, string(b), stamp(s.now()), id, step, raw)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Saved from another tab, or tapped twice: carry on from what is saved.
		http.Redirect(w, r, path, http.StatusSeeOther)
		return
	}
	step = next
	show("")
}

// signupSteps is the sign-up, one small thing at a time (T70). A draft saved
// under an older, bigger step carries on at the matching one.
var signupSteps = []struct{ step, name string }{
	{"phone", "Your phone"}, {"code", "Code"}, {"hotel", "Hotel"}, {"owner", "You"},
	{"plan", "Plan"}, {"location", "Map pin"}, {"address", "Address"}, {"review", "Review"},
}

func stepNum(step string) int {
	for i, x := range signupSteps {
		if x.step == step {
			return i + 1
		}
	}
	return 0
}

func stepName(step string) string {
	if n := stepNum(step); n > 0 {
		return signupSteps[n-1].name
	}
	return ""
}

// prevStep is where Back goes: the steps after the code, never before it.
func prevStep(step string) string {
	if n := stepNum(step); n > 3 {
		return signupSteps[n-2].step
	}
	return ""
}

func httpSize(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	return r.ParseForm() == nil
}

// seenBefore asks a person to look when a new hotel may be one that already
// joined: the same name in the same state, or the same spot on the map. It
// could be a second free year for one hotel. It never stops anybody, because
// two hotels can share a name or a building.
func (s *Server) seenBefore(ctx context.Context, t Tenant) {
	rows, err := s.control.db.QueryContext(ctx, `SELECT o.name,o.slug,o.state,n.state,coalesce(o.lat_e6,0),coalesce(o.lng_e6,0),coalesce(n.lat_e6,0),coalesce(n.lng_e6,0) FROM tenants o JOIN tenants n ON n.id=? WHERE o.id!=n.id`, t.ID)
	if err != nil {
		s.log.Error("repeat sign-up check", "err", err)
		return
	}
	var like []string
	for rows.Next() {
		var name, slug, state, mine string
		var a, b, c, d float64
		if rows.Scan(&name, &slug, &state, &mine, &a, &b, &c, &d) != nil {
			break
		}
		near := a != 0 && c != 0 && guide.Km(a/1e6, b/1e6, c/1e6, d/1e6) < .08
		if (near || state == mine && guide.Key(name) == guide.Key(t.Name)) && len(like) < 3 {
			like = append(like, slug)
		}
	}
	rows.Close()
	if len(like) == 0 {
		return
	}
	now := s.now()
	if _, err := s.control.db.ExecContext(ctx, `INSERT INTO support_tasks(tenant_id,subject,priority,due,author,created_at) VALUES(?,?,'normal',?,'sign-up',?)`,
		t.ID, clip("Is this the same hotel as "+strings.Join(like, ", ")+"? One free year for each hotel.", 200), lagosDate(now), stamp(now)); err != nil {
		s.log.Error("repeat sign-up check", "err", err)
	}
}
