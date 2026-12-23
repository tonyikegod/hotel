package e2e

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"hms/internal/cloud"
)

// startCloudNoSMS is a VPS with no way to send SMS, as before Termii approves
// the sender name, with a platform admin and a clock the test moves.
func startCloudNoSMS(t *testing.T, clock *testClock) (*httptest.Server, *cloud.Server) {
	t.Helper()
	data := t.TempDir()
	if _, _, err := cloud.CreateAdminAccount(context.Background(), data, adminEmail, adminPassword); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	s, err := cloud.New(cloud.Config{DataDir: data, PublicURL: ts.URL, Secret: strings.Repeat("s", 40), Now: clock.now,
		Lease: lease, PollWait: pollWait, RPCTimeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = s
	t.Cleanup(func() { ts.Close(); s.Close() })
	return ts, s
}

// form posts a sign-up step and returns the page.
func (c *wizardClient) form(path, step string, v url.Values) (int, string) {
	c.t.Helper()
	v.Set("step", step)
	req, _ := http.NewRequest("POST", c.base+path, strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	for _, k := range res.Cookies() {
		c.cookie = k
	}
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

// T70: before SMS is set up, test mode shows the sign-up code on screen, and
// hotels that join are free with no end date. Password-reset codes are never
// shown. Without test mode, sign-up says SMS is unavailable.
func TestSignupTestModeAndFreeHotels(t *testing.T) {
	clock := &testClock{t: time.Now()}
	ts, s := startCloudNoSMS(t, clock)
	c := &wizardClient{t: t, base: ts.URL}
	phone := nextPhone("testmode")

	// Test mode off: nothing can verify the phone.
	if _, page := c.form("/signup/step", "phone", url.Values{"phone": {phone}, "consent": {"yes"}}); !strings.Contains(page, "SMS verification is unavailable") || strings.Contains(page, "Test mode") {
		t.Fatal("without test mode or SMS, sign-up should say SMS is unavailable")
	}

	t.Setenv("HMS_SIGNUP_TEST", "1")
	c = &wizardClient{t: t, base: ts.URL}
	if page := getPage(t, ts.URL+"/signup"); !strings.Contains(page, "Test mode.") || !strings.Contains(page, "Step 1 of 9") {
		t.Fatal("the first step should say test mode is on and show the progress")
	}
	_, page := c.form("/signup/step", "phone", url.Values{"phone": {phone}, "consent": {"yes"}})
	m := regexp.MustCompile(`your code is <b>(\d{6})</b>`).FindStringSubmatch(page)
	if m == nil || !strings.Contains(page, `value="`+m[1]+`"`) {
		t.Fatalf("test mode should show the code and fill it in: %.600s", page)
	}
	c.post("code", url.Values{"code": {m[1]}})

	// One small step at a time, with Back keeping what was saved.
	c.post("hotel", url.Values{"name": {"Test Mode Hotel"}, "slug": {"testmode"}})
	if _, page = c.form("/signup/step", "owner", url.Values{"back": {"yes"}}); !strings.Contains(page, "Step 3 of 9") || !strings.Contains(page, `value="Test Mode Hotel"`) {
		t.Fatalf("Back from the owner step should return to the hotel step, filled in: %.400s", page)
	}
	c.details(url.Values{"owner": {"Test Owner"}, "name": {"Test Mode Hotel"}, "slug": {"testmode"}, "email": {"testmode@example.com"}, "password": {"owner-password"}, "mode": {"cloud"}})
	if _, page = c.form("/signup/step", "address", testPin()); !strings.Contains(page, "Step 7 of 9") || !strings.Contains(page, `id="place-q" value="3 Road, Ikeja, Lagos, Lagos"`) {
		t.Fatal("after the address comes the pin, with the address ready to find it")
	}
	c.post("location", url.Values{"link": {"https://www.google.com/maps/place/Hotel/@6.60,3.39,17z/data=!3m1!4b1!4m6!3m5!1s0x0:0x0!8m2!3d6.6012!4d3.4012"}})
	c.post("photo", url.Values{})
	if resp := c.post("review", url.Values{"confirm": {"yes"}}); resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d", resp.StatusCode)
	}

	owner := ownerLogin(t, ts.URL, "testmode")
	if b := owner.must("GET", "/owner/api/billing", nil); b["state"] != "free" {
		t.Fatalf("a test-mode hotel should be free: %v", b["state"])
	}
	// A year on, billing still leaves it alone.
	clock.set(clock.now().AddDate(1, 0, 0))
	if err := s.RunBilling(context.Background()); err != nil {
		t.Fatal(err)
	}
	if b := owner.must("GET", "/owner/api/billing", nil); b["state"] != "free" || b["open_invoice"] != nil {
		t.Fatalf("a free hotel gets no bill: %v", b)
	}

	// A reset code is never shown, test mode or not.
	r := &wizardClient{t: t, base: ts.URL}
	if _, page = r.form("/signup/reset/step", "phone", url.Values{"phone": {phone}, "consent": {"yes"}}); strings.Contains(page, "your code is") || !strings.Contains(page, "SMS verification is unavailable") {
		t.Fatal("password-reset codes must never be shown on screen")
	}

	// The admin ends free use: a normal trial starts from today.
	admin := adminLogin(t, ts.URL)
	var id string
	for _, h := range admin.must("GET", "/admin/api/hotels", nil)["hotels"].([]any) {
		if h := h.(map[string]any); h["slug"] == "testmode" {
			id = jsonID(h)
		}
	}
	if status, _ := admin.call("POST", "/admin/api/hotels/"+id+"/billing/free", map[string]any{"free": false}); status != http.StatusBadRequest {
		t.Fatal("ending free use needs a reason")
	}
	ended := admin.must("POST", "/admin/api/hotels/"+id+"/billing/free", map[string]any{"free": false, "reason": "test over"})
	if ended["state"] != "trial" {
		t.Fatalf("ending free use starts a trial: %v", ended)
	}
	again := admin.must("POST", "/admin/api/hotels/"+id+"/billing/free", map[string]any{"free": true, "reason": "partner hotel"})
	if again["state"] != "free" {
		t.Fatalf("make free again: %v", again)
	}
}

// T70: the Contact page shows the details set on the VPS and takes messages;
// the map's tile address reaches the page intact (it was encoded, so maps
// were blank).
func TestContactPageAndMapTiles(t *testing.T) {
	t.Setenv("HMS_CONTACT_PHONE", "0803 123 4567")
	t.Setenv("HMS_CONTACT_WHATSAPP", "08031234567")
	t.Setenv("HMS_CONTACT_EMAIL", "hello@ghms.ng")
	t.Setenv("HMS_CONTACT_COMPANY", "GHMS Technologies Ltd")
	ts, _ := startCloud(t)
	page := getPage(t, ts.URL+"/contact")
	for _, want := range []string{"Contact us", `href="tel:08031234567"`, `href="https://wa.me/2348031234567"`, "hello@ghms.ng", "run by GHMS Technologies Ltd", "How we use SMS", `name="kind" value="contact"`} {
		if !strings.Contains(page, want) {
			t.Errorf("contact page lacks %q", want)
		}
	}
	if strings.Contains(page, "OFFICE") {
		t.Error("an empty address should be left out")
	}
	res, err := http.PostForm(ts.URL+"/demo", url.Values{"kind": {"contact"}, "name": {"Ada"}, "reach": {"0803 000 1111"}, "message": {"How do I list my hotel?"}})
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("message: %d", res.StatusCode)
	}
	if res, _ = http.PostForm(ts.URL+"/demo", url.Values{"kind": {"contact"}, "name": {"Ada"}, "reach": {"x"}}); res.StatusCode != 400 {
		t.Fatal("a message needs text")
	}
	if !strings.Contains(getPage(t, ts.URL+"/"), `href="/contact"`) {
		t.Error("every page should link to Contact us")
	}
	if p := getPage(t, ts.URL+"/"); !strings.Contains(p, `data-tiles="https://tile.openstreetmap.org/{z}/{x}/{y}.png"`) {
		t.Error("map tiles address mangled")
	}
}

// T71: Privacy and Terms pages exist, name the company set on the VPS, and
// every ghms.ng page links to them from the footer (computers) and the ☰
// menu (phones).
func TestPrivacyTermsAndMenu(t *testing.T) {
	t.Setenv("HMS_CONTACT_COMPANY", "GHMS Technologies Ltd")
	t.Setenv("HMS_CONTACT_EMAIL", "hello@ghms.ng")
	ts, _ := startCloud(t)
	for path, want := range map[string]string{"/privacy": "Privacy policy", "/terms": "Terms of use"} {
		p := getPage(t, ts.URL+path)
		for _, w := range []string{want, "run by GHMS Technologies Ltd", `href="mailto:hello@ghms.ng"`} {
			if !strings.Contains(p, w) {
				t.Errorf("%s lacks %q", path, w)
			}
		}
	}
	if p := getPage(t, ts.URL+"/privacy"); !strings.Contains(p, "Nigeria Data Protection Act 2023") || !strings.Contains(p, "Paystack") {
		t.Error("the privacy policy should name the law and the payment provider")
	}
	home := getPage(t, ts.URL+"/")
	menu := home[strings.Index(home, `<details class="menu">`):strings.Index(home, "</header>")]
	foot := home[strings.Index(home, "<footer"):]
	for _, link := range []string{`href="/privacy"`, `href="/terms"`, `href="/contact"`, `href="/owner/"`} {
		if !strings.Contains(menu, link) || !strings.Contains(foot, link) {
			t.Errorf("%s should be in both the ☰ menu and the footer", link)
		}
	}
	if !strings.Contains(getPage(t, ts.URL+"/sitemap.xml"), "/privacy") {
		t.Error("the sitemap should list the privacy policy")
	}
}

// T72: an owner who stops at any step after the code carries on from there
// on another phone, after verifying the same number again. Before, stopping
// at the owner, plan or address step lost everything.
func TestSignupResumesAtEveryStep(t *testing.T) {
	clock := &testClock{t: time.Now()}
	ts, _ := startCloudWith(t, t.TempDir(), func(cfg *cloud.Config) { cfg.Now = clock.now })
	phone := nextPhone("resume")
	verify := func() (*wizardClient, string) {
		clock.set(clock.now().Add(25 * time.Hour))
		c := &wizardClient{t: t, base: ts.URL}
		c.post("phone", url.Values{"phone": {phone}, "consent": {"yes"}})
		_, page := c.form("/signup/step", "code", url.Values{"code": {smsCode(t, phone)}})
		return c, page
	}
	c, _ := verify()
	c.post("hotel", url.Values{"name": {"Resume Inn"}, "slug": {"resumeinn"}})
	for _, s := range []struct {
		step string
		v    url.Values
	}{
		{"owner", url.Values{"owner": {"Ada"}, "password": {"owner-password"}}},
		{"plan", url.Values{"mode": {"cloud"}}},
		{"address", testPin()},
		{"location", testPin()},
		{"photo", url.Values{}},
		{"review", url.Values{"confirm": {"yes"}}},
	} {
		next, page := verify()
		if !strings.Contains(page, `name="step" value="`+s.step+`"`) {
			t.Fatalf("stopping at %s should resume there: %.700s", s.step, page)
		}
		if s.step == "review" && !strings.Contains(page, "Resume Inn") {
			t.Fatal("details lost")
		}
		if res, _ := send(t, "GET", ts.URL+"/h/resumeinn/", "", "", "", nil); res.StatusCode != 404 {
			t.Fatal("not registered until the owner confirms")
		}
		if res := next.post(s.step, s.v); s.step == "review" && res.StatusCode != 201 {
			t.Fatal(res.StatusCode)
		}
	}
	if res, _ := send(t, "GET", ts.URL+"/h/resumeinn/", "", "", "", nil); res.StatusCode != 200 {
		t.Fatal("registered", res.StatusCode)
	}
}
