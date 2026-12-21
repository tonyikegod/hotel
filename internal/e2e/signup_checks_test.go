package e2e

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"hms/internal/cloud"
)

// T116: the platform admin chooses SMS, email or both for a new hotel's
// codes; with both, both are needed. A cover photo can come with the sign-up.

func (f *fakeSMTP) codeTo(t *testing.T, to string) string {
	t.Helper()
	for i := 0; i < 100; i++ {
		f.mu.Lock()
		for j := len(f.mail) - 1; j >= 0; j-- {
			if m := f.mail[j]; strings.Contains(m, to) {
				if c := regexp.MustCompile(`code is (\d{6})`).FindStringSubmatch(m); c != nil {
					f.mu.Unlock()
					return c[1]
				}
			}
		}
		f.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("no email code for", to)
	return ""
}

func startCloudWithMail(t *testing.T, clock *testClock) (*httptest.Server, *fakeSMTP, *cloud.Server) {
	t.Helper()
	mail := newFakeSMTP(t)
	host, port, _ := net.SplitHostPort(mail.addr)
	data := t.TempDir()
	if _, _, err := cloud.CreateAdminAccount(context.Background(), data, adminEmail, adminPassword); err != nil {
		t.Fatal(err)
	}
	ts, s := startCloudWith(t, data, func(c *cloud.Config) {
		c.Mail = &cloud.Mailer{Host: host, Port: port, User: "u", Pass: "p", From: "codes@hms.test"}
		c.Now = clock.now
	})
	return ts, mail, s
}

func setChecks(t *testing.T, admin *client, sms, email bool) {
	t.Helper()
	if got := admin.must("POST", "/admin/api/signup-checks", map[string]any{"sms": sms, "email": email}); got["sms"] != sms || got["email"] != email {
		t.Fatalf("checks: %v", got)
	}
}

func TestSignupByEmailSMSOrBoth(t *testing.T) {
	clock := &testClock{t: time.Now()}
	ts, mail, _ := startCloudWithMail(t, clock)
	admin := adminLogin(t, ts.URL)
	if c := admin.must("GET", "/admin/api/signup-checks", nil); c["sms"] != true || c["email"] != false || c["email_ready"] != true {
		t.Fatalf("SMS alone until changed: %v", c)
	}
	if status, _ := admin.call("POST", "/admin/api/signup-checks", map[string]any{"sms": false, "email": false}); status != http.StatusBadRequest {
		t.Fatal("both off must be refused")
	}

	// Email only: the email is proved, the phone is not.
	setChecks(t, admin, false, true)
	phone := nextPhone("byemail")
	c := &wizardClient{t: t, base: ts.URL}
	if page := getPage(t, ts.URL+"/signup"); !strings.Contains(page, "Verify your email") || !strings.Contains(page, `name="email"`) || !strings.Contains(page, `name="phone"`) {
		t.Fatal("email only asks for the email, and the phone for guests")
	}
	if _, page := c.form("/signup/step", "phone", url.Values{"phone": {phone}, "email": {"not-an-email"}, "consent": {"yes"}}); !strings.Contains(page, "doesn’t look right") {
		t.Fatal("a bad email is refused")
	}
	_, page := c.form("/signup/step", "phone", url.Values{"phone": {phone}, "email": {"Owner@ByEmail.test"}, "consent": {"yes"}})
	if !strings.Contains(page, "Check your email") || strings.Contains(page, `name="code"`) {
		t.Fatalf("only the email code is asked for: %.500s", page)
	}
	if _, ok := smsCodes.Load(phone); ok {
		t.Fatal("no SMS goes out when SMS is off")
	}
	code := mail.codeTo(t, "owner@byemail.test")
	if _, page = c.form("/signup/step", "code", url.Values{"ecode": {"000000"}}); !strings.Contains(page, "isn’t right") {
		t.Fatal("a wrong email code is refused")
	}
	c.post("code", url.Values{"ecode": {code}})
	c.post("hotel", url.Values{"name": {"By Email Inn"}, "slug": {"byemail"}})
	if page = getPageWith(t, c, "/signup"); !strings.Contains(page, "✓ Verified") || strings.Contains(page, `name="email"`) {
		t.Fatalf("the proved email is shown, not asked again: %.800s", page)
	}
	c.post("owner", url.Values{"owner": {"Email Owner"}, "email": {"someone-else@x.test"}, "password": {"owner-password"}})
	c.post("plan", url.Values{"mode": {"cloud"}})
	c.post("location", testPin())
	c.post("address", testPin())

	// The cover photo: anything that isn't a photo is refused; a photo is kept.
	if res := c.upload(t, []byte("not a picture")); !strings.Contains(res, "photo=bad") {
		t.Fatalf("not a photo: %s", res)
	}
	c.upload(t, pngPhoto())
	if page = getPageWith(t, c, "/signup"); !strings.Contains(page, `src="/signup/photo?v=`) {
		t.Fatal("the photo should be shown")
	}
	if res, _ := send(t, "GET", ts.URL+"/signup/photo", "", "", "", nil); res.StatusCode != 404 {
		t.Fatal("only the person signing up sees the photo")
	}
	c.post("photo", url.Values{})
	if resp := c.post("review", url.Values{"confirm": {"yes"}}); resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d", resp.StatusCode)
	}
	o := &client{t: t, base: ts.URL}
	o.token = o.must("POST", "/owner/api/login", map[string]string{"email": "owner@byemail.test", "password": "owner-password"})["token"].(string)
	if p := o.must("GET", "/owner/api/page", nil); p["cover"] == nil {
		t.Fatalf("the sign-up photo is the cover: %v", p)
	}

	// The password reset goes by email while SMS is off.
	clock.set(clock.now().Add(2 * time.Minute))
	r := &wizardClient{t: t, base: ts.URL, reset: true}
	if page := getPage(t, ts.URL+"/signup/reset"); !strings.Contains(page, `name="email"`) || strings.Contains(page, `name="phone"`) {
		t.Fatal("reset by email asks for the email")
	}
	r.post("phone", url.Values{"email": {"owner@byemail.test"}, "consent": {"yes"}})
	r.post("code", url.Values{"ecode": {mail.codeTo(t, "owner@byemail.test")}})
	r.post("reset", url.Values{"password": {"changed-password"}})
	o.must("POST", "/owner/api/login", map[string]string{"email": "owner@byemail.test", "password": "changed-password"})

	// Both: one code each, and both are needed.
	setChecks(t, admin, true, true)
	phone = nextPhone("bothcodes")
	b := &wizardClient{t: t, base: ts.URL}
	if _, page = b.form("/signup/step", "phone", url.Values{"phone": {phone}, "email": {"both@codes.test"}, "consent": {"yes"}}); !strings.Contains(page, `name="code"`) || !strings.Contains(page, `name="ecode"`) {
		t.Fatalf("both codes are asked for: %.600s", page)
	}
	sms, email := smsCode(t, phone), mail.codeTo(t, "both@codes.test")
	if _, page = b.form("/signup/step", "code", url.Values{"code": {sms}, "ecode": {"111111"}}); !strings.Contains(page, "One of the codes") {
		t.Fatal("the SMS code alone is not enough")
	}
	b.post("code", url.Values{"code": {sms}, "ecode": {email}})
	b.post("hotel", url.Values{"name": {"Both Codes Inn"}, "slug": {"bothcodes"}})

	// SMS only again: the email is not asked for.
	setChecks(t, admin, true, false)
	if page := getPage(t, ts.URL+"/signup"); !strings.Contains(page, "Verify your phone") || strings.Contains(page, `name="email"`) {
		t.Fatal("SMS only asks for the phone alone")
	}
	// The same email can't open a second account.
	setChecks(t, admin, false, true)
	d := &wizardClient{t: t, base: ts.URL}
	if _, page = d.form("/signup/step", "phone", url.Values{"phone": {nextPhone("again")}, "email": {"owner@byemail.test"}, "consent": {"yes"}}); !strings.Contains(page, "already has an account") {
		t.Fatal("one account for each email")
	}
}

func getPageWith(t *testing.T, c *wizardClient, path string) string {
	t.Helper()
	req, _ := http.NewRequest("GET", c.base+path, nil)
	req.AddCookie(c.cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var b bytes.Buffer
	b.ReadFrom(res.Body)
	return b.String()
}

// upload sends a photo the way the sign-up page does, and gives where it led.
func (c *wizardClient) upload(t *testing.T, data []byte) string {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	f, _ := w.CreateFormFile("photo", "front.png")
	f.Write(data)
	w.Close()
	req, _ := http.NewRequest("POST", c.base+"/signup/photo", &body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.AddCookie(c.cookie)
	res, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("upload: %d", res.StatusCode)
	}
	return res.Header.Get("Location")
}

func pngPhoto() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 640, 360))
	for x := 0; x < 640; x++ {
		for y := 0; y < 360; y++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 120, 255})
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}
