package cloud

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// TestJobSeekersByEmail: while SMS isn't set up, a job seeker confirms an
// email. The phone they type is not proved, so it opens nobody else's post
// (T151).
func TestJobSeekersByEmail(t *testing.T) {
	s, sms := guideServer(t)
	if b := get(s, "/jobs/post").Body.String(); strings.Contains(b, `name="email"`) {
		t.Error("with SMS there is no need for an email")
	}
	s.cfg.OTP = nil
	if b := get(s, "/jobs/post").Body.String(); !strings.Contains(b, "Codes can’t be sent right now") {
		t.Error("with neither, say so")
	}
	stub := newSMTPStub(t, nil)
	s.cfg.Mail = stub.mailer()
	if b := get(s, "/jobs/post").Body.String(); !strings.Contains(b, `name="email"`) || strings.Contains(b, "text you") {
		t.Fatal("the form should ask for an email")
	}
	code6 := func() string {
		stub.mu.Lock()
		defer stub.mu.Unlock()
		return regexp.MustCompile(`Subject: .*?(\d{6})`).FindStringSubmatch(stub.msgs[len(stub.msgs)-1])[1]
	}
	tokenIn := regexp.MustCompile(`name="token" value="([^"]+)"`)
	send := func(path string, v url.Values, want int) string {
		t.Helper()
		code, body := form(s, path, v)
		if code != 200 {
			t.Fatalf("%s: %d %s", path, code, body)
		}
		code, body = form(s, "/jobs/code", url.Values{"token": {tokenIn.FindStringSubmatch(body)[1]}, "code": {code6()}})
		if code != want {
			t.Fatalf("%s code: %d, want %d", path, code, want)
		}
		return body
	}
	post := func(name, phone, email string) url.Values {
		return url.Values{"name": {name}, "phone": {phone}, "email": {email}, "role": {"cook"}, "state": {"Rivers"}, "town": {"Port Harcourt"}, "agree": {"1"}}
	}
	rows := func(where string) (n int) {
		s.control.db.QueryRow(`SELECT count(*) FROM job_seekers WHERE ` + where).Scan(&n)
		return
	}
	if code, body := form(s, "/jobs/post", post("Chidi Okafor", "08034445555", "chidi")); code != 400 || !strings.Contains(body, "email address") {
		t.Errorf("a bad email: %d", code)
	}
	texts := len(sms.to)
	_, body := form(s, "/jobs/post", post("Chidi Okafor", "08034445555", "Chidi@Mail.test"))
	if !strings.Contains(body, "ch•••@mail.test") || strings.Contains(body, "chidi@mail.test") || rows("1") != 0 {
		t.Error("the code page hides the address, and nothing shows before the code")
	}
	send("/jobs/post", post("Chidi Okafor", "08034445555", "Chidi@Mail.test"), 200)
	if len(sms.to) != texts || rows(`phone='+2348034445555' AND email='chidi@mail.test'`) != 1 {
		t.Fatal("the post isn't there")
	}
	if b := get(s, "/jobs/people").Body.String(); !strings.Contains(b, "Chidi O.") || strings.Contains(b, "mail.test") || strings.Contains(b, "444") {
		t.Error("the public list shows a short name only")
	}
	owner := ownerSignIn(t, s, "Garden City Hotel", "gardencity")
	_, out := ownerCall(s, owner, "GET", "/jobs/people", nil)
	one := out["items"].([]any)[0].(map[string]any)
	if one["phone"] != "08034445555" || one["phone_checked"] != false || strings.Contains(fmt.Sprint(out), "mail.test") {
		t.Error("hotels see the number, that it wasn't checked, and no email:", one)
	}

	// Somebody else types Chidi's number: his post stays.
	if b := send("/jobs/post", post("Mallory X", "08034445555", "mallory@mail.test"), 403); !strings.Contains(b, "already a post with this phone") {
		t.Error("not told why")
	}
	if rows(`name='Chidi Okafor'`) != 1 || rows("1") != 1 {
		t.Fatal("someone else's post was changed")
	}
	// The same email replaces its own post, also with a new number.
	send("/jobs/post", post("Chidi Okafor", "08034446666", "chidi@mail.test"), 200)
	if rows("1") != 1 || rows(`phone='+2348034446666'`) != 1 {
		t.Error("one post for each email")
	}
	// Removing goes by the email.
	if code, _ := form(s, "/jobs/remove", url.Values{"email": {"mallory@mail.test"}}); code != 400 {
		t.Error("mallory has no post")
	}
	s.control.db.Exec(`DELETE FROM job_codes`) // three a day
	send("/jobs/remove", url.Values{"email": {"chidi@mail.test"}}, 200)
	if rows("1") != 0 {
		t.Error("the post should be gone")
	}

	// SMS works again: whoever has the phone takes over a post with it.
	send("/jobs/post", post("Mallory X", "08034445555", "mallory@mail.test"), 200)
	s.cfg.OTP = sms
	_, body = form(s, "/jobs/post", post("Chidi Okafor", "08034445555", ""))
	form(s, "/jobs/code", url.Values{"token": {tokenIn.FindStringSubmatch(body)[1]}, "code": {sixDigits.FindString(sms.last())}})
	if rows("1") != 1 || rows(`name='Chidi Okafor' AND email=''`) != 1 {
		t.Error("the phone's owner should have the post")
	}
	// Taken down stays down, for the phone and for the email.
	s.control.db.Exec(`UPDATE job_seekers SET removed_by='boss',removed_reason='Asked for money',email='chidi@mail.test'`)
	s.cfg.OTP = nil
	s.control.db.Exec(`DELETE FROM job_codes`)
	send("/jobs/post", post("Chidi Okafor", "08030009999", "chidi@mail.test"), 403)
	if rows(`removed_by=''`) != 0 {
		t.Error("a post taken down came back")
	}
}

