package e2e

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"hms/internal/cloud"
)

// A receipt is a picture of one moment. What happens afterwards (another
// payment, a refund, checking out, a new logo, a new private link, the link
// ending) must never make a genuine one look false; and the page must say
// what it said then and what the hotel's records say now (T242).
func TestAGenuineReceiptStaysGenuine(t *testing.T) {
	box, clock := newSMSBox(t), &testClock{t: time.Now()}
	ts, _ := startCloudWith(t, t.TempDir(), func(c *cloud.Config) {
		c.Now, c.LinkDays = clock.now, 30
		c.SMS = &cloud.Termii{APIKey: "TK", Sender: "ghms", Channel: "dnd", BaseURL: box.srv.URL}
	})
	owner, staff, _ := cloudHotel(t, ts, "later")
	cloudHotel(t, ts, "otherhotel")
	owner.must("POST", "/owner/api/receipt-sms", map[string]any{"on": true})
	rooms := staff.callList(t, "/api/v1/rooms")
	today := staff.must("GET", "/api/v1/me", nil)["today"].(string)
	b := staff.must("POST", "/api/v1/bookings", map[string]any{"room_id": rooms[0].(map[string]any)["id"], "check_in": today, "check_out": addDate(t, today, 2),
		"check_in_now": true, "guest": map[string]any{"name": "Private Person", "phone": "08031234567"}})
	ref := b["ref"].(string)
	pay := func(kind string, kobo int) map[string]any {
		t.Helper()
		f := staff.must("POST", "/api/v1/bookings/"+ref+"/folio", map[string]any{"kind": kind, "method": "cash", "amount_kobo": kobo, "description": "x"})
		return f
	}
	pay("payment", 2000000)
	lines := staff.must("GET", "/api/v1/bookings/"+ref, nil)
	lineID := regexp.MustCompile(`"id":(\d+),[^{}]*"kind":"payment"|"kind":"payment"[^{}]*"id":(\d+)`).FindStringSubmatch(jsonText(lines))
	if lineID == nil {
		t.Fatalf("no payment line in %s", jsonText(lines))
	}
	id := lineID[1] + lineID[2]

	// The desk's receipt for that payment, and the guest's own receipt.
	res, _ := send(t, "POST", staff.base+"/api/v1/bookings/"+ref+"/receipts/"+id+"/pdf?paper=80", "", staff.token, "", []byte("{}"))
	desk := res.Header.Get("X-Receipt-Verification")
	private := regexp.MustCompile(`http\S+/r/[A-Z2-9]{12}`).FindString(box.one(t, "received N20,000 for booking "+ref))
	if desk == "" || private == "" {
		t.Fatalf("receipts: %q %q", desk, private)
	}
	guest := func() (url, print string) {
		t.Helper()
		page := getPage(t, private)
		u := regexp.MustCompile(`href="([^"]+/v/[^"]+)"`).FindStringSubmatch(page)
		f := regexp.MustCompile(`class="fp">([0-9A-F]{16})<`).FindStringSubmatch(page)
		if u == nil || f == nil {
			t.Fatal("no verification on the receipt")
		}
		return u[1], f[1]
	}
	first, print := guest()
	check := func(what, url string, want ...string) string {
		t.Helper()
		res, page := send(t, "GET", url, "", "", "", nil)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s: a genuine receipt is refused (%d)", what, res.StatusCode)
		}
		for _, w := range want {
			if !strings.Contains(page, w) {
				t.Errorf("%s: the page lacks %q", what, w)
			}
		}
		for _, secret := range []string{"Private Person", "08031234567", "2348031234567", private} {
			if strings.Contains(page, secret) {
				t.Errorf("%s: shows %q", what, secret)
			}
		}
		return page
	}
	const same, moved = "Nothing has changed since", "has changed since"
	check("fresh, guest", first, print, "₦20,000", same)
	check("fresh, desk", desk, "₦20,000", same)

	// The room is left and the hotel has a new logo: the money is the same.
	png := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	staff.call("POST", "/api/v1/invoice-settings", map[string]any{"header": "New header", "footer": "New footer", "logo": "data:image/png;base64," + png})
	if again, fp := guest(); again != first || fp != print {
		t.Error("the same bill should give the same receipt")
	}
	check("after a new look, guest", first, print, "₦20,000", same)

	// A second payment: the first receipts stay true, and say so.
	pay("payment", 1000000)
	check("second payment, desk", desk, "₦20,000", same)
	check("second payment, guest", first, print, "₦20,000", "₦30,000", moved)
	second, _ := guest()
	if second == first {
		t.Error("a new bill gives a new receipt")
	}
	check("second receipt", second, "₦30,000", same)

	// Money goes back.
	pay("refund", 500000)
	check("refund, first guest receipt", first, "₦20,000", "₦25,000", moved)
	check("refund, desk", desk, "₦20,000", same)

	// The desk's payment is voided: genuine, but no longer standing.
	staff.must("POST", "/api/v1/bookings/"+ref+"/folio/"+id+"/void", map[string]any{"reason": "wrong guest"})
	check("voided, desk", desk, "₦20,000", "void", moved)

	// Made-up, copied and misplaced codes. Make sure the deliberate
	// signature mutations actually change the randomly generated codes.
	guestSuffix := "_"
	if strings.HasSuffix(first, guestSuffix) {
		guestSuffix = "A"
	}
	deskSuffix := "zzz"
	if strings.HasSuffix(desk, deskSuffix) {
		deskSuffix = "aaa"
	}
	for _, bad := range []string{first + "A", first[:len(first)-1] + guestSuffix, strings.Replace(first, ref, "AAAA-1111", 1),
		strings.Replace(desk, "/h/later/", "/h/otherhotel/", 1), desk[:len(desk)-3] + deskSuffix, ts.URL + "/v/1." + ref, ts.URL + "/v/...", ts.URL + "/v/1." + ref + ".9999.aaaaaaaaaaaaaaaa"} {
		if bad == first || bad == desk {
			t.Fatal("invalid-code fixture did not change the genuine receipt")
		}
		if res, page := send(t, "GET", bad, "", "", "", nil); res.StatusCode != http.StatusNotFound || strings.Contains(page, "20,000") {
			t.Errorf("%s: %d", bad, res.StatusCode)
		}
	}

	// Long after the stay the private link has ended; the paper is still
	// genuine, and the page says what it said without opening the booking.
	clock.move(400 * 24 * time.Hour)
	if res, _ := http.Get(private); res.StatusCode != http.StatusGone {
		t.Fatalf("the private link should have ended: %d", res.StatusCode)
	}
	old := check("a year later", first, print, "₦20,000")
	if strings.Contains(old, "₦25,000") {
		t.Error("shows today's bill of a booking whose link has ended")
	}
}
