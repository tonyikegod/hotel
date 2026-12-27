package cloud

import (
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestScanPost(t *testing.T) {
	for _, c := range []struct {
		text, want, why string
	}{
		{"Two years as a receptionist. I can start at once.", "ok", ""},
		{"Clean rooms, change sheets. Pay is ₦50,000 a month and we pay for uniforms.", "ok", ""},
		{"We will pay for training. Feeding is free.", "ok", ""},
		{"We never ask for a registration fee. Beware of anyone who asks you to pay a fee.", "ok", ""},
		{"No application fee. Come to the hotel on Monday.", "ok", ""},
		{"I have 15 years experience in hotel kitchens.", "ok", ""},
		{"Handle cash, bank deposits and guest bills.", "ok", ""},
		{"Pay a registration fee of 5000 before the interview.", "hold", "Asks for a fee"},
		{"To apply, pay for the form.", "hold", "Asks people to pay"},
		{"Send your BVN and ATM card number.", "hold", "bank secrets"},
		{"Hookup available for guests", "hold", "Sexual"},
		{"Join our WhatsApp group https://chat.example", "check", "link"},
		{"Earn 20,000 daily from home, work from home", "check", "quick-money"},
		{"Waitress wanted in Dubai, visa ready", "check", "abroad"},
		{"We need beautiful girls for the bar", "check", "looks"},
		{"Girls of 16 years old and above", "check", "under 18"},
	} {
		got, why := scanPost("Job", c.text, 0, false)
		if got != c.want || !strings.Contains(strings.Join(why, "; "), c.why) {
			t.Errorf("%q: %s %v, want %s %s", c.text, got, why, c.want, c.why)
		}
	}
	if got, _ := scanPost("Cook", "", 5_000_000_00, false); got != "check" {
		t.Error("₦5m a month for a cook")
	}
	if got, _ := scanPost("Manager", "", 5_000_000_00, true); got != "ok" {
		t.Error("a manager may earn that")
	}
}

// boostPay is Paystack for these tests: it opens checkouts and says what was
// paid.
type boostPay struct {
	mu   sync.Mutex
	refs []string
	back map[string]string // reference → callback
	paid map[string]int64
}

func newBoostPay(t *testing.T, s *Server) *boostPay {
	f := &boostPay{back: map[string]string{}, paid: map[string]int64{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.URL.Path == "/transaction/initialize" {
			var in struct {
				Reference, Amount, Email string
				Callback                 string `json:"callback_url"`
			}
			json.NewDecoder(r.Body).Decode(&in)
			if in.Email == "" || in.Amount != "100000" {
				t.Errorf("checkout for %q, %s", in.Email, in.Amount)
			}
			f.refs = append(f.refs, in.Reference)
			f.back[in.Reference] = in.Callback
			io.WriteString(w, `{"status":true,"data":{"authorization_url":"https://checkout.paystack.com/abc"}}`)
			return
		}
		ref := r.URL.Path[strings.LastIndexByte(r.URL.Path, '/')+1:]
		if n, ok := f.paid[ref]; ok {
			fmt.Fprintf(w, `{"status":true,"data":{"status":"success","amount":%d,"reference":%q,"currency":"NGN"}}`, n, ref) // as Paystack's verify answers
			return
		}
		io.WriteString(w, `{"status":true,"data":{"status":"abandoned","amount":100000}}`)
	}))
	t.Cleanup(srv.Close)
	s.cfg.Paystack = &Paystack{Secret: "sk_test", BaseURL: srv.URL}
	return f
}

func (f *boostPay) last() string { f.mu.Lock(); defer f.mu.Unlock(); return f.refs[len(f.refs)-1] }

func hook(s *Server, ref string, amount int64) int {
	b := []byte(fmt.Sprintf(`{"event":"charge.success","data":{"reference":%q,"amount":%d,"status":"success"}}`, ref, amount))
	m := hmac.New(sha512.New, []byte("sk_test"))
	m.Write(b)
	return send(s, "POST", "/paystack/webhook", b, "X-Paystack-Signature", hex.EncodeToString(m.Sum(nil))).Code
}

