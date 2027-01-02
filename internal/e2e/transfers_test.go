package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"hms/internal/cloud"
)

// smsBox is a fake Termii that keeps messages and can be taken down.
type smsBox struct {
	mu   sync.Mutex
	got  []map[string]string
	down bool
	srv  *httptest.Server
}

func newSMSBox(t *testing.T) *smsBox {
	b := &smsBox{}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]string
		json.NewDecoder(r.Body).Decode(&m)
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.down {
			w.WriteHeader(503)
			return
		}
		b.got = append(b.got, m)
		w.Write([]byte(`{"message_id":"1"}`))
	}))
	t.Cleanup(b.srv.Close)
	return b
}

func (b *smsBox) set(down bool) { b.mu.Lock(); b.down = down; b.mu.Unlock() }

// with lists the messages containing a text.
func (b *smsBox) with(text string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for _, m := range b.got {
		if strings.Contains(m["sms"], text) {
			out = append(out, m["sms"])
		}
	}
	return out
}

func (b *smsBox) one(t *testing.T, text string) string {
	t.Helper()
	eventually(t, "SMS with "+text, func() bool { return len(b.with(text)) > 0 })
	time.Sleep(100 * time.Millisecond)
	list := b.with(text)
	if len(list) != 1 || len(list[0]) > 160 {
		t.Fatalf("want one SMS of 160 characters or fewer with %q: %q", text, list)
	}
	return list[0]
}

func transferCloud(t *testing.T, dir string, box *smsBox, clock *testClock) (*httptest.Server, *cloud.Server) {
	return startCloudWith(t, dir, func(c *cloud.Config) {
		c.Now = clock.now
		c.SMS = &cloud.Termii{APIKey: "TK", Sender: "ghms", Channel: "dnd", BaseURL: box.srv.URL}
	})
}

const nuban = "0123456789"

// takesTransfers sets up a hotel's bank account in the owner dashboard.
func takesTransfers(t *testing.T, owner *client) {
	t.Helper()
	a := map[string]any{"enabled": true, "bank": "Zenith Bank", "account_number": nuban, "account_name": "Palm Hotels Ltd", "hours": 2}
	if code, _ := owner.call("POST", "/owner/api/transfers/account", a); code != 400 {
		t.Fatal("a new bank account needs the password", code)
	}
	a["password"] = "owner-password"
	owner.must("POST", "/owner/api/transfers/account", a)
}

var noFollow = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// bookByTransfer sends the booking form and returns the guest's page address.
func bookByTransfer(t *testing.T, base, slug string, typeID any, in, out, request, name string) (int, string, string) {
	t.Helper()
	res, err := noFollow.PostForm(base+"/h/"+slug+"/book", url.Values{"request_id": {request}, "room_type_id": {fmt.Sprint(typeID)},
		"check_in": {in}, "check_out": {out}, "name": {name}, "phone": {"0803 123 4567"}, "pay": {"transfer"}})
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b := new(strings.Builder)
	fmt.Fprint(b, readAll(res))
	return res.StatusCode, res.Header.Get("Location"), b.String()
}

func readAll(res *http.Response) string {
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := res.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			return b.String()
		}
	}
}

func transferItems(owner *client) []map[string]any {
	var out []map[string]any
	for _, x := range owner.must("GET", "/owner/api/transfers", nil)["items"].([]any) {
		out = append(out, x.(map[string]any))
	}
	return out
}

func stayIn(days int) (string, string) {
	return time.Now().AddDate(0, 0, days).Format("2006-01-02"), time.Now().AddDate(0, 0, days+2).Format("2006-01-02")
}

// cloudHotel is a hotel without its own PC, with one room at ₦45,000.
func cloudHotel(t *testing.T, ts *httptest.Server, slug string) (owner, staff *client, rt map[string]any) {
	signup(t, ts.URL, slug, "cloud")
	owner = ownerLogin(t, ts.URL, slug)
	staff = staffLogin(t, ts.URL+"/h/"+slug+"/staff", "admin", "owner-password")
	rt = staff.must("POST", "/api/v1/room-types", map[string]any{"name": "Deluxe Room", "rate_kobo": 4500000, "sell_online": true})
	staff.must("POST", "/api/v1/rooms", map[string]any{"number": "101", "room_type_id": rt["id"], "active": true})
	takesTransfers(t, owner)
	return
}

