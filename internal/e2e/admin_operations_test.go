package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"hms/internal/cloud"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestOperationsDesk(t *testing.T) {
	data := t.TempDir()
	sms := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p map[string]string
		json.NewDecoder(r.Body).Decode(&p)
		if p["api_key"] != "opaque-key" || p["to"] == "2348031234568" {
			http.Error(w, "rejected", 400)
			return
		}
		fmt.Fprint(w, `{"message_id":"test"}`)
	}))
	defer sms.Close()
	fake := newFakeSMTP(t)
	host, port, _ := net.SplitHostPort(fake.addr)
	cfg := cloud.Config{OTP: fakeCodes(t), DataDir: data, Secret: strings.Repeat("y", 40), SMS: &cloud.Termii{BaseURL: sms.URL}, Mail: &cloud.Mailer{Host: host, Port: port, User: "u", Pass: "p", From: "ops@hms.test"}}
	s, e := cloud.New(cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	ts := httptest.NewServer(s)
	defer ts.Close()
	if _, _, e = cloud.CreateAdminAccount(context.Background(), data, adminEmail, adminPassword); e != nil {
		t.Fatal(e)
	}
	signup(t, ts.URL, "lagoonview", "cloud")
	owner := ownerLogin(t, ts.URL, "lagoonview")
	for _, path := range []string{"/operations", "/tasks", "/delivery", "/delivery/test"} {
		if status, _ := owner.call("GET", "/admin/api"+path, nil); status == 200 {
			t.Fatal(path)
		}
		if status, _ := owner.call("POST", "/admin/api"+path, nil); status == 200 {
			t.Fatal(path)
		}
	}
	a := adminLogin(t, ts.URL)
	a.must("POST", "/admin/api/delivery", map[string]string{"channel": "sms", "sender": "AllHotel", "key": "opaque-key", "route": "generic"})
	for _, ch := range []string{"sms", "email"} {
		a.must("POST", "/admin/api/delivery/test", map[string]string{"channel": ch, "to": "08031234567"})
	}
	if status, _ := a.call("POST", "/admin/api/delivery/test", map[string]string{"channel": "sms", "to": "08031234568"}); status != 400 {
		t.Fatal(status)
	}
	owner.must("POST", "/owner/api/test-email", nil)
	owner.must("POST", "/owner/api/test-sms", nil)
	if status, _ := a.call("POST", "/admin/api/delivery", map[string]string{"channel": "sms", "sender": "AllHotel", "key": "rejected", "route": "generic"}); status != 200 {
		t.Fatal(status)
	}
	if status, _ := owner.call("POST", "/owner/api/test-sms", nil); status != 400 {
		t.Fatal(status)
	}
	phone := nextPhone("otherhotel")
	wizard := wizardClient{t: t, base: ts.URL}
	wizard.post("phone", url.Values{"phone": {phone}, "consent": {"yes"}})
	wizard.post("code", url.Values{"code": {smsCode(t, phone)}})
	op := a.must("GET", "/admin/api/operations?days=7", nil)
	hotels := op["hotels"].([]any)
	if len(hotels) != 1 || op["stages"].(map[string]any)["hotel"] != float64(1) || len(op["daily"].([]any)) != 7 {
		t.Fatal(op)
	}
	h := hotels[0].(map[string]any)
	if h["State"] != "Lagos" || h["Area"] != "Ikeja" || h["PhoneVerified"] != true || h["SMSFailed"] != float64(1) || h["SMS"] != float64(1) || h["Email"] != float64(1) {
		t.Fatal(h)
	}
	platform := op["platform"].(map[string]any)
	if platform["SMS"] != float64(3) || platform["Email"] != float64(1) || platform["Failed"] != float64(1) {
		t.Fatal(platform)
	}
	task := map[string]any{"action": "create", "hotel": h["id"], "subject": "Confirm street", "priority": "urgent", "due": "2026-12-14"}
	a.must("POST", "/admin/api/tasks", task)
	if !strings.Contains(a.must("GET", "/admin/api/tasks", nil)["raw"].(string), "Confirm street") {
		t.Fatal("missing task")
	}
	task["id"] = 1
	for _, v := range []string{"close", "reopen"} {
		task["action"] = v
		a.must("POST", "/admin/api/tasks", task)
	}
	for _, path := range []string{"/audit", "/delivery", "/operations"} {
		b, _ := json.Marshal(a.must("GET", "/admin/api"+path, nil))
		for _, q := range []string{"opaque-key", "code_hash", "pass_hash", "opaque-mail-pass", "08031234568"} {
			if strings.Contains(string(b), q) {
				t.Fatalf("unexpected private data on %s", path)
			}
		}
	}
}
