package cloud

import (
	"fmt"
	"net/http"
	"strings"
)

// Subscriptions in the admin console (T04): the platform's prices, each
// hotel's bills and payments, and free days.

func (s *Server) adminBillingRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /admin/api/billing/settings", s.adminMay("money", s.adminBillingSettings))
	m.HandleFunc("POST /admin/api/billing/settings", s.adminAuth(s.sure(s.adminSetBillingSettings)))
	m.HandleFunc("GET /admin/api/hotels/{id}/billing", s.adminMay("money", s.adminHotelBilling))
	m.HandleFunc("POST /admin/api/hotels/{id}/billing/extend", s.adminMay("money", s.sure(s.adminExtendBilling)))
	m.HandleFunc("POST /admin/api/hotels/{id}/billing/free", s.adminMay("money", s.sure(s.adminFreeBilling)))
}

func (s *Server) adminBillingSettings(w http.ResponseWriter, r *http.Request, a Admin) {
	set, err := s.control.BillingSettings(r.Context())
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, set)
}

// adminSetBillingSettings changes the prices. Bills already issued keep
// their amount; the new price applies from each hotel's next bill.
func (s *Server) adminSetBillingSettings(w http.ResponseWriter, r *http.Request, a Admin) {
	var req BillingSettings
	if err := readJSON(w, r, &req, 4<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	if err := s.control.SetBillingSettings(r.Context(), req); err != nil {
		s.writeErr(w, err)
		return
	}
	s.control.RecordAdmin(r.Context(), a, "billing_settings", 0, fmt.Sprintf("%s per room, minimum %s, trial %d days, grace %d days",
		Naira(req.PricePerRoomKobo), Naira(req.MinimumKobo), req.TrialDays, req.GraceDays))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) adminHotelBilling(w http.ResponseWriter, r *http.Request, a Admin) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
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
	invoices, err := s.control.Invoices(ctx, t.ID, 24)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	attempts, err := s.control.Attempts(ctx, t.ID, 50)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"state": billingState(sub, lagosDate(s.now()), set.GraceDays), "trial": sub.Trial, "free": sub.Free, "due_date": sub.DueDate,
		"card_label": sub.CardLabel, "auto_charge": sub.AutoCharge, "invoices": invoices, "attempts": attempts,
	})
}

// adminFreeBilling makes a hotel free with no end date (T70), or ends that,
// which starts a normal free trial from today.
func (s *Server) adminFreeBilling(w http.ResponseWriter, r *http.Request, a Admin) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	var req struct {
		Free   bool   `json:"free"`
		Reason string `json:"reason"`
	}
	if err := readJSON(w, r, &req, 4<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	if strings.TrimSpace(req.Reason) == "" {
		s.writeErr(w, bad("write why, so you remember later"))
		return
	}
	ctx := r.Context()
	set, err := s.control.BillingSettings(ctx)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if err := s.control.SetFree(ctx, t.ID, req.Free, lagosDate(s.now()), set.TrialDays); err != nil {
		s.writeErr(w, err)
		return
	}
	sub, err := s.control.Subscription(ctx, t.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	state := billingState(sub, lagosDate(s.now()), set.GraceDays)
	if err := s.control.SetBillingState(ctx, t.ID, state); err != nil {
		s.writeErr(w, err)
		return
	}
	action, detail := "billing_free", "free with no end date"
	if !req.Free {
		action, detail = "billing_free_end", "free use ended, trial until "+sub.DueDate
	}
	s.control.RecordAdmin(ctx, a, action, t.ID, detail+": "+req.Reason)
	writeJSON(w, http.StatusOK, map[string]any{"state": state, "due_date": sub.DueDate})
}

// adminExtendBilling gives a hotel free days: its due date moves on and the
// open bill for the old date is voided (a new one is issued later). This is
// also how to restore a hotel that paid outside Paystack.
func (s *Server) adminExtendBilling(w http.ResponseWriter, r *http.Request, a Admin) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	var req struct {
		Days   int    `json:"days"`
		Reason string `json:"reason"`
	}
	if err := readJSON(w, r, &req, 4<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	if req.Days < 1 || req.Days > 366 {
		s.writeErr(w, bad("give between 1 and 366 days"))
		return
	}
	if req.Reason == "" {
		s.writeErr(w, bad("write why, so you remember later"))
		return
	}
	ctx := r.Context()
	sub, err := s.control.Subscription(ctx, t.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	// Free days start from today for a hotel already past its due date.
	today := lagosDate(s.now())
	from := sub.DueDate
	if today > from {
		from = today
	}
	newDue := addDays(from, req.Days)
	if err := s.control.ExtendSubscription(ctx, t.ID, sub.DueDate, newDue); err != nil {
		s.writeErr(w, err)
		return
	}
	set, _ := s.control.BillingSettings(ctx)
	sub.DueDate = newDue
	if err := s.control.SetBillingState(ctx, t.ID, billingState(sub, today, set.GraceDays)); err != nil {
		s.writeErr(w, err)
		return
	}
	s.control.RecordAdmin(ctx, a, "billing_extend", t.ID, fmt.Sprintf("%d days, now due %s: %s", req.Days, newDue, req.Reason))
	writeJSON(w, http.StatusOK, map[string]any{"due_date": newDue})
}
