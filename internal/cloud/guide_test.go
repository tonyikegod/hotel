package cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"hms/internal/auth"
	"hms/internal/guide"
	"hms/internal/hotel"
)

func init() { auth.Iterations = 1000 }

type sentSMS struct {
	sync.Mutex
	to, text []string
}

func (f *sentSMS) Send(_ context.Context, to, text string) error {
	f.Lock()
	defer f.Unlock()
	f.to, f.text = append(f.to, to), append(f.text, text)
	return nil
}

func (f *sentSMS) last() string { return f.text[len(f.text)-1] }

// guideServer has the directory, claims and invitations on, and three
// invented hotels: 1 is public with a checked number and pin, 2 is public
// with neither, 3 is a draft with a private candidate number.
func guideServer(t *testing.T) (*Server, *sentSMS) {
	t.Helper()
	for _, k := range []string{"HMS_DIRECTORY", "HMS_DIRECTORY_CLAIMS", "HMS_DIRECTORY_INVITES"} {
		t.Setenv(k, "1")
	}
	sms := &sentSMS{}
	s, err := New(Config{DataDir: t.TempDir(), PublicURL: "https://ghms.ng", BaseDomain: "ghms.ng", Secret: strings.Repeat("x", 40), OTP: sms})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	ctx := context.Background()
	b, _ := json.Marshal([]map[string]any{
		{"hotel_id": 1, "name": "Palm Court Hotel", "state": "Lagos", "city": "Ikeja", "address": "12 Example Close, Ikeja", "latitude": 6.6012, "longitude": 3.3512, "phone": "08031110001", "rooms": []any{map[string]any{"name": "Deluxe", "rate": 25000}}},
		{"hotel_id": 2, "name": "Hill View Inn", "state": "Lagos", "city": "Ikeja", "address": "Ikeja", "latitude": 6.61, "longitude": 3.36},
		{"hotel_id": 3, "name": "Secret Draft Lodge", "state": "Kano", "phone": "08031110003", "email": "private@draft.example"},
	})
	os.WriteFile(filepath.Join(s.guide.Dir, "inbox", "h.json"), b, 0o644)
	s.guide.Queue(ctx, "hotels", "h.json", false, "test")
	if _, err := s.guide.WorkOne(ctx, ""); err != nil {
		t.Fatal(err)
	}
	// Hotel 2 went public before a street address was needed.
	s.guide.DB.Exec(`UPDATE hotels SET lifecycle='published' WHERE id=2`)
	s.guide.SetLifecycle(ctx, "rev", []int64{1}, "published", "Owner confirmed, 17 Dec 2026")
	if err := errors.Join(s.guide.DecideContact(ctx, "rev", 1, true, "Called, manager answered", ""), s.guide.DecidePin(ctx, "rev", 1, true, "building", "Satellite picture checked")); err != nil {
		t.Fatal(err)
	}
	return s, sms
}