// seekerUp posts somebody's wish and gives the page they end on.
func seekerUp(t *testing.T, s *Server, sms *sentSMS, name, phone, details string) string {
	t.Helper()
	_, body := form(s, "/jobs/post", url.Values{"name": {name}, "phone": {phone}, "role": {"cook"}, "state": {"Rivers"}, "town": {"Port Harcourt"}, "details": {details}, "agree": {"1"}})
	m := regexp.MustCompile(`name="token" value="([^"]+)"`).FindStringSubmatch(body)
	if m == nil {
		t.Fatal("no code page: ", body)
	}
	code, body := form(s, "/jobs/code", url.Values{"token": {m[1]}, "code": {sixDigits.FindString(sms.last())}})
	if code != 200 {
		t.Fatal(code, body)
	}
	return body
}

func setJobs(t *testing.T, s *Server, set string) {
	t.Helper()
	if _, err := s.control.db.Exec(`UPDATE job_settings SET ` + set); err != nil {
		t.Fatal(err)
	}
}

func TestPromotedPosts(t *testing.T) {
	s, sms := guideServer(t)
	s.formLimit, s.limiter = newRateLimiter(1000, time.Minute), newRateLimiter(1000, time.Minute)
	pay := newBoostPay(t, s)
	if b := seekerUp(t, s, sms, "Old Free", "08030000001", ""); strings.Contains(b, "/jobs/boost") {
		t.Error("off until the owner switches it on")
	}
	setJobs(t, s, `promote_on=1`)
	body := seekerUp(t, s, sms, "Paid Person", "08030000002", "")
	if !strings.Contains(body, "₦1,000") || !strings.Contains(body, "You don’t have to pay") {
		t.Fatal("the offer should say it is a choice")
	}
	seekerUp(t, s, sms, "New Free", "08030000003", "")
	token := regexp.MustCompile(`name="token" value="([^"]+)"`).FindStringSubmatch(body)[1]
	order := func() string {
		b := get(s, "/jobs/people").Body.String()
		var out []string
		for _, m := range regexp.MustCompile(`<h2>(\w+) \w\.</h2>`).FindAllStringSubmatch(b, -1) {
			out = append(out, m[1])
		}
		return strings.Join(out, " ")
	}
	before := order()
	if strings.HasPrefix(before, "Paid") {
		t.Fatal(before)
	}
	if code, b := form(s, "/jobs/boost", url.Values{"token": {token}, "amount": {"50000"}}); code != 400 || !strings.Contains(b, "price has changed") {
		t.Error("a price of their own:", code)
	}
	if code, _ := form(s, "/jobs/boost", url.Values{"token": {token[:len(token)-1] + "x"}, "amount": {"100000"}}); code != 400 {
		t.Error("a forged token:", code)
	}
	code, b := form(s, "/jobs/boost", url.Values{"token": {token}, "amount": {"100000"}})
	if code != 200 || !strings.Contains(b, "https://checkout.paystack.com/abc") {
		t.Fatal(code, b)
	}
	ref := pay.last()
	// Back without paying: nothing changes.
	if b := get(s, "/jobs/paid?reference="+ref).Body.String(); !strings.Contains(b, "Payment not finished") || order() != before {
		t.Error("not paid, but promoted")
	}
	// Someone else's notice, unsigned.
	if c := send(s, "POST", "/paystack/webhook", []byte(`{"event":"charge.success","data":{"reference":"`+ref+`","amount":100000,"status":"success"}}`)).Code; c != 401 || order() != before {
		t.Error("an unsigned notice", c)
	}
	if c := hook(s, ref, 100000); c != 200 || !strings.HasPrefix(order(), "Paid") {
		t.Fatal("paid, but not first:", c, order())
	}
	if b := get(s, "/jobs/people").Body.String(); strings.Count(b, ">Promoted<") != 1 {
		t.Error("it must be marked")
	}
	ends := func() (v string) {
		s.control.db.QueryRow(`SELECT boosted_until FROM job_seekers WHERE phone='+2348030000002'`).Scan(&v)
		return
	}
	first := ends()
	hook(s, ref, 100000) // Paystack may tell twice
	if ends() != first {
		t.Error("one payment counted twice")
	}
	if b := get(s, "/jobs/paid?reference="+ref).Body.String(); !strings.Contains(b, "at the top") {
		t.Error("the page after paying")
	}
	// Posting again keeps what was paid for.
	seekerUp(t, s, sms, "Paid Person", "08030000002", "New words")
	if ends() != first || !strings.HasPrefix(order(), "Paid") {
		t.Error("posting again lost the promotion")
	}
	// Paying again adds to it; here the page asks Paystack, without a notice.
	form(s, "/jobs/boost", url.Values{"token": {token}, "amount": {"100000"}})
	ref = pay.last()
	pay.mu.Lock()
	pay.paid[ref] = 100000
	pay.mu.Unlock()
	get(s, "/jobs/paid?reference="+ref)
	a, _ := time.Parse(time.RFC3339, first)
	if z, _ := time.Parse(time.RFC3339, ends()); z.Sub(a) != 7*24*time.Hour {
		t.Error("seven more days:", first, ends())
	}
	// Too little, or a post that is gone, waits for a person.
	form(s, "/jobs/boost", url.Values{"token": {token}, "amount": {"100000"}})
	hook(s, pay.last(), 100)
	form(s, "/jobs/boost", url.Values{"token": {token}, "amount": {"100000"}})
	s.control.db.Exec(`UPDATE job_seekers SET removed_by='boss',removed_reason='Scam' WHERE phone='+2348030000002'`)
	hook(s, pay.last(), 100000)
	money := admin(t, s, "boss@x.example", "super")
	_, out := call(s, money, "GET", "/list/job_boosts", nil)
	review := 0
	for _, x := range out["rows"].([]any) {
		if x.(map[string]any)["status"] == "review" {
			review++
		}
	}
	if review != 2 {
		t.Error(review, "wait for a person, want 2")
	}
	id := int(out["rows"].([]any)[0].(map[string]any)["id"].(float64))
	if c, _ := call(s, money, "POST", fmt.Sprintf("/jobs/boosts/%d/refunded", id), map[string]any{}); c != 200 {
		t.Error("paid back:", c)
	}
	if c, _ := call(s, money, "POST", fmt.Sprintf("/jobs/boosts/%d/refunded", id), map[string]any{}); c == 200 {
		t.Error("paid back twice")
	}

	// A hotel's advert, from its dashboard.
	owner := ownerSignIn(t, s, "Garden City Hotel", "gardencity")
	other := ownerSignIn(t, s, "Other Inn", "otherinn")
	s.control.db.Exec(`UPDATE tenants SET phone='+2348030000009'`)
	job := map[string]any{"title": "Cook", "role": "cook", "kind": "full_time", "state": "Rivers", "town": "Port Harcourt"}
	ownerCall(s, owner, "POST", "/jobs", job)
	job["title"] = "Waiter"
	ownerCall(s, owner, "POST", "/jobs", job)
	if c, _ := ownerCall(s, other, "POST", "/jobs/1/promote", map[string]any{"amount_kobo": 100000}); c != 404 {
		t.Error("another hotel's advert:", c)
	}
	if c, o := ownerCall(s, owner, "POST", "/jobs/1/promote", map[string]any{"amount_kobo": 100000}); c != 200 || o["url"] != "https://checkout.paystack.com/abc" {
		t.Fatal(c, o)
	}
	hook(s, pay.last(), 100000)
	if b := get(s, "/jobs").Body.String(); strings.Index(b, ">Cook</a>") > strings.Index(b, ">Waiter</a>") || strings.Count(b, ">Promoted<") != 1 {
		t.Error("the paid advert should be first, and marked")
	}
	last := time.Now().In(lagos()).AddDate(0, 0, 2).Format("2006-01-02")
	s.control.db.Exec(`UPDATE job_ads SET closes_on=? WHERE id=2`, last)
	if c, o := ownerCall(s, owner, "POST", "/jobs/2/promote", map[string]any{"amount_kobo": 100000}); c == 200 || !strings.Contains(fmt.Sprint(o), "later last day") {
		t.Error("paying for days after it ends:", c, o)
	}
}

