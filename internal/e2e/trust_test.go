package e2e

import (
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"hms/internal/cloud"
)

// A guest asks to cancel from the receipt: the hotel is told once, nothing is
// cancelled by itself, and another hotel's owner sees none of it (T84).
func TestGuestAsksToCancel(t *testing.T) {
	box, clock := newSMSBox(t), &testClock{t: time.Now()}
	ts, _ := transferCloud(t, t.TempDir(), box, clock)
	owner, staff, rt := cloudHotel(t, ts, "palmcourt")
	other, _, _ := cloudHotel(t, ts, "lagoonview")
	in, out := stayIn(7)
	bookByTransfer(t, ts.URL, "palmcourt", rt["id"], in, out, "req-1", "Tolu Bakare")
	x := transferItems(owner)[0]
	ref := x["booking_ref"].(string)
	owner.must("POST", "/owner/api/transfers/"+jsonText(x["id"])+"/received", map[string]any{"amount_kobo": 9000000})
	page := regexp.MustCompile(`/r/[A-Za-z0-9_-]+`).FindString(box.one(t, "/r/"))
	if page == "" {
		t.Fatal("no receipt link was sent")
	}
	if p := getPage(t, ts.URL+page); !strings.Contains(p, "I need to cancel") || !strings.Contains(p, "gives you back <strong>₦") && !strings.Contains(p, "no refund if you cancel now") {
		t.Fatal("the receipt should offer it, with the hotel's rule")
	}
	for range 3 { // tapped again and again
		res, err := noFollow.PostForm(ts.URL+page+"/cancel", url.Values{"why": {"My trip   moved\n<b>x</b>"}})
		if err != nil || res.StatusCode != http.StatusSeeOther {
			t.Fatal(res.StatusCode, err)
		}
		res.Body.Close()
	}
	if p := getPage(t, ts.URL+page); !strings.Contains(p, "You asked to cancel") || strings.Contains(p, "I need to cancel") {
		t.Error("the receipt should say it was asked")
	}
	list := func(c *client) []any {
		_, body := send(t, "GET", ts.URL+"/owner/api/cancel-requests", "", c.token, "", nil)
		var out []any
		json.Unmarshal([]byte(body), &out)
		return out
	}
	if l := list(owner); len(l) != 1 || l[0].(map[string]any)["ref"] != ref || l[0].(map[string]any)["why"] != "My trip moved <b>x</b>" {
		t.Fatal(l)
	}
	if owner.must("GET", "/owner/api/status", nil)["cancels_to_check"] != float64(1) || len(list(other)) != 0 {
		t.Error("only this hotel's owner should see it")
	}
	if s := staff.must("GET", "/api/v1/bookings/"+ref, nil)["booking"].(map[string]any)["status"]; s != "confirmed" {
		t.Fatal("asking must not cancel", s)
	}
	send(t, "POST", ts.URL+"/owner/api/cancel-requests", "", other.token, "", []byte(`{"ref":"`+ref+`"}`))
	if len(list(owner)) != 1 {
		t.Error("another hotel's owner took it off the list")
	}
	send(t, "POST", ts.URL+"/owner/api/cancel-requests", "", owner.token, "", []byte(`{"ref":"`+ref+`"}`))
	if len(list(owner)) != 0 {
		t.Error("dealt with, but still listed")
	}
	if res, _ := noFollow.PostForm(ts.URL+"/r/wrongtoken/cancel", nil); res.StatusCode != 404 {
		t.Error("a made-up link", res.StatusCode)
	}
}

