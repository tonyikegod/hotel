package e2e

import (
	"bytes"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"hms/internal/cloud"
)

// roomsForm posts /rooms/book and gives the status, the page and where it
// sends the guest.
func roomsForm(t *testing.T, public string, f url.Values) (int, string, string) {
	t.Helper()
	r, err := noRedirect().PostForm(public+"/rooms/book", f)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	body, _ := io.ReadAll(r.Body)
	return r.StatusCode, html.UnescapeString(string(body)), r.Header.Get("Location")
}

func groupCode(t *testing.T, page string) string {
	t.Helper()
	m := regexp.MustCompile(`class="ref">(GR-[A-Z0-9]{6})<`).FindStringSubmatch(page)
	if m == nil || !strings.Contains(page, "Booking confirmed") {
		t.Fatalf("not confirmed: %s", page)
	}
	return m[1]
}

// roomsFixture is a cloud hotel with two doubles (₦45,000) and a suite
// (₦75,000, sleeps 4), and a form for a double and the suite, two nights.
func roomsFixture(t *testing.T) (fake *fakePaystack, owner, staff *client, public string, f url.Values) {
	fake = newFakePaystack(t)
	ts, _ := startCloudWith(t, t.TempDir(), func(c *cloud.Config) {
		c.Paystack = &cloud.Paystack{Secret: "sk_test_platform", BaseURL: fake.srv.URL}
	})
	owner, staff, rt := cloudHotel(t, ts, "palms")
	owner.must("POST", "/owner/api/settings", map[string]any{"pay_online": true, "paystack_subaccount": "ACCT_palms"})
	staff.must("POST", "/api/v1/rooms", map[string]any{"number": "102", "room_type_id": rt["id"], "active": true})
	suite := staff.must("POST", "/api/v1/room-types", map[string]any{"name": "Family Suite", "rate_kobo": 7500000, "sell_online": true, "capacity": 4})
	staff.must("POST", "/api/v1/rooms", map[string]any{"number": "201", "room_type_id": suite["id"], "active": true})
	in, out := stayIn(8)
	return fake, owner, staff, ts.URL + "/h/palms", url.Values{"n": {"2"}, "type": {fmt.Sprint(rt["id"]), fmt.Sprint(suite["id"])}, "adults": {"1", "2"}, "children": {"0", "1"},
		"check_in": {in}, "check_out": {out}, "request_id": {"rooms-1"}, "quoted_kobo": {"24000000"},
		"name": {"Example Guest"}, "phone": {"08030000000"}, "email": {"guest@example.com"}, "pay": {"hotel"}}
}