func TestReportsHideAndAlert(t *testing.T) {
	s, sms := guideServer(t)
	s.formLimit, s.limiter = newRateLimiter(1000, time.Minute), newRateLimiter(1000, time.Minute)
	stub := newSMTPStub(t, nil)
	s.cfg.Mail = stub.mailer()
	setJobs(t, s, `alert_email='boss@ghms.test'`)
	mails := func(want string) bool {
		for range 60 {
			stub.mu.Lock()
			all := strings.Join(stub.msgs, "\n")
			stub.mu.Unlock()
			if strings.Contains(all, want) {
				return true
			}
			time.Sleep(50 * time.Millisecond)
		}
		return false
	}
	seekerUp(t, s, sms, "Chidi Okafor", "08034445555", "Five years in kitchens")
	shows := func() bool { return strings.Contains(get(s, "/jobs/people").Body.String(), "Chidi O.") }
	report := func(why, from string) int {
		return send(s, "POST", "/jobs/report", []byte(url.Values{"kind": {"person"}, "id": {"1"}, "why": {why}, "note": {"He asked me for 5000"}}.Encode()), "Content-Type", "application/x-www-form-urlencoded", "Origin", "https://ghms.ng", "X-Forwarded-For", from).Code
	}
	if report("nonsense", "1.1.1.1") != 400 {
		t.Error("a reason that doesn't exist")
	}
	// The same person many times counts once.
	for range 5 {
		if c := report("money", "1.1.1.1"); c != 200 {
			t.Fatal(c)
		}
	}
	if !shows() {
		t.Fatal("one person can't hide a post")
	}
	if !mails("A job post was reported") {
		t.Error("nobody was told")
	}
	ctx := context.Background()
	s.reportJob(ctx, "person", 1, "filled", "", "b") // not serious
	s.reportJob(ctx, "person", 1, "filled", "", "c")
	s.reportJob(ctx, "person", 1, "fake", "", "d")
	if !shows() {
		t.Fatal("two serious reports")
	}
	owner := ownerSignIn(t, s, "Garden City Hotel", "gardencity")
	if c, _ := ownerCall(s, owner, "POST", "/jobs/people/1/report", map[string]any{"why": "abuse", "note": "Rude on the phone"}); c != 200 {
		t.Fatal("a hotel's report", c)
	}
	if shows() {
		t.Fatal("three serious reports hide it")
	}
	if !mails("hidden after 3 reports") {
		t.Error("nobody was told it is hidden")
	}
	// Posting again doesn't get round it.
	if b := seekerUp(t, s, sms, "Chidi Okafor", "08034445555", "Other words"); !strings.Contains(b, "A person checks your post first") || shows() {
		t.Error("posting again brought it back")
	}
	sup := admin(t, s, "sup@x.example", "support")
	_, q := call(s, sup, "GET", "/jobs/queue", nil)
	x := q["rows"].([]any)[0].(map[string]any)
	if q["total"] != float64(1) || x["hold"] != "reports" || x["reports"] != float64(5) || len(x["said"].([]any)) != 5 || s.jobsToLookAt(ctx) != 1 {
		t.Fatal(q)
	}
	if c, _ := call(s, sup, "POST", "/jobs/fine", map[string]any{"kind": "person", "id": 1}); c != 200 || !shows() || s.jobsToLookAt(ctx) != 0 {
		t.Error("a person said it is fine")
	}
	// Old reports don't count again after that.
	s.reportJob(ctx, "person", 1, "fake", "", "e")
	if !shows() {
		t.Error("hidden by one new report")
	}
	// Another post never gets a gone one's reports, even with its number.
	s.control.db.Exec(`DELETE FROM job_seekers`)
	seekerUp(t, s, sms, "Ada Obi", "08031112222", "")
	var n int
	s.control.db.QueryRow(`SELECT count(*) FROM job_reports`).Scan(&n)
	if n != 0 {
		t.Error(n, "reports of a post that is gone")
	}
}

