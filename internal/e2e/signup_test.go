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
}

func (c *wizardClient) post(step string, v url.Values) *http.Response {
	v.Set("step", step)
	req, _ := http.NewRequest("POST", c.base+"/signup/step", strings.NewReader(v.Encode()))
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
