package e2e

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
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"hms/internal/cloud"
)

// fakePaystack implements the Paystack calls the platform makes: checkout,
// verify, and charging a saved card (subscriptions).
type fakePaystack struct {
	mu    sync.Mutex
	txns  map[string]*fakeTxn
	cards map[string]*fakeCard // by authorization code
	srv   *httptest.Server
	down  bool // no answer when asked about a payment
	asked int
}

type fakeTxn struct {
	Currency   string
	Amount     int64
	Subaccount string
	Status     string
	Email      string
	Card       string // authorization code of the card used, if paid by card
}

type fakeCard struct {
	Email    string
	Last4    string
	Declined bool
	Charges  int // successful and failed charge_authorization calls
}

func newFakePaystack(t *testing.T) *fakePaystack {
	f := &fakePaystack{txns: map[string]*fakeTxn{}, cards: map[string]*fakeCard{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /transaction/initialize", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk_test_platform" {
			w.WriteHeader(401)
			return
		}
		var in struct {
			Email, Amount, Reference, Subaccount string
		}
		json.NewDecoder(r.Body).Decode(&in)
		amt, _ := strconv.ParseInt(in.Amount, 10, 64)
		f.mu.Lock()
		f.txns[in.Reference] = &fakeTxn{Currency: "NGN", Amount: amt, Subaccount: in.Subaccount, Status: "abandoned", Email: in.Email}
		f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"status": true, "data": map[string]any{
			"authorization_url": f.srv.URL + "/checkout/" + in.Reference, "reference": in.Reference}})
	})
	mux.HandleFunc("GET /transaction/verify/{ref}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		tx := f.txns[r.PathValue("ref")]
		f.mu.Unlock()
		if tx == nil {
			json.NewEncoder(w).Encode(map[string]any{"status": false, "message": "not found"})
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.down {
			w.WriteHeader(502)
			return
		}
		f.asked++
		d := f.chargeData(r.PathValue("ref"), tx)
		if tx.Subaccount != "" { // as in Paystack's documentation of split payments
			d["subaccount"] = map[string]any{"subaccount_code": tx.Subaccount, "business_name": "Hotel", "percentage_charge": 0}
		}
		json.NewEncoder(w).Encode(map[string]any{"status": true, "data": d})
	})
	mux.HandleFunc("POST /transaction/charge_authorization", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk_test_platform" {
			w.WriteHeader(401)
			return
		}
		var in struct {
			AuthorizationCode string `json:"authorization_code"`
			Email, Amount     string
			Reference         string
		}
		json.NewDecoder(r.Body).Decode(&in)
		amt, _ := strconv.ParseInt(in.Amount, 10, 64)
		f.mu.Lock()
		defer f.mu.Unlock()
		card := f.cards[in.AuthorizationCode]
		if card == nil || card.Email != in.Email {
			json.NewEncoder(w).Encode(map[string]any{"status": false, "message": "Invalid authorization"})
			return
		}
		card.Charges++
		tx := &fakeTxn{Currency: "NGN", Amount: amt, Status: "success", Email: in.Email, Card: in.AuthorizationCode}
		if card.Declined {
			tx.Status = "failed"
		}
		f.txns[in.Reference] = tx
		json.NewEncoder(w).Encode(map[string]any{"status": true, "data": f.chargeData(in.Reference, tx)})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakePaystack) pay(ref string) {
	f.mu.Lock()
	f.txns[ref].Status = "success"
	f.mu.Unlock()
}

// chargeData is a transaction as Paystack describes it (call with f.mu held
// or from a handler that holds it).
func (f *fakePaystack) chargeData(ref string, tx *fakeTxn) map[string]any {
	d := map[string]any{"currency": tx.Currency, "status": tx.Status, "amount": tx.Amount, "reference": ref,
		"customer": map[string]any{"email": tx.Email}}
	if tx.Status == "failed" {
		d["gateway_response"] = "Insufficient Funds"
	}
	if c := f.cards[tx.Card]; c != nil {
		d["authorization"] = map[string]any{"authorization_code": tx.Card, "reusable": true, "channel": "card",
			"last4": c.Last4, "brand": "visa"}
	}
	return d
}

// payByCard settles a checkout as paid with a reusable card.
func (f *fakePaystack) payByCard(ref, authCode, last4 string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	tx := f.txns[ref]
	tx.Status, tx.Card = "success", authCode
	f.cards[authCode] = &fakeCard{Email: tx.Email, Last4: last4}
}