func TestHeldForItsWords(t *testing.T) {
	s, sms := guideServer(t)
	s.formLimit, s.limiter = newRateLimiter(1000, time.Minute), newRateLimiter(1000, time.Minute)
	owner := ownerSignIn(t, s, "Garden City Hotel", "gardencity")
	job := map[string]any{"title": "Cleaner", "role": "cleaner", "kind": "full_time", "state": "Rivers", "town": "Port Harcourt", "details": "Pay a registration fee of 5000 first."}
	_, out := ownerCall(s, owner, "POST", "/jobs", job)
	if strings.Contains(get(s, "/jobs").Body.String(), ">Cleaner</a>") || strings.Contains(get(s, "/sitemap-pages.xml").Body.String(), "cleaner") {
		t.Fatal("it shows")
	}
	if u := out["url"].(string); get(s, strings.TrimPrefix(u, "https://ghms.ng")).Code != 404 {
		t.Error("its own page opens")
	}
	_, out = ownerCall(s, owner, "GET", "/jobs", nil)
	if out["jobs"].([]any)[0].(map[string]any)["state"] != "checking" {
		t.Error("the hotel isn't told")
	}
	sup := admin(t, s, "sup@x.example", "support")
	call(s, sup, "POST", "/jobs/fine", map[string]any{"kind": "ad", "id": 1})
	if !strings.Contains(get(s, "/jobs").Body.String(), ">Cleaner</a>") {
		t.Error("a person said it is fine")
	}
	job["id"], job["town"] = 1, "Obio" // the same words: not held again
	ownerCall(s, owner, "POST", "/jobs", job)
	if !strings.Contains(get(s, "/jobs").Body.String(), ">Cleaner</a>") {
		t.Error("held again for words that were cleared")
	}
	job["details"] = "Send your BVN."
	ownerCall(s, owner, "POST", "/jobs", job)
	if strings.Contains(get(s, "/jobs").Body.String(), ">Cleaner</a>") {
		t.Error("new words are looked at again")
	}
	job["details"] = "Clean the rooms."
	ownerCall(s, owner, "POST", "/jobs", job)
	if !strings.Contains(get(s, "/jobs").Body.String(), ">Cleaner</a>") {
		t.Error("good words show at once")
	}
	if b := seekerUp(t, s, sms, "Bad Person", "08030000001", "Hookup ready"); !strings.Contains(b, "A person checks your post first") || strings.Contains(get(s, "/jobs/people").Body.String(), "Bad P.") {
		t.Error("a held person shows")
	}
	seekerUp(t, s, sms, "Ada Obi", "08030000002", "")
	_, in := call(s, sup, "GET", "/jobs/insights", nil)
	roles := fmt.Sprint(in["roles"])
	if !strings.Contains(roles, "Cook / chef") || !strings.Contains(roles, "Cleaner") {
		t.Error(roles)
	}
}

