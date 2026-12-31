package cloud

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Paystack is a minimal client for the two calls we need, plus webhook
// verification.
type Paystack struct {
	Secret string // sk_live_... / sk_test_...
	// WebhookSecret is the whsec_ signing secret for the newer
	// Paystack-Signature header (optional; the older header is also accepted).
	WebhookSecret string
	BaseURL       string // default https://api.paystack.co
	Client        *http.Client
}

func (p *Paystack) enabled() bool { return p != nil && p.Secret != "" }

func (p *Paystack) call(ctx context.Context, method, path string, body, out any) error {
	base := p.BaseURL
	if base == "" {
		base = "https://api.paystack.co"
	}
	// Never forward a payment payload or credentials to a redirect target.
	var client http.Client
	if p.Client != nil {
		client = *p.Client
	}
	if client.Timeout <= 0 || client.Timeout > 20*time.Second {
		client.Timeout = 20 * time.Second
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("paystack: invalid request")
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+path, rd)
	if err != nil {
		return fmt.Errorf("paystack: invalid endpoint")
	}
	req.Header.Set("Authorization", "Bearer "+p.Secret)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("paystack: request did not complete")
	}
	defer resp.Body.Close()
	var env struct {
		Status  bool            `json:"status"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	const limit = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(raw) > limit || json.Unmarshal(raw, &env) != nil {
		return fmt.Errorf("paystack: bad response (%d)", resp.StatusCode)
	}
	if !env.Status || resp.StatusCode >= 300 {
		// Never retain the free-form provider message. Subscription recovery
		// recognises a missing transaction by the words "not found".
		no := &paystackSaidNo{Code: resp.StatusCode}
		switch strings.TrimSuffix(strings.ToLower(strings.TrimSpace(env.Message)), ".") {
		case "not found", "transaction not found", "transaction reference not found":
			if no.Code == http.StatusOK || no.Code == http.StatusBadRequest || no.Code == http.StatusNotFound {
				no.Message = "not found"
			}
		}
		return no
	}
	if len(env.Data) == 0 || string(env.Data) == "null" || json.Unmarshal(env.Data, out) != nil {
		return fmt.Errorf("paystack: invalid result")
	}
	return nil
}

// Initialize starts a checkout and returns the page to send the guest to.
func (p *Paystack) Initialize(ctx context.Context, email string, amountKobo int64, reference, callbackURL, subaccount string, meta map[string]any) (string, error) {
	body := map[string]any{
		"email":        email,
		"amount":       strconv.FormatInt(amountKobo, 10),
		"currency":     "NGN",
		"reference":    reference,
		"callback_url": callbackURL,
		"metadata":     meta,
	}
	if subaccount != "" {
		body["subaccount"] = subaccount
	}
	var out struct {
		AuthorizationURL string `json:"authorization_url"`
		Reference        string `json:"reference"`
	}
	if err := p.call(ctx, http.MethodPost, "/transaction/initialize", body, &out); err != nil {
		return "", err
	}
	if out.Reference != reference || reference == "" {
		return "", fmt.Errorf("paystack: checkout reference mismatch")
	}
	u, err := url.Parse(out.AuthorizationURL)
	if err != nil || !p.checkoutURL(u) {
		return "", fmt.Errorf("paystack: no checkout URL returned")
	}
	return out.AuthorizationURL, nil
}

func (p *Paystack) checkoutURL(u *url.URL) bool {
	if u.User != nil || u.Hostname() == "" {
		return false
	}
	if p.BaseURL == "" {
		return u.Scheme == "https" && strings.EqualFold(u.Host, "checkout.paystack.com")
	}
	// An explicit local test server may serve its own checkout over HTTP.
	base, err := url.Parse(p.BaseURL)
	return u.Scheme == "https" || (err == nil && u.Scheme == "http" && u.Host == base.Host &&
		(u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1"))
}

// paystackSaidNo is a clear answer from Paystack, unlike no answer at all.
type paystackSaidNo struct {
	Code    int
	Message string
}

func (e *paystackSaidNo) Error() string {
	if e.Message == "not found" {
		return "paystack: transaction not found"
	}
	return fmt.Sprintf("paystack: request declined (%d)", e.Code)
}

// bookingCharge is common to signed notifications and server verification.
type bookingCharge struct {
	Reference string `json:"reference"`
	Status    string `json:"status"`
	Amount    int64  `json:"amount"`
	Currency  string `json:"currency"`
	// Subaccount is the hotel's account the money was split to. Paystack
	// gives an object with its code when it verifies a payment; a notice may
	// leave it out or send it empty.
	Subaccount json.RawMessage `json:"subaccount"`
}

// account is the code of the hotel's account the money went to, or "" when
// Paystack didn't say.
func (c bookingCharge) account() string {
	var o struct {
		Code string `json:"subaccount_code"`
	}
	json.Unmarshal(c.Subaccount, &o) // anything else than the object says nothing
	return o.Code
}

func (c bookingCharge) matches(p Payment) bool {
	return c.Status == "success" && c.Reference == p.Reference && c.Currency == "NGN" && c.Amount == p.AmountKobo && c.Amount > 0
}

func (p *Paystack) verifyBooking(ctx context.Context, reference string) (bookingCharge, error) {
	var out bookingCharge
	err := p.call(ctx, http.MethodGet, "/transaction/verify/"+url.PathEscape(reference), nil, &out)
	return out, err
}

// VerifyWebhook checks a webhook's signature. It accepts the newer
// Paystack-Signature header (t=<unix>,v1=<key id>:<hex>, HMAC-SHA512 of
// "t.body" with the whsec_ secret, within 5 minutes) and the older
// X-Paystack-Signature (HMAC-SHA512 of the body with the secret key).
func (p *Paystack) VerifyWebhook(body []byte, h http.Header, now time.Time) bool {
	if sig := h.Get("Paystack-Signature"); sig != "" && p.WebhookSecret != "" {
		var t string
		var candidates []string
		for _, field := range strings.Split(sig, ",") {
			k, v, ok := strings.Cut(strings.TrimSpace(field), "=")
			if !ok {
				continue
			}
			switch k {
			case "t":
				t = v
			case "v1":
				if _, hexSig, ok := strings.Cut(v, ":"); ok {
					candidates = append(candidates, hexSig)
				}
			}
		}
		ts, err := strconv.ParseInt(t, 10, 64)
		if err != nil || now.Sub(time.Unix(ts, 0)).Abs() > 5*time.Minute {
			return false
		}
		want := hmacHex(p.WebhookSecret, []byte(t+"."+string(body)))
		for _, c := range candidates {
			if hmac.Equal([]byte(c), []byte(want)) {
				return true
			}
		}
		return false
	}
	if sig := h.Get("X-Paystack-Signature"); sig != "" && p.Secret != "" {
		return hmac.Equal([]byte(strings.ToLower(sig)), []byte(hmacHex(p.Secret, body)))
	}
	return false
}

func hmacHex(key string, msg []byte) string {
	m := hmac.New(sha512.New, []byte(key))
	m.Write(msg)
	return hex.EncodeToString(m.Sum(nil))
}
