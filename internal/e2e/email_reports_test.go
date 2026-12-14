package e2e

import (
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"strings"
	"testing"
	"time"

	"hms/internal/cloud"
)

// emailParts reads one email from the fake SMTP server: its subject and its
// plain-text and HTML parts, decoded.
func emailParts(t *testing.T, raw string) (subject, text, html string) {
	t.Helper()
	for _, line := range strings.Split(raw, "\n") {
		if len(line) > 998 { // the SMTP limit, whatever the content
			t.Fatalf("a line of %d characters", len(line))
		}
	}
	m, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	subject, _ = new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject"))
	mt, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/alternative" {
		t.Fatalf("content type %q: %v", m.Header.Get("Content-Type"), err)
	}
	r := multipart.NewReader(m.Body, params["boundary"])
	for {
		p, err := r.NextPart() // decodes quoted-printable
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(p)
		switch {
		case strings.HasPrefix(p.Header.Get("Content-Type"), "text/plain"):
			text = string(b)
		case strings.HasPrefix(p.Header.Get("Content-Type"), "text/html"):
			html = string(b)
		}
	}
	if text == "" || html == "" {
		t.Fatalf("missing a part: text %d bytes, html %d bytes", len(text), len(html))
	}
	return
}

func (f *fakeSMTP) subjects(t *testing.T) []string {
	t.Helper()
	f.mu.Lock()
	raw := append([]string(nil), f.mail...)
	f.mu.Unlock()
	var out []string
	for _, m := range raw {
		s, _, _ := emailParts(t, m)
		out = append(out, s)
	}
	return out
}

func countPrefix(list []string, prefix string) int {
	n := 0
	for _, s := range list {
		if strings.HasPrefix(s, prefix) {
			n++
		}
	}
	return n
}