func TestJobSwitches(t *testing.T) {
	s, sms := guideServer(t)
	s.formLimit, s.limiter = newRateLimiter(1000, time.Minute), newRateLimiter(1000, time.Minute)
	s.cfg.Mail = newSMTPStub(t, nil).mailer()
	boss, sup := admin(t, s, "boss@x.example", "super"), admin(t, s, "sup@x.example", "support")
	owner := ownerSignIn(t, s, "Garden City Hotel", "gardencity")
	seekerUp(t, s, sms, "Ada Obi", "08030000002", "")
	set := func(change map[string]any) {
		t.Helper()
		in := map[string]any{"show": true, "people": true, "ads": true, "sms": true, "email": true, "price_kobo": 100000, "days": 7, "hide_after": 3}
		for k, v := range change {
			in[k] = v
		}
		if c, o := call(s, boss, "POST", "/jobs/settings", in); c != 200 {
			t.Fatal(c, o)
		}
	}
	if c, _ := call(s, sup, "POST", "/jobs/settings", map[string]any{}); c != 403 {
		t.Error("support changed the settings:", c)
	}
	for _, bad := range []map[string]any{{"price_kobo": 0}, {"price_kobo": 100050}, {"days": 0}, {"hide_after": -1}, {"alert_email": "x"}} {
		in := map[string]any{"price_kobo": 100000, "days": 7, "hide_after": 3}
		for k, v := range bad {
			in[k] = v
		}
		if c, _ := call(s, boss, "POST", "/jobs/settings", in); c == 200 {
			t.Error("accepted", bad)
		}
	}
	page := func() string { return get(s, "/jobs/post").Body.String() }
	set(map[string]any{"sms": false})
	if !strings.Contains(page(), "Email me a code") {
		t.Error("SMS off: email")
	}
	set(map[string]any{"sms": false, "email": false})
	if !strings.Contains(page(), "Codes can’t be sent") {
		t.Error("both off")
	}
	// Switched off between the form and the code.
	set(nil)
	_, body := form(s, "/jobs/post", url.Values{"name": {"Late One"}, "phone": {"08030000003"}, "role": {"cook"}, "state": {"Rivers"}, "town": {"PH"}, "agree": {"1"}})
	token := regexp.MustCompile(`name="token" value="([^"]+)"`).FindStringSubmatch(body)[1]
	set(map[string]any{"people": false})
	if c, _ := form(s, "/jobs/code", url.Values{"token": {token}, "code": {sixDigits.FindString(sms.last())}}); c != 403 {
		t.Error("posted after posting was switched off:", c)
	}
	if !strings.Contains(page(), "Posting is paused") || !strings.Contains(get(s, "/jobs/people").Body.String(), "Ada O.") {
		t.Error("no new posts, and the old ones stay")
	}
	set(map[string]any{"ads": false})
	if c, _ := ownerCall(s, owner, "POST", "/jobs", map[string]any{"title": "Cook", "role": "cook", "kind": "full_time", "state": "Rivers", "town": "PH"}); c == 200 {
		t.Error("a hotel posted")
	}
	set(map[string]any{"show": false})
	for _, p := range []string{"/jobs", "/jobs/people", "/jobs/post"} {
		if c := get(s, p).Code; c != 503 {
			t.Error(p, c)
		}
	}
	if strings.Contains(get(s, "/").Body.String(), `id="jobs-title"`) {
		t.Error("the home page still shows jobs")
	}
	if c, b := form(s, "/jobs/remove", url.Values{"phone": {"08030000002"}}); c != 200 || !strings.Contains(b, "Type the code") {
		t.Error("people must always be able to take their post down:", c)
	}
}

// Posts from before the check get their look later, and stay up meanwhile.
func TestOldPostsAreLookedAt(t *testing.T) {
	s, _ := guideServer(t)
	s.control.db.Exec(`INSERT INTO job_seekers(name,phone,role,state,town,details,expires_on,created_at,updated_at) VALUES('Old One','+2348099990000','cook','Lagos','Ikeja','Pay a registration fee','2099-01-01','2026-12-01T00:00:00Z','2026-12-01T00:00:00Z')`)
	s.sweepJobs(context.Background())
	if s.jobsToLookAt(context.Background()) != 1 || !strings.Contains(get(s, "/jobs/people").Body.String(), "Old O.") {
		t.Error("it should show, and wait in the queue")
	}
}
