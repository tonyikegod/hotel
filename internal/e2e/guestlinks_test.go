package e2e

import (
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"hms/internal/cloud"
)

var privateLink = regexp.MustCompile(`/r/[A-Za-z0-9_-]+`)

// everyDoor asks for each private address below a guest's link.
func everyDoor(t *testing.T, base, page string) map[string]int {
	t.Helper()
	out := map[string]int{}
	do := func(method, path string) {
		var body io.Reader
		if method == "POST" {
			body = strings.NewReader("about=other&words=hello&once=stranger-01&why=x")
		}
		req, _ := http.NewRequest(method, base+path, body)
		if method == "POST" {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		res, err := noFollow.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		text := readAll(res)
		res.Body.Close()
		if strings.Contains(text, "Tolu") || strings.Contains(text, "BK-") {
			t.Errorf("%s %s tells who is staying", method, path)
		}
		if h := res.Header; h.Get("Cache-Control") != "no-store" || h.Get("Referrer-Policy") != "no-referrer" || h.Get("X-Robots-Tag") != "noindex" {
			t.Errorf("%s %s may be kept, passed on or listed: %v", method, path, h)
		}
		out[method+" "+strings.TrimPrefix(path, page)] = res.StatusCode
	}
	for _, p := range []string{"", "/help", "/receipt.pdf", "/stay.ics"} {
		do("GET", page+p)
	}
	do("POST", page+"/help")
	do("POST", page+"/cancel")
	do("GET", "/h/palmcourt/receipt/"+strings.TrimPrefix(page, "/r/"))
	return out
}

// Once a hotel replaces a private link, the old one opens nothing, and no
// other page the wrong person may have been sent shows the new one (T197).
func TestReplacedLinkStaysDead(t *testing.T) {
	box, clock := newSMSBox(t), &testClock{t: time.Now()}
	ts, _ := transferCloud(t, t.TempDir(), box, clock)
	owner, _, rt := cloudHotel(t, ts, "palmcourt")
	in, out := stayIn(7)
	_, paying, _ := bookByTransfer(t, ts.URL, "palmcourt", rt["id"], in, out, "req-1", "Tolu Bakare")
	x := transferItems(owner)[0]
	ref := x["booking_ref"].(string)
	owner.must("POST", "/owner/api/transfers/"+jsonText(x["id"])+"/received", map[string]any{"amount_kobo": 9000000})
	eventually(t, "confirmed", func() bool { return transferItems(owner)[0]["state"] == "confirmed" })
	old := privateLink.FindString(getPage(t, ts.URL+paying))
	if old == "" {
		t.Fatal("the paying page should lead to the booking")
	}

	// Replaced by four people at once: all but the last are dead, and no more
	// than three a day are made.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); owner.call("POST", "/owner/api/help/new-link", map[string]any{"ref": ref}) }()
	}
	wg.Wait()
	eventually(t, "three messages", func() bool { return len(box.with("new link to")) == 3 })
	works := map[string]bool{}
	for _, m := range box.with("new link to") {
		if p := privateLink.FindString(m); getStatus(t, ts.URL+p) == 200 {
			works[p] = true
		}
	}
	if len(works) != 1 || works[old] {
		t.Fatal("one link should work, and not the old one:", works)
	}
	for door, code := range everyDoor(t, ts.URL, old) {
		if code != 404 {
			t.Errorf("the old link: %s gives %d", door, code)
		}
	}
	for _, p := range []string{paying, "/h/palmcourt/pay/return?reference=TRF-1-" + ref} {
		res, err := http.Get(ts.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		if text := readAll(res); privateLink.MatchString(text) || strings.Contains(text, "Tolu") {
			t.Errorf("%s leads to the new link", p)
		}
	}
	// The guest still gets in by showing the code and phone.
	res, err := http.PostForm(ts.URL+"/h/palmcourt/d", url.Values{"code": {ref}, "phone": {"08031234567"}})
	if err != nil || res.StatusCode != 200 || !strings.Contains(readAll(res), "Tolu Bakare") {
		t.Error("the guest can't open their booking")
	}
}

func getStatus(t *testing.T, u string) int {
	t.Helper()
	res, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

// Links end only when the operator says so, only those made after that, and a
// guest who shows who they are gets another (T197).
func TestPrivateLinksEnd(t *testing.T) {
	box, clock := newSMSBox(t), &testClock{t: time.Now()}
	dir := t.TempDir()
	days := 0
	start := func() (string, func()) {
		ts, s := startCloudWith(t, dir, func(c *cloud.Config) {
			c.Now, c.LinkDays = clock.now, days
			c.SMS = &cloud.Termii{APIKey: "TK", Sender: "ghms", Channel: "dnd", BaseURL: box.srv.URL}
		})
		return ts.URL, func() { ts.Close(); s.Close() }
	}
	ts, s := transferCloud(t, dir, box, clock)
	owner, staff, rt := cloudHotel(t, ts, "palmcourt")
	staff.must("POST", "/api/v1/rooms", map[string]any{"number": "102", "room_type_id": rt["id"], "active": true})
	_, before := helpStay(t, box, ts.URL, owner, "palmcourt", rt, "req-1", "Tolu Old")
	ts.Close()
	s.Close()

	days = 100
	base, stop := start()
	owner = ownerLogin(t, base, "palmcourt")
	ref, page := helpStay(t, box, base, owner, "palmcourt", rt, "req-2", "Tolu Bakare")
	clock.move(108 * 24 * time.Hour) // the stay ends in 9 days: the last day but one
	if getStatus(t, base+page) != 200 {
		t.Fatal("it ended too soon")
	}
	clock.move(3 * 24 * time.Hour)
	for door, code := range everyDoor(t, base, page) {
		if code != 410 && !(code == 404 && door == "GET /stay.ics") {
			t.Errorf("an ended link: %s gives %d", door, code)
		}
	}
	if getStatus(t, base+before) != 200 {
		t.Error("a link from before must keep working")
	}
	again := func() string {
		res, err := noFollow.PostForm(base+"/h/palmcourt/d", url.Values{"code": {ref}, "phone": {"08031234567"}})
		if err != nil || res.StatusCode != 303 {
			t.Fatal("the way back in", err)
		}
		return res.Header.Get("Location")
	}
	fresh := again()
	if getStatus(t, base+fresh) != 200 || getStatus(t, base+page) == 200 {
		t.Error("the new link should work and the old stay dead")
	}
	if again() != fresh {
		t.Error("one that works is not replaced")
	}
	clock.move(9 * 24 * time.Hour)
	if getStatus(t, base+fresh) == 200 {
		t.Error("the second link works for a week")
	}
	stop()
}

// A guest who booked with an email and lost the code gets the link by email,
// and nobody else learns whether they are staying (T197).
func TestLostBookingCodeByEmail(t *testing.T) {
	post := newFakeSMTP(t)
	host, port, _ := net.SplitHostPort(post.addr)
	ts, _ := startCloudWith(t, t.TempDir(), func(c *cloud.Config) {
		c.Mail = &cloud.Mailer{Host: host, Port: port, User: "u", Pass: "p", From: "stay@hms.test"}
	})
	_, staff, _ := cloudHotel(t, ts, "palmcourt")
	in, out := stayIn(7)
	b := staff.must("POST", "/api/v1/bookings", map[string]any{"room_id": 1, "check_in": in, "check_out": out, "guest": map[string]any{"name": "Tolu Bakare", "email": "Tolu@Example.com"}})
	ref := b["ref"].(string)
	ask := func(email string) (int, string) {
		res, err := http.PostForm(ts.URL+"/h/palmcourt/d", url.Values{"do": {"lost"}, "email": {email}})
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, readAll(res)
	}
	c1, known := ask("tolu@example.com")
	c2, unknown := ask("nobody@example.com")
	if c1 != 200 || c2 != 200 || regexp.MustCompile(`value="[^"]*"`).ReplaceAllString(known, "") != regexp.MustCompile(`value="[^"]*"`).ReplaceAllString(unknown, "") {
		t.Fatal("the answer gives away who is staying")
	}
	if c, _ := ask("Tolu <tolu@example.com>, x@y.z"); c != 400 {
		t.Error("more than an address was taken", c)
	}
	ask("tolu@example.com")
	mails := func() (n int, link string) {
		post.mu.Lock()
		defer post.mu.Unlock()
		for _, m := range post.mail {
			if strings.Contains(m, "Your booking "+ref) {
				n++
				link = privateLink.FindString(strings.ReplaceAll(m, "=\r\n", ""))
			}
			if strings.Contains(m, "nobody@example.com") {
				t.Error("a stranger was written to")
			}
		}
		return
	}
	eventually(t, "the email", func() bool { n, _ := mails(); return n > 0 })
	time.Sleep(300 * time.Millisecond)
	n, link := mails()
	if n != 1 || link == "" || getStatus(t, ts.URL+link) != 200 {
		t.Fatalf("want one email with a link that opens: %d %q", n, link)
	}
}
