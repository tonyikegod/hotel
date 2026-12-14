package cloud

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var errCheckout = errors.New("merchant checkout unavailable")

const (
	flutter = "https://api.flutterwave.com/v3"
	kora    = "https://api.korapay.com/merchant/api/v1/charges"
	monnify = "https://api.monnify.com"
	opay    = "https://api.opaycheckout.com/api/v1/international/cashier"
)

type fields map[string]any

func (s *Server) guestClient() *http.Client {
	return &http.Client{Timeout: 12 * time.Second, Transport: s.cfg.GuestTransport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (s *Server) guestPaystack(m merchant) *Paystack {
	return &Paystack{Secret: m.Secret, Client: s.guestClient(), BaseURL: s.cfg.GuestPaystackURL}
}

// Only server-defined API origins are permitted. Never log provider bodies,
// which may contain guest details or reusable authorisations.
func (s *Server) providerCall(ctx context.Context, endpoint, auth, merchantID string, body fields, out any) error {
	method := "GET"
	var data []byte
	if body != nil {
		method = "POST"
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			return errCheckout
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(data))
	if err != nil {
		return errCheckout
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", auth)
	if merchantID != "" {
		req.Header.Set("MerchantId", merchantID)
	}
	res, err := s.guestClient().Do(req)
	if err != nil {
		return errCheckout
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out) != nil {
		return errCheckout
	}
	return nil
}

func (s *Server) monnifyAuth(ctx context.Context, m merchant) (string, error) {
	var r struct {
		RequestSuccessful bool
		ResponseBody      struct{ AccessToken string }
	}
	basic := base64.StdEncoding.EncodeToString([]byte(m.Public + ":" + m.Secret))
	if s.providerCall(ctx, monnify+"/api/v1/auth/login", "Basic "+basic, "", fields{}, &r) != nil || !r.RequestSuccessful || r.ResponseBody.AccessToken == "" {
		return "", errCheckout
	}
	return "Bearer " + r.ResponseBody.AccessToken, nil
}

func major(k int64) json.Number { return json.Number(fmt.Sprintf("%d.%02d", k/100, k%100)) }

func (s *Server) checkout(ctx context.Context, m merchant, p Payment, back string) (string, error) {
	var link, domain string
	var err error
	customer := fields{"name": p.GuestName, "email": p.Email}
	amount := major(p.AmountKobo)
	switch m.Provider {
	case "paystack":
		domain = "paystack.com"
		link, err = s.guestPaystack(m).Initialize(ctx, p.Email, p.AmountKobo, p.Reference, back, "", map[string]any{"booking_ref": p.BookingRef})
		if err == nil && s.cfg.GuestPaystackURL != "" && strings.HasPrefix(link, s.cfg.GuestPaystackURL+"/") {
			return link, nil
		}
	case "flutterwave":
		var r struct {
			Status string
			Data   struct{ Link string }
		}
		err = s.providerCall(ctx, flutter+"/payments", "Bearer "+m.Secret, "", fields{"tx_ref": p.Reference, "amount": amount.String(), "currency": "NGN", "redirect_url": back, "customer": customer}, &r)
		if r.Status == "success" {
			link, domain = r.Data.Link, "flutterwave.com"
		}
	case "kora":
		var r struct {
			Status bool
			Data   struct {
				URL       string `json:"checkout_url"`
				Reference string
			}
		}
		err = s.providerCall(ctx, kora+"/initialize", "Bearer "+m.Secret, "", fields{"reference": p.Reference, "amount": amount, "currency": "NGN", "redirect_url": back, "customer": customer}, &r)
		if r.Status && r.Data.Reference == p.Reference {
			link, domain = r.Data.URL, "korapay.com"
		}
	case "opay":
		var r struct {
			Code string
			Data struct{ CashierURL, Reference string }
		}
		err = s.providerCall(ctx, opay+"/create", "Bearer "+m.Public, m.Account, fields{"country": "NG", "reference": p.Reference, "amount": fields{"currency": "NGN", "total": p.AmountKobo}, "returnUrl": back, "cancelUrl": back, "expireAt": 900, "productList": []fields{{"productId": p.BookingRef, "name": "Hotel stay", "description": "Room reservation", "quantity": 1, "price": p.AmountKobo}}}, &r)
		if r.Code == "00000" && r.Data.Reference == p.Reference {
			link, domain = r.Data.CashierURL, "opaycheckout.com"
		}
	case "monnify":
		token, e := s.monnifyAuth(ctx, m)
		if e != nil {
			return "", e
		}
		var r struct {
			RequestSuccessful bool
			ResponseBody      struct{ CheckoutURL string }
		}
		err = s.providerCall(ctx, monnify+"/api/v1/merchant/transactions/init-transaction", token, "", fields{"contractCode": m.Account, "customerEmail": p.Email, "customerName": p.GuestName, "paymentReference": p.Reference, "paymentDescription": "Hotel stay", "currencyCode": "NGN", "amount": amount, "redirectUrl": back}, &r)
		if r.RequestSuccessful {
			link, domain = r.ResponseBody.CheckoutURL, "monnify.com"
		}
	}
	u, e := url.Parse(link)
	if e != nil || err != nil || domain == "" || u.Scheme != "https" || u.User != nil || (u.Host != domain && !strings.HasSuffix(u.Host, "."+domain)) {
		return "", errCheckout
	}
	return link, nil
}

// The same decimal amount may be a JSON string or number. Never use floats.
func exactAmount(n json.Number, want int64) bool {
	whole, frac, _ := strings.Cut(n.String(), ".")
	return want > 0 && whole == strconv.FormatInt(want/100, 10) && strings.TrimRight(frac, "0") == strings.TrimRight(fmt.Sprintf("%02d", want%100), "0")
}

func (ps *Paystack) matches(ctx context.Context, p Payment) bool {
	var d struct {
		Status, Reference, Currency string
		Amount                      int64
	}
	return ps.call(ctx, "GET", "/transaction/verify/"+url.PathEscape(p.Reference), nil, &d) == nil && d.Status == "success" && d.Reference == p.Reference && d.Currency == "NGN" && d.Amount == p.AmountKobo
}

func (s *Server) checkCharge(ctx context.Context, m merchant, p Payment) bool {
	switch m.Provider {
	case "paystack":
		return s.guestPaystack(m).matches(ctx, p)
	case "flutterwave":
		var r struct {
			Status string
			Data   struct {
				Status, Currency string
				Ref              string `json:"tx_ref"`
				Amount           json.Number
			}
		}
		d := &r.Data
		return s.providerCall(ctx, flutter+"/transactions/verify_by_reference?tx_ref="+url.QueryEscape(p.Reference), "Bearer "+m.Secret, "", nil, &r) == nil && r.Status == "success" && d.Status == "successful" && d.Ref == p.Reference && d.Currency == "NGN" && exactAmount(d.Amount, p.AmountKobo)
	case "kora":
		var r struct {
			Status bool
			Data   struct {
				Status, Currency, Reference string
				Amount                      json.Number
				Paid                        json.Number `json:"amount_paid"`
			}
		}
		d := &r.Data
		return s.providerCall(ctx, kora+"/"+url.PathEscape(p.Reference), "Bearer "+m.Secret, "", nil, &r) == nil && r.Status && d.Status == "success" && d.Reference == p.Reference && d.Currency == "NGN" && exactAmount(d.Amount, p.AmountKobo) && exactAmount(d.Paid, p.AmountKobo)
	case "opay":
		var r struct {
			Code string
			Data struct {
				Status, Reference string
				Amount            struct {
					Currency string
					Total    json.Number
				}
			}
		}
		d := &r.Data
		body := fields{"country": "NG", "reference": p.Reference}
		raw, _ := json.Marshal(body)
		return s.providerCall(ctx, opay+"/status", "Bearer "+hmacHex(m.Secret, raw), m.Account, body, &r) == nil && r.Code == "00000" && d.Status == "SUCCESS" && d.Reference == p.Reference && d.Amount.Currency == "NGN" && d.Amount.Total.String() == strconv.FormatInt(p.AmountKobo, 10)
	case "monnify":
		token, e := s.monnifyAuth(ctx, m)
		if e != nil {
			return false
		}
		var r struct {
			RequestSuccessful bool
			ResponseBody      struct {
				PaymentStatus, PaymentReference, CurrencyCode string
				AmountPaid                                    json.Number
			}
		}
		d := &r.ResponseBody
		return s.providerCall(ctx, monnify+"/api/v2/merchant/transactions/query?paymentReference="+url.QueryEscape(p.Reference), token, "", nil, &r) == nil && r.RequestSuccessful && d.PaymentStatus == "PAID" && d.PaymentReference == p.Reference && d.CurrencyCode == "NGN" && exactAmount(d.AmountPaid, p.AmountKobo)
	}
	return false
}
