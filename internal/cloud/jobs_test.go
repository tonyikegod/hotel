package cloud

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// form posts a form the way a browser on ghms.ng does.
func form(s *Server, path string, v url.Values) (int, string) {
	w := send(s, "POST", path, []byte(v.Encode()), "Content-Type", "application/x-www-form-urlencoded", "Origin", "https://ghms.ng")
	return w.Code, w.Body.String()
}

func ownerCall(s *Server, token, method, path string, v any) (int, map[string]any) {
	b, _ := json.Marshal(v)
	w := send(s, method, "/owner/api"+path, b, "Authorization", "Bearer "+token, "Content-Type", "application/json")
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func ownerSignIn(t *testing.T, s *Server, name, slug string) string {
	t.Helper()
	if _, err := s.control.CreateTenant(context.Background(), SignupInput{Name: name, Slug: slug, Email: slug + "@example.com", Password: "a-long-password", Mode: "cloud"}); err != nil {
		t.Fatal(err)
	}
	s.control.db.Exec(`UPDATE tenants SET phone='+2348031112222',state='Lagos',city='Ikeja' WHERE slug=?`, slug)
	b, _ := json.Marshal(map[string]string{"email": slug + "@example.com", "password": "a-long-password"})
	w := send(s, "POST", "/owner/api/login", b, "Content-Type", "application/json")
	var out struct{ Token string }
	json.Unmarshal(w.Body.Bytes(), &out)
	if out.Token == "" {
		t.Fatalf("owner login: %d %s", w.Code, w.Body.String())
	}
	return out.Token
}

// TestHotelJobs: a registered hotel posts a job; it shows on ghms.ng/jobs
// and the home page with what search engines need; someone applies once;
// the hotel sees the application; closing the job takes it down (T137).
func TestHotelJobs(t *testing.T) {
	s, _ := guideServer(t)
	owner := ownerSignIn(t, s, "Palm Court Hotel", "palmcourt")

	code, out := ownerCall(s, owner, "GET", "/jobs", nil)
	if code != 200 || out["defaults"].(map[string]any)["state"] != "Lagos" || out["defaults"].(map[string]any)["phone"] != "08031112222" {
		t.Fatalf("jobs tab: %d %v", code, out)
	}
	// What the hotel types is checked.
	for _, bad := range []map[string]any{
		{"title": "Receptionist", "role": "nope", "kind": "full_time", "state": "Lagos", "town": "Ikeja"},
		{"title": "Receptionist", "role": "front_desk", "kind": "full_time", "state": "Atlantis", "town": "Ikeja"},
		{"title": "Receptionist", "role": "front_desk", "kind": "full_time", "state": "Lagos", "town": "Ikeja", "pay_min_kobo": 9000000, "pay_max_kobo": 100},
		{"title": "Receptionist", "role": "front_desk", "kind": "full_time", "state": "Lagos", "town": "Ikeja", "closes_on": "2020-01-01"},
	} {
		if code, _ := ownerCall(s, owner, "POST", "/jobs", bad); code != 400 {
			t.Errorf("%v was taken: %d", bad, code)
		}
	}
	code, out = ownerCall(s, owner, "POST", "/jobs", map[string]any{"title": "Night receptionist", "role": "front_desk", "kind": "full_time", "state": "Lagos", "town": "Ikeja",
		"area": "Allen", "pay_min_kobo": 6000000, "pay_max_kobo": 8000000, "details": "Nights, 7pm to 7am.\nSome computer skills."})
	if code != 200 {
		t.Fatalf("post a job: %d %v", code, out)
	}
	link := strings.TrimPrefix(out["url"].(string), "https://ghms.ng")
	if !strings.HasPrefix(link, "/jobs/1/night-receptionist-ikeja") {
		t.Fatalf("link %s", link)
	}

	list := get(s, "/jobs").Body.String()
	for _, want := range []string{"Night receptionist", "Palm Court Hotel", "Allen, Ikeja, Lagos", "Full-time", "₦60,000 to ₦80,000 a month", `href="tel:&#43;2348031112222"`} {
		if !strings.Contains(list, want) {
			t.Errorf("the jobs page should show %q", want)
		}
	}
	if !strings.Contains(get(s, "/jobs?state=Lagos&role=front_desk").Body.String(), "Night receptionist") || strings.Contains(get(s, "/jobs?state=Kano").Body.String(), "Night receptionist") {
		t.Error("filters")
	}
	if home := get(s, "/").Body.String(); !strings.Contains(home, "1 open job") || !strings.Contains(home, `href="/jobs/post"`) {
		t.Error("the home page should have the jobs band with the count")
	}
	page := get(s, link).Body.String()
	for _, want := range []string{`"@type":"JobPosting"`, `"employmentType":"FULL_TIME"`, `"addressLocality":"Ikeja"`, `"currency":"NGN"`, "Never pay to get a job", `name="phone"`, `rel="canonical" href="https://ghms.ng` + link} {
		if !strings.Contains(page, want) {
			t.Errorf("the job page should have %q", want)
		}
	}
	if w := get(s, "/jobs/1/old-words"); w.Code != 301 || w.Header().Get("Location") != link {
		t.Errorf("an old address should move to the job: %d", w.Code)
	}
	if sm := get(s, "/sitemap-pages.xml").Body.String(); !strings.Contains(sm, "https://ghms.ng"+link) || !strings.Contains(sm, "https://ghms.ng/jobs</loc>") {
		t.Error("the site map should list jobs")
	}

	// Applying.
	apply := url.Values{"name": {"Ada Obi"}, "phone": {"0805 555 1234"}, "town": {"Yaba"}, "note": {"Two years at a guest house."}}
	if code, body := form(s, link, url.Values{"name": {"Ada"}, "phone": {"123"}}); code != 400 || !strings.Contains(body, "11 digits") {
		t.Errorf("a bad phone: %d", code)
	}
	if code, body := form(s, link, apply); code != 200 || !strings.Contains(body, "Application sent") {
		t.Fatalf("apply: %d", code)
	}
	if code, body := form(s, link, apply); code != 400 || !strings.Contains(body, "already applied") {
		t.Errorf("applying twice: %d", code)
	}
	if code, _ := form(s, link, url.Values{"name": {"Bot"}, "phone": {"08055551235"}, "website": {"x"}}); code != 200 {
		t.Error("a robot is told it worked")
	}
	if w := send(s, "POST", link, []byte(apply.Encode()), "Content-Type", "application/x-www-form-urlencoded", "Origin", "https://evil.example"); w.Code != 403 {
		t.Errorf("a form from another site: %d", w.Code)
	}
	code, out = ownerCall(s, owner, "GET", "/jobs/applications", nil)
	rows := out["rows"].([]any)
	if code != 200 || len(rows) != 1 || rows[0].(map[string]any)["phone"] != "+2348055551234" || rows[0].(map[string]any)["seen"] != "" {
		t.Fatalf("applications: %d %v", code, out)
	}
	if _, st := ownerCall(s, owner, "GET", "/status", nil); st["job_apps_new"] != float64(1) {
		t.Errorf("the menu should count the new application: %v", st["job_apps_new"])
	}
	id := int(rows[0].(map[string]any)["id"].(float64))
	ownerCall(s, owner, "POST", "/jobs/applications/"+strconv.Itoa(id)+"/seen", nil)
	if _, st := ownerCall(s, owner, "GET", "/status", nil); st["job_apps_new"] != float64(0) {
		t.Error("opened applications aren't new")
	}

	// Another hotel can't see or change it.
	other := ownerSignIn(t, s, "Other Inn", "otherinn")
	if _, out := ownerCall(s, other, "GET", "/jobs/applications", nil); len(out["rows"].([]any)) != 0 {
		t.Error("another hotel sees the applications")
	}
	if code, _ := ownerCall(s, other, "POST", "/jobs/1/close", nil); code != 404 {
		t.Errorf("another hotel closed the job: %d", code)
	}

	// Closing takes it down.
	ownerCall(s, owner, "POST", "/jobs/1/close", nil)
	if strings.Contains(get(s, "/jobs").Body.String(), "Night receptionist") || get(s, link).Code != 410 {
		t.Error("a closed job still shows")
	}
	// A suspended hotel's jobs don't show.
	ownerCall(s, owner, "POST", "/jobs", map[string]any{"id": 1, "title": "Night receptionist", "role": "front_desk", "kind": "full_time", "state": "Lagos", "town": "Ikeja"})
	s.control.db.Exec(`UPDATE tenants SET suspended=1 WHERE slug='palmcourt'`)
	if strings.Contains(get(s, "/jobs").Body.String(), "Night receptionist") {
		t.Error("a suspended hotel's job shows")
	}
}

// TestJobSeekers: someone posts the work they want after an SMS code; the
// public sees a short name and no phone; registered hotels see the phone;
// they can remove it; an admin can take it down for good (T137).
func TestJobSeekers(t *testing.T) {
	s, sms := guideServer(t)
	post := url.Values{"name": {"Chidi Okafor"}, "phone": {"0803 444 5555"}, "role": {"cook"}, "state": {"Rivers"}, "town": {"Port Harcourt"},
		"details": {"5 years in hotel kitchens. Call me on 0803 444 5555."}, "agree": {"1"}}
	if code, body := form(s, "/jobs/post", url.Values{"name": {"Chidi"}, "phone": {"08034445555"}, "role": {"cook"}, "state": {"Rivers"}, "town": {"PH"}}); code != 400 || !strings.Contains(body, "Tick the box") {
		t.Errorf("without agreeing: %d", code)
	}
	code, body := form(s, "/jobs/post", post)
	if code != 200 || !strings.Contains(body, "Type the code") || sms.to[len(sms.to)-1] != "2348034445555" {
		t.Fatalf("start: %d", code)
	}
	token := regexp.MustCompile(`name="token" value="([^"]+)"`).FindStringSubmatch(body)[1]
	if strings.Contains(get(s, "/jobs/people").Body.String(), "Chidi") {
		t.Fatal("nothing shows before the code")
	}
	if code, body := form(s, "/jobs/code", url.Values{"token": {token}, "code": {"000000"}}); code != 400 || !strings.Contains(body, "Check the message and try again") {
		t.Errorf("a wrong code: %d", code)
	}
	if code, _ := form(s, "/jobs/code", url.Values{"token": {strings.Split(token, ".")[0] + ".forged"}, "code": {"000000"}}); code != 303 {
		t.Errorf("a forged token: %d", code)
	}
	code6 := sixDigits.FindString(sms.last())
	if code, body := form(s, "/jobs/code", url.Values{"token": {token}, "code": {code6}}); code != 200 || !strings.Contains(body, "Your post is up") {
		t.Fatalf("the right code: %d %s", code, body)
	}
	if code, _ := form(s, "/jobs/code", url.Values{"token": {token}, "code": {code6}}); code != 400 {
		t.Error("a code works once")
	}
	public := get(s, "/jobs/people").Body.String()
	if !strings.Contains(public, "Chidi O.") || strings.Contains(public, "Okafor") || strings.Contains(public, "4445555") || strings.Contains(public, "444 5555") || !strings.Contains(public, "[number removed]") || !strings.Contains(public, `content="noindex"`) {
		t.Errorf("the public list must show a short name and no phone:\n%s", public)
	}
	owner := ownerSignIn(t, s, "Garden City Hotel", "gardencity")
	_, out := ownerCall(s, owner, "GET", "/jobs/people?state=Rivers&role=cook", nil)
	items := out["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["phone"] != "08034445555" || items[0].(map[string]any)["name"] != "Chidi Okafor" {
		t.Fatalf("a hotel should see the phone: %v", out)
	}
	if code := send(s, "GET", "/owner/api/jobs/people", nil).Code; code != 401 {
		t.Errorf("signed out: %d", code)
	}

	// Removing it.
	code, body = form(s, "/jobs/remove", url.Values{"phone": {"08034445555"}})
	token = regexp.MustCompile(`name="token" value="([^"]+)"`).FindStringSubmatch(body)[1]
	if code, body := form(s, "/jobs/code", url.Values{"token": {token}, "code": {sixDigits.FindString(sms.last())}}); code != 200 || !strings.Contains(body, "removed") {
		t.Fatalf("remove: %d", code)
	}
	var n int
	s.control.db.QueryRow(`SELECT count(*) FROM job_seekers`).Scan(&n)
	if n != 0 {
		t.Error("removing should delete the post and the phone")
	}

	// Three codes a day for one phone.
	for i := 0; i < 2; i++ {
		form(s, "/jobs/post", post)
	}
	if code, body := form(s, "/jobs/post", post); code != 400 || !strings.Contains(body, "Too many codes") {
		t.Errorf("a fourth code: %d", code)
	}

	// An admin takes a post down for good.
	s.control.db.Exec(`INSERT INTO job_seekers(name,phone,role,state,town,expires_on,created_at,updated_at) VALUES('Bad Actor','+2348099990000','cook','Lagos','Ikeja','2099-01-01','2026-12-01T00:00:00Z','2026-12-01T00:00:00Z')`)
	boss := admin(t, s, "boss@x.example", "super")
	var id int64
	s.control.db.QueryRow(`SELECT id FROM job_seekers WHERE phone='+2348099990000'`).Scan(&id)
	if code, out := call(s, boss, "POST", "/jobs/remove", map[string]any{"kind": "person", "id": id, "reason": "Asked hotels for money"}); code != 200 {
		t.Fatalf("take down: %d %v", code, out)
	}
	if strings.Contains(get(s, "/jobs/people").Body.String(), "Bad A.") {
		t.Error("a post taken down still shows")
	}
	s.control.db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='job_post_removed'`).Scan(&n)
	if n != 1 {
		t.Error("taking down is in the admin activity")
	}

	// Old posts, applications and codes are deleted.
	s.control.db.Exec(`UPDATE job_seekers SET expires_on='2020-01-01' WHERE removed_by=''`)
	s.sweepJobs(context.Background())
	s.control.db.QueryRow(`SELECT count(*) FROM job_seekers WHERE removed_by=''`).Scan(&n)
	if n != 0 {
		t.Error("expired posts should go")
	}
}

// TestJobPagesRunTheSiteScript: the jobs pages get the platform's security
// policy, so the site's own script (the phone menu, install) runs (T137).
func TestJobPagesRunTheSiteScript(t *testing.T) {
	s, _ := guideServer(t)
	for _, p := range []string{"/jobs", "/jobs/people", "/jobs/post", "/jobs/remove"} {
		if csp := get(s, p).Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") {
			t.Errorf("%s: %s", p, csp)
		}
	}
}

// T163: with no job open the page shows no row of noughts, but the kinds of
// work to start a post from, each a real one that the form then has chosen.
func TestJobsPageWithNoJobs(t *testing.T) {
	s := landingServer(t, 1)
	page := get(s, "/jobs").Body.String()
	if strings.Contains(page, "<b>0</b>") || !strings.Contains(page, "What work do you do?") || !strings.Contains(page, "No CV needed") {
		t.Error("the empty jobs page")
	}
	for _, w := range workTiles {
		if w.Name() == "" || w.Name() == w.Key || !strings.Contains(page, "/jobs/post?role="+w.Key) {
			t.Errorf("%q is not a kind of work", w.Key)
		}
	}
	if none := get(s, "/jobs?role=cook").Body.String(); !strings.Contains(none, "No jobs match that yet") {
		t.Error("a search that finds nothing")
	}
}
