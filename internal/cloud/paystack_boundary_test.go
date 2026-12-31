package cloud

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPaymentProviderBoundary(t *testing.T) {
	var redirected atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/outside", http.StatusTemporaryRedirect)
		case "/outside":
			redirected.Store(true)
		case "/large":
			fmt.Fprint(w, `{"status":true,"data":{}}`, strings.Repeat(" ", 1<<20))
		case "/extra":
			fmt.Fprint(w, `{"status":true,"data":{}}{}`)
		case "/null":
			fmt.Fprint(w, `{"status":true,"data":null}`)
		case "/transaction/initialize":
			fmt.Fprint(w, `{"status":true,"data":{"reference":"other","authorization_url":"https://checkout.paystack.com/example"}}`)
		default:
			fmt.Fprint(w, `{"status":false,"message":"private-provider-detail"}`)
		}
	}))
	defer s.Close()
	p := Paystack{BaseURL: s.URL, Client: s.Client()}
	for _, path := range []string{"/large", "/extra", "/null", "/redirect", "/declined"} {
		err := p.call(t.Context(), "POST", path, map[string]string{}, &bookingCharge{})
		if err == nil || strings.Contains(err.Error(), "private-provider-detail") || redirected.Load() {
			t.Fatal("unsafe provider response", path)
		}
	}
	if p.Client.CheckRedirect != nil || p.Client.Timeout != 0 {
		t.Fatal("shared client modified")
	}
	if u, err := p.Initialize(t.Context(), "test@example.invalid", 200, "expected", "", "", nil); err == nil || u != "" {
		t.Fatal("accepted a different checkout")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if p.call(ctx, "GET", "/cancel", nil, &bookingCharge{}) != context.Canceled {
		t.Fatal("lost cancellation")
	}
}

func TestNoticeSignatureWindow(t *testing.T) {
	p := Paystack{WebhookSecret: "fixture"}
	now := time.Unix(1800000000, 0)
	body := []byte("{}")
	h := http.Header{}
	h.Set("Paystack-Signature", "t=1800000000,v1=whk_old:bad,v1=whk_current:"+hmacHex(p.WebhookSecret, []byte("1800000000.{}")))
	for _, delta := range []int{-301, -300, 0, 300, 301} {
		if p.VerifyWebhook(body, h, now.Add(time.Duration(delta)*time.Second)) != (delta >= -300 && delta <= 300) {
			t.Fatal("timestamp window", delta)
		}
	}
	if p.VerifyWebhook([]byte("{ }"), h, now) {
		t.Fatal("accepted altered body")
	}
}

func TestCheckoutDestinationAndSafeDecline(t *testing.T) {
	p := Paystack{}
	for _, raw := range []string{"https://checkout.paystack.com/abc", "http://checkout.paystack.com/abc", "https://other.invalid/", "https://user@checkout.paystack.com/", "//checkout.paystack.com/"} {
		u, err := url.Parse(raw)
		if err != nil || p.checkoutURL(u) != (raw == "https://checkout.paystack.com/abc") {
			t.Fatal("unexpected checkout destination", raw)
		}
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"status":false,"message":"Transaction reference not found."}`)
	}))
	defer s.Close()
	p.BaseURL = s.URL
	if _, err := p.verifyBooking(t.Context(), "fixture"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatal("lost the missing transaction signal used by subscription recovery")
	}
}