// Every owner request there is, sent to the platform with one hotel's login,
// never shows or changes anything of another hotel's. The list is read from
// the source, so a new request is covered the day it is written.
func TestOwnerLoginNeverCrossesHotels(t *testing.T) {
	box, clock := newSMSBox(t), &testClock{t: time.Now()}
	ts, _ := transferCloud(t, t.TempDir(), box, clock)
	alpha, _, _ := cloudHotel(t, ts, "alphainn")
	bravo, bravoStaff, rt := cloudHotel(t, ts, "bravolodge")
	in, out := stayIn(5)
	bookByTransfer(t, ts.URL, "bravolodge", rt["id"], in, out, "req-1", "Yemi Okonkwo")
	bravo.must("POST", "/owner/api/page", map[string]any{"description": "Bravo private words"})
	bravo.must("POST", "/owner/api/announcements", map[string]any{"title": "Bravo notice"})
	id := jsonText(transferItems(bravo)[0]["id"])

	var routes []string
	files, _ := filepath.Glob("../cloud/*.go")
	for _, f := range files {
		src, _ := os.ReadFile(f)
		for _, m := range regexp.MustCompile(`m\.HandleFunc\((?:method ?\+ ?)?" ?([A-Z]*) ?(/owner/api/[^"]+)", s\.ownerAuth`).FindAllStringSubmatch(string(src), -1) {
			methods := []string{m[1]}
			if m[1] == "" {
				methods = []string{"GET", "POST"}
			}
			for _, x := range methods {
				routes = append(routes, x+" "+m[2])
			}
		}
	}
	if len(routes) < 50 {
		t.Fatalf("only %d requests found", len(routes))
	}
	see := func() string {
		var all []string
		for _, r := range routes {
			if m, p, _ := strings.Cut(r, " "); m == "GET" && !strings.Contains(p, "{") && !strings.HasSuffix(p, ".zip") && !strings.HasSuffix(p, "/board") {
				_, b := send(t, "GET", ts.URL+p, "", bravo.token, "", nil)
				all = append(all, p+" "+b)
			}
		}
		all = append(all, jsonText(bravoStaff.must("GET", "/api/v1/bookings/"+transferItems(bravo)[0]["booking_ref"].(string), nil)))
		return strings.Join(all, "\n")
	}
	// The server counts a hotel's rooms for the directory in its own time:
	// wait for that, so it isn't taken for something alpha did.
	for end := time.Now().Add(2 * time.Minute); bravo.must("GET", "/owner/api/location", nil)["rooms"] != float64(1); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the rooms were never counted")
		}
	}
	before := see()
	if !strings.Contains(before, "Yemi Okonkwo") || !strings.Contains(before, "Bravo private words") {
		t.Fatal("this test would prove nothing")
	}
	for _, r := range routes {
		m, p, _ := strings.Cut(r, " ")
		u := ts.URL + strings.ReplaceAll(p, "{id}", id)
		if res, _ := send(t, m, u, "", "", "", []byte(`{}`)); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s answers without a login: %d", r, res.StatusCode)
		}
		if p == "/owner/api/test-sms" || p == "/owner/api/test-email" {
			continue
		}
		_, body := send(t, m, u, "", alpha.token, "", []byte(`{}`))
		for _, no := range []string{"Yemi Okonkwo", "Bravo private words", "Bravo notice", "bravolodge"} {
			if strings.Contains(body, no) {
				t.Errorf("%s shows another hotel's %q", r, no)
			}
		}
	}
	if after := see(); after != before {
		t.Errorf("hotel bravo changed:\n%s\n---\n%s", before, after)
	}
}

// A month before the free year ends the owner hears about it once, with the
// price. A hotel that has just joined, or pays nothing, hears nothing.
func TestFreeYearEndingIsToldEarly(t *testing.T) {
	mail := newFakeSMTP(t)
	host, port, _ := net.SplitHostPort(mail.addr)
	start := time.Now()
	clock := &testClock{t: start}
	data := t.TempDir()
	ts, s := startCloudWith(t, data, func(c *cloud.Config) {
		c.Now, c.BillingEvery = clock.now, time.Hour
		c.Mail = &cloud.Mailer{Host: host, Port: port, User: "u", Pass: "p", From: "billing@hms.test"}
	})
	if _, _, err := cloud.CreateAdminAccount(t.Context(), data, adminEmail, adminPassword); err != nil {
		t.Fatal(err)
	}
	owner, _, _ := cloudHotel(t, ts, "palmcourt")
	admin := adminLogin(t, ts.URL)
	price := func(kobo int) {
		admin.must("POST", "/admin/api/confirm", map[string]string{"password": adminPassword}) // days later: prove it is still them
		admin.must("POST", "/admin/api/billing/settings", map[string]any{"price_per_room_kobo": kobo, "minimum_kobo": 0, "trial_days": 365, "grace_days": 3})
	}
	run := func(day int) {
		clock.set(start.AddDate(0, 0, day))
		if err := s.RunBilling(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	told := func() int {
		mail.mu.Lock()
		defer mail.mu.Unlock()
		n := 0 // emails, not mentions: each email has a text and an HTML part
		for _, m := range mail.mail {
			if strings.Contains(m, "Your free time ends on") {
				n++
			}
		}
		return n
	}
	run(0)
	if b := owner.must("GET", "/owner/api/billing", nil); b["days_left"] != float64(365) || b["state"] != "trial" {
		t.Fatal(b["days_left"], b["state"])
	}
	run(340) // no price is set: nothing to warn about
	if told() != 0 {
		t.Fatal("told about a price of nothing")
	}
	price(500_00)
	run(341)
	run(342)
	run(350)
	if n := told(); n != 1 {
		t.Fatalf("told %d times, want once", n)
	}
}