// An advert brings many people through one phone network's address. Emails
// cost nothing, so they aren't stopped after ten; texts have their own count.
func TestSignupsBehindOneAddress(t *testing.T) {
	s, _ := guideServer(t)
	s.cfg.Mail = newSMTPStub(t, nil).mailer()
	s.control.db.Exec(`UPDATE signup_checks SET sms=0,email=1`)
	ctx := context.Background()
	for i := range 30 {
		if _, _, err := s.sendCode(ctx, fmt.Sprintf("+23480312340%02d", i), fmt.Sprintf("o%d@mail.test", i), "mtn", "signup"); err != nil {
			t.Fatal(i, err)
		}
	}
	t.Setenv("HMS_OTP_DAILY_CAP", "1")
	s.control.db.Exec(`UPDATE signup_checks SET sms=1,email=0`)
	if _, _, err := s.sendCode(ctx, "+2348031239999", "", "mtn", "signup"); err != nil {
		t.Error("emails used up the texts:", err)
	}
	t.Setenv("HMS_OTP_EMAIL_DAILY_CAP", "30")
	s.control.db.Exec(`UPDATE signup_checks SET sms=0,email=1`)
	if _, _, err := s.sendCode(ctx, "+2348031238888", "last@mail.test", "glo", "signup"); err == nil {
		t.Error("the day's limit for emails")
	}
}

// The pages say what sign-up really asks for.
func TestPagesFollowTheSignupChecks(t *testing.T) {
	s, _ := guideServer(t)
	for _, c := range []struct {
		sms, email    int
		steps, answer string
	}{{1, 0, "We text you a code. No email needed.", "No. Your Nigerian mobile number is enough"}, {0, 1, "Confirm your email", "Yes, for now."}, {1, 1, "Confirm your phone and email", "Yes. We send a code to your phone"}} {
		s.control.db.Exec(`UPDATE signup_checks SET sms=?,email=?`, c.sms, c.email)
		if d := get(s, "/demo").Body.String(); !strings.Contains(d, c.steps) || !strings.Contains(get(s, "/for-hotels").Body.String(), c.steps) {
			t.Errorf("sms=%d email=%d: the steps lack %q", c.sms, c.email, c.steps)
		}
		if q := get(s, "/questions").Body.String(); !strings.Contains(q, c.answer) {
			t.Errorf("sms=%d email=%d: the answer lacks %q", c.sms, c.email, c.answer)
		}
	}
}

// The WhatsApp number may be typed as people write it.
func TestContactWhatsApp(t *testing.T) {
	s, _ := guideServer(t)
	t.Setenv("HMS_CONTACT_WHATSAPP", "2348031234567")
	if b := get(s, "/contact").Body.String(); !strings.Contains(b, `href="https://wa.me/2348031234567"`) {
		t.Error("the Contact page lacks the WhatsApp link")
	}
}
