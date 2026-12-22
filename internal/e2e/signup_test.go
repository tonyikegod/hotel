package e2e

import (
	"encoding/json"
	"fmt"
	"hms/internal/cloud"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var smsCodes sync.Map
var phones atomic.Int64

func nextPhone(slug string) string {
	if slug == "grandview" {
		return "+2348011111111"
	}
	return fmt.Sprintf("+23480%08d", phones.Add(1))
}
func fakeCodes(t *testing.T) *cloud.Termii {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ To, SMS string }
		json.NewDecoder(r.Body).Decode(&in)
		smsCodes.Store("+"+in.To, strings.Fields(in.SMS)[2][:6])
		io.WriteString(w, `{"message_id":"test"}`)
	}))
	t.Cleanup(ts.Close)
	return &cloud.Termii{BaseURL: ts.URL, Sender: "Hotel", APIKey: "fake"}
}
func smsCode(t *testing.T, p string) string {
	v, ok := smsCodes.Load(p)
	if !ok {
		t.Fatal("no SMS", p)
	}
	return v.(string)
}
func testPin() url.Values {
	return url.Values{"address": {"3 Road"}, "area": {"Ikeja"}, "state": {"Lagos"}, "city": {"Lagos"}, "lat": {"6.6"}, "lng": {"3.4"}}
}

type wizardClient struct {
	t      *testing.T
	base   string
	cookie *http.Cookie
	reset  bool
}

func (c *wizardClient) post(step string, v url.Values) *http.Response {
	v.Set("step", step)
	path := "/signup/step"
	if c.reset {
		path = "/signup/reset/step"
	}
	req, _ := http.NewRequest("POST", c.base+path, strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	res, e := http.DefaultClient.Do(req)
	if e != nil {
		c.t.Fatal(e)
	}
	for _, k := range res.Cookies() {
		if !k.Secure || !k.HttpOnly || k.SameSite != http.SameSiteLaxMode {
			c.t.Fatal("cookie")
		}
		c.cookie = k
	}
	if step != "review" {
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 || strings.Contains(string(b), `role="alert"`) {
			c.t.Fatalf("%s: %d %.3500s", step, res.StatusCode, b)
		}
	}
	return res
}

// details walks the hotel, owner and plan steps (T70), each with its fields.
func (c *wizardClient) details(v url.Values) {
	c.post("hotel", url.Values{"name": {v.Get("name")}, "slug": {v.Get("slug")}})
	c.post("owner", url.Values{"owner": {v.Get("owner")}, "email": {v.Get("email")}, "password": {v.Get("password")}})
	c.post("plan", url.Values{"mode": {v.Get("mode")}})
}

// place walks the address and map pin steps (the address first, T120).
func (c *wizardClient) place() {
	c.post("address", testPin())
	c.post("location", testPin())
	c.post("photo", url.Values{}) // no photo: "Skip for now"
}

func TestDirectPostRemoved(t *testing.T) {
	ts, _ := startCloud(t)
	res, e := http.PostForm(ts.URL+"/signup", url.Values{"slug": {"direct"}})
	if e != nil {
		t.Fatal(e)
	}
	defer res.Body.Close()
	if res.StatusCode != 405 {
		t.Fatal(res.StatusCode)
	}
}

func TestPhoneOnlyOwnerReset(t *testing.T) {
	clock := &testClock{t: time.Now()}
	ts, _ := startCloudWith(t, t.TempDir(), func(cfg *cloud.Config) { cfg.Now = clock.now })
	phone := nextPhone("solo")
	c := &wizardClient{t: t, base: ts.URL}
	c.post("phone", url.Values{"phone": {phone}, "consent": {"yes"}})
	c.post("code", url.Values{"code": {smsCode(t, phone)}})
	c.details(url.Values{"owner": {"Test Owner"}, "name": {"Solo Inn"}, "slug": {"solo"}, "password": {"owner-password"}, "mode": {"cloud"}})
	if res, _ := send(t, "GET", ts.URL+"/h/solo/", "", "", "", nil); res.StatusCode != 404 {
		t.Fatal("registered early")
	}
	clock.set(clock.now().Add(25 * time.Hour))
	c.cookie = nil
	c.post("phone", url.Values{"phone": {phone}, "consent": {"yes"}})
	c.post("code", url.Values{"code": {smsCode(t, phone)}})
	c.place()
	resp := c.post("review", url.Values{"confirm": {"yes"}})
	resp.Body.Close()
	if resp.StatusCode != 201 {
		t.Fatal(resp.StatusCode)
	}
	o := &client{t: t, base: ts.URL}
	login := func(password string) string {
		return o.must("POST", "/owner/api/login", map[string]string{"email": phone, "password": password})["token"].(string)
	}
	o.token = login("owner-password")
	o.must("GET", "/owner/api/status", nil)
	clock.set(clock.now().Add(time.Minute))
	c.cookie = nil
	c.reset = true
	c.post("phone", url.Values{"phone": {phone}, "consent": {"yes"}})
	c.post("code", url.Values{"code": {smsCode(t, phone)}})
	c.post("reset", url.Values{"password": {"changed-password"}})
	if status, _ := o.call("GET", "/owner/api/status", nil); status != 401 {
		t.Fatal("old session", status)
	}
	o.token = login("changed-password")
	o.must("GET", "/owner/api/status", nil)
}
