package cloud

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"hms/internal/auth"
	"hms/internal/guide"
	"math"
	"math/big"
	"net/http"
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
	PhoneOK, EmailOK                                                      bool              // proved by a code (T116)
	Photo                                                                 string            // the cover photo waiting in signupPhotos (T116)
	Photos                                                                []string          // more photos of the hotel, waiting there too (T121)
	Prints                                                                map[string]uint64 `json:",omitempty"` // each waiting photo's fingerprint, so one isn't added twice (T123)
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
	if link = strings.TrimSpace(link); link != "" {
		a, b, ok := pairIn(link)
		if !ok {
			return 0, 0, bad("That link doesn’t hold a position. In Google Maps, press and hold on your hotel, then copy the numbers at the top (like 6.4598, 7.5380) and paste them here. Or use Find, or tap your hotel on the map.")
		}
		lat, lng = a, b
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
	s.purgeSignupPhotos()
	s.control.db.ExecContext(ctx, `DELETE FROM signups WHERE tenant_id IS NULL AND ((verified_at IS NULL AND created_at<?) OR updated_at<?)`, stamp(s.now().Add(-24*time.Hour)), stamp(s.now().Add(-30*24*time.Hour)))
}
func (s *Server) digest(id, code string) string {
	h := hmac.New(sha256.New, []byte(s.cfg.Secret))
	fmt.Fprint(h, id, ":", code)
	return fmt.Sprintf("%x", h.Sum(nil))
}
func (s *Server) notifyPlatform(_ context.Context, msg string) { s.tellPlatformOnce("", msg) }