func TestBankTransferFromBookingToReceipt(t *testing.T) {
	box, clock := newSMSBox(t), &testClock{t: time.Now()}
	ts, s := transferCloud(t, t.TempDir(), box, clock)
	owner, staff, rt := cloudHotel(t, ts, "palmcourt")
	other, _, _ := cloudHotel(t, ts, "lagoonview")
	box.one(t, "account guests of Hotel palmcourt")
	in, out := stayIn(7)

	if p := getPage(t, ts.URL+"/h/palmcourt/"); !strings.Contains(p, `value="transfer"`) || strings.Contains(p, nuban) {
		t.Fatal("the page should offer a transfer, without showing the account to everyone")
	}
	// The form sent twice gives the same page and holds one room.
	code, page, _ := bookByTransfer(t, ts.URL, "palmcourt", rt["id"], in, out, "req-1", "Tolu Bakare")
	_, again, _ := bookByTransfer(t, ts.URL, "palmcourt", rt["id"], in, out, "req-1", "Tolu Bakare")
	if code != 303 || page != again || !strings.HasPrefix(page, "/h/palmcourt/pay/transfer/") {
		t.Fatal(code, page, again)
	}
	if code, _, _ := bookByTransfer(t, ts.URL, "palmcourt", rt["id"], in, out, "req-2", "Someone Else"); code != http.StatusConflict {
		t.Fatal("the held room was offered to someone else", code)
	}
	x := transferItems(owner)[0]
	ref := x["booking_ref"].(string)
	if len(transferItems(owner)) != 1 || x["state"] != "waiting" {
		t.Fatal(transferItems(owner))
	}
	p := getPage(t, ts.URL+page)
	for _, want := range []string{"Zenith Bank", nuban, "Palm Hotels Ltd", "₦90,000", ref, "I have paid", "noindex"} {
		if !strings.Contains(p, want) {
			t.Errorf("the guest's page lacks %q", want)
		}
	}
	link := regexp.MustCompile(`http\S+/t/\S+`).FindString(box.one(t, "to keep booking "+ref))
	if res, err := http.Get(link); err != nil || res.StatusCode != 200 || !strings.HasSuffix(res.Request.URL.Path, page) {
		t.Fatal("SMS link", link, err)
	}

	// "I have paid" opens WhatsApp to the hotel and tells the owner.
	for range 2 {
		res, _ := noFollow.Get(ts.URL + page + "/paid")
		if l := res.Header.Get("Location"); !strings.HasPrefix(l, "https://wa.me/234") || !strings.Contains(l, ref) {
			t.Fatal("WhatsApp link", l)
		}
	}
	if st := owner.must("GET", "/owner/api/status", nil); st["transfers_to_check"] != float64(1) {
		t.Fatal(st["transfers_to_check"])
	}
	if p := getPage(t, ts.URL+page); !strings.Contains(p, "We are checking for your") || strings.Contains(p, "Booking confirmed") {
		t.Fatal("the guest's word must not confirm the booking")
	}

	// Only this hotel's owner can answer, and not for more than is due.
	id := fmt.Sprint(x["id"])
	if code, _ := other.call("POST", "/owner/api/transfers/"+id+"/received", map[string]any{"amount_kobo": 9000000}); code != 404 {
		t.Fatal("another hotel's owner confirmed it", code)
	}
	if code, _ := owner.call("POST", "/owner/api/transfers/"+id+"/received", map[string]any{"amount_kobo": 9000001}); code != 400 {
		t.Fatal("more than is due", code)
	}
	var wg sync.WaitGroup // tapped several times at once, while the loop runs
	for range 5 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			owner.call("POST", "/owner/api/transfers/"+id+"/received", map[string]any{"amount_kobo": 9000000})
		}()
		go func() { defer wg.Done(); s.RunTransfers(context.Background()) }()
	}
	wg.Wait()
	if x := transferItems(owner)[0]; x["state"] != "confirmed" {
		t.Fatal(x)
	}
	f := staff.must("GET", "/api/v1/bookings/"+ref, nil)
	lines := f["lines"].([]any)
	if f["balance_kobo"] != float64(0) || len(lines) != 1 || lines[0].(map[string]any)["method"] != "transfer" || f["booking"].(map[string]any)["status"] != "confirmed" {
		t.Fatalf("the bill: %v", f)
	}

	// Issue a separate front-desk payment PDF from the recorded folio line.
	paymentID := fmt.Sprint(lines[0].(map[string]any)["id"])
	deskPDF, deskBody := send(t, "POST", staff.base+"/api/v1/bookings/"+ref+"/receipts/"+paymentID+"/pdf?paper=A4", "", staff.token, "", []byte("{}"))
	if deskPDF.StatusCode != http.StatusOK || !strings.HasPrefix(deskBody, "%PDF-") {
		t.Fatal("front desk receipt", deskPDF.StatusCode)
	}
	deskLink := deskPDF.Header.Get("X-Receipt-Verification")
	if deskLink == "" {
		t.Fatal("front desk receipt verification missing")
	}
	deskVerify, deskPage := send(t, "GET", deskLink, "", "", "", nil)
	if deskVerify.StatusCode != http.StatusOK || !strings.Contains(deskPage, "90,000") || strings.Contains(deskPage, "Tolu Bakare") {
		t.Fatal("front desk verification missing or leaking guest data")
	}

	sms := box.one(t, "booking "+ref+" confirmed")
	t.Log(sms)
	receipt := regexp.MustCompile(`http\S+/r/[A-Z2-9]{12}`).FindString(sms)
	if !strings.Contains(sms, "Paid N90,000") || receipt == "" {
		t.Fatal(sms)
	}
	// Without the address: the test server's port may be 40803 (T246).
	if p := strings.ReplaceAll(getPage(t, receipt), ts.Listener.Addr().String(), "here"); !strings.Contains(p, "Tolu Bakare") || !strings.Contains(p, "Bank transfer") || !strings.Contains(p, "₦90,000") || !strings.Contains(p, "noindex") || strings.Contains(p, "Left to pay") || strings.Contains(p, "0803") {
		t.Fatalf("receipt: %s", p)
	}
	res, _ := http.Get(receipt + "/receipt.pdf")
	pdf := readAll(res)
	if res.Header.Get("Content-Type") != "application/pdf" || !strings.Contains(res.Header.Get("Content-Disposition"), "receipt-"+ref+".pdf") || !strings.HasPrefix(pdf, "%PDF-") || !strings.Contains(pdf, "NGN 90,000") {
		t.Fatal("PDF", res.Header, len(pdf))
	}
	for _, format := range []struct {
		query, width, suffix string
	}{
		{"58", "/MediaBox[0 0 164.41 ", "-58mm.pdf"},
		{"80", "/MediaBox[0 0 226.77 ", "-80mm.pdf"},
		{"a4", "/MediaBox[0 0 595.28 ", ".pdf"},
	} {
		res, body := send(t, "GET", receipt+"/receipt.pdf?paper="+format.query, "", "", "", nil)
		if res.StatusCode != http.StatusOK || !strings.Contains(body, format.width) || !strings.Contains(res.Header.Get("Content-Disposition"), format.suffix) || res.Header.Get("Cache-Control") != "no-store" || res.Header.Get("Referrer-Policy") != "no-referrer" {
			t.Fatalf("PDF format %s: %d %v", format.query, res.StatusCode, res.Header)
		}
	}
	if page := getPage(t, receipt); !strings.Contains(page, "Share receipt on WhatsApp") || !strings.Contains(page, "https://wa.me/") || !strings.Contains(page, "paper=58") || !strings.Contains(page, "paper=80") || !strings.Contains(page, "no-referrer") {
		t.Fatal("receipt actions missing")
	}
	if bad, _ := send(t, "GET", receipt+"/receipt.pdf?paper=invalid", "", "", "", nil); bad.StatusCode != http.StatusBadRequest {
		t.Fatal("invalid receipt format", bad.StatusCode)
	}
	// A scan must open an independent, privacy-safe verification page.
	receiptPageHTML := getPage(t, receipt)
	match := regexp.MustCompile(`href="([^"]+/v/[^"]+)"`).FindStringSubmatch(receiptPageHTML)
	if len(match) != 2 || !strings.Contains(receiptPageHTML, "Scan to verify receipt") {
		t.Fatal("verification QR or link missing")
	}
	verified, check := send(t, "GET", match[1], "", "", "", nil)
	if verified.StatusCode != http.StatusOK || !strings.Contains(check, "GHMS · RECEIPT VERIFICATION") ||
		!strings.Contains(check, "₦90,000") || strings.Contains(check, "Tolu Bakare") ||
		strings.Contains(check, receipt) || verified.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("verification missing or exposed guest details", verified.StatusCode)
	}
	tampered := match[1] + "A"
	if forged, _ := send(t, "GET", tampered, "", "", "", nil); forged.StatusCode != http.StatusNotFound {
		t.Fatal("forged verification accepted", forged.StatusCode)
	}
	// A refund shows on the same receipt at once.
	staff.must("POST", "/api/v1/bookings/"+ref+"/folio", map[string]any{"kind": "refund", "amount_kobo": 1000000, "method": "transfer", "description": "Goodwill"})
	if p := getPage(t, receipt); !strings.Contains(p, "Refund: Bank transfer") || !strings.Contains(p, "Left to pay") || !strings.Contains(p, "₦10,000") {
		t.Fatal("the receipt should follow the bill")
	}
	if checked, body := send(t, "GET", match[1], "", "", "", nil); checked.StatusCode != http.StatusOK || !strings.Contains(body, "₦10,000") || check == body {
		t.Fatal("verification did not reflect the refund")
	}
	if res, _ := http.Get(ts.URL + "/r/ABCDEFGHJKMN"); res.StatusCode != 404 {
		t.Fatal("a made-up receipt", res.StatusCode)
	}
	if p := owner.must("GET", "/owner/api/status", nil); p["transfers_to_check"] != float64(0) {
		t.Fatal("still to check")
	}
}