// T30: the owner's daily email goes once a day at the time they choose, and
// the weekly digest once a week, on a fake clock.
func TestDailyEmailAndWeeklyDigest(t *testing.T) {
	smtp := newFakeSMTP(t)
	host, port, _ := net.SplitHostPort(smtp.addr)
	lagos, _ := time.LoadLocation("Africa/Lagos")
	n := time.Now().In(lagos)
	day0 := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, lagos) // the hotel signs up today
	clock := &testClock{t: day0.Add(6 * time.Hour)}
	at := func(days int, hhmm string) {
		t.Helper()
		d, _ := time.ParseInLocation("15:04", hhmm, lagos)
		clock.set(day0.AddDate(0, 0, days).Add(time.Duration(d.Hour())*time.Hour + time.Duration(d.Minute())*time.Minute))
	}

	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	s, err := cloud.New(cloud.Config{OTP: fakeCodes(t), DataDir: t.TempDir(), PublicURL: ts.URL, Secret: strings.Repeat("s", 40),
		Lease: lease, PollWait: pollWait, RPCTimeout: 3 * time.Second,
		Mail: &cloud.Mailer{Host: host, Port: port, User: "u", Pass: "p", From: "reports@hms.test"},
		Now:  clock.now, ReportEvery: time.Hour, BillingEvery: time.Hour, AlertEvery: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = s
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	t.Cleanup(func() { cancel(); ts.Close(); s.Close() })
	run := func() {
		t.Helper()
		if err := s.RunEmailReports(ctx); err != nil {
			t.Fatal(err)
		}
	}

	// City Lodge has no PC. One room, Ada in it for two nights at ₦25,000
	// with ₦10,000 paid, and the lager running low.
	signup(t, ts.URL, "citylodge", "cloud")
	staff := &client{t: t, base: ts.URL + "/h/citylodge/staff"}
	staff.token = staff.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "owner-password"})["token"].(string)
	today := staff.must("GET", "/api/v1/me", nil)["today"].(string)
	rt := staff.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 25_000_00})
	room := staff.must("POST", "/api/v1/rooms", map[string]any{"number": "7", "room_type_id": rt["id"], "active": true})
	staff.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": today, "check_out": addDate(t, today, 2),
		"guest": map[string]any{"name": "Ada <b>Obi</b>", "phone": "+2348000000001"}, "check_in_now": true,
		"deposit_kobo": 10_000_00, "deposit_method": "cash"})
	staff.must("POST", "/api/v1/stock", map[string]any{"name": "Star lager", "unit": "bottle", "reorder_level": 6, "active": true})
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "citylodge@example.com", "password": "owner-password"})["token"].(string)

	// Signed up today: nothing today, even after the send time.
	at(0, "07:00")
	run()
	at(0, "23:00")
	run()
	if got := smtp.subjects(t); len(got) != 0 {
		t.Fatalf("emails on the day of signing up: %v", got)
	}
	// Tomorrow: nothing at 06:59. At 07:00 the mail server is down, so it
	// goes on the next try; then still one later that day.
	at(1, "06:59")
	run()
	if got := smtp.subjects(t); len(got) != 0 {
		t.Fatalf("sent before 07:00: %v", got)
	}
	smtp.mu.Lock()
	smtp.down = true
	smtp.mu.Unlock()
	at(1, "07:00")
	run()
	smtp.mu.Lock()
	smtp.down = false
	smtp.mu.Unlock()
	at(1, "07:01")
	run()
	run()
	at(1, "15:30")
	run()
	got := smtp.subjects(t)
	if len(got) != 1 || countPrefix(got, "Hotel citylodge: daily report for") != 1 {
		t.Fatalf("day 1: %v", got)
	}
	smtp.mu.Lock()
	subject, text, html := emailParts(t, smtp.mail[0])
	smtp.mu.Unlock()
	t.Logf("%s\n%s", subject, text)
	for _, want := range []string{
		"Occupancy: 100% (1 of 1 rooms)", "Room revenue: ₦25,000", "Money received: ₦10,000",
		"MONEY STILL OWED", "1 guest(s) owe ₦40,000 in total.", "Ada <b>Obi</b> | 7 | In house | ₦40,000",
		"LOW STOCK", "Star lager | 6 bottle | 0 bottle", ts.URL + "/owner/",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("plain text has no %q", want)
		}
	}
	for _, want := range []string{"Ada &lt;b&gt;Obi&lt;/b&gt;", "₦40,000", "Star lager", `href="` + ts.URL + `/owner/"`} {
		if !strings.Contains(html, want) {
			t.Errorf("HTML has no %q", want)
		}
	}
	for _, bad := range []string{"<script", "<img", "<b>Obi", "http://fonts", "https://"} {
		if strings.Contains(html, bad) {
			t.Errorf("HTML has %q", bad)
		}
	}

	// The owner moves it to 18:00: day 2 sends at 18:00, not 07:00.
	owner.must("POST", "/owner/api/reports", map[string]any{"daily_on": true, "weekly_on": true, "send_at": "18:00"})
	if st, _ := owner.call("POST", "/owner/api/reports", map[string]any{"daily_on": true, "send_at": "6pm"}); st != http.StatusBadRequest {
		t.Fatalf("a bad send time was accepted: %d", st)
	}
	at(2, "07:00")
	run()
	if got := smtp.subjects(t); len(got) != 1 {
		t.Fatalf("sent at 07:00 after moving it to 18:00: %v", got)
	}
	at(2, "18:00")
	run()
	run()
	if got := smtp.subjects(t); countPrefix(got, "Hotel citylodge: daily report") != 2 {
		t.Fatalf("day 2: %v", got)
	}
	// Switched off: nothing on day 3.
	owner.must("POST", "/owner/api/reports", map[string]any{"daily_on": false, "weekly_on": true, "send_at": "18:00"})
	at(3, "19:00")
	run()
	if got := smtp.subjects(t); countPrefix(got, "Hotel citylodge: daily report") != 2 {
		t.Fatalf("sent while switched off: %v", got)
	}
	owner.must("POST", "/owner/api/reports", map[string]any{"daily_on": true, "weekly_on": true, "send_at": "07:00"})
	if r := owner.must("GET", "/owner/api/reports", nil)["prefs"].(map[string]any); r["send_at"] != "07:00" || r["daily_on"] != true {
		t.Fatalf("settings: %v", r)
	}

	// The weekly digest: the first Monday whose week before starts on or
	// after the signup day. One digest that Monday however often the loop
	// runs, none on Tuesday, and the next one the Monday after.
	monday := 1
	for day0.AddDate(0, 0, monday).Weekday() != time.Monday || monday < 7 {
		monday++
	}
	before := len(smtp.subjects(t))
	at(monday-1, "07:00") // Sunday: a daily, no digest yet
	run()
	if got := smtp.subjects(t); countPrefix(got, "Hotel citylodge: weekly digest") != 0 {
		t.Fatalf("a digest before Monday: %v", got)
	}
	at(monday, "07:00")
	run()
	run()
	at(monday, "20:00")
	run()
	at(monday+1, "07:00")
	run()
	got = smtp.subjects(t)
	if countPrefix(got, "Hotel citylodge: weekly digest") != 1 || len(got) != before+4 { // Sun, Mon, Tue dailies + 1 digest
		t.Fatalf("week 1: %v", got[before:])
	}
	smtp.mu.Lock()
	var digest string
	for _, m := range smtp.mail {
		if s, text, _ := emailParts(t, m); strings.HasPrefix(s, "Hotel citylodge: weekly digest") {
			digest = text
		}
	}
	smtp.mu.Unlock()
	t.Logf("digest:\n%s", digest)
	for _, want := range []string{"compared with the week before", "Occupancy:", "Room revenue:", "DAY BY DAY", "Cancelled: 0 (same)"} {
		if !strings.Contains(digest, want) {
			t.Errorf("digest has no %q", want)
		}
	}
	at(monday+7, "07:00")
	run()
	if got := smtp.subjects(t); countPrefix(got, "Hotel citylodge: weekly digest") != 2 {
		t.Fatalf("week 2: %v", got)
	}

	// "Send me today's report now" sends one without using up today's.
	owner.must("POST", "/owner/api/reports/test", nil)
	if got := smtp.subjects(t); countPrefix(got, "Hotel citylodge: daily report") != len(got)-2 {
		t.Fatalf("test send: %v", got)
	}
}
