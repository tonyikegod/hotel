package cloud

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type merchantTransport func(*http.Request) (*http.Response, error)

func (f merchantTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMerchantCheckouts(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ name, initURL, verifyURL, initBody, verifyBody string }{
		{"paystack", "https://api.paystack.co/transaction/initialize", "https://api.paystack.co/transaction/verify/ref1",
			`{"status":true,"data":{"authorization_url":"https://checkout.paystack.com/order"}}`,
			`{"status":true,"data":{"status":"success","amount":12345,"currency":"NGN","reference":"ref1"}}`},
		{"flutterwave", flutter + "/payments", flutter + "/transactions/verify_by_reference?tx_ref=ref1",
			`{"status":"success","data":{"link":"https://checkout.flutterwave.com/order"}}`,
			`{"status":"success","data":{"status":"successful","amount":123.45,"currency":"NGN","tx_ref":"ref1"}}`},
		{"kora", kora + "/initialize", kora + "/ref1",
			`{"status":true,"data":{"checkout_url":"https://checkout.korapay.com/order","reference":"ref1"}}`,
			`{"status":true,"data":{"status":"success","amount":"123.45","amount_paid":"123.45","currency":"NGN","reference":"ref1"}}`},
		{"opay", opay + "/create", opay + "/status",
			`{"code":"00000","data":{"cashierUrl":"https://cashier.opaycheckout.com/order","reference":"ref1"}}`,
			`{"code":"00000","data":{"status":"SUCCESS","amount":{"total":12345,"currency":"NGN"},"reference":"ref1"}}`},
		{"monnify", monnify + "/api/v1/merchant/transactions/init-transaction", monnify + "/api/v2/merchant/transactions/query?paymentReference=ref1",
			`{"requestSuccessful":true,"responseBody":{"checkoutUrl":"https://sdk.monnify.com/order"}}`,
			`{"requestSuccessful":true,"responseBody":{"paymentStatus":"PAID","amountPaid":"123.45","currencyCode":"NGN","paymentReference":"ref1"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := merchant{Provider: tc.name, Secret: "merchant-key", Public: "public", Account: "contract"}
			p := Payment{Provider: tc.name, AmountKobo: 12345, Reference: "ref1", Email: "person@example.com", GuestName: "Example"}
			s := &Server{cfg: Config{Paystack: &Paystack{Secret: "billing-only"}}}
			response := tc.verifyBody
			s.cfg.GuestTransport = merchantTransport(func(r *http.Request) (*http.Response, error) {
				var raw []byte
				if r.Body != nil {
					raw, _ = io.ReadAll(r.Body)
				}
				var result string
				want := "Bearer " + m.Secret
				switch r.URL.String() {
				case monnify + "/api/v1/auth/login":
					want = "Basic " + base64.StdEncoding.EncodeToString([]byte(m.Public+":"+m.Secret))
					result = `{"requestSuccessful":true,"responseBody":{"accessToken":"mon-token"}}`
				case tc.initURL:
					result = tc.initBody
					if r.Method != "POST" || !strings.Contains(string(raw), "ref1") || strings.Contains(string(raw), "subaccount") || !strings.Contains(string(raw), "NGN") {
						t.Fatal("wrong initialization", string(raw))
					}
					if m.Provider == "opay" {
						want = "Bearer public"
					}
					if m.Provider == "monnify" {
						want = "Bearer mon-token"
					}
				case tc.verifyURL:
					result = response
					if m.Provider == "monnify" {
						want = "Bearer mon-token"
					}
					if m.Provider == "opay" {
						want = "Bearer " + hmacHex(m.Secret, []byte(`{"country":"NG","reference":"ref1"}`))
					}
				default:
					t.Fatal(r.URL)
				}
				if r.Header.Get("Authorization") != want {
					t.Fatal("wrong merchant authorization")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(result))}, nil
			})
			if link, e := s.checkout(ctx, m, p, "https://example.com/return"); e != nil || !strings.HasSuffix(link, "/order") {
				t.Fatal(link, e)
			}
			if !s.checkCharge(ctx, m, p) {
				t.Fatal("valid receipt rejected")
			}
			for _, pair := range [][2]string{{"NGN", "USD"}, {"ref1", "ref2"}, {"123", "122"}, {"123", "124"}, {"success", "failed"}, {"SUCCESS", "FAIL"}, {"PAID", "PENDING"}} {
				response = strings.ReplaceAll(tc.verifyBody, pair[0], pair[1])
				if response != tc.verifyBody && s.checkCharge(ctx, m, p) {
					t.Fatal("invalid receipt accepted", pair)
				}
			}
		})
	}
}

func TestOwnerGatewayIsolation(t *testing.T) {
	ctx := context.Background()
	s, e := New(Config{Secret: strings.Repeat("a", 40), DataDir: t.TempDir()})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	create := func(slug string) Tenant {
		tn, e := s.control.CreateTenant(ctx, SignupInput{Name: slug, Slug: slug, Email: slug + "@example.com", Password: "example-password", Mode: "cloud"})
		if e != nil {
			t.Fatal(e)
		}
		return tn
	}
	a, b := create("alpha"), create("bravo")
	for _, hotel := range []Tenant{a, b} {
		w := httptest.NewRecorder()
		s.ownerGateway(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"provider":"paystack","secret":"sk_live_fake_`+hotel.Slug+`"}`)), hotel)
		if w.Code != 200 || strings.Contains(w.Body.String(), "fake_") {
			t.Fatal(w.Code)
		}
	}
	p := Payment{TenantID: a.ID, AmountKobo: 200, Reference: "HMS-private", BookingRef: "private-booking"}
	old, e := s.gateway(ctx, &p)
	if e != nil || old.Secret != "sk_live_fake_alpha" {
		t.Fatal(e)
	}
	if e = s.control.CreatePayment(ctx, p); e != nil {
		t.Fatal(e)
	}
	duplicate := p
	duplicate.Reference = "HMS-retry"
	if s.control.CreatePayment(ctx, duplicate) == nil {
		t.Fatal("duplicate checkout")
	}
	s.cfg.PreviousSecrets = []string{s.cfg.Secret}
	s.cfg.Secret = strings.Repeat("b", 40)
	if e = s.rotateMerchants(); e != nil {
		t.Fatal(e)
	}
	s.cfg.PreviousSecrets = nil
	if m, e := s.gateway(ctx, &p); e != nil || m != old {
		t.Fatal("rotation", e)
	}
	if e = s.saveMerchant(ctx, a.ID, merchant{Provider: "kora", Secret: "new-account"}, false); e != nil {
		t.Fatal(e)
	}
	if e = s.saveMerchant(ctx, a.ID, merchant{}, true); e != nil {
		t.Fatal(e)
	}
	if s.activeProvider(ctx, a.ID) != "" || s.activeProvider(ctx, b.ID) != "paystack" {
		t.Fatal("wrong tenant affected")
	}
	saved, e := s.control.PaymentByReference(ctx, p.Reference)
	if e != nil {
		t.Fatal(e)
	}
	if m, e := s.gateway(ctx, &saved); e != nil || m != old {
		t.Fatal("lost checkout after switch", e)
	}
	saved.TenantID = b.ID
	if _, e = s.gateway(ctx, &saved); e == nil {
		t.Fatal("cross-hotel credentials")
	}
	var ciphertext []byte
	if e = s.control.db.QueryRow("SELECT sealed FROM hotel_gateways WHERE id=?", p.GatewayID).Scan(&ciphertext); e != nil || strings.Contains(string(ciphertext), old.Secret) {
		t.Fatal("key storage", e)
	}
	if _, e = s.openMerchant(b.ID, p.Provider, ciphertext); e == nil {
		t.Fatal("unbound ciphertext")
	}
	if _, e = s.control.db.Exec(`INSERT INTO billing_invoices(tenant_id,period_start,period_end,rooms,price_per_room_kobo,amount_kobo,status,created_at) VALUES(?, '2026-12-01','2027-01-01',1,100,100,'open',?)`, a.ID, s.control.ts()); e != nil {
		t.Fatal(e)
	}
	if _, e = s.control.db.Exec(`INSERT INTO billing_attempts(reference,invoice_id,kind,status,created_at,updated_at) VALUES('subscription-only',1,'link','pending',?,?)`, s.control.ts(), s.control.ts()); e != nil {
		t.Fatal(e)
	}
	for _, fn := range []func(http.ResponseWriter, *http.Request, Admin){s.adminOperations, s.adminTotals, s.adminHotels} {
		w := httptest.NewRecorder()
		fn(w, httptest.NewRequest("GET", "/", nil), Admin{})
		body := w.Body.String()
		if w.Code != 200 || strings.Contains(body, p.Reference) || strings.Contains(body, "private-booking") || strings.Contains(body, "payments_month") || strings.Contains(body, "sk_live") || strings.Contains(body, `"payments":`) && !strings.Contains(body, "subscription-only") {
			t.Fatal("admin payment boundary", w.Code)
		}
	}
}
