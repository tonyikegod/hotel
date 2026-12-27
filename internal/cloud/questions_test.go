package cloud

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestQuestionsStayShort(t *testing.T) {
	seen, n, top := map[string]bool{}, 0, 0
	for _, g := range questions(BillingSettings{TrialDays: 30, GraceDays: 3}, signupChecks{SMS: true}) {
		if len(g.List) != 10 {
			t.Errorf("%s has %d questions, not 10", g.Name, len(g.List))
		}
		for _, q := range g.List {
			if n++; q.Top {
				top++
			}
			if seen[q.Q] || !strings.HasSuffix(q.Q, "?") || q.A == "" || utf8.RuneCountInString(q.Q) > 50 || utf8.RuneCountInString(q.A) > 200 {
				t.Errorf("repeated, empty or too long: %s (%d)", q.Q, utf8.RuneCountInString(q.A))
			}
			seen[q.Q] = true
		}
	}
	if n != 120 || top != 5 || len(questions(BillingSettings{}, signupChecks{})) != 12 {
		t.Errorf("%d questions, %d on the main page", n, top)
	}
}

func TestPriceInWords(t *testing.T) {
	s := landingServer(t, 1)
	set := func(room, min int64) {
		t.Helper()
		if _, err := s.control.db.Exec(`UPDATE billing_settings SET price_per_room_kobo=?, minimum_kobo=?, trial_days=30, grace_days=3`, room, min); err != nil {
			t.Fatal(err)
		}
	}
	set(0, 0)
	b, all := get(s, "/for-hotels").Body.String(), get(s, "/questions").Body.String()
	for _, p := range []string{b, all} {
		if strings.Contains(p, "₦0") || !strings.Contains(p, "Your first 30 days are free. There is no charge right now") {
			t.Error("no price set must not read as \u20a60")
		}
	}
	if !strings.Contains(b, "Your first 30 days are free</h2>") || strings.Count(b, "<summary>") > 7 || !strings.Contains(b, "See all 120 questions") {
		t.Error("the main page should stay short")
	}
	if strings.Count(all, "data-faq-item") != 120 || !strings.Contains(all, `href="#offline"`) || !strings.Contains(all, `id="offline"`) {
		t.Error("the questions page lacks questions or topics")
	}
	set(50000, 1500000) // ₦500 a room, at least ₦15,000
	if b := get(s, "/for-hotels").Body.String(); !strings.Contains(b, "₦500<small> a room, each month") || !strings.Contains(b, "at least ₦15,000 a month") || !strings.Contains(b, "20 rooms pays ₦15,000 a month") {
		t.Error("the price, the minimum or the example is wrong")
	}
	set(100000, 0)
	if b := get(s, "/for-hotels").Body.String(); !strings.Contains(b, "20 rooms pays ₦20,000 a month") || strings.Contains(b, "at least") {
		t.Error("the example for 20 rooms is wrong")
	}
}

// The offer on the pages is the one new hotels really get (T83).
func TestFirstYearIsFree(t *testing.T) {
	s := landingServer(t, 1)
	for _, p := range []string{"/", "/for-hotels", "/questions"} {
		if b := get(s, p).Body.String(); !strings.Contains(b, "Your first year is free") || strings.Contains(b, "30 days") {
			t.Errorf("%s doesn't make the offer", p)
		}
	}
	b, err := s.control.BillingSettings(t.Context())
	if err != nil || b.TrialDays != 365 {
		t.Fatalf("trial is %d days: %v", b.TrialDays, err)
	}
	now := time.Now().UTC()
	res, err := s.control.db.Exec(`INSERT INTO tenants(slug,name,mode,created_at) VALUES('newinn','New Inn','cloud',?)`, now.Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	if err := s.control.EnsureSubscriptions(t.Context(), b.TrialDays); err != nil {
		t.Fatal(err)
	}
	if sub, err := s.control.Subscription(t.Context(), id); err != nil || !sub.Trial || sub.DueDate != addDays(lagosDate(now), 365) {
		t.Errorf("a new hotel's free time ends on %s: %v", sub.DueDate, err)
	}
	for days, want := range map[int]string{0: "", 1: "Your first day is free", 60: "Your first 60 days are free"} {
		if freeWords(days) != want {
			t.Errorf("%d days: %q", days, freeWords(days))
		}
	}
	if w := priceWords(BillingSettings{PricePerRoomKobo: 50000}); w != "It is ₦500 for each active room a month." {
		t.Errorf("no free time: %q", w)
	}
}

func TestPublicSupportPages(t *testing.T) {
	s := landingServer(t, 1)
	for _, c := range []struct {
		path, section string
	}{
		{"/privacy", "rights"},
		{"/terms", "photos"},
		{"/questions", "guests"},
	} {
		resp := get(s, c.path)
		body := resp.Body.String()
		if resp.Code != 200 || !strings.Contains(body, "support.css") || !strings.Contains(body, `href="#`+c.section+`"`) || !strings.Contains(body, `id="`+c.section+`"`) {
			t.Errorf("%s lacks its support layout or section", c.path)
		}
	}
	body := get(s, "/questions").Body.String()
	if strings.Count(body, "data-faq-item") != 120 || strings.Count(body, `"@type":"Question"`) != 120 || !strings.Contains(body, "faq.js") {
		t.Error("FAQ must render all 120 questions and matching structured data")
	}
}
