package staffapi

import (
	"net/http"
	"strconv"

	"hms/internal/hotel"
)

// changeStay extends, shortens or moves a stay. With "preview": true it
// only works out the new dates, room and room charge.
func (a *API) changeStay(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		hotel.StayChangeRequest
		Preview bool `json:"preview"`
		overrideRequest
	}
	err := readJSON(w, r, &req)
	if err == nil && !req.Preview {
		req.Override, err = a.override(r, st, req.overrideRequest)
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	req.By = actor(st)
	ref := r.PathValue("ref")
	c, err := a.o.Hotel.ChangeStay(r.Context(), ref, req.StayChangeRequest, req.Preview)
	if err == nil && !req.Preview {
		details := c.Summary()
		if c.Reason != "" {
			details += " (" + c.Reason + ")"
		}
		a.record(r, st, "stay_changed", ref, details)
	}
	a.ok(w, c, err)
}

func (a *API) lateCheckout(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	ref := r.PathValue("ref")
	f, err := a.o.Hotel.LateCheckout(r.Context(), ref, actor(st))
	if err == nil {
		a.record(r, st, "late_checkout", ref, "")
	}
	a.ok(w, f, err)
}

func (a *API) getCheckoutRules(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	rules, err := a.o.Hotel.CheckoutRules(r.Context())
	a.ok(w, rules, err)
}

func (a *API) setCheckoutRules(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var rules hotel.CheckoutRules
	if err := readJSON(w, r, &rules); err != nil {
		a.fail(w, err)
		return
	}
	rules, err := a.o.Hotel.SetCheckoutRules(r.Context(), rules)
	if err == nil {
		fee := "no late fee"
		if rules.LateFeeKobo > 0 {
			fee = "late fee " + strconv.FormatInt(rules.LateFeeKobo/100, 10)
		} else if rules.LateFeePct > 0 {
			fee = "late fee " + strconv.Itoa(rules.LateFeePct) + "% of a night"
		}
		a.record(r, st, "checkout_rules", "check-out "+rules.CheckoutTime, fee)
	}
	a.ok(w, rules, err)
}

// ---- cancellation rule (T64) ----

func (a *API) getCancelRules(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	rules, err := a.o.Hotel.CancelRules(r.Context())
	a.ok(w, rules, err)
}

func (a *API) setCancelRules(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var rules hotel.CancelRules
	if err := readJSON(w, r, &rules); err != nil {
		a.fail(w, err)
		return
	}
	rules, err := a.o.Hotel.SetCancelRules(r.Context(), rules)
	if err == nil {
		a.record(r, st, "cancel_rules", "cancellation", strconv.Itoa(rules.FreeHours)+" hours free, then keep "+rules.Keep)
	}
	a.ok(w, rules, err)
}

// cancelQuote tells the front desk, before cancelling, what the guest paid,
// what the hotel keeps and what is due back.
func (a *API) cancelQuote(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	q, err := a.o.Hotel.CancelQuote(r.Context(), r.PathValue("ref"))
	a.ok(w, q, err)
}
