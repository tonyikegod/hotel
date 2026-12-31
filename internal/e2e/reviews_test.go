package e2e

import (
	"context"
	"hms/internal/cloud"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestReviewAfterCheckout(t *testing.T) {
	mail := newFakeSMTP(t)
	host, port, _ := net.SplitHostPort(mail.addr)
	dir := t.TempDir()
	if _, _, err := cloud.CreateAdminAccount(context.Background(), dir, adminEmail, adminPassword); err != nil {
		t.Fatal(err)
	}
	ts, _ := startCloudWith(t, dir, func(c *cloud.Config) {
		// Every event counts as old, as after a day without internet: alerts
		// are dropped, the invitation to review isn't (T189).
		c.EventMaxAge = time.Nanosecond
		c.ReviewAppeals = true
		c.Mail = &cloud.Mailer{Host: host, Port: port, User: "u", Pass: "p", From: "hotel@example.org"}
	})
	signup(t, ts.URL, "reviewinn", "cloud")
	desk := staffLogin(t, ts.URL+"/h/reviewinn/staff", "admin", "owner-password")
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Room", "rate_kobo": 500000, "sell_online": true})
	room := desk.must("POST", "/api/v1/rooms", map[string]any{"number": "1", "room_type_id": rt["id"], "active": true})
	today := lagosToday()
	booking := desk.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": today, "check_out": addDate(t, today, 1), "check_in_now": true, "guest": map[string]any{"name": "Guest", "email": "guest@example.org", "phone": "08031234567"}})
	desk.must("POST", "/api/v1/bookings/"+booking["ref"].(string)+"/check-out", map[string]any{"force": true})
	var link string
	eventually(t, "invitation", func() bool {
		mail.mu.Lock()
		defer mail.mu.Unlock()
		link = regexp.MustCompile(`/review/[a-zA-Z0-9_-]+`).FindString(strings.Join(mail.mail, " "))
		return link != ""
	})
	res, e := http.PostForm(ts.URL+link, url.Values{"rating": {"6"}, "comment": {"Enjoyed the garden"}, "staff": {"5"}})
	if e != nil || res.StatusCode != 400 || !strings.Contains(readAll(res), "Enjoyed the garden") {
		t.Fatal("a mistake should keep what the guest wrote", e)
	}
	for _, status := range []int{200, 410} {
		res, e := http.PostForm(ts.URL+link, url.Values{"rating": {"5"}, "comment": {"Enjoyed the garden <script>alert(1)</script>"}, "staff": {"5"}, "value": {"3"}, "clean": {""}})
		if e != nil {
			t.Fatal(e)
		}
		res.Body.Close()
		if res.StatusCode != status {
			t.Fatal(res.StatusCode)
		}
	}
	o := ownerLogin(t, ts.URL, "reviewinn")
	reviews := o.must("GET", "/owner/api/reviews", nil)
	if reviews["sms"] != false || len(reviews["items"].([]any)) != 1 {
		t.Fatal(reviews)
	}
	o.must("POST", "/owner/api/reviews", map[string]any{"id": 1, "reply": "Thanks for visiting"})
	if !strings.Contains(getPage(t, ts.URL+"/h/reviewinn/"), "Thanks for visiting") {
		t.Fatal("reply")
	}

	if res, e := http.PostForm(ts.URL+"/review/made-up-link", url.Values{"rating": {"5"}, "comment": {"Never stayed"}}); e != nil || res.StatusCode != 410 {
		t.Fatal("a made-up link was taken", e)
	}

	// What the guest rated shows, and what they didn't is not a zero.
	page := getPage(t, ts.URL+"/h/reviewinn/reviews")
	if strings.Contains(page, "<script>alert") || !strings.Contains(page, "&lt;script&gt;") {
		t.Fatal("HTML in a review must be shown as words")
	}
	if !strings.Contains(page, "Staff 5 · Value for money 3") || strings.Contains(page, "Cleanliness") || !strings.Contains(page, "Stayed in ") || !strings.Contains(page, "noindex") {
		t.Fatal(page)
	}

	for q, found := range map[string]bool{"q=garden": true, "q=pool": false, "about=power": false, "stars=5&q=enjoy": true, "stars=1": false, "q=%3Cscript%3E": true, "about=x&page=-4": true} {
		p := getPage(t, ts.URL+"/h/reviewinn/reviews?"+q)
		if strings.Contains(p, "Enjoyed the garden") != found || strings.Contains(p, "<script>") {
			t.Errorf("reviews?%s: found should be %v", q, found)
		}
	}

	// Reported by a guest and by the hotel: it stays until a person decides.
	report := func(slug, why string) int {
		res, e := http.PostForm(ts.URL+"/h/"+slug+"/reviews/report", url.Values{"id": {"1"}, "why": {why}})
		if e != nil {
			t.Fatal(e)
		}
		res.Body.Close()
		return res.StatusCode
	}
	signup(t, ts.URL, "otherinn", "cloud")
	other := ownerLogin(t, ts.URL, "otherinn")
	if report("reviewinn", "bad") != 400 || report("otherinn", "abuse") != 404 || report("reviewinn", "abuse") != 200 {
		t.Fatal("reports")
	}
	if c, _ := other.call("POST", "/owner/api/reviews", map[string]any{"id": 1, "report": "fake", "words": "x"}); c != 404 {
		t.Fatal("another hotel reported it", c)
	}
	if x := o.must("POST", "/owner/api/reviews", map[string]any{"id": 1, "report": "fake", "words": "Never here"})["items"].([]any)[0].(map[string]any); x["Reported"] != true {
		t.Fatal(x)
	}
	shown := func() bool { return strings.Contains(getPage(t, ts.URL+"/h/reviewinn/"), "Enjoyed the garden") }
	boss := adminLogin(t, ts.URL)
	l := boss.must("GET", "/admin/api/list/reviews_reported", nil)
	if l["total"] != float64(1) || l["rows"].([]any)[0].(map[string]any)["times"] != float64(2) || !shown() {
		t.Fatal("two reports, one decision, still shown", l)
	}
	decide := func(in map[string]any) int { c, _ := boss.call("POST", "/admin/api/reviews", in); return c }
	if decide(map[string]any{"id": 1, "keep": true}) != 400 || decide(map[string]any{"id": 1, "keep": true, "reason": "A fair review"}) != 200 || decide(map[string]any{"id": 1, "keep": true, "reason": "again"}) != 400 || !shown() {
		t.Fatal("keeping it")
	}
	if report("reviewinn", "private") != 200 || decide(map[string]any{"id": 1, "reason": "Private details"}) != 200 || shown() {
		t.Fatal("removing it")
	}
	if l := boss.must("GET", "/admin/api/list/reviews_reported", nil); l["total"] != float64(0) {
		t.Fatal(l)
	}

	// The guest asks for a second look, from their own booking page only and
	// once; a person puts it back, with a reason on record (T195).
	res, e = noFollow.PostForm(ts.URL+"/h/reviewinn/d", url.Values{"code": {booking["ref"].(string)}, "phone": {"08031234567"}})
	if e != nil || res.StatusCode != 303 {
		t.Fatal("the guest's page", e)
	}
	mine := "/r/" + res.Header.Get("Location")[strings.LastIndex(res.Header.Get("Location"), "/")+1:]
	if !strings.Contains(getPage(t, ts.URL+mine), "Ask for a second look") {
		t.Fatal("the guest isn't told it was removed")
	}
	again := func(page, words string) int {
		res, e := noFollow.PostForm(ts.URL+page+"/review", url.Values{"words": {words}})
		if e != nil {
			t.Fatal(e)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if decide(map[string]any{"id": 1, "removed": "stays_off", "reason": "x"}) != 400 {
		t.Error("deciding on what nobody asked")
	}
	if again("/r/madeup", "x") != 404 || again(mine, " ") != 400 || again(mine, "I named nobody <b>") != 303 || again(mine, "A second try") != 303 {
		t.Error("asking")
	}
	if p := getPage(t, ts.URL+mine); !strings.Contains(p, "You asked for a second look") || shown() {
		t.Error("it stays off until somebody decides")
	}
	if l := boss.must("GET", "/admin/api/list/reviews_removed", nil); l["total"] != float64(1) || l["rows"].([]any)[0].(map[string]any)["words"] != "I named nobody <b>" {
		t.Fatal(l)
	}
	if c, _ := o.call("POST", "/admin/api/reviews", map[string]any{"id": 1, "removed": "back", "reason": "x"}); c == 200 {
		t.Error("a hotel decided")
	}
	if decide(map[string]any{"id": 1, "removed": "back"}) != 400 || decide(map[string]any{"id": 1, "removed": "back", "reason": "No private details in it"}) != 200 || !shown() {
		t.Error("putting it back")
	}
	if !strings.Contains(jsonText(boss.must("GET", "/admin/api/list/audit", nil)), "restore_review") {
		t.Error("the decision isn't on record")
	}
	if decide(map[string]any{"id": 1, "reason": "Still private"}) != 200 || again(mine, "Once more") != 303 || !strings.Contains(getPage(t, ts.URL+mine), "it stays removed") {
		t.Error("one second look for each review")
	}
}