func TestTransferDeadlinesAndLateMoney(t *testing.T) {
	box, clock := newSMSBox(t), &testClock{t: time.Now()}
	ts, s := transferCloud(t, t.TempDir(), box, clock)
	owner, staff, rt := cloudHotel(t, ts, "deadline")
	run := func() {
		t.Helper()
		if err := s.RunTransfers(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	free := func(in, out string) float64 {
		res, body := send(t, "GET", ts.URL+"/h/deadline/api/availability?check_in="+in+"&check_out="+out, "", "", "", nil)
		var v struct{ Options []struct{ Free float64 } }
		if json.Unmarshal([]byte(body), &v) != nil || len(v.Options) != 1 {
			t.Fatal(res.StatusCode, body)
		}
		return v.Options[0].Free
	}
	received := func(x map[string]any, kobo int) map[string]any {
		return owner.must("POST", "/owner/api/transfers/"+fmt.Sprint(x["id"])+"/received", map[string]any{"amount_kobo": kobo})
	}

	// Not paid in time: released, and the guest is told once.
	in, out := stayIn(5)
	_, page, _ := bookByTransfer(t, ts.URL, "deadline", rt["id"], in, out, "a", "Late Payer")
	run()
	if free(in, out) != 0 {
		t.Fatal("the room should be held")
	}
	clock.set(clock.now().Add(2*time.Hour + time.Minute))
	run()
	run()
	x := transferItems(owner)[0]
	if free(in, out) != 1 || x["state"] != "expired" {
		t.Fatal("should be released", x["state"])
	}
	box.one(t, "so the room was released")
	if p := getPage(t, ts.URL+page); !strings.Contains(p, "Don't pay now") || strings.Contains(p, nuban) {
		t.Fatal("a released booking must not show the account")
	}
	// The money came late and the room is still free: kept. Part of it: the rest stays owed.
	if x = received(x, 5000000); x["state"] != "confirmed" || free(in, out) != 0 {
		t.Fatal("late money", x)
	}
	if m := box.one(t, "Paid N50,000"); !strings.Contains(m, "N40,000 left to pay") {
		t.Fatal(m)
	}

	// Late money when the room has gone: a refund, never two guests in a room.
	in, out = stayIn(10)
	bookByTransfer(t, ts.URL, "deadline", rt["id"], in, out, "b", "Lost Room")
	clock.set(clock.now().Add(3 * time.Hour))
	run()
	public := &client{t: t, base: ts.URL + "/h/deadline"}
	public.must("POST", "/api/book", map[string]any{"room_type_id": rt["id"], "check_in": in, "check_out": out, "guest": map[string]string{"name": "Quick", "phone": "08030000001"}})
	if x = received(transferItems(owner)[0], 9000000); x["state"] != "refund_needed" {
		t.Fatal("no room left", x)
	}
	box.one(t, "arrived after the room was taken")

	// Reported as paid: kept past the deadline until the hotel answers.
	in, out = stayIn(15)
	_, page, _ = bookByTransfer(t, ts.URL, "deadline", rt["id"], in, out, "c", "Patient")
	noFollow.Get(ts.URL + page + "/paid")
	clock.set(clock.now().Add(5 * time.Hour))
	run()
	if x = transferItems(owner)[0]; x["state"] != "check" || free(in, out) != 0 {
		t.Fatal("a reported transfer must not be released by the clock", x["state"])
	}
	if x = owner.must("POST", "/owner/api/transfers/"+fmt.Sprint(x["id"])+"/not-received", map[string]any{}); x["state"] != "not_received" || free(in, out) != 1 {
		t.Fatal(x)
	}

	// The front desk can answer too; the guest hears the same way.
	in, out = stayIn(20)
	bookByTransfer(t, ts.URL, "deadline", rt["id"], in, out, "d", "Desk Guest")
	ref := transferItems(owner)[0]["booking_ref"].(string)
	for range 2 {
		staff.must("POST", "/api/v1/bookings/"+ref+"/transfer-received", map[string]any{"amount_kobo": 9000000})
	}
	run()
	run()
	if x = transferItems(owner)[0]; x["state"] != "confirmed" {
		t.Fatal(x)
	}
	box.one(t, "booking "+ref+" confirmed")
	if f := staff.must("GET", "/api/v1/bookings/"+ref, nil); f["balance_kobo"] != float64(0) || len(f["lines"].([]any)) != 1 || f["lines"].([]any)[0].(map[string]any)["staff_name"] != "Test Owner" {
		t.Fatalf("desk bill: %v", f["lines"])
	}
	// An ordinary booking has no transfer to confirm.
	if code, _ := staff.call("POST", "/api/v1/bookings/BK-NOPE/transfer-received", map[string]any{"amount_kobo": 1}); code != 404 {
		t.Fatal(code)
	}
}

// Messages wait in the database: the provider is down, the VPS restarts, and
// the guest still gets exactly one.
func TestGuestMessagesSurviveARestart(t *testing.T) {
	box, clock, dir := newSMSBox(t), &testClock{t: time.Now()}, t.TempDir()
	ts, s := transferCloud(t, dir, box, clock)
	_, staff, rt := cloudHotel(t, ts, "durable")
	in, out := stayIn(3)
	box.set(true)
	public := &client{t: t, base: ts.URL + "/h/durable"}
	ref := public.must("POST", "/api/book", map[string]any{"room_type_id": rt["id"], "check_in": in, "check_out": out, "guest": map[string]string{"name": "Ada", "phone": "08031234567"}})["ref"].(string)
	_ = staff
	time.Sleep(300 * time.Millisecond)
	if len(box.with(ref)) != 0 {
		t.Fatal("the provider is down")
	}
	ts.Close()
	s.Close()
	box.set(false)
	transferCloud(t, dir, box, clock)
	deadline := time.Now().Add(25 * time.Second)
	for len(box.with(ref)) == 0 && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	box.one(t, "booking "+ref+" confirmed")
}

// A hotel with its own PC: the owner confirms while it is offline and it
// finishes by itself; the desk confirms and the VPS texts the guest.
func TestBankTransferAtAHotelWithItsOwnPC(t *testing.T) {
	box, clock := newSMSBox(t), &testClock{t: time.Now()}
	ts, _ := transferCloud(t, t.TempDir(), box, clock)
	code := signup(t, ts.URL, "edgepay", "edge")
	dir := t.TempDir()
	pc := startEdge(t, dir, ts.URL, code)
	staff := staffLogin(t, pc.http.URL, "admin", "admin-password")
	rt := staff.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000, "sell_online": true})
	for _, n := range []string{"1", "2"} {
		staff.must("POST", "/api/v1/rooms", map[string]any{"number": n, "room_type_id": rt["id"], "active": true})
	}
	owner := ownerLogin(t, ts.URL, "edgepay")
	takesTransfers(t, owner)
	eventually(t, "hotel online", func() bool { return owner.must("GET", "/owner/api/status", nil)["booking_open"] == true })
	in, out := stayIn(4)
	book := func(id, name string) map[string]any {
		t.Helper()
		if code, _, body := bookByTransfer(t, ts.URL, "edgepay", rt["id"], in, out, id, name); code != 303 {
			t.Fatalf("%d %.800s", code, body)
		}
		return transferItems(owner)[0]
	}
	state := func(ref string) any {
		for _, x := range transferItems(owner) {
			if x["booking_ref"] == ref {
				return x["state"]
			}
		}
		return nil
	}

	first := book("e1", "Desk Confirms")
	ref := first["booking_ref"].(string)
	staff.must("POST", "/api/v1/bookings/"+ref+"/transfer-received", map[string]any{"amount_kobo": 5000000})
	eventually(t, "VPS notices", func() bool { return state(ref) == "confirmed" })
	box.one(t, "booking "+ref+" confirmed")

	second := book("e2", "Owner Confirms")
	ref = second["booking_ref"].(string)
	pc.stop()
	eventually(t, "hotel offline", func() bool { return owner.must("GET", "/owner/api/status", nil)["booking_open"] == false })
	if x := owner.must("POST", "/owner/api/transfers/"+fmt.Sprint(second["id"])+"/received", map[string]any{"amount_kobo": 5000000}); x["state"] != "received" {
		t.Fatal("must wait for the hotel, not confirm by itself", x["state"])
	}
	if len(box.with("booking "+ref+" confirmed")) != 0 {
		t.Fatal("told the guest too early")
	}
	pc = startEdge(t, dir, ts.URL, "")
	eventually(t, "finishes when the hotel is back", func() bool { return state(ref) == "confirmed" })
	box.one(t, "booking "+ref+" confirmed")
	staff = staffLogin(t, pc.http.URL, "admin", "admin-password")
	if f := staff.must("GET", "/api/v1/bookings/"+ref, nil); f["balance_kobo"] != float64(0) || len(f["lines"].([]any)) != 1 {
		t.Fatalf("bill: %v", f["lines"])
	}
}