func noRedirect() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func TestPayNowOnlineAndWhileHotelOffline(t *testing.T) {
	fake := newFakePaystack(t)
	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	s, err := cloud.New(cloud.Config{OTP: fakeCodes(t),
		DataDir: t.TempDir(), PublicURL: ts.URL, Secret: strings.Repeat("s", 40),
		Lease: lease, PollWait: pollWait, RPCTimeout: 3 * time.Second, DeliveryEvery: 150 * time.Millisecond,
		Paystack: &cloud.Paystack{Secret: "sk_test_platform", BaseURL: fake.srv.URL},
	})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = s
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	t.Cleanup(func() { cancel(); ts.Close(); s.Close() })

	code := signup(t, ts.URL, "lagoonview", "edge")
	dataDir := t.TempDir()
	hotelPC := startEdge(t, dataDir, ts.URL, code)
	desk := &client{t: t, base: hotelPC.http.URL}
	desk.token = desk.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "admin-password"})["token"].(string)
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Deluxe", "rate_kobo": 3000000, "sell_online": true})
	desk.must("POST", "/api/v1/rooms", map[string]any{"number": "7", "room_type_id": rt["id"], "active": true})

	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "lagoonview@example.com", "password": "owner-password"})["token"].(string)
	if status, _ := owner.call("POST", "/owner/api/settings", map[string]any{"pay_online": true}); status != http.StatusBadRequest {
		t.Fatal("pay online without a subaccount should be refused")
	}
	owner.must("POST", "/owner/api/settings", map[string]any{"pay_online": true, "paystack_subaccount": "ACCT_lagoon"})

	public := ts.URL + "/h/lagoonview"
	eventually(t, "hotel online with rooms", func() bool {
		resp, err := http.Get(public + "/")
		if err != nil {
			return false
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return strings.Contains(string(b), "Pay now")
	})

	payNow := func(in, out, request string) string {
		t.Helper()
		form := url.Values{"request_id": {request}, "room_type_id": {fmt.Sprint(rt["id"])}, "check_in": {in}, "check_out": {out},
			"name": {"Ngozi Eze"}, "phone": {"+2348055555555"}, "email": {"ngozi@example.com"}, "pay": {"online"}}
		resp, err := noRedirect().PostForm(public+"/book", form)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		loc := resp.Header.Get("Location")
		if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(loc, fake.srv.URL+"/checkout/") {
			t.Fatalf("want redirect to Paystack, got %d %q", resp.StatusCode, loc)
		}
		ref := strings.TrimPrefix(loc, fake.srv.URL+"/checkout/")
		if tx := fake.txns[ref]; tx.Amount != 6000000 || tx.Subaccount != "ACCT_lagoon" {
			t.Fatalf("paystack got %+v", tx)
		}
		return ref
	}
	day := func(n int) string { return time.Now().AddDate(0, 0, n).Format("2006-01-02") }

	// 1. Hotel online: guest pays, returns, booking confirmed and on the bill.
	ref := payNow(day(5), day(7), "pay-1")
	fake.pay(ref)
	resp, err := http.Get(public + "/pay/return?reference=" + url.QueryEscape(ref))
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(page), "Booking confirmed") || !strings.Contains(string(page), "Paid online") {
		t.Fatalf("return page:\n%s", page)
	}
	var bookingRef string
	for _, p := range ownerPayments(t, owner) {
		if p["reference"] == ref {
			if p["status"] != "confirmed" {
				t.Fatalf("payment status %v", p["status"])
			}
			bookingRef = p["booking_ref"].(string)
		}
	}
	folio := desk.must("GET", "/api/v1/bookings/"+bookingRef, nil)
	if folio["balance_kobo"] != float64(0) || folio["payments_kobo"] != float64(6000000) {
		t.Fatalf("bill after online payment: %v", folio)
	}

	// 2. Guest is paying when the hotel's internet drops. The webhook arrives
	//    while it is offline; the booking is confirmed when it reconnects.
	ref2 := payNow(day(10), day(12), "pay-2")
	hotelPC.stop()
	eventually(t, "hotel offline", func() bool {
		resp, _ := http.Get(public + "/")
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return strings.Contains(string(b), "paused")
	})
	fake.pay(ref2)
	body := `{"event":"charge.success","data":{"reference":"` + ref2 + `","currency":"NGN","amount":6000000,"status":"success"}}`
	bad, _ := http.NewRequest("POST", ts.URL+"/paystack/webhook", strings.NewReader(body))
	bad.Header.Set("X-Paystack-Signature", "forged")
	if r, _ := http.DefaultClient.Do(bad); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("forged webhook accepted: %d", r.StatusCode)
	}
	mac := hmac.New(sha512.New, []byte("sk_test_platform"))
	mac.Write([]byte(body))
	req, _ := http.NewRequest("POST", ts.URL+"/paystack/webhook", strings.NewReader(body))
	req.Header.Set("X-Paystack-Signature", hex.EncodeToString(mac.Sum(nil)))
	if r, err := http.DefaultClient.Do(req); err != nil || r.StatusCode != 200 {
		t.Fatalf("webhook: %v %v", err, r)
	}
	eventually(t, "payment waiting for the hotel", func() bool { return paymentStatus(t, owner, ref2) == "paid" })
	resp, _ = http.Get(public + "/pay/return?reference=" + url.QueryEscape(ref2))
	page, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(page), "Payment received") {
		t.Fatalf("guest should see payment received while hotel offline:\n%s", page)
	}

	hotelPC = startEdge(t, dataDir, "", "")
	eventually(t, "payment delivered after reconnect", func() bool { return paymentStatus(t, owner, ref2) == "confirmed" })
	desk = &client{t: t, base: hotelPC.http.URL}
	desk.token = desk.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "admin-password"})["token"].(string)
	var ref2Booking string
	for _, p := range ownerPayments(t, owner) {
		if p["reference"] == ref2 {
			ref2Booking = p["booking_ref"].(string)
		}
	}
	f2 := desk.must("GET", "/api/v1/bookings/"+ref2Booking, nil)
	if f2["booking"].(map[string]any)["status"] != "confirmed" || f2["payments_kobo"] != float64(6000000) || f2["balance_kobo"] != float64(0) {
		t.Fatalf("booking paid while offline is not settled on the hotel server: %v", f2)
	}
}

func ownerPayments(t *testing.T, owner *client) []map[string]any {
	t.Helper()
	_, out := owner.call("GET", "/owner/api/payments", nil)
	var list []map[string]any
	json.Unmarshal([]byte(out["raw"].(string)), &list)
	return list
}

func paymentStatus(t *testing.T, owner *client, ref string) string {
	for _, p := range ownerPayments(t, owner) {
		if p["reference"] == ref {
			return p["status"].(string)
		}
	}
	return ""
}