// The page prices each room, says what is wrong with one that can't be had,
// and lets nobody book until every room can be.
func TestRoomsPagePricesEachRoom(t *testing.T) {
	_, owner, _, public, f := roomsFixture(t)
	see := func(change func(url.Values)) string {
		q := url.Values{}
		for _, k := range []string{"n", "type", "adults", "children", "check_in", "check_out"} {
			q[k] = append([]string(nil), f[k]...)
		}
		change(q)
		return html.UnescapeString(getPage(t, public+"/rooms?"+q.Encode()))
	}
	page := see(func(url.Values) {})
	for _, want := range []string{"Room 1: Deluxe Room", "Room 2: Family Suite", "₦90,000", "₦150,000", "₦240,000", "Pay now", "2 adults, 1 child", "Cancel", "Free to cancel until", "Price of each night"} {
		if !strings.Contains(strings.ReplaceAll(page, "cancel more", "Cancel more"), want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(page, "<script") || strings.Contains(page, `value="transfer"`) || !strings.Contains(page, `content="noindex"`) || len(page) > 30000 {
		t.Error("the page should be small, private and without script or bank transfer:", len(page))
	}
	for name, bad := range map[string]string{
		"Too small: it sleeps 2":        see(func(q url.Values) { q["adults"] = []string{"3", "1"} }),
		"Only 1 left of this kind":      see(func(q url.Values) { q["type"] = []string{f["type"][1], f["type"][1]} }),
		"Choose another kind of room":   see(func(q url.Values) { q["type"] = []string{"999", f["type"][1]} }),
		"No free room for these guests": see(func(q url.Values) { q["n"], q["type"] = []string{"4"}, nil }),
	} {
		if !strings.Contains(bad, name) || strings.Contains(bad, "/rooms/book") {
			t.Errorf("%q should be said, with nothing to book yet", name)
		}
	}
	if r, _ := http.Get(public + "/rooms?n=6"); r.StatusCode != 400 {
		t.Error("six rooms:", r.StatusCode)
	}
	if r, _ := http.Get(public + "/rooms?check_in=2099-01-01&check_out=2100-01-02"); r.StatusCode != 400 {
		t.Error("a year's stay:", r.StatusCode)
	} else if b, _ := io.ReadAll(r.Body); !bytes.Contains(b, []byte("Check these dates")) {
		t.Error("the guest can't change the dates")
	}
	// The hotel's page leads here, and shares out a party no room can sleep.
	home := html.UnescapeString(getPage(t, public+"/"))
	big := html.UnescapeString(getPage(t, public+"/?adults=5&children=1"))
	if !strings.Contains(home, "Book 2 to 5 rooms together") || !strings.Contains(big, "No single room sleeps 6 guests") {
		t.Fatal("the hotel page should offer several rooms")
	}
	link := regexp.MustCompile(`href="(/h/palms/rooms\?[^"]+)"`).FindStringSubmatch(big)
	if link == nil || !strings.Contains(link[1], "adults=3&adults=2&") || !strings.Contains(link[1], "children=0&children=1") {
		t.Fatal(link)
	}
	owner.must("POST", "/owner/api/settings", map[string]any{"booking_enabled": false})
	if shut := see(func(url.Values) {}); strings.Contains(shut, "/rooms/book") || !strings.Contains(shut, "switched online booking off") {
		t.Error("a closed hotel takes no booking")
	}
}

func TestSeveralRoomsPaidAtTheHotel(t *testing.T) {
	_, owner, staff, public, f := roomsFixture(t)
	refuse := func(want int, words string, change func()) {
		t.Helper()
		keep := url.Values{}
		for k, v := range f {
			keep[k] = append([]string(nil), v...)
		}
		change()
		code, page, _ := roomsForm(t, public, f)
		if code != want || !strings.Contains(page, words) || strings.Contains(page, "Booking confirmed") {
			t.Errorf("got %d, want %d and %q", code, want, words)
		}
		f = keep
	}
	refuse(400, "check your rooms", func() { f["adults"] = []string{"1"} })
	refuse(400, "payment method", func() { f.Set("pay", "transfer") })
	refuse(400, "payment method", func() { f.Del("quoted_kobo") })
	refuse(409, "price has changed", func() { f.Set("quoted_kobo", "23999999") })
	refuse(400, "sleeps up to 2", func() { f["adults"] = []string{"3", "1"} })
	refuse(409, "No room was booked", func() { f["type"], f["adults"] = []string{f["type"][1], f["type"][1]}, []string{"1", "1"} })
	if list := owner.callList(t, "/owner/api/bookings?from="+f.Get("check_in")+"&to="+f.Get("check_out")); len(list) != 0 {
		t.Fatalf("a refused booking left rooms behind: %v", list)
	}

	f["guest"], f["arrival"], f["request"] = []string{"", "Second Guest"}, []string{"18:00"}, []string{"Rooms close together"}
	code, page, _ := roomsForm(t, public, f)
	if code != 200 || !strings.Contains(page, "<strong>Family Suite</strong>") || !strings.Contains(page, "Second Guest") || !strings.Contains(page, "Free to cancel until") || !strings.Contains(page, "₦240,000") {
		t.Fatal(code, page)
	}
	ref := groupCode(t, page)
	// The same form again gives the same booking, not two more rooms.
	if _, again, _ := roomsForm(t, public, f); groupCode(t, again) != ref {
		t.Fatal("a repeat booked again")
	}
	rooms := owner.callList(t, "/owner/api/bookings?code="+ref)
	if len(rooms) != 2 {
		t.Fatalf("the owner finds %d rooms by the code", len(rooms))
	}
	var due float64
	for _, r := range rooms {
		one := staff.must("GET", "/api/v1/bookings/"+r.(map[string]any)["ref"].(string), nil)
		due += one["balance_kobo"].(float64)
		if one["booking"].(map[string]any)["status"] != "confirmed" {
			t.Fatal(one)
		}
	}
	if due != 24000000 {
		t.Fatal("the bills should add up to the total:", due)
	}
	// The front desk reads what the guest told us.
	group := fmt.Sprint(rooms[0].(map[string]any)["group_id"])
	if g := staff.must("GET", "/api/v1/groups/"+group, nil); !strings.Contains(fmt.Sprint(g), "Arriving about 18:00. Guest asks: Rooms close together") {
		t.Fatal(g)
	}
	// The stay for the guest's own calendar, and what others may be told.
	manage := regexp.MustCompile(`href="[^"]*(/r/[A-Z0-9a-z]+)/stay.ics"`).FindStringSubmatch(page)
	if manage == nil {
		t.Fatal("no calendar link")
	}
	cal := getPage(t, owner.base+manage[1]+"/stay.ics")
	if !strings.HasPrefix(cal, "BEGIN:VCALENDAR\r\n") || !strings.Contains(cal, "DTSTART;VALUE=DATE:"+strings.ReplaceAll(f.Get("check_in"), "-", "")) || !strings.Contains(strings.ReplaceAll(cal, "\r\n ", ""), ref) {
		t.Fatal(cal)
	}
	tell := regexp.MustCompile(`href="(https://wa.me/[^"]+)"`).FindStringSubmatch(page)
	if tell == nil || strings.Contains(tell[1], ref) || strings.Contains(tell[1], "/r/") {
		t.Fatal("the message for others must not carry the code or the private link:", tell)
	}
	if r, _ := http.Get(owner.base + "/r/NOTATOKEN/stay.ics"); r.StatusCode != 404 {
		t.Fatal(r.StatusCode)
	}
	// The guest finds it at the front desk card with the six letters alone,
	// and the receipt can ask to cancel all of it.
	r, err := noRedirect().PostForm(public+"/d", url.Values{"code": {ref[3:]}, "phone": {"08030000000"}})
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	_, token, ok := strings.Cut(r.Header.Get("Location"), "/receipt/")
	if !ok {
		t.Fatal("booking not found by its code", r.StatusCode, r.Header)
	}
	receipt := html.UnescapeString(getPage(t, owner.base+"/r/"+token))
	if !strings.Contains(receipt, ref) || !strings.Contains(receipt, "₦240,000") || !strings.Contains(receipt, "I need to cancel") {
		t.Fatal(receipt)
	}
	if r, err := noRedirect().PostForm(public+"/d", url.Values{"code": {ref}, "phone": {"08039999999"}}); err != nil || strings.Contains(r.Header.Get("Location"), "/receipt/") {
		t.Fatal("found with someone else's phone")
	}
	if _, err := http.PostForm(owner.base+"/r/"+token+"/cancel", url.Values{"why": {"Plans changed"}}); err != nil {
		t.Fatal(err)
	}
	if asked := owner.callList(t, "/owner/api/cancel-requests"); len(asked) != 1 || asked[0].(map[string]any)["ref"] != ref {
		t.Fatal(asked)
	}
}

func TestSeveralRoomsPaidOnline(t *testing.T) {
	fake, owner, staff, public, f := roomsFixture(t)
	f.Set("pay", "online")
	f.Set("email", "")
	if code, _, _ := roomsForm(t, public, f); code != 400 {
		t.Fatal("paying online needs an email", code)
	}
	f.Set("email", "guest@example.com")
	code, _, to := roomsForm(t, public, f)
	ref := strings.TrimPrefix(to, fake.srv.URL+"/checkout/")
	if code != 303 || ref == to {
		t.Fatal(code, to)
	}
	if code, page, _ := roomsForm(t, public, f); code != 409 || !strings.Contains(page, "already started") {
		t.Fatal("a repeat must not start a second payment", code)
	}
	pays := ownerPayments(t, owner)
	if len(pays) != 1 || pays[0]["amount_kobo"] != float64(24000000) {
		t.Fatal(pays)
	}
	group := pays[0]["booking_ref"].(string)
	// Too little money confirms nothing.
	fake.pay(ref)
	fake.mu.Lock()
	fake.txns[ref].Amount = 9000000
	fake.mu.Unlock()
	sendWebhook(t, owner.base, fake, ref)
	if paymentStatus(t, owner, ref) != "pending" {
		t.Fatal("part of the price settled the whole booking")
	}
	fake.mu.Lock()
	fake.txns[ref].Amount = 24000000
	fake.mu.Unlock()
	for range 3 {
		sendWebhook(t, owner.base, fake, ref)
	}
	eventually(t, "the rooms are confirmed", func() bool { return paymentStatus(t, owner, ref) == "confirmed" })
	page := getPage(t, public+"/pay/return?reference="+url.QueryEscape(ref))
	if groupCode(t, page) != group || !strings.Contains(page, "Paid online") {
		t.Fatal(page)
	}
	var paid, due float64
	for _, r := range owner.callList(t, "/owner/api/bookings?code="+group) {
		one := staff.must("GET", "/api/v1/bookings/"+r.(map[string]any)["ref"].(string), nil)
		paid += one["payments_kobo"].(float64)
		due += one["balance_kobo"].(float64)
	}
	if paid != 24000000 || due != 0 {
		t.Fatal("paid", paid, "left", due)
	}
}

// oldPC is a hotel PC from before several rooms could be booked together: it
// has never heard of the call.
type oldPC struct{ next http.RoundTripper }

func (o oldPC) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := o.next.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	b = bytes.ReplaceAll(b, []byte(`"hold_rooms"`), []byte(`"not_known_yet"`))
	resp.Body, resp.ContentLength = io.NopCloser(bytes.NewReader(b)), int64(len(b))
	resp.Header.Del("Content-Length")
	return resp, err
}

func TestSeveralRoomsAtAHotelWithItsOwnPC(t *testing.T) {
	ts, _ := startCloud(t)
	code := signup(t, ts.URL, "grandview", "edge")
	dir := t.TempDir()
	pc := startEdgeWith(t, dir, ts.URL, code, &http.Client{Timeout: 5 * time.Second, Transport: oldPC{http.DefaultTransport}})
	desk := &client{t: t, base: pc.http.URL}
	desk.token = desk.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "admin-password"})["token"].(string)
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Deluxe", "rate_kobo": 4500000, "capacity": 2, "sell_online": true})
	for _, n := range []string{"201", "202", "203"} {
		desk.must("POST", "/api/v1/rooms", map[string]any{"number": n, "room_type_id": rt["id"], "active": true})
	}
	in, out := stayIn(10)
	public, id := ts.URL+"/h/grandview", fmt.Sprint(rt["id"])
	f := url.Values{"n": {"2"}, "type": {id, id}, "adults": {"2", "1"}, "children": {"0", "0"}, "check_in": {in}, "check_out": {out},
		"request_id": {"pc-1"}, "quoted_kobo": {"18000000"}, "name": {"Example Guest"}, "phone": {"08030000000"}, "pay": {"hotel"}}
	ready := func() bool {
		r, err := http.Get(public + "/rooms?check_in=" + in + "&check_out=" + out)
		if err != nil {
			return false
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return bytes.Contains(b, []byte("/rooms/book"))
	}
	eventually(t, "rooms on the site", ready)
	if code, page, _ := roomsForm(t, public, f); code != 400 || !strings.Contains(page, "needs an update") || !strings.Contains(page, "No room was booked") {
		t.Fatal("an older hotel PC should be refused in plain words", code)
	}
	count := func() int { return len(desk.callList(t, "/api/v1/bookings?from="+in+"&to="+out)) }
	if count() != 0 {
		t.Fatal("rooms were held")
	}
	// The hotel PC is updated: same data, new program.
	pc.stop()
	pc = startEdge(t, dir, "", "")
	desk.base = pc.http.URL
	eventually(t, "the updated PC takes the booking", func() bool {
		time.Sleep(time.Second)
		code, page, _ := roomsForm(t, public, f)
		return code == 200 && groupCode(t, page) != ""
	})
	if count() != 2 {
		t.Fatal("the hotel PC has", count(), "rooms booked")
	}
	// Offline, nothing is booked or queued.
	pc.stop()
	eventually(t, "booking pauses", func() bool {
		return strings.Contains(getPage(t, public+"/rooms"), "paused because the hotel")
	})
	f.Set("request_id", "pc-2")
	if code, page, _ := roomsForm(t, public, f); code != 503 || strings.Contains(page, "Booking confirmed") {
		t.Fatal("booked while the hotel is offline", code)
	}
}