// Receipts for payments taken at the desk: off until the owner turns it on.
func TestDeskReceiptSMS(t *testing.T) {
	box, clock := newSMSBox(t), &testClock{t: time.Now()}
	ts, _ := transferCloud(t, t.TempDir(), box, clock)
	owner, staff, rt := cloudHotel(t, ts, "deskpay")
	in, out := stayIn(1)
	public := &client{t: t, base: ts.URL + "/h/deskpay"}
	ref := public.must("POST", "/api/book", map[string]any{"room_type_id": rt["id"], "check_in": in, "check_out": out, "guest": map[string]string{"name": "Ada", "phone": "08031234567"}})["ref"].(string)
	pay := func(kobo int) {
		staff.must("POST", "/api/v1/bookings/"+ref+"/folio", map[string]any{"kind": "payment", "amount_kobo": kobo, "method": "cash"})
	}
	pay(1000000)
	time.Sleep(400 * time.Millisecond)
	owner.must("POST", "/owner/api/receipt-sms", map[string]any{"on": true})
	pay(3000000)
	if m := box.one(t, "we received"); !strings.Contains(m, "N30,000") || !strings.Contains(m, "/r/") || !strings.Contains(m, ref) {
		t.Fatal(m)
	}
}

// The front desk QR card, and what guests and owners can do for themselves.
func TestFrontDeskQRAndSelfService(t *testing.T) {
	box, clock := newSMSBox(t), &testClock{t: time.Now()}
	ts, s := transferCloud(t, t.TempDir(), box, clock)
	owner, staff, rt := cloudHotel(t, ts, "deskqr")
	other, _, _ := cloudHotel(t, ts, "notmine")
	base := ts.URL + "/h/deskqr"
	if p := getPage(t, base+"/desk-card"); !strings.Contains(p, "<svg") || !strings.Contains(p, "/h/deskqr/d") || strings.Contains(p, nuban) {
		t.Fatal("desk card")
	}
	find := func(hotel, code, phone string) (int, string) {
		res, err := noFollow.PostForm(ts.URL+"/h/"+hotel+"/d", url.Values{"code": {code}, "phone": {phone}})
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode, res.Header.Get("Location")
	}
	act := func(c *client, x map[string]any, what string) (int, map[string]any) {
		return c.call("POST", "/owner/api/transfers/"+fmt.Sprint(x["id"])+"/"+what, map[string]any{})
	}

	in, out := stayIn(6)
	_, page, _ := bookByTransfer(t, ts.URL, "deskqr", rt["id"], in, out, "q1", "=HYPERLINK(1)")
	x := transferItems(owner)[0]
	ref := x["booking_ref"].(string)
	// The month it was booked in: three hours on, late on the last day, is the next (T239).
	month := clock.now().In(time.FixedZone("WAT", 3600)).Format("2006-01")
	// Found by code (however it's typed) and phone; not by one alone, nor at another hotel.
	if code, to := find("deskqr", " "+strings.ToLower(strings.TrimPrefix(ref, "BK-")), "+234 803 123 4567"); code != 303 || to != page {
		t.Fatal("find my booking", code, to)
	}
	for _, bad := range [][3]string{{"deskqr", ref, "08039999999"}, {"deskqr", "BK-AAAAAA", "08031234567"}, {"deskqr", ref, ""}, {"notmine", ref, "08031234567"}} {
		if code, to := find(bad[0], bad[1], bad[2]); code != 404 || to != "" {
			t.Fatal("should not be found", bad, code, to)
		}
	}

	// Two more hours, and the clock then leaves the room alone.
	if code, _ := act(other, x, "more-time"); code != 404 {
		t.Fatal("another hotel's transfer", code)
	}
	if code, y := act(owner, x, "more-time"); code != 200 || y["pay_by"] == x["pay_by"] {
		t.Fatal(code, y)
	}
	clock.set(clock.now().Add(3 * time.Hour))
	s.RunTransfers(context.Background())
	if y := transferItems(owner)[0]; y["state"] != "waiting" {
		t.Fatal("released in spite of the extra time", y["state"])
	}
	for i := range 20 {
		if code, _ := act(owner, x, "more-time"); code == 400 {
			break
		} else if i == 19 {
			t.Fatal("extra time must have an end")
		}
	}

	// Sending again is limited.
	box.one(t, "to keep booking "+ref)
	for i := range 4 {
		if code, _ := act(owner, x, "resend"); (code == 200) != (i < 3) {
			t.Fatal("resend", i, code)
		}
	}
	eventually(t, "sent three times more", func() bool { return len(box.with("to keep booking "+ref)) == 4 })

	// The guest gives the room up: free at once, and nothing can be cancelled twice.
	for range 2 {
		res, _ := noFollow.PostForm(ts.URL+page+"/cancel", nil)
		res.Body.Close()
	}
	if y := transferItems(owner)[0]; y["state"] != "cancelled" {
		t.Fatal(y["state"])
	}
	if p := getPage(t, ts.URL+page); !strings.Contains(p, "Booking cancelled") || strings.Contains(p, nuban) {
		t.Fatal("cancelled page")
	}
	if code, _, _ := bookByTransfer(t, ts.URL, "deskqr", rt["id"], in, out, "q2", "Next Guest"); code != 303 {
		t.Fatal("the room should be free", code)
	}

	// A month for the accounts, safe to open in a spreadsheet.
	res, body := send(t, "GET", ts.URL+"/owner/api/transfers.csv?month="+month, "", owner.token, "", nil)
	if res.StatusCode != 200 || !strings.Contains(body, "'=HYPERLINK") || !strings.Contains(body, "90000.00") || !strings.Contains(body, "Cancelled by guest") {
		t.Fatal(res.StatusCode, body)
	}
	if _, body := send(t, "GET", ts.URL+"/owner/api/transfers.csv?month="+month, "", other.token, "", nil); strings.Contains(body, ref) {
		t.Fatal("another hotel's list")
	}

	// A walk-in who owes money scans the card, and sees where to pay and a code staff can scan.
	today := staff.must("GET", "/api/v1/me", nil)["today"].(string)
	rooms := staff.must("POST", "/api/v1/rooms", map[string]any{"number": "102", "room_type_id": rt["id"], "active": true})
	walkin := staff.must("POST", "/api/v1/bookings", map[string]any{"room_id": rooms["id"], "check_in": today, "check_out": addDate(t, today, 1), "guest": map[string]string{"name": "Walk In", "phone": "08055555555"}})
	code, to := find("deskqr", walkin["ref"].(string), "0805 555 5555")
	if code != 303 || !strings.HasPrefix(to, "/h/deskqr/receipt/") {
		t.Fatal(code, to)
	}
	if p := getPage(t, ts.URL+to); !strings.Contains(p, nuban) || !strings.Contains(p, "₦45,000") || !strings.Contains(p, "Send proof on WhatsApp") || !strings.Contains(p, "<svg") {
		t.Fatal("a guest who owes should see the account")
	}
	staff.must("POST", "/api/v1/bookings/"+walkin["ref"].(string)+"/folio", map[string]any{"kind": "payment", "amount_kobo": 4500000, "method": "transfer"})
	if p := getPage(t, ts.URL+to); strings.Contains(p, nuban) || !strings.Contains(p, "Paid in full") {
		t.Fatal("paid: no account any more")
	}
}