// tellPlatformOnce queues a message to the platform's own chat, like an owner's
// alert: Telegram being slow or down neither holds up a page nor loses it
// (T241). One with a name is only ever queued once.
func (s *Server) tellPlatformOnce(name, msg string) error {
	b := s.bot()
	if b.chat == "" || !b.enabled() {
		return nil
	}
	return s.alerts.put(ownerNote{chat: b.chat, dedupe: name, text: msg})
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

// sendCode makes and sends the codes a purpose needs (T116): by SMS to the
// phone, by email to the address, or both. In test mode a sign-up code for a
// channel that isn't set up is returned as shown, for the page to display.
func (s *Server) sendCode(ctx context.Context, phone, email, ip, purpose string) (id string, shown [2]string, err error) {
	return s.sendSignupCode(ctx, phone, email, ip, purpose, false)
}

func (s *Server) sendSignupCode(ctx context.Context, phone, email, ip, purpose string, telegram bool) (id string, shown [2]string, err error) {
	checks := s.signupChecks(ctx)
	needs := checks.needs(purpose)
	if telegram && (purpose != "signup" || !checks.SMS || !checks.TG || !s.telegramSignupEnabled(ctx)) {
		return "", shown, bad("Use the verification methods shown on the registration page")
	}
	bySMS, byEmail := strings.Contains(needs, "sms"), strings.Contains(needs, "email")
	sender, mailer := s.otpVia(), s.emailProvider()
	devLog := os.Getenv("HMS_DEV_OTP_LOG") == "1"
	smsTest, emailTest := purpose == "signup" && s.smsShown(), purpose == "signup" && s.emailShown()
	if bySMS && !telegram && sender == nil && !devLog && !smsTest {
		return "", shown, bad("SMS verification is unavailable. Try again later.")
	}
	if byEmail && !mailer.enabled() && !devLog && !emailTest {
		return "", shown, bad("Email verification is unavailable. Try again later.")
	}
	if phone == "" && (bySMS || purpose == "signup") {
		return "", shown, bad("Enter a Nigerian mobile number with 11 digits, like 0803 123 4567")
	}
	if byEmail {
		ok := false
		if email, ok = cleanEmail(email); !ok {
			return "", shown, bad("That email address doesn’t look right. Check it and try again.")
		}
	} else {
		email = ""
	}
	now := s.now()
	tx, e := s.control.db.BeginTx(ctx, nil)
	if e != nil {
		return "", shown, e
	}
	defer tx.Rollback()
	var exists, mailExists bool
	if e = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM owners WHERE phone=? AND ?!=''),EXISTS(SELECT 1 FROM owners WHERE email=? AND ?!='')`, phone, phone, email, email).Scan(&exists, &mailExists); e != nil {
		return "", shown, e
	}
	switch {
	case purpose == "reset" && bySMS && !exists:
		return "", shown, bad("Use the verified phone on your account")
	case purpose == "reset" && byEmail && !mailExists:
		return "", shown, bad("Use the email on your account")
	case purpose == "reset" && byEmail: // the account's phone, if it has one, keeps the limits below together
		tx.QueryRow(`SELECT coalesce(phone,'') FROM owners WHERE email=?`, email).Scan(&phone)
	case purpose != "reset" && exists:
		return "", shown, bad("This phone already has an account. Log in or reset your password.")
	case purpose != "reset" && mailExists:
		return "", shown, bad("This email already has an account. Log in or reset your password.")
	}
	var total, addr, hour, recent int
	who := `((phone=?1 AND ?1!='') OR (email=?2 AND ?2!=''))`
	e = tx.QueryRow(`SELECT count(case when (needs LIKE '%sms%')=?7 then 1 end),count(case when ip=?3 AND (needs LIKE '%sms%')=?7 then 1 end),count(case when `+who+` and created_at>?4 then 1 end),count(case when `+who+` and created_at>?5 then 1 end) FROM signups WHERE created_at>?6`,
		phone, email, ip, stamp(now.Add(-time.Hour)), stamp(now.Add(-time.Minute)), stamp(now.Add(-24*time.Hour)), bySMS).Scan(&total, &addr, &hour, &recent)
	if e != nil {
		return "", shown, e
	}
	// Texts cost money and emails don't. Phone networks put many people behind
	// one address, so an address isn't one person (T151).
	cap, perIP := otpLimit(), smsCodesPerIP
	if !bySMS {
		cap, perIP = emailCodeLimit(), emailCodesPerIP
	}
	if hour >= 3 {
		return "", shown, bad("Too many codes were asked for. Wait an hour, then try again.")
	}
	if total >= cap || addr >= perIP {
		s.log.Warn("sign-up codes at their daily limit", "today", total, "address_today", addr)
		return "", shown, bad("Very many people are signing up right now. Try again later today, or contact us and we will help you.")
	}
	if recent > 0 {
		return "", shown, bad("Please wait 60 seconds before asking for another code")
	}
	id = auth.RandomToken(32)
	var codes [2]string
	for i, on := range []bool{bySMS && !telegram, byEmail} {
		if !on {
			continue
		}
		n, e := rand.Int(rand.Reader, big.NewInt(1000000))
		if e != nil {
			return "", shown, e
		}
		codes[i] = fmt.Sprintf("%06d", n)
	}
	hashOf := func(c, kind string) string {
		if c == "" {
			return ""
		}
		return s.digest(id+kind, c)
	}
	phoneHash := hashOf(codes[0], "")
	if telegram {
		phoneHash = "telegram-pending"
	}
	if _, e = tx.Exec(`UPDATE signups SET code_hash='',email_hash='' WHERE ((phone=?1 AND ?1!='') OR (email=?2 AND ?2!='')) AND verified_at IS NULL`, phone, email); e != nil {
		return "", shown, e
	}
	_, e = tx.Exec(`INSERT INTO signups(id,phone,email,needs,purpose,code_hash,email_hash,code_expires_at,ip,created_at,updated_at,sends,via_telegram) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		id, phone, email, needs, purpose, phoneHash, hashOf(codes[1], ":email"), stamp(now.Add(10*time.Minute)), ip, stamp(now), stamp(now), hour+1, telegram)
	if e != nil {
		return "", shown, e
	}
	if e = tx.Commit(); e != nil {
		return "", shown, e
	}
	if total+1 == cap {
		s.notifyPlatform(ctx, Brand()+" sign-up code limit reached for today")
	}
	var tenant int64
	label := purpose
	if strings.HasPrefix(purpose, "link") {
		tenant, _ = strconv.ParseInt(strings.TrimPrefix(purpose, "link"), 10, 64)
		label = "link"
	}
	if purpose == "reset" {
		s.control.db.QueryRowContext(ctx, "SELECT tenant_id FROM owners WHERE (phone=?1 AND ?1!='') OR (email=?2 AND ?2!='')", phone, email).Scan(&tenant)
	}
	if bySMS && !telegram {
		switch {
		case sender != nil:
			if s.track(tenant, "sms", label+"_otp", sender.Send(ctx, phone[1:], Brand()+" code: "+codes[0]+". It expires in 10 min. Never share it.")) != nil {
				return "", shown, bad("We couldn’t send the SMS. Check the number, then try again in a minute.")
			}
		case smsTest:
			shown[0] = codes[0]
		default:
			s.log.Info("development SMS", "code", codes[0])
		}
	}
	if byEmail {
		switch {
		case mailer.enabled():
			body := "Your " + Brand() + " code is " + codes[1] + ".\n\nType it on the " + Brand() + " page you came from. It expires in 10 minutes.\n\nNever share this code: " + Brand() + " will never ask you for it.\n\nIf you didn't ask for this code, you can ignore this email."
			v := mailView{Subject: codes[1] + " is your " + Brand() + " code", Preheader: "It expires in 10 minutes.", Text: body, Code: codes[1], From: Brand()}
			// Sent now, before the page answers: the person is waiting for it.
			if err := s.track(tenant, "email", label+"_otp", mailer.SendView(ctx, email, Brand(), v)); err != nil {
				s.log.Warn("sign-up email not sent", "purpose", purpose, "why", mailWhy(err))
				var me *MailError
				if errors.As(err, &me) && me.Stage == "recipient" {
					return "", shown, bad("That email address can’t receive mail. Check it and try again.")
				}
				return "", shown, bad("We couldn’t send the email just now. Try again in a minute. If it keeps failing, contact us.")
			}
		case emailTest:
			shown[1] = codes[1]
		default:
			s.log.Info("development email", "code", codes[1])
		}
	}
	return id, shown, nil
}

