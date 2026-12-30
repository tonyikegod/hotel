package e2e

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"hms/internal/cloud"
)

// helpStay is a paid booking at a cloud hotel and the guest's private page.
func helpStay(t *testing.T, box *smsBox, base string, owner *client, slug string, rt map[string]any, request, name string) (ref, page string) {
	t.Helper()
	in, out := stayIn(7)
	bookByTransfer(t, base, slug, rt["id"], in, out, request, name)
	x := transferItems(owner)[0]
	ref = x["booking_ref"].(string)
	owner.must("POST", "/owner/api/transfers/"+jsonText(x["id"])+"/received", map[string]any{"amount_kobo": 9000000})
	eventually(t, "receipt link", func() bool {
		for _, m := range box.with(ref) {
			if p := regexp.MustCompile(`/r/[A-Za-z0-9_-]+`).FindString(m); p != "" {
				page = p
			}
		}
		return page != ""
	})
	return ref, page
}

var onceField = regexp.MustCompile(`name="once" value="([^"]+)"`)

func postHelp(t *testing.T, u string, f url.Values) int {
	t.Helper()
	res, err := noFollow.PostForm(u, f)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

// A guest asks for help from the booking page, the hotel answers, the guest
// hears of it once and opens it again; another hotel, another guest and
// ghms.ng support see nothing until the guest asks support to look (T188).
func TestGuestHelpFromAskToSolved(t *testing.T) {
	box, clock := newSMSBox(t), &testClock{t: time.Now()}
	ts, _ := transferCloud(t, t.TempDir(), box, clock)
	owner, staff, rt := cloudHotel(t, ts, "palmcourt")
	other, _, rt2 := cloudHotel(t, ts, "lagoonview")
	ref, page := helpStay(t, box, ts.URL, owner, "palmcourt", rt, "req-1", "Tolu Bakare")
	_, page2 := helpStay(t, box, ts.URL, other, "lagoonview", rt2, "req-2", "Ada Obi")

	receipt := getPage(t, ts.URL+page)
	if !strings.Contains(receipt, "<strong>Confirmed</strong>") || !strings.Contains(receipt, page+"/help") {
		t.Fatal("the booking page should say it is confirmed and offer help")
	}
	form := getPage(t, ts.URL+page+"/help")
	once := onceField.FindStringSubmatch(form)[1]
	ask := url.Values{"about": {"arrival"}, "words": {"Can I come at 9am?\n<script>alert(1)</script> card 4242424242424242"}, "once": {once}}
	var wg sync.WaitGroup
	for range 4 { // tapped four times at once
		wg.Add(1)
		go func() { defer wg.Done(); postHelp(t, ts.URL+page+"/help", ask) }()
	}
	wg.Wait()
	list := owner.must("GET", "/owner/api/help", nil)
	if list["total"] != float64(1) {
		t.Fatal("four taps, one request:", list)
	}
	item := list["items"].([]any)[0].(map[string]any)
	if item["guest"] != "Tolu Bakare" || owner.must("GET", "/owner/api/status", nil)["help_to_answer"] != float64(1) {
		t.Fatal(item)
	}
	req := item["request"].(map[string]any)
	path, code := "/owner/api/help/"+jsonText(req["id"]), req["code"].(string)
	one := owner.must("GET", path, nil)
	if w := one["log"].([]any)[0].(map[string]any)["words"].(string); strings.Contains(w, "4242") || !strings.Contains(w, "[card number removed]") {
		t.Fatal("the card number was kept:", w)
	}
	if b := one["booking"].(map[string]any); b["paid_kobo"] != float64(9000000) || b["status"] != "confirmed" {
		t.Fatal(b)
	}
	guestPage := getPage(t, ts.URL+page+"/help")
	if strings.Contains(guestPage, "<script>alert") || !strings.Contains(guestPage, "&lt;script&gt;") {
		t.Fatal("the guest's words must be shown as words")
	}

	// Nobody else: not another hotel, not another guest, not support yet.
	if c, _ := other.call("GET", path, nil); c != 404 {
		t.Error("another hotel read it", c)
	}
	if c, _ := other.call("POST", path, map[string]any{"rev": 1, "do": "wrote", "words": "hello", "once": "other-0001"}); c != 404 {
		t.Error("another hotel answered it", c)
	}
	if c := postHelp(t, ts.URL+page2+"/help", url.Values{"code": {code}, "do": {"wrote"}, "words": {"not mine"}, "once": {"stranger-01"}}); c != 404 {
		t.Error("another guest wrote in it", c)
	}
	if strings.Contains(getPage(t, ts.URL+page2+"/help"), code) {
		t.Error("another guest sees it")
	}
	if c := postHelp(t, ts.URL+"/r/madeup/help", ask); c != 404 {
		t.Error("a made-up link", c)
	}

	clock.move(time.Minute)
	// Two answers from two screens: the second, from an old screen, is refused.
	rev := req["rev"]
	r := owner.must("POST", path, map[string]any{"rev": rev, "do": "wrote", "words": "Yes, from 9am.", "once": "owner-0001"})
	if r["told"] != true || r["request"].(map[string]any)["status"] != "waiting_guest" {
		t.Fatal(r)
	}
	if c, _ := owner.call("POST", path, map[string]any{"rev": rev, "do": "wrote", "words": "No.", "once": "owner-0002"}); c != 409 {
		t.Fatal("an old screen:", c)
	}
	rev = r["request"].(map[string]any)["rev"]
	owner.must("POST", path, map[string]any{"rev": rev, "do": "wrote", "words": "Yes, from 9am.", "once": "owner-0001"}) // the same tap, sent again
	r = owner.must("GET", path, nil)
	if n := len(r["log"].([]any)); n != 2 {
		t.Fatal("sent twice, kept twice:", n)
	}
	r = owner.must("POST", path, map[string]any{"rev": rev, "do": "note", "words": "He was rude on the phone", "once": "owner-0003"})
	r = owner.must("POST", path, map[string]any{"rev": r["request"].(map[string]any)["rev"], "do": "wrote", "words": "Breakfast is open too.", "once": "owner-0004"})
	if sms := box.one(t, "/help"); !strings.Contains(sms, page+"/help") || strings.Contains(sms, "9am") {
		t.Fatal("one SMS until it is opened, with the link and not the words:", sms)
	}
	if !strings.Contains(getPage(t, ts.URL+page), "You have an answer") {
		t.Error("the booking page should say there is an answer")
	}
	guestPage = getPage(t, ts.URL+page+"/help")
	if !strings.Contains(guestPage, "Yes, from 9am.") || strings.Contains(guestPage, "rude") {
		t.Fatal("the answer is for the guest, the note is not")
	}
	clock.move(time.Minute)

	// Sorted out, then not: it opens again, and nothing about the booking moved.
	r = owner.must("POST", path, map[string]any{"rev": r["request"].(map[string]any)["rev"], "do": "resolved", "words": "See you then.", "once": "owner-0005"})
	eventually(t, "a second SMS, now that the first was read", func() bool { return len(box.with("/help")) == 2 })
	if c := postHelp(t, ts.URL+page+"/help", url.Values{"code": {code}, "do": {"wrote"}, "words": {"The gate was locked"}, "once": {"guest-00001"}}); c != 303 {
		t.Fatal(c)
	}
	if s := owner.must("GET", path, nil)["request"].(map[string]any); s["status"] != "waiting_hotel" {
		t.Fatal("it should be open again", s)
	}
	if b := staff.must("GET", "/api/v1/bookings/"+ref, nil)["booking"].(map[string]any); b["status"] != "confirmed" {
		t.Fatal("asking for help changed the booking", b)
	}
	// Closed by the guest: only a private note may be added.
	if c := postHelp(t, ts.URL+page+"/help", url.Values{"code": {code}, "do": {"solved"}, "once": {"guest-00002"}}); c != 303 {
		t.Fatal(c)
	}
	rev = owner.must("GET", path, nil)["request"].(map[string]any)["rev"]
	if c, _ := owner.call("POST", path, map[string]any{"rev": rev, "do": "wrote", "words": "again", "once": "owner-0006"}); c != 400 {
		t.Fatal("a closed request took a message", c)
	}
	owner.must("POST", path, map[string]any{"rev": rev, "do": "note", "words": "Gate key fixed", "once": "owner-0007"})
}

// Support at ghms.ng reads a request only after the guest asked, which they
// can do only once the hotel is late; finance staff never can (T188).
func TestGuestAsksSupportWhenTheHotelIsLate(t *testing.T) {
	box, clock := newSMSBox(t), &testClock{t: time.Now()}
	dir := t.TempDir()
	ts, _ := transferCloud(t, dir, box, clock)
	if _, _, err := cloud.CreateAdminAccount(context.Background(), dir, adminEmail, adminPassword); err != nil {
		t.Fatal(err)
	}
	support := adminLogin(t, ts.URL)
	owner, _, rt := cloudHotel(t, ts, "palmcourt")
	_, page := helpStay(t, box, ts.URL, owner, "palmcourt", rt, "req-1", "Tolu Bakare")
	postHelp(t, ts.URL+page+"/help", url.Values{"about": {"refund"}, "words": {"Where is my money?"}, "once": {"guest-ask-1"}})
	req := owner.must("GET", "/owner/api/help", nil)["items"].([]any)[0].(map[string]any)["request"].(map[string]any)
	id, code := jsonText(req["id"]), req["code"].(string)
	up := url.Values{"code": {code}, "do": {"ghms_asked"}, "once": {"guest-up-01"}}
	if c := postHelp(t, ts.URL+page+"/help", up); c != 400 {
		t.Fatal("asked before the hotel was late", c)
	}
	if c, _ := support.call("GET", "/admin/api/help/"+id, nil); c != 404 {
		t.Fatal("support read it before being asked", c)
	}
	clock.move(25 * time.Hour)
	if !strings.Contains(getPage(t, ts.URL+page+"/help"), `value="ghms_asked"`) {
		t.Fatal("the guest should be offered it now")
	}
	if c := postHelp(t, ts.URL+page+"/help", up); c != 303 {
		t.Fatal(c)
	}
	if l := support.must("GET", "/admin/api/list/guesthelp", nil); l["total"] != float64(1) {
		t.Fatal(l)
	}
	one := support.must("GET", "/admin/api/help/"+id, nil)
	r := support.must("POST", "/admin/api/help/"+id, map[string]any{"rev": one["request"].(map[string]any)["rev"], "do": "wrote", "words": "We have called the hotel.", "once": "admin-0001"})
	if strings.Contains(fmt.Sprint(r["log"]), adminEmail) {
		t.Error("the admin's email is shown")
	}
	p := getPage(t, ts.URL+page+"/help")
	if !strings.Contains(p, "We have called the hotel.") || !strings.Contains(p, "support") || strings.Contains(p, adminEmail) {
		t.Error("the guest should see support's answer, without the person's email")
	}
	if !strings.Contains(fmt.Sprint(owner.must("GET", "/owner/api/help/"+id, nil)["log"]), "We have called the hotel.") {
		t.Error("the hotel should see it too")
	}
}

// Limits: three open requests on a booking, twenty messages a day.
func TestGuestHelpLimits(t *testing.T) {
	box, clock := newSMSBox(t), &testClock{t: time.Now()}
	ts, _ := transferCloud(t, t.TempDir(), box, clock)
	owner, _, rt := cloudHotel(t, ts, "palmcourt")
	_, page := helpStay(t, box, ts.URL, owner, "palmcourt", rt, "req-1", "Tolu Bakare")
	ask := func(i int, about, words string) int {
		return postHelp(t, ts.URL+page+"/help", url.Values{"about": {about}, "words": {words}, "once": {fmt.Sprintf("limit-%04d", i)}})
	}
	for i, x := range []struct{ about, words string }{{"money", "x"}, {"other", " "}, {"other", strings.Repeat("a", 1001)}} {
		if c := ask(i, x.about, x.words); c != 400 {
			t.Errorf("%q %.5q was taken: %d", x.about, x.words, c)
		}
	}
	for i := range 4 {
		want := http.StatusSeeOther
		if i == 3 {
			want = 400
		}
		if c := ask(10+i, "other", "Question"); c != want {
			t.Fatalf("request %d: %d, want %d", i+1, c, want)
		}
	}
	if c := ask(20, "other", "Too many from one address"); c != 400 && c != http.StatusTooManyRequests {
		t.Fatal(c)
	}
}

// A cancelled booking says so on the guest's page, and never "Paid in full"
// when the hotel owes the guest (T188).
func TestBookingPageTellsTheTruthAfterCancelling(t *testing.T) {
	box, clock := newSMSBox(t), &testClock{t: time.Now()}
	ts, _ := transferCloud(t, t.TempDir(), box, clock)
	owner, staff, rt := cloudHotel(t, ts, "palmcourt")
	ref, page := helpStay(t, box, ts.URL, owner, "palmcourt", rt, "req-1", "Tolu Bakare")
	if p := getPage(t, ts.URL+page); !strings.Contains(p, "Paid in full") {
		t.Fatal("paid, and not said")
	}
	staff.must("POST", "/api/v1/bookings/"+ref+"/cancel", map[string]any{})
	p := getPage(t, ts.URL+page)
	for _, want := range []string{"<strong>Cancelled</strong>", "To be given back to you", "₦90,000"} {
		if !strings.Contains(p, want) {
			t.Errorf("the page should say %q", want)
		}
	}
	for _, no := range []string{"Paid in full", "Show this at the front desk", "I need to cancel"} {
		if strings.Contains(p, no) {
			t.Errorf("the page still says %q", no)
		}
	}
	staff.must("POST", "/api/v1/bookings/"+ref+"/folio", map[string]any{"kind": "refund", "method": "transfer", "amount_kobo": 3000000, "description": "Refund", "request_id": "refund-1"})
	if p := getPage(t, ts.URL+page); !strings.Contains(p, "To be given back to you") || !strings.Contains(p, "₦60,000") {
		t.Error("after part of the money is back, the page should show what is still owed")
	}
	staff.must("POST", "/api/v1/bookings/"+ref+"/folio", map[string]any{"kind": "refund", "method": "transfer", "amount_kobo": 6000000, "description": "Refund", "request_id": "refund-2"})
	if p := getPage(t, ts.URL+page); !strings.Contains(p, "Refund: Bank transfer") || strings.Contains(p, "To be given back") || strings.Contains(p, "Paid in full") {
		t.Error("after the refund is recorded the page should show it and nothing owed")
	}
}

// A lost booking code: the page says the same whoever asks, only the number
// on the booking gets the link, and once a day (T188).
func TestLostBookingCode(t *testing.T) {
	box, clock := newSMSBox(t), &testClock{t: time.Now()}
	ts, _ := transferCloud(t, t.TempDir(), box, clock)
	owner, staff, rt := cloudHotel(t, ts, "palmcourt")
	ref, page := helpStay(t, box, ts.URL, owner, "palmcourt", rt, "req-1", "Tolu Bakare")
	ask := func(phone string) (int, string) {
		res, err := http.PostForm(ts.URL+"/h/palmcourt/d", url.Values{"do": {"lost"}, "phone": {phone}})
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		return res.StatusCode, regexp.MustCompile(`value="[^"]*"`).ReplaceAllString(readAll(res), "")
	}
	if !strings.Contains(getPage(t, ts.URL+"/h/palmcourt/"), "Find my booking") {
		t.Error("the hotel's page should lead to it")
	}
	c1, known := ask("+234 803 123 4567") // as abroad; booked with 0803 123 4567
	c2, unknown := ask("0809 999 9999")
	if c1 != 200 || c2 != 200 || known != unknown {
		t.Fatal("the answer gives away who is staying")
	}
	if c, _ := ask("123"); c != 400 {
		t.Error("not a phone number", c)
	}
	if sms := box.one(t, "See it here"); !strings.Contains(sms, page) || !strings.Contains(sms, ref) {
		t.Fatal(sms)
	}
	ask("08031234567")
	time.Sleep(300 * time.Millisecond)
	box.one(t, "See it here") // still one today
	box.mu.Lock()
	for _, m := range box.got {
		if strings.Contains(m["to"], "8099999999") {
			t.Error("a stranger's number was texted")
		}
	}
	box.mu.Unlock()
	staff.must("POST", "/api/v1/bookings/"+ref+"/cancel", map[string]any{})
	clock.move(24 * time.Hour)
	ask("08031234567")
	time.Sleep(300 * time.Millisecond)
	box.one(t, "See it here") // a cancelled booking isn't sent
}
