package cloud

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Card is a Paystack card authorization that can be charged again.
type Card struct {
	Code     string // authorization_code: a secret
	Reusable bool
	Channel  string
	Last4    string
	Brand    string
	Email    string
}

// Label is how the card is shown to its owner, e.g. "Visa ending 4081".
func (c Card) Label() string {
	brand := strings.TrimSpace(c.Brand)
	if brand == "" {
		brand = "Card"
	} else {
		brand = strings.ToUpper(brand[:1]) + brand[1:]
	}
	return brand + " ending " + c.Last4
}

type paystackCharge struct {
	Status          string `json:"status"`
	Amount          int64  `json:"amount"`
	Currency        string `json:"currency"`
	Reference       string `json:"reference"`
	GatewayResponse string `json:"gateway_response"`
	Authorization   struct {
		AuthorizationCode string `json:"authorization_code"`
		Reusable          bool   `json:"reusable"`
		Channel           string `json:"channel"`
		Last4             string `json:"last4"`
		Brand             string `json:"brand"`
	} `json:"authorization"`
	Customer struct {
		Email string `json:"email"`
	} `json:"customer"`
}

func (p paystackCharge) card() Card {
	a := p.Authorization
	return Card{Code: a.AuthorizationCode, Reusable: a.Reusable, Channel: a.Channel, Last4: a.Last4, Brand: a.Brand, Email: p.Customer.Email}
}

// VerifyCharge is Verify plus the card used, so it can be saved for
// automatic monthly charges.
func (p *Paystack) VerifyCharge(ctx context.Context, reference string) (paystackCharge, error) {
	var out paystackCharge
	err := p.call(ctx, http.MethodGet, "/transaction/verify/"+url.PathEscape(reference), nil, &out)
	return out, err
}

// ChargeCard charges a saved card. Paystack answers success, failed, or
// (rarely) something pending, which is then settled by the webhook.
func (p *Paystack) ChargeCard(ctx context.Context, card Card, amountKobo int64, reference string, meta map[string]any) (paystackCharge, error) {
	var out paystackCharge
	err := p.call(ctx, http.MethodPost, "/transaction/charge_authorization", map[string]any{
		"authorization_code": card.Code,
		"email":              card.Email,
		"amount":             strconv.FormatInt(amountKobo, 10),
		"currency":           "NGN",
		"reference":          reference,
		"metadata":           meta,
	}, &out)
	return out, err
}