// verifyCode checks the codes a sign-up, reset or phone link needs: each
// one it needs must be right. Five wrong tries end it.
func (s *Server) verifyCode(ctx context.Context, id, code, emailCode, purpose string) error {
	tx, e := s.control.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var hash, ehash, phone, email, needs string
	var telegram bool
	now := stamp(s.now())
	e = tx.QueryRow(`SELECT code_hash,email_hash,phone,email,needs,via_telegram FROM signups WHERE id=? AND purpose=? AND step='code' AND code_tries<5 AND code_expires_at>?`, id, purpose, now).Scan(&hash, &ehash, &phone, &email, &needs, &telegram)
	bySMS, byEmail := strings.Contains(needs, "sms"), strings.Contains(needs, "email")
	if e != nil || bySMS && hash == "" || byEmail && ehash == "" || !bySMS && !byEmail {
		return bad("This code has expired or was tried too many times. Ask for a new one below.")
	}
	if telegram && hash == "telegram-pending" {
		return bad("Send /code to the bot and share your own Telegram contact first")
	}
	right := (!bySMS || hmac.Equal([]byte(hash), []byte(s.digest(id, strings.TrimSpace(code))))) &&
		(!byEmail || hmac.Equal([]byte(ehash), []byte(s.digest(id+":email", strings.TrimSpace(emailCode)))))
	if !right {
		if _, e = tx.Exec(`UPDATE signups SET code_tries=code_tries+1 WHERE id=?`, id); e != nil {
			return e
		}
		if e = tx.Commit(); e != nil {
			return e
		}
		switch {
		case bySMS && byEmail:
			return bad("One of the codes isn’t right. Check your phone and the email, and type each 6-digit code again.")
		case byEmail:
			return bad("That code isn’t right. Check the email and type the 6 numbers again.")
		}
		return bad("That code isn’t right. Check your phone and type the 6 numbers again.")
	}
	step, data := "hotel", "{}"
	if purpose == "signup" {
		// Carry on with an earlier draft only where the same thing was proved:
		// a phone that took no code never opens somebody else's draft.
		match, key := `phone=? AND needs LIKE '%sms%'`, phone
		if telegram {
			match += " AND via_telegram=1"
		} else if bySMS {
			match += " AND via_telegram=0"
		}
		if !bySMS {
			match, key = `email=? AND email!='' AND needs LIKE '%email%'`, email
		}
		tx.QueryRow(`SELECT step,data FROM signups WHERE purpose='signup' AND `+match+` AND tenant_id IS NULL AND verified_at IS NOT NULL AND updated_at>? AND step IN ('hotel','owner','plan','location','address','photo','review') ORDER BY updated_at DESC LIMIT 1`, key, stamp(s.now().Add(-720*time.Hour))).Scan(&step, &data)
		if _, e = tx.Exec(`UPDATE signups SET step='replaced',data='{}' WHERE purpose='signup' AND `+match+` AND verified_at IS NOT NULL AND tenant_id IS NULL`, key); e != nil {
			return e
		}
		var d draft
		json.Unmarshal([]byte(data), &d)
		d.PhoneOK, d.EmailOK = bySMS, byEmail
		if byEmail {
			d.Email = email
		}
		b, _ := json.Marshal(d)
		data = string(b)
	} else {
		step = purpose
	}
	_, e = tx.Exec(`UPDATE signups SET code_hash='',email_hash='',step=?,data=?,verified_at=?,updated_at=? WHERE id=?`, step, data, now, now, id)
	if e != nil {
		return e
	}
	return tx.Commit()
}