func send(s *Server, method, path string, body []byte, head ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://ghms.ng"+path, bytes.NewReader(body))
	for i := 0; i+1 < len(head); i += 2 {
		r.Header.Set(head[i], head[i+1])
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestDirectoryIsOffUntilSwitchedOn(t *testing.T) {
	s, _ := guideServer(t)
	t.Setenv("HMS_DIRECTORY", "")
	for _, p := range []string{"/directory", "/directory/Lagos", "/directory/hotel/1/palm-court-hotel", "/api/directory/hotels", "/api/directory/states", "/claim/1", "/sitemap-directory/0.xml"} {
		if w := get(s, p); w.Code != 404 {
			t.Errorf("%s: %d with the directory off", p, w.Code)
		}
	}
	if strings.Contains(get(s, "/sitemap.xml").Body.String(), "sitemap-directory") || strings.Contains(get(s, "/").Body.String(), `"/directory"`) {
		t.Error("the directory is linked while it is off")
	}
}

func TestDirectoryPages(t *testing.T) {
	s, _ := guideServer(t)
	p1 := get(s, "/directory").Body.String()
	if n := strings.Count(p1, `<li><a href="/directory/`); n != 12 || !strings.Contains(p1, "Page 1 of 4") || !strings.Contains(p1, ">Abia<") {
		t.Errorf("want 12 states on page 1 of 4, got %d", n)
	}
	if p4 := get(s, "/directory?page=4").Body.String(); !strings.Contains(p4, ">Zamfara<") || strings.Count(p4, `<li><a href="/directory/`) != 1 {
		t.Error("the last page should hold Zamfara alone")
	}
	if w := get(s, "/directory?q=lagos"); w.Code != 302 || w.Header().Get("Location") != "/directory/Lagos" {
		t.Error("typing a state should open it")
	}
	if w := get(s, "/directory/lagos"); w.Code != 301 {
		t.Error("each state has one address")
	}
	list := get(s, "/directory/Lagos").Body.String()
	for _, want := range []string{"Palm Court Hotel", "Hill View Inn", "Call to book", "No online booking yet", `href="tel:&#43;2348031110001"`, `rel="canonical" href="https://ghms.ng/directory/Lagos"`} {
		if !strings.Contains(list, want) {
			t.Errorf("the list lacks %s", want)
		}
	}
	if !strings.Contains(get(s, "/directory/Lagos?q=palm").Body.String(), "noindex") || strings.Contains(list, "noindex") {
		t.Error("searches must not be indexed, the plain list must")
	}
	h := get(s, "/directory/hotel/1/palm-court-hotel")
	b := h.Body.String()
	if h.Code != 200 || !strings.Contains(b, "You can’t book this hotel online yet") || !strings.Contains(b, "12 Example Close") || !strings.Contains(b, "/claim/1") {
		t.Error("the hotel page lacks its notice, address or claim link")
	}
	// No made-up booking, prices or rooms, to people or to search engines.
	if !strings.Contains(b, "Deluxe") || !strings.Contains(b, "Ask the hotel for today") {
		t.Error("kinds of room should show, with a warning that they are not checked")
	}
	for _, no := range []string{"25,000", "25000", "priceRange", "Offer", "aggregateRating", "View rooms", "Book now", "/h/"} {
		if strings.Contains(b, no) {
			t.Errorf("the page of an unclaimed hotel shows %q", no)
		}
	}
	// A pin is shown only when it was checked.
	if two := get(s, "/directory/hotel/2/hill-view-inn").Body.String(); strings.Contains(two, "Get directions") || strings.Contains(two, "geo") && strings.Contains(two, "GeoCoordinates") || strings.Contains(two, "3.36") {
		t.Error("an unchecked position is public")
	}
	if pins := get(s, "/api/directory/pins?w=2&s=4&e=15&n=14&z=12").Body.String(); strings.Count(pins, `"n":1`) != 1 || !strings.Contains(pins, "Palm Court") {
		t.Errorf("map: %s", pins)
	}
	near := post(s, "/api/nearest", url.Values{"lat": {"6.6"}, "lng": {"3.35"}})
	if near.Code != 200 || strings.Count(near.Body.String(), `"m":`) != 1 || strings.Contains(near.Body.String(), "3.36") || near.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("near me: %s", near.Body)
	}
	sm := get(s, "/sitemap-directory/0.xml").Body.String()
	if !strings.Contains(sm, "/directory/hotel/1/palm-court-hotel") || strings.Contains(sm, "draft") || !strings.Contains(get(s, "/sitemap.xml").Body.String(), "/sitemap-directory/0.xml") {
		t.Error("the site map must hold public hotels only")
	}
}

func TestHomeLeadsWithTheGuide(t *testing.T) {
	s, _ := guideServer(t)
	b := get(s, "/").Body.String()
	for _, want := range []string{"Find hotels by state", "2 hotels.", `href="/directory/Abia"`, `href="/directory?page=2#results"`, "Discover hotels", "Palm Court Hotel", "Is your hotel here?", `id="near"`} {
		if !strings.Contains(b, want) {
			t.Errorf("the home page lacks %q", want)
		}
	}
	// T150: the size of the directory is in the hero, the real number.
	if !strings.Contains(b, `<ul class="reach"><li><b>2</b> hotels listed</li>`) || strings.Index(b, `id="list"`) > strings.Index(b, `id="jobs-title"`) {
		t.Error("the hero lacks the directory's size, or owners come after the jobs")
	}
	if strings.Contains(b, "Hill View Inn</a>") {
		t.Error("a hotel with no photo or rooms shouldn't be picked for the home page")
	}
	for _, q := range []string{"/find?q=palm", "/find?q=lagos", "/hotels/Lagos/Ikeja", "/find?lat=6.60&lng=3.35"} {
		p := get(s, q).Body.String()
		if !strings.Contains(p, "Palm Court Hotel") || !strings.Contains(p, "You can’t book these online yet. Call those with a phone button.") || strings.Contains(p, "No hotels match yet") {
			t.Errorf("%s doesn't show the listed hotel", q)
		}
	}
	if p := get(s, "/find?q=palm&open=on").Body.String(); strings.Contains(p, "Palm Court Hotel") {
		t.Error("a listed hotel isn't one that takes bookings now")
	}
	near := func() (v nearReply) {
		json.Unmarshal(post(s, "/api/nearest", url.Values{"lat": {"6.6000"}, "lng": {"3.3500"}}).Body.Bytes(), &v)
		return v
	}
	if v := near(); len(v.Hotels) != 1 || v.Hotels[0].Book || v.Hotels[0].Name != "Palm Court Hotel" || v.Hotels[0].URL != "/directory/hotel/1/palm-court-hotel" || v.Within != 1 || v.More {
		t.Errorf("the closest hotel of all: %+v", v)
	}
	// One that takes bookings is never put before a closer hotel (T109).
	s.directory.list = []listing{{ID: 9, Name: "Joined Inn", Slug: "joined", Area: "Yaba", City: "Lagos", Lat: 6.5, Lng: 3.38, Link: "https://joined.ghms.ng/", enabled: true}}
	if v := near(); len(v.Hotels) != 2 || v.Hotels[0].Name != "Palm Court Hotel" || v.Hotels[0].Book || !v.Hotels[1].Book || !v.Hotels[1].Open || v.Within != 25 {
		t.Errorf("the closest comes first: %+v", v)
	}
	s.directory.list[0].Lat, s.directory.list[0].Lng = 6.6001, 3.3501
	if v := near(); len(v.Hotels) != 2 || v.Hotels[0].Name != "Joined Inn" || v.Hotels[0].Metres > 20 {
		t.Errorf("the closest takes bookings: %+v", v)
	}
}

func TestVisitsAreCountedWithoutNames(t *testing.T) {
	s, _ := guideServer(t)
	clock := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	s.cfg.Now = func() time.Time { return clock }
	s.cfg.TrustProxy = true
	phone := []string{"User-Agent", "Mozilla/5.0 (Linux; Android 14) Mobile Safari", "X-Forwarded-For", "102.89.1.1", "Referer", "https://www.google.com/search?q=private"}
	desk := []string{"User-Agent", "Mozilla/5.0 (Windows NT 10.0)", "X-Forwarded-For", "102.89.1.2"}
	for _, p := range []string{"/", "/directory/Lagos", "/directory/hotel/1/palm-court-hotel", "/directory?q=palm", "/directory?q=zebra+lodge", "/directory?q=08031234567", "/directory?q=ada@mail.example"} {
		get(s, p, phone...)
	}
	get(s, "/directory/hotel/1/palm-court-hotel", desk...)
	get(s, "/directory/hotel/1/palm-court-hotel", "User-Agent", "Googlebot/2.1", "X-Forwarded-For", "66.249.1.1")
	for _, p := range []string{"/1/called", "/1/directions", "/3/called", "/99/called"} { // 3 is a draft
		if w := send(s, "POST", "/api/directory/tap"+p, nil, phone...); w.Code != 204 {
			t.Errorf("tap %s: %d", p, w.Code)
		}
	}
	if w := send(s, "POST", "/api/directory/tap/1/anything", nil, phone...); w.Code != 404 {
		t.Error("an unknown tap must be refused")
	}
	rev := admin(t, s, "rev@x.example", "reviewer")
	n, v := call(s, rev, "GET", "/guide/visits?days=7", nil)
	now, _ := v["now"].(map[string]any)
	want := map[string]float64{"visitor": 2, "page": 8, "Opened a hotel": 2, "Searched": 4, "Tapped Call": 1, "Tapped Directions": 1}
	for k, x := range want {
		if now[k] != x {
			t.Errorf("%s is %v, want %v", k, now[k], x)
		}
	}
	if n != 200 || v["active"] != 2.0 {
		t.Errorf("status %d, %v on the site now", n, v["active"])
	}
	all := fmt.Sprint(v)
	for _, yes := range []string{"palm", "zebra lodge", "Google", "Phone or tablet", "Computer", "name:Lagos", "name:10"} { // 09:00 UTC is 10:00 in Lagos
		if !strings.Contains(all, yes) {
			t.Errorf("the report lacks %q", yes)
		}
	}
	s.saveVisits(context.Background())
	rows, _ := s.guide.DB.Query(`SELECT name FROM visits`)
	stored := ""
	for rows.Next() {
		var x string
		rows.Scan(&x)
		stored += x + "|"
	}
	rows.Close()
	for _, no := range []string{"102.89", "Mozilla", "0803", "mail", "private", "Safari"} {
		if strings.Contains(stored, no) || strings.Contains(all, no) {
			t.Errorf("the counts hold %q", no)
		}
	}
	w := send(s, "GET", "/admin/api/guide/visits.csv?sort=called", nil, "Authorization", rev)
	if !strings.Contains(w.Body.String(), "Palm Court Hotel,Ikeja,Lagos,1,2,1,1,0,unclaimed") {
		t.Errorf("download: %s", w.Body)
	}
	// The same person tomorrow is a visitor again, and today becomes "before".
	clock = clock.AddDate(0, 0, 7)
	get(s, "/", phone...)
	_, v = call(s, rev, "GET", "/guide/visits?days=7", nil)
	if v["now"].(map[string]any)["visitor"] != 1.0 || v["before"].(map[string]any)["visitor"] != 2.0 {
		t.Errorf("comparing weeks: %v %v", v["now"], v["before"])
	}
	if w := get(s, "/admin/api/guide/visits"); w.Code != 401 {
		t.Error("the report needs a sign-in")
	}
}

func TestNothingPrivateIsPublic(t *testing.T) {
	s, _ := guideServer(t)
	for _, p := range []string{"/", "/directory", "/directory/Kano", "/directory?q=secret", "/directory/hotel/3/secret-draft-lodge", "/api/directory/hotels?q=secret", "/api/directory/hotels?state=Kano", "/api/directory/hotels", "/api/directory/pins?w=2&s=4&e=15&n=14&z=6", "/api/directory/states", "/sitemap-directory/0.xml", "/claim/3", "/directory/hotel/2/hill-view-inn"} {
		b := get(s, p).Body.String()
		for _, no := range []string{"Secret Draft Lodge", "1110003", "private@draft", "Called, manager", "Satellite picture", "source_id", "/guide/"} {
			if strings.Contains(b, no) {
				t.Errorf("%s shows %q", p, no)
			}
		}
	}
	for _, p := range []string{"/admin/api/guide/overview", "/admin/api/guide/hotels", "/admin/api/guide/claims", "/admin/api/guide/evidence/1", "/admin/api/guide/images/1"} {
		if w := get(s, p); w.Code != 401 {
			t.Errorf("%s: %d without signing in", p, w.Code)
		}
	}
	for _, f := range []string{strings.Repeat("a", 64) + "-400.jpg", "../guide.db", "x.jpg"} {
		if w := get(s, "/directory/photo/"+url.PathEscape(f)); w.Code != 404 {
			t.Errorf("photo %s: %d", f, w.Code)
		}
	}
}

func TestListsAreKeptUntilSomethingChanges(t *testing.T) {
	s, _ := guideServer(t)
	a := get(s, "/api/directory/hotels?state=Lagos")
	tag := a.Header().Get("ETag")
	if w := get(s, "/api/directory/hotels?state=Lagos", "If-None-Match", tag); w.Code != 304 || !strings.Contains(a.Header().Get("Cache-Control"), "public") {
		t.Error("an unchanged list should answer 304")
	}
	s.guide.SetLifecycle(context.Background(), "a", []int64{1}, "reviewed", "")
	if w := get(s, "/api/directory/hotels?state=Lagos", "If-None-Match", tag); w.Code != 200 || strings.Contains(w.Body.String(), "Palm Court") {
		t.Error("a hidden hotel must leave the list at once")
	}
}

// Every booking, payment and availability address, tried with an unclaimed
// and a pending hotel: there is nothing there to book.
func TestUnclaimedHotelsCannotBeBooked(t *testing.T) {
	s, _ := guideServer(t)
	s.guide.DB.Exec(`UPDATE hotels SET claim_state='pending' WHERE id=2`)
	form := url.Values{"room_type_id": {"1"}, "check_in": {"2027-01-01"}, "check_out": {"2027-01-02"}, "guest_name": {"A"}, "phone": {"08030000000"}}
	for _, slug := range []string{"palm-court-hotel", "palmcourthotel", "hillviewinn", "1", "2"} {
		for _, p := range []string{"", "book", "api/book", "api/availability", "pay/return", "transfer"} {
			if w := post(s, "/h/"+slug+"/"+p, form); w.Code != 404 {
				t.Errorf("POST /h/%s/%s: %d", slug, p, w.Code)
			}
			if w := get(s, "/h/"+slug+"/"+p); w.Code != 404 {
				t.Errorf("GET /h/%s/%s: %d", slug, p, w.Code)
			}
		}
	}
	for _, id := range []string{"1", "2"} {
		for _, p := range []string{"book", "pay", "availability", "rooms"} {
			if w := post(s, "/directory/hotel/"+id+"/"+p, form); w.Code < 400 {
				t.Errorf("POST /directory/hotel/%s/%s: %d", id, p, w.Code)
			}
		}
	}
	var n int
	s.control.db.QueryRow(`SELECT (SELECT count(*) FROM tenants)+(SELECT count(*) FROM payments)`).Scan(&n)
	if n != 0 {
		t.Error("something was created for a hotel that hasn't joined")
	}
}

func TestOwnershipHoldStopsBooking(t *testing.T) {
	s, _ := guideServer(t)
	ctx := context.Background()
	s.control.db.Exec(`INSERT INTO tenants(id,slug,name,phone,mode,created_at,state) VALUES(5,'palmcourt','PALM COURT','+2348030000009','cloud','2026-01-01T00:00:00Z','Lagos')`)
	s.control.db.Exec(`INSERT INTO owners(tenant_id,phone,phone_verified_at,pass_hash,created_at) VALUES(5,'+2348030000009','x','x','x')`)
	tn, _ := s.control.TenantByID(ctx, 5)
	if open, _ := s.bookingOpen(tn); !open {
		t.Fatal("setup: booking should be open")
	}
	tn = s.ownershipCheck(ctx, tn, "+2348030000009", "Lagos")
	stored, _ := s.control.TenantByID(ctx, 5)
	if tn.OwnershipHold == "" || stored.OwnershipHold == "" {
		t.Fatal("a registration with a listed hotel's name must wait for a check")
	}
	if open, _ := s.bookingOpen(stored); open {
		t.Error("booking is open during the check")
	}
	if _, err := s.holdRoom(ctx, stored, hotel.HoldRequest{}); !errors.Is(err, hotel.ErrClosed) {
		t.Errorf("a room could be held: %v", err)
	}
	// The owner's own switch doesn't open it.
	s.control.SetBookingEnabled(ctx, 5, true)
	stored, _ = s.control.TenantByID(ctx, 5)
	if w := post(s, "/h/palmcourt/api/book", url.Values{}); w.Code == 200 {
		t.Error("the booking address still works")
	}
	if open, _ := s.bookingOpen(stored); open {
		t.Error("the owner's switch must not end the check")
	}
	other := s.ownershipCheck(ctx, Tenant{ID: 6, Name: "Brand New Place"}, "+2348030000010", "Lagos")
	if other.OwnershipHold != "" {
		t.Error("a hotel we don't list must not wait")
	}
}

type claimant struct {
	s      *Server
	cookie string
}

func (c *claimant) do(method, path string, v url.Values, head ...string) *httptest.ResponseRecorder {
	w := send(c.s, method, path, []byte(v.Encode()), append([]string{"Content-Type", "application/x-www-form-urlencoded", "Cookie", c.cookie}, head...)...)
	for _, k := range w.Result().Cookies() {
		if k.Name == claimCookie {
			c.cookie = k.Name + "=" + k.Value
		}
	}
	return w
}

var sixDigits = regexp.MustCompile(`\b\d{6}\b`)

func admin(t *testing.T, s *Server, email, role string) string {
	t.Helper()
	a, _, err := s.control.CreateAdmin(context.Background(), email, "a-long-password")
	if err != nil {
		t.Fatal(err)
	}
	s.control.db.Exec(`UPDATE admins SET role=? WHERE id=?`, role, a.ID)
	token, err := s.openSession(context.Background(), httptest.NewRequest("POST", "/admin/api/login", nil), a)
	if err != nil {
		t.Fatal(err)
	}
	return "Bearer " + token
}

func call(s *Server, token, method, path string, v any) (int, map[string]any) {
	b, _ := json.Marshal(v)
	w := send(s, method, "/admin/api"+path, b, "Authorization", token, "Content-Type", "application/json")
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestClaimFromPhoneToOwner(t *testing.T) {
	s, sms := guideServer(t)
	clock := time.Now()
	s.cfg.Now = func() time.Time { return clock }
	c := &claimant{s: s}
	page := c.do("GET", "/claim/1", nil).Body.String()
	if !strings.Contains(page, "0803 ••• ••01") || strings.Contains(page, "08031110001") || strings.Contains(page, `name="phone"`) || strings.Contains(page, `name="email"`) {
		t.Error("the page must show a masked number and offer no way to give another")
	}
	// A number of the claimant's own choosing is ignored.
	w := c.do("POST", "/claim/1", url.Values{"name": {"Ada Obi"}, "role": {"Owner"}, "phone": {"08039999999"}, "email": {"x@y.example"}, "to": {"08039999999"}})
	if w.Code != 303 || len(sms.to) != 1 || sms.to[0] != "2348031110001" {
		t.Fatalf("the code must go to the number on file only: %d %v", w.Code, sms.to)
	}
	if w := c.do("POST", "/claim/1", url.Values{"name": {"Ada Obi"}, "role": {"Owner"}}, "Origin", "https://evil.example"); w.Code != 403 {
		t.Error("a form from another website must be refused")
	}
	code := sixDigits.FindString(sms.last())
	if strings.Contains(c.do("GET", "/claim/mine", nil).Body.String(), code) {
		t.Error("the code is on the page")
	}
	if w := c.do("POST", "/claim/code", url.Values{"code": {"12"}}); w.Code != 400 {
		t.Error("a wrong code was accepted")
	}
	if w := (&claimant{s: s}).do("POST", "/claim/code", url.Values{"code": {code}}); w.Header().Get("Location") == "/claim/mine" {
		t.Error("the code worked in another browser")
	}
	if w := c.do("POST", "/claim/code", url.Values{"code": {code}}); w.Code != 303 {
		t.Fatalf("the right code: %d", w.Code)
	}
	if !strings.Contains(c.do("GET", "/claim/mine", nil).Body.String(), "checking your claim") {
		t.Error("the claim should be waiting for a person")
	}
	if strings.Contains(get(s, "/directory/hotel/1/palm-court-hotel").Body.String(), "Claim this hotel") {
		t.Error("a pending hotel should say so")
	}
	// A document.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	f, _ := mw.CreateFormFile("document", "cac.pdf")
	f.Write([]byte("%PDF-1.4 invented"))
	mw.Close()
	if w := send(s, "POST", "/claim/document", body.Bytes(), "Content-Type", mw.FormDataContentType(), "Cookie", c.cookie); w.Code != 303 {
		t.Fatalf("document: %d", w.Code)
	}

	// Only a super admin with an authenticator app decides.
	boss, rev := admin(t, s, "boss@x.example", "super"), admin(t, s, "rev@x.example", "reviewer")
	yes := map[string]any{"action": "approve", "evidence": "CAC certificate seen", "callback": "Spoke to the manager"}
	if n, _ := call(s, rev, "POST", "/guide/claims/1", yes); n != 403 {
		t.Errorf("a reviewer approved a claim: %d", n)
	}
	if n, _ := call(s, rev, "GET", "/guide/evidence/1", nil); n != 403 {
		t.Errorf("a reviewer opened a document: %d", n)
	}
	if n, _ := call(s, boss, "POST", "/guide/claims/1", yes); n == 200 {
		t.Error("approved without an authenticator app")
	}
	_, key := call(s, boss, "POST", "/mfa/start", map[string]any{})
	next := func() string {
		clock = clock.Add(30 * time.Second)
		v, _ := auth.TOTP(key["secret"].(string), clock.Unix()/30)
		return v
	}
	if n, out := call(s, boss, "POST", "/mfa/confirm", map[string]any{"code": next()}); n != 200 {
		t.Fatal(out)
	}
	yes["code"] = "000000"
	if n, _ := call(s, boss, "POST", "/guide/claims/1", yes); n == 200 {
		t.Error("approved with a wrong code")
	}
	yes["code"] = next()
	if n, out := call(s, boss, "POST", "/guide/claims/1", yes); n != 200 {
		t.Fatal(out)
	}
	if n, _ := call(s, boss, "POST", "/guide/claims/1", map[string]any{"action": "suspend", "reason": "Complaint", "code": yes["code"]}); n == 200 {
		t.Error("an app code worked twice")
	}

	// The owner registers with that phone and gets this record, no other.
	s.control.db.Exec(`INSERT INTO tenants(id,slug,name,phone,mode,created_at,state) VALUES(5,'palmcourt','Palm Court Hotel','+2348031110001','cloud','2026-01-01T00:00:00Z','Lagos')`)
	s.control.db.Exec(`INSERT INTO owners(tenant_id,phone,phone_verified_at,pass_hash,created_at) VALUES(5,'+2348031110001','x','x','x')`)
	tn, _ := s.control.TenantByID(context.Background(), 5)
	if tn = s.ownershipCheck(context.Background(), tn, "+2348031110001", "Lagos"); tn.OwnershipHold != "" {
		t.Error("the approved owner must not be held up")
	}
	if strings.Contains(get(s, "/directory/Lagos").Body.String(), "Palm Court") {
		t.Error("a hotel that joined must leave the guide")
	}
	if w := get(s, "/directory/hotel/1/palm-court-hotel"); w.Code != 302 || !strings.Contains(w.Header().Get("Location"), "palmcourt") {
		t.Errorf("its old page should lead to its own: %d", w.Code)
	}
	if n, out := call(s, boss, "POST", "/guide/claims/1", map[string]any{"action": "suspend", "reason": "Complaint received", "code": next()}); n != 200 {
		t.Fatal(out)
	}
	tn, _ = s.control.TenantByID(context.Background(), 5)
	if open, _ := s.bookingOpen(tn); open {
		t.Error("suspending the owner must stop booking at once")
	}
	if n, _ := call(s, boss, "POST", "/guide/hold/5", map[string]any{"note": "Checked again by phone", "code": "1"}); n == 200 {
		t.Error("the hold was cleared without a code")
	}
}

func TestReviewerSeesOnlyTheGuide(t *testing.T) {
	s, _ := guideServer(t)
	rev := admin(t, s, "rev@x.example", "reviewer")
	for _, p := range []string{"/totals", "/hotels", "/audit", "/delivery", "/operations", "/guide/claims", "/guide/invites", "/guide/held"} {
		if n, _ := call(s, rev, "GET", p, nil); n != 403 {
			t.Errorf("reviewer %s: %d", p, n)
		}
	}
	for p, v := range map[string]any{"/guide/imports": map[string]any{"kind": "hotels", "file": "h.json"}, "/guide/hotels/1/invite": map[string]any{"basis": "they asked on a call"}, "/hotels/1/suspend": map[string]any{}} {
		if n, _ := call(s, rev, "POST", p, v); n != 403 {
			t.Errorf("reviewer POST %s: %d", p, n)
		}
	}
	if n, out := call(s, rev, "GET", "/guide/hotels?queue=contacts", nil); n != 200 || out["total"] != 1.0 {
		t.Errorf("the reviewer's own list: %d %v", n, out)
	}
	if n, _ := call(s, rev, "POST", "/guide/lifecycle", map[string]any{"ids": []int{3}, "to": "published", "basis": "The owner confirmed it, 17 Dec"}); n != 200 {
		t.Error("a reviewer should be able to publish a checked record")
	}
}

func TestAdminSignInWithApp(t *testing.T) {
	s, _ := guideServer(t)
	clock := time.Now()
	s.cfg.Now = func() time.Time { return clock }
	tok := admin(t, s, "boss@x.example", "super")
	_, key := call(s, tok, "POST", "/mfa/start", map[string]any{})
	code, _ := auth.TOTP(key["secret"].(string), clock.Unix()/30)
	call(s, tok, "POST", "/mfa/confirm", map[string]any{"code": code})
	in := map[string]any{"email": "boss@x.example", "password": "a-long-password"}
	if n, out := call(s, "", "POST", "/login", in); n != 401 || out["need_code"] != true {
		t.Errorf("the password alone must not be enough: %d %v", n, out)
	}
	clock = clock.Add(30 * time.Second)
	in["code"], _ = auth.TOTP(key["secret"].(string), clock.Unix()/30)
	if n, out := call(s, "", "POST", "/login", in); n != 200 {
		t.Errorf("password and code: %d %v", n, out)
	}
	var sealed []byte
	s.control.db.QueryRow(`SELECT totp FROM admins WHERE email='boss@x.example'`).Scan(&sealed)
	if len(sealed) == 0 || bytes.Contains(sealed, []byte(key["secret"].(string))) {
		t.Error("the app key must be stored encrypted")
	}
}

func TestInvitationNeedsSwitchAndStops(t *testing.T) {
	s, _ := guideServer(t)
	boss := admin(t, s, "boss@x.example", "super")
	n, out := call(s, boss, "POST", "/guide/hotels/1/invite", map[string]any{"basis": "Manager asked on a call"})
	if n != 200 {
		t.Fatal(out)
	}
	code := regexp.MustCompile(`/stop/(\w+)`).FindStringSubmatch(out["text"].(string))[1]
	if n, _ := call(s, boss, "POST", "/guide/invites/1/send", map[string]any{"confirm": "send"}); n == 200 {
		t.Error("no SMS company is set up, so nothing can be sent")
	}
	if w := get(s, "/stop/"+code); w.Code != 200 || !strings.Contains(w.Body.String(), "<button>") {
		t.Error("opening the link must only ask")
	}
	if n := func() (n int) { s.guide.DB.QueryRow(`SELECT count(*) FROM opt_outs`).Scan(&n); return }(); n != 0 {
		t.Error("a link preview must not count as a stop")
	}
	t.Setenv("HMS_DIRECTORY", "") // a stop works even when the directory is off
	if w := post(s, "/stop/"+code, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Done") {
		t.Errorf("stop: %d", w.Code)
	}
	if n := func() (n int) { s.guide.DB.QueryRow(`SELECT count(*) FROM opt_outs`).Scan(&n); return }(); n != 1 {
		t.Error("the stop was not kept")
	}
}

func TestDirectorySearchIsLimited(t *testing.T) {
	s, _ := guideServer(t)
	last := 0
	for i := 0; i < 100; i++ {
		last = get(s, fmt.Sprintf("/api/directory/hotels?q=x%d", i)).Code
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("the hundredth search in a minute: %d", last)
	}
	_ = guide.States
}

// T83: numbered pages, facility filters, and a state to fall back on.
func TestDirectoryPagesAndFacilities(t *testing.T) {
	t.Setenv("HMS_DIRECTORY", "1")
	t.Setenv("HMS_DIRECTORY_CLAIMS", "1")
	s, err := New(Config{DataDir: t.TempDir(), PublicURL: "https://ghms.ng", BaseDomain: "ghms.ng", Secret: strings.Repeat("x", 40)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	var list []map[string]any
	var ids []int64
	for i := 1; i <= 45; i++ {
		h := map[string]any{"hotel_id": i, "name": fmt.Sprintf("Inn %02d", i), "state": "Lagos", "city": "Ikeja", "address": fmt.Sprintf("%d Example Close, Ikeja", i), "amenities": []string{"Parking"}}
		if i <= 3 {
			h["amenities"] = []string{"Free Wi-Fi", "Secure parking"}
		}
		list, ids = append(list, h), append(ids, int64(i))
	}
	b, _ := json.Marshal(list)
	os.WriteFile(filepath.Join(s.guide.Dir, "inbox", "h.json"), b, 0o644)
	s.guide.Queue(context.Background(), "hotels", "h.json", false, "test")
	if _, err := s.guide.WorkOne(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	s.guide.DB.Exec(`UPDATE duplicates SET status='different'`)
	if n, err := s.guide.SetLifecycle(context.Background(), "rev", ids, "published", "Owner confirmed, 17 Dec 2026"); n.Changed != 45 {
		t.Fatal(n, err)
	}
	p2 := get(s, "/directory/Lagos?page=2").Body.String()
	for _, want := range []string{"25–45 of 45 hotels", "Page 2 of 2", `rel="canonical" href="https://ghms.ng/directory/Lagos?page=2"`, "Hotels in Lagos, page 2", `rel="prev" href="/directory/Lagos`, "on Google Maps"} {
		if !strings.Contains(p2, want) {
			t.Errorf("page 2 lacks %s", want)
		}
	}
	for _, no := range []string{"all them directly", "maps/dir/", "tel:"} {
		if strings.Contains(p2, no) {
			t.Errorf("no hotel here has a number or a position, but the page says %q", no)
		}
	}
	if w := get(s, "/directory/Lagos?page=9"); w.Code != 302 || w.Header().Get("Location") != "/directory/Lagos?page=2" {
		t.Error("past the end should open the last page")
	}
	if w := get(s, "/directory/Lagos?has=parking&has=wifi&has=nonsense"); w.Code != 302 || w.Header().Get("Location") != "/directory/Lagos?has=wifi%2Cparking" {
		t.Errorf("each choice has one address: %s", w.Header().Get("Location"))
	}
	f := get(s, "/directory/Lagos?has=wifi%2Cparking").Body.String()
	if !strings.Contains(f, "<strong>3 hotels</strong>") || !strings.Contains(f, "noindex") || strings.Contains(f, "Inn 04") || strings.Count(f, " checked>") != 2 {
		t.Error("the facility filter is wrong")
	}
	if n := get(s, "/directory/Lagos?has=gym").Body.String(); !strings.Contains(n, "Try fewer facilities") {
		t.Error("nothing found should say what to do")
	}
	if h := get(s, "/directory/hotel/1/inn-01").Body.String(); strings.Contains(h, "/claim/1") || !strings.Contains(h, "Contact us") {
		t.Error("a hotel without a checked number can't be claimed online")
	}
	// Nobody can say which is closest, so they get their state instead.
	for _, p := range []string{"/api/nearest"} {
		if v := post(s, p, url.Values{"lat": {"6.6000"}, "lng": {"3.3500"}}).Body.String(); !strings.Contains(v, `"in":{"name":"Lagos","url":"/directory/Lagos","n":45}`) {
			t.Errorf("%s: %s", p, v)
		}
	}
	// Every destination has a photo or a drawing that is really there.
	for state := range states {
		if w := get(s, scene(state, "")); w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "image/") {
			t.Errorf("%s has no picture: %d %s", state, w.Code, w.Header().Get("Content-Type"))
		}
	}
	// T162: with dates, directory hotels are said to be ones we can't see into.
	soon := func(d int) string { return s.now().AddDate(0, 0, d).Format("2006-01-02") }
	if p := get(s, "/find?q=Lagos&check_in="+soon(5)+"&check_out="+soon(7)).Body.String(); !strings.Contains(p, "we can’t see their rooms for your dates") || strings.Contains(p, "Available on your dates") {
		t.Error("a directory hotel must not seem to have rooms free")
	}
	home := get(s, "/").Body.String()
	if !strings.Contains(home, "Popular destinations") || !strings.Contains(home, "45 hotels") || strings.Contains(home, "Is your hotel here?") {
		t.Error("the home page lacks popular places, or offers a claim nobody can make")
	}
}

// The owner's own check: an eligible hotel is on the home page, in its state
// and in search as soon as it is approved, and is nothing more than a listing.
func TestApprovedHotelsShowAtOnce(t *testing.T) {
	s, _ := guideServer(t)
	ctx := context.Background()
	rev, boss := admin(t, s, "rev@x.example", "reviewer"), admin(t, s, "boss@x.example", "super")
	b, _ := json.Marshal([]map[string]any{
		{"hotel_id": 20, "name": "Sapphire Gate Hotel", "state": "Enugu", "city": "Enugu", "address": "7 Ogui Road, Enugu", "phone": "08031110020", "latitude": 6.4402, "longitude": 7.4943, "rooms": []any{map[string]any{"name": "Deluxe", "rate": 41000}}},
		{"hotel_id": 21, "name": "Streetless Hotel", "state": "Enugu", "city": "Enugu", "address": "Enugu"},
		{"hotel_id": 22, "name": "Joined Already Hotel", "state": "Enugu", "city": "Enugu", "address": "8 Ogui Road, Enugu"},
		{"hotel_id": 23, "name": "Marble Arch Hotel", "state": "Enugu", "city": "Nsukka", "address": "9 University Road, Nsukka"},
	})
	os.WriteFile(filepath.Join(s.guide.Dir, "inbox", "n.json"), b, 0o644)
	s.guide.Queue(ctx, "hotels", "n.json", false, "test")
	if _, err := s.guide.WorkOne(ctx, ""); err != nil {
		t.Fatal(err)
	}
	tn, err := s.control.CreateTenant(ctx, SignupInput{Name: "Joined Already", Slug: "joined", Email: "j@inn.ng", Password: "long-password", Mode: "cloud"})
	if err != nil {
		t.Fatal(err)
	}
	s.control.db.Exec(`UPDATE tenants SET state='Enugu' WHERE id=?`, tn.ID)
	pages := []string{"/", "/directory/Enugu", "/find?q=sapphire"}
	for _, p := range pages {
		if strings.Contains(get(s, p).Body.String(), "Sapphire Gate") {
			t.Errorf("%s shows it before it was approved", p)
		}
	}
	if n, out := call(s, rev, "GET", "/guide/publishing?group=ineligible&state=Enugu", nil); n != 200 || out["eligible"] != 2.0 || out["ineligible"] != 2.0 || !strings.Contains(fmt.Sprint(out["hotels"]), "already joined") {
		t.Fatalf("%d %v", n, out)
	}
	if n, _ := call(s, rev, "POST", "/guide/lifecycle", map[string]any{"ids": []int{4}, "to": "published"}); n != 400 {
		t.Errorf("published without a reason: %d", n)
	}
	n, out := call(s, rev, "POST", "/guide/lifecycle", map[string]any{"ids": []int{4, 5, 6}, "to": "published", "basis": "Facts confirmed by the owner, 18 Dec"})
	if n != 200 || out["changed"] != 1.0 || len(out["refused"].([]any)) != 2 {
		t.Fatalf("%d %v", n, out)
	}
	for _, p := range pages {
		b := get(s, p).Body.String()
		if !strings.Contains(b, "Sapphire Gate") || strings.Contains(b, "Streetless") || strings.Contains(b, "Joined Already Hotel") {
			t.Errorf("%s isn't right just after approval", p)
		}
	}
	h := get(s, "/directory/hotel/4/sapphire-gate-hotel").Body.String()
	if !strings.Contains(h, "You can’t book this hotel online yet") {
		t.Error("an unclaimed hotel is directory only")
	}
	for _, no := range []string{"08031110020", "8031110020", "tel:", "6.4402", "41,000", "Book now", "View rooms", "Verified"} {
		if strings.Contains(h, no) {
			t.Errorf("publishing the listing let out %q", no)
		}
	}
	if n, _ := call(s, rev, "POST", "/guide/publish-next", map[string]any{"basis": "Facts confirmed by the owner, 18 Dec"}); n != 403 {
		t.Error("publishing hundreds at a time is for a super admin")
	}
	if n, out := call(s, boss, "POST", "/guide/publish-next", map[string]any{"state": "Enugu", "basis": "Facts confirmed by the owner, 18 Dec"}); n != 200 || out["changed"] != 1.0 || out["left"] != 0.0 {
		t.Errorf("%d %v", n, out)
	}
	if !strings.Contains(get(s, "/directory/Enugu").Body.String(), "Marble Arch") {
		t.Error("the rest should show at once too")
	}
	if n, _ := call(s, rev, "POST", "/guide/lifecycle", map[string]any{"ids": []int{4}, "to": "reviewed"}); n != 200 || strings.Contains(get(s, "/").Body.String()+get(s, "/directory/Enugu").Body.String(), "Sapphire Gate") {
		t.Error("hiding it should work at once, with no reason needed")
	}
}
