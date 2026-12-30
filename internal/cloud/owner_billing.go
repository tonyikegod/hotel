package cloud

import (
	"context"
	"net/http"
	"strings"
)

// The owner's Subscription card: plan, state, next payment, pay now, and
// automatic card charging (T04).

func (s *Server) ownerBillingRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /owner/api/billing", s.ownerAuth(s.ownerBilling))
	m.HandleFunc("POST /owner/api/billing/pay", s.ownerAuth(s.ownerBillingPay))
	m.HandleFunc("POST /owner/api/billing/auto", s.ownerAuth(s.ownerBillingAuto))
	m.HandleFunc("POST /owner/api/billing/forget-card", s.ownerAuth(s.ownerBillingForgetCard))
	m.HandleFunc("GET /owner/billing/return", s.ownerBillingReturn)
}

func (s *Server) ownerBilling(w http.ResponseWriter, r *http.Request, t Tenant) {
	ctx := r.Context()
	set, err := s.control.BillingSettings(ctx)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if err := s.control.EnsureSubscriptions(ctx, set.TrialDays); err != nil {
		s.writeErr(w, err)
		return
	}
	sub, err := s.control.Subscription(ctx, t.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	invoices, err := s.control.Invoices(ctx, t.ID, 12)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	today := lagosDate(s.now())
	plan, _ := s.planShown(ctx, t.ID, sub, set, today)
	out := map[string]any{
		"state":       billingState(sub, today, set.GraceDays),
		"trial":       sub.Trial,
		"days_left":   max(0, int(parseDay(sub.DueDate).Sub(parseDay(today)).Hours()/24)),
		"due_date":    sub.DueDate,
		"suspends_on": addDays(sub.DueDate, set.GraceDays),
		"bill_from":   addDays(sub.DueDate, -billDaysAhead),
		"plan":        plan,
		"invoices":    invoices,
		"paystack":    s.cfg.Paystack.enabled(),
	}
	if inv, open, _ := s.control.OpenInvoice(ctx, t.ID, sub.DueDate); open {
		out["open_invoice"] = inv
	}
	if sub.CardLabel != "" {
		// Only the label: the authorization code is a secret.
		out["card"] = map[string]any{"label": sub.CardLabel, "auto_charge": sub.AutoCharge, "yearly": sub.Yearly}
	}
	writeJSON(w, http.StatusOK, out)
}

// planShown is what a hotel pays now and why, for its owner and the console.
func (s *Server) planShown(ctx context.Context, tenantID int64, sub Subscription, set BillingSettings, today string) (map[string]any, string) {
	rooms, now, day, err := s.roomsToBill(ctx, tenantID, set, today)
	wrong := ""
	if err != nil {
		wrong = err.Error()
	}
	p := planFor(set, sub, max(today, sub.DueDate))
	return map[string]any{
		"price_per_room_kobo": p.Price, "minimum_kobo": p.Minimum, "own": p.Own,
		"extra_after": p.ExtraAfter, "extra_room_kobo": p.ExtraPrice,
		"rooms": rooms, "rooms_now": now, "rooms_day": day, "highest": set.CountHighest,
		"estimate_kobo": p.month(rooms), "year_kobo": p.year(rooms), "year_free": max(0, 12-p.YearMonths) * min(1, p.YearMonths),
	}, wrong
}

func (s *Server) ownerBillingPay(w http.ResponseWriter, r *http.Request, t Tenant) {
	req := struct {
		Months int `json:"months"`
	}{Months: 1}
	if r.ContentLength != 0 {
		if err := readJSON(w, r, &req, 1<<10); err != nil {
			s.writeErr(w, err)
			return
		}
	}
	sub, err := s.control.Subscription(r.Context(), t.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	inv, open, err := s.control.OpenInvoice(r.Context(), t.ID, sub.DueDate)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if !open || inv.AmountKobo == 0 {
		s.writeErr(w, bad("there is nothing to pay yet: your next bill is issued a week before %s", shortDate(sub.DueDate)))
		return
	}
	if req.Months != 1 && (req.Months != 12 || inv.YearKobo == 0) {
		s.writeErr(w, bad("this bill can't be paid for %d months", req.Months))
		return
	}
	u, err := s.startPayLink(r.Context(), t, inv.choose(req.Months, sub.AnchorDay))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": u})
}

func (s *Server) ownerBillingAuto(w http.ResponseWriter, r *http.Request, t Tenant) {
	var req struct {
		On     bool  `json:"on"`
		Yearly *bool `json:"yearly"` // left out: as it was
	}
	if err := readJSON(w, r, &req, 1<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	sub, err := s.control.Subscription(r.Context(), t.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if req.On && sub.CardAuth == "" {
		s.writeErr(w, bad("pay once by card first; that card is then saved for automatic payments"))
		return
	}
	if req.Yearly != nil {
		if err := s.control.SetYearly(r.Context(), t.ID, *req.Yearly); err != nil {
			s.writeErr(w, err)
			return
		}
	}
	if err := s.control.SetAutoCharge(r.Context(), t.ID, req.On); err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) ownerBillingForgetCard(w http.ResponseWriter, r *http.Request, t Tenant) {
	if err := s.control.ForgetCard(r.Context(), t.ID); err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ownerBillingReturn is where Paystack sends the owner back after paying.
// The redirect alone proves nothing, so Paystack is asked for the result.
func (s *Server) ownerBillingReturn(w http.ResponseWriter, r *http.Request) {
	ref := r.URL.Query().Get("reference")
	if ref == "" {
		ref = r.URL.Query().Get("trxref")
	}
	result := "pending"
	a, err := s.control.AttemptByReference(r.Context(), ref)
	if err != nil || !strings.HasPrefix(ref, subRefPrefix) || !s.cfg.Paystack.enabled() {
		http.Redirect(w, r, "/owner/?billing=unknown#billing", http.StatusSeeOther)
		return
	}
	inv, _ := s.control.Invoice(r.Context(), a.InvoiceID)
	switch {
	case a.Status == "success" || inv.PaidReference == ref:
		result = "paid"
	default:
		ch, err := s.cfg.Paystack.VerifyCharge(r.Context(), ref)
		switch {
		case err != nil:
			s.log.Error("paystack verify (subscription)", "reference", ref, "err", err)
		case ch.Status == "success":
			if _, err := s.billingPaid(r.Context(), ref, ch); err != nil {
				s.log.Error("subscription payment", "reference", ref, "err", err)
			}
			if cur, _ := s.control.AttemptByReference(r.Context(), ref); cur.Status == "success" {
				result = "paid"
			} else if cur.Status == "refund_needed" {
				result = "duplicate"
			}
		case ch.Status == "failed":
			s.control.SetAttempt(r.Context(), ref, "failed", ch.GatewayResponse)
			result = "failed"
		}
	}
	http.Redirect(w, r, "/owner/?billing="+result+"#billing", http.StatusSeeOther)
}