// SlugFromName makes a hotel's web address from its name (T65): "First
// Hotel" becomes "firsthotel" (firsthotel.ghms.ng). Letters and digits
// only, accents dropped, at most 40; a very short name gets "hotel" added.
func SlugFromName(name string) string {
	slug := plainSlug(name)
	if len(slug) > 40 {
		slug = slug[:40]
	}
	if len(slug) < 3 {
		slug += "hotel"
	}
	return slug
}

// plainSlug is a name in plain letters and digits, accents dropped.
func plainSlug(name string) string {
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
	return b.String()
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

// slugWords are the words of a name as they go into an address: plain
// letters and digits, accents dropped.
func slugWords(name string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(name, func(r rune) bool { return r == ' ' || r == '-' || r == '&' || r == '.' || r == ',' || r == '/' }) {
		if p := plainSlug(w); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// addressWords are words most hotels' names share: an address without them
// is shorter and still the hotel's.
var addressWords = map[string]bool{"hotel": true, "hotels": true, "suites": true, "suite": true, "guest": true, "house": true,
	"guesthouse": true, "lodge": true, "inn": true, "motel": true, "resort": true, "resorts": true, "apartments": true,
	"the": true, "and": true, "of": true, "ltd": true, "limited": true, "nig": true, "international": true, "intl": true}

// slugOptions are a few free web addresses for a hotel to choose from (T119):
// the name, the name without "hotel" and the like, its first and last
// words, initials ("Danny White Hotel" → dwhotel, dw-hotel), the first name
// shortened ("dannywhite" → danwhite), with the town, or with a hyphen.
// Only addresses that are free and allowed are given, at most n.
func (s *Server) slugOptions(ctx context.Context, name, city string, n int) []string {
	ws := slugWords(name)
	if len(ws) == 0 {
		return []string{}
	}
	var core []string // without the common words
	for _, w := range ws {
		if !addressWords[w] {
			core = append(core, w)
		}
	}
	if len(core) == 0 {
		core = ws
	}
	join := func(parts ...string) string { return strings.Join(parts, "") }
	initials := func(list []string) string {
		var b strings.Builder
		for _, w := range list {
			b.WriteByte(w[0])
		}
		return b.String()
	}
	short := func(w string) string { // "danny" → "dan", "olumide" → "olu"
		if len(w) > 4 {
			return w[:3]
		}
		return w
	}
	var tries []string
	tries = append(tries, join(ws...), join(core...))
	if len(core) >= 2 {
		tries = append(tries,
			join(short(core[0]), join(core[1:]...)), // danwhite
			join(core[0], core[len(core)-1]),        // first and last
			strings.Join(core, "-"),                 // danny-white
			join(initials(core), "hotel"),           // dwhotel
			join(core[0], initials(core[1:])),       // dannyw
			initials(ws),                            // dwh
		)
	} else {
		tries = append(tries, join(core[0], "hotel"), join(short(core[0]), "hotel"), join(core[0], "hotels"))
	}
	if c := SlugFromName(city); city != "" && len(c) >= 3 {
		tries = append(tries, join(join(core...), c), join(core...)+"-"+c)
	}
	out := []string{}
	seen := map[string]bool{}
	for _, t := range tries {
		t = trimSlug(strings.Trim(t, "-"))
		if len(t) < 3 || seen[t] {
			continue
		}
		seen[t] = true
		if s.available(ctx, t) {
			out = append(out, t)
			if len(out) == n {
				break
			}
		}
	}
	return out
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
	var raw, phone, verified, needs string
	e = tx.QueryRow(`SELECT data,phone,verified_at,needs FROM signups WHERE id=? AND purpose='signup' AND step='review' AND tenant_id IS NULL AND verified_at>?`, id, stamp(s.now().Add(-24*time.Hour))).Scan(&raw, &phone, &verified, &needs)
	if e != nil || json.Unmarshal([]byte(raw), &d) != nil {
		return t, d, bad("Verify your number again")
	}
	now := s.control.ts()
	res, e := tx.Exec(`INSERT INTO tenants(name,slug,phone,city,mode,created_at,address,area,state,lat_e6,lng_e6) VALUES (?,?,?,?,?,?,?,?,?,?,?)`, d.Name, d.Slug, phone, d.City, d.Mode, now, d.Address, d.Area, d.State, d.Lat, d.Lng)
	if e != nil {
		return t, d, bad("That web address is taken. Edit the hotel details.")
	}
	tid, _ := res.LastInsertId()
	phoneAt, emailAt := verified, verified // proved only by the codes this sign-up took (T116)
	if !d.PhoneOK && !strings.Contains(needs, "sms") {
		phoneAt = ""
	}
	if !d.EmailOK {
		emailAt = ""
	}
	_, e = tx.Exec(`INSERT INTO owners(tenant_id,phone,phone_verified_at,email,email_verified_at,full_name,pass_hash,created_at) VALUES(?,?,nullif(?,''),nullif(?,''),nullif(?,''),?,?,?)`, tid, phone, phoneAt, d.Email, emailAt, d.Owner, d.Hash, now)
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
	if s.testingFor(needs) { // T70: hotels that join in test mode are free, no end date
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
	if e == nil { // the photos chosen during sign-up; the hotel exists without them
		s.keepSignupPhotos(ctx, t, d)
	}
	return t, d, e
}
func (s *Server) signupRoutes(m *http.ServeMux) {
	for _, path := range []string{"/signup", "/signup/reset"} {
		m.HandleFunc("GET "+path, s.wizard)
		m.HandleFunc("POST "+path+"/step", s.wizard)
	}
	m.HandleFunc("GET /signup/place", s.signupPlace) // T120
	m.HandleFunc("GET /signup/available", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, s.available(r.Context(), r.URL.Query().Get("slug")))
	})
	// T65: the web address made from the hotel's name, free to use.
	m.HandleFunc("GET /signup/suggest", func(w http.ResponseWriter, r *http.Request) {
		name, city := r.URL.Query().Get("name"), r.URL.Query().Get("city")
		if len(name) > 100 {
			name = name[:100]
		}
		slug := s.suggestSlug(r.Context(), name, city)
		writeJSON(w, 200, map[string]any{"slug": slug, "address": slug + "." + Brand(), "options": s.slugOptions(r.Context(), name, city, 6)})
	})
	m.HandleFunc("GET /admin/api/drafts", s.adminMay("support", s.draftList))
	m.HandleFunc("POST /signup/photo", s.signupPhotoUpload)
	m.HandleFunc("GET /signup/photo", s.signupPhotoShow)
	m.HandleFunc("POST /owner/api/phone", s.ownerAuth(s.linkPhone))
}
func (s *Server) draftList(w http.ResponseWriter, r *http.Request, a Admin) {
	rows, e := s.control.db.QueryContext(r.Context(), `SELECT phone,data,step,updated_at FROM signups WHERE tenant_id IS NULL AND purpose='signup' AND verified_at IS NOT NULL AND step IN ('hotel','owner','plan','location','address','photo','review') AND updated_at>=? AND NOT EXISTS(SELECT 1 FROM owners o WHERE o.phone=signups.phone) ORDER BY updated_at DESC LIMIT 100`, stamp(s.now().AddDate(0, 0, -30)))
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
		id, _, e := s.sendCode(r.Context(), mobile(in.Phone), "", s.clientIP(r), kind)
		if e != nil {
			s.writeErr(w, e)
			return
		}
		writeJSON(w, 200, map[string]string{"id": id})
		return
	}
	if e := s.verifyCode(r.Context(), in.ID, in.Code, "", kind); e != nil {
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
	var id, phone, email, needs, raw, verified string
	var telegram bool
	var d draft
	step := "phone"
	cookie := "ah_" + purpose
	if c, e := r.Cookie(cookie); e == nil {
		id = c.Value
		if s.control.db.QueryRowContext(ctx, `SELECT phone,email,needs,step,data,coalesce(verified_at,''),via_telegram FROM signups WHERE id=? AND purpose=? AND tenant_id IS NULL AND step NOT IN ('replaced','done') AND (verified_at IS NULL OR verified_at>?)`, id, purpose, stamp(s.now().Add(-24*time.Hour))).Scan(&phone, &email, &needs, &step, &raw, &verified, &telegram) != nil {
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
	var shown [2]string
	var typed, typedEmail string // as entered, kept when they need fixing
	if step == "phone" {         // what this sign-up or reset will need, as the admin set it now
		needs = s.signupChecks(ctx).needs(purpose)
	}
	show := func(msg string) {
		lat, lng := "", ""
		if d.Lat != 0 || d.Lng != 0 {
			lat = fmt.Sprintf("%.6f", float64(d.Lat)/1e6)
			lng = fmt.Sprintf("%.6f", float64(d.Lng)/1e6)
		}

		if e := platformPages.ExecuteTemplate(w, "wizard.html", map[string]any{"Lat": lat, "Lng": lng, "Step": step, "Num": stepNum(step), "Steps": len(signupSteps), "StepName": stepName(step), "Rail": signupRail(step), "Testing": purpose == "signup" && s.testingFor(needs), "ShownCode": shown[0], "ShownEmail": shown[1], "Typed": typed, "TypedEmail": typedEmail, "Title": "Hotel account", "Phone": phone, "Email": email,
			"OfferTelegram": purpose == "signup" && s.telegramSignupEnabled(ctx), "ViaTelegram": telegram, "TelegramBot": strings.TrimPrefix(s.bot().username, "@"), "SMSReady": s.otpVia() != nil || s.smsShown(),
			"BySMS": strings.Contains(needs, "sms"), "ByEmail": strings.Contains(needs, "email"), "Reset": purpose == "reset", "HasPhoto": d.Photo != "", "Photos": d.photos(), "PhotoSlots": signupPhotoMax - len(d.photos()), "PhotoTotal": signupPhotoMax, "PhotoMax": MaxPhotoUpload >> 20, "PhotoError": photoError[r.URL.Query().Get("photo")], "D": d, "States": states, "Tile": tile, "Credit": os.Getenv("HMS_MAP_ATTRIBUTION"), "Own": s.ourMap(), "Path": path, "Error": msg, "Ref": r.URL.Query().Get("ref"), "PlaceQuery": strings.Join(nonEmpty(d.Address, d.Area, d.City, d.State), ", ")}); e != nil {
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
	if !s.formLimit.allow("wizard|" + step + "|" + s.clientIP(r)) {
		w.WriteHeader(http.StatusTooManyRequests)
		show("Too many tries. Wait one minute, then try again. Your details are saved.")
		return
	}
	if act == "phone" || act == "resend" && step == "code" {
		if act == "phone" {
			typed, typedEmail = v("phone"), v("email")
			phone, email = mobile(typed), typedEmail
			needs = s.signupChecks(ctx).needs(purpose)
			if v("consent") != "yes" || v("website") != "" {
				show("Tick the box to agree to get a code, then try again")
				return
			}
		}
		if act == "phone" {
			telegram = v("delivery") == "telegram"
		}
		newID, code, e := s.sendSignupCode(ctx, phone, email, s.clientIP(r), purpose, telegram)
		if e != nil {
			show(e.Error())
			return
		}
		shown = code
		s.control.db.QueryRowContext(ctx, `SELECT phone,email,needs FROM signups WHERE id=?`, newID).Scan(&phone, &email, &needs)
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
		if e := s.verifyCode(ctx, id, v("code"), v("ecode"), purpose); e != nil {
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
		who, key := "phone=?", phone // the account the code went to (T116)
		if !strings.Contains(needs, "sms") {
			who, key = "email=?", email
		}
		if _, e = tx.Exec(`UPDATE owners SET pass_hash=?,version=version+1 WHERE `+who+` AND ?!=''`, hash, key, key); e != nil {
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
		next = "address" // T120: the address first, so it can place the pin
	case "owner": // the owner's name, email and password
		d.Owner = strings.TrimSpace(v("owner"))
		if !d.EmailOK { // a proved email stays as proved
			d.Email = strings.ToLower(strings.TrimSpace(v("email")))
		}
		if d.Owner == "" || len(d.Owner) > 100 {
			show("Enter the owner's full name")
			return
		}
		if d.Email != "" && !d.EmailOK {
			if _, ok := cleanEmail(d.Email); !ok {
				show("That email address doesn’t look right. Fix it, or leave it empty.")
				return
			}
			var taken bool
			s.control.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM owners WHERE email=?)`, d.Email).Scan(&taken)
			if taken {
				show("This email already has an account. Use another, or leave it empty.")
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
		form := r.PostForm
		if link := strings.TrimSpace(form.Get("link")); link != "" { // a Google short link holds no position until opened
			long, err := longMapLink(ctx, link)
			if err != nil {
				show("That short link couldn’t be opened. Open it in Google Maps, press and hold on your hotel, and paste the numbers it shows instead.")
				return
			}
			form.Set("link", long)
		}
		if e := d.pin(form); e != nil {
			show(e.Error())
			return
		}
		next = "photo"
		if d.Address == "" { // a draft from before the address came first
			next = "address"
		}
	case "address":
		if e := d.address(r.PostForm); e != nil {
			show(e.Error())
			return
		}
		next = "location"
		if d.Lat != 0 || d.Lng != 0 { // a draft from before: its pin is in already
			next = "photo"
		}
	case "photo": // the photo itself comes by /signup/photo; this only moves on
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

// photoError is what went wrong with an upload, from /signup/photo.
var photoError = map[string]string{"big": "A photo was too large, or didn’t arrive. Choose ones under 10 MB and try again.", "bad": "A file wasn’t a photo we can use. Choose JPEG or PNG photos.",
	"many": "Only the first 6 photos were kept. Add more later in your dashboard.",
	"same": "You chose the same photo twice, so it was added only once."}

// signupSteps is the sign-up, one small thing at a time (T70). A draft saved
// under an older, bigger step carries on at the matching one.
var signupSteps = []struct{ step, name string }{
	{"phone", "Phone or email"}, {"code", "Code"}, {"hotel", "Hotel name"}, {"owner", "Your account"},
	{"plan", "Plan"}, {"address", "Address"}, {"location", "Map pin"}, {"photo", "Photos"}, {"review", "Review"},
}

// railStep is one line of the step list beside the sign-up (T122).
type railStep struct {
	Num        int
	Name       string
	Done, Here bool
}

func signupRail(step string) []railStep {
	now := stepNum(step)
	out := make([]railStep, len(signupSteps))
	for i, x := range signupSteps {
		out[i] = railStep{Num: i + 1, Name: x.name, Done: i+1 < now, Here: i+1 == now}
	}
	return out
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
