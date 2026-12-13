package e2e

import (
	"hms/internal/cloud"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

func TestReviewAfterCheckout(t *testing.T) {
	mail := newFakeSMTP(t)
	host, port, _ := net.SplitHostPort(mail.addr)
	ts, _ := startCloudWith(t, t.TempDir(), func(c *cloud.Config) {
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
	for _, status := range []int{200, 410} {
		res, e := http.PostForm(ts.URL+link, url.Values{"rating": {"5"}, "comment": {"Enjoyed the garden"}})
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
}
