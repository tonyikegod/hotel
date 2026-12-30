package cloud

import (
	"fmt"
	"net/http"
	"strings"

	"hms/internal/hotel"
)

// Subscriptions in the admin console (T04): the platform's prices, each
// hotel's bills and payments, and free days.

func (s *Server) adminBillingRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /admin/api/billing/settings", s.adminMay("money", s.adminBillingSettings))
	m.HandleFunc("POST /admin/api/billing/settings", s.adminAuth(s.sure(s.adminSetBillingSettings)))
	m.HandleFunc("POST /admin/api/billing/preview", s.adminMay("money", s.adminPreviewPrices))
	m.HandleFunc("POST /admin/api/hotels/{id}/billing/price", s.adminMay("money", s.sure(s.adminOwnPrice)))
	m.HandleFunc("POST /admin/api/hotels/{id}/billing/paid", s.adminMay("money", s.sure(s.adminBillPaid)))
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
	writeJSON(w, http.StatusOK, struct {
		BillingSettings
		LastRun *billRun `json:"last_run,omitempty"`
	}{set, s.lastBilling.Load()})
}

// readPrices is the prices in a request on top of those in force, so a page
// that doesn't know a setting leaves it as it is.
func (s *Server) readPrices(w http.ResponseWriter, r *http.Request) (BillingSettings, error) {
	set, err := s.control.BillingSettings(r.Context())
	if err != nil {
		return set, err
	}
	return set, readJSON(w, r, &set, 4<<10)
}

// adminPreviewPrices says what prices would bring in, without saving them.
func (s *Server) adminPreviewPrices(w http.ResponseWriter, r *http.Request, a Admin) {
	set, err := s.readPrices(w, r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	p, err := s.previewPrices(r.Context(), set)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// adminSetBillingSettings changes the prices. Bills already issued keep
// their amount; the new price applies from each hotel's next bill.
func (s *Server) adminSetBillingSettings(w http.ResponseWriter, r *http.Request, a Admin) {
	req, err := s.readPrices(w, r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if err := s.control.SetBillingSettings(r.Context(), req); err != nil {
		s.writeErr(w, err)
		return
	}
	s.control.RecordAdmin(r.Context(), a, "billing_settings", 0, req.words())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// words is the settings on one line, for the history.
func (b BillingSettings) words() string {
	w := fmt.Sprintf("%s per room, minimum %s, trial %d days, grace %d days", Naira(b.PricePerRoomKobo), Naira(b.MinimumKobo), b.TrialDays, b.GraceDays)
	if b.ExtraAfter > 0 {
		w += fmt.Sprintf(", %s for each room after %d", Naira(b.ExtraRoomKobo), b.ExtraAfter)
	}
	if b.YearMonths > 0 {
		w += fmt.Sprintf(", a year costs %d months", b.YearMonths)
	}
	if b.FoundingHotels > 0 {
		w += fmt.Sprintf(", first %d hotels %d days free", b.FoundingHotels, b.FoundingDays)
	}
	if b.CountHighest {
		w += ", highest number of rooms counted"
	}
	return w
}

// adminOwnPrice agrees a price with one hotel, or ends that. It applies from
// the hotel's next bill.
func (s *Server) adminOwnPrice(w http.ResponseWriter, r *http.Request, a Admin) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	var req struct {
		Price   *int64 `json:"price_per_room_kobo"` // null: everybody's price again
		Minimum *int64 `json:"minimum_kobo"`        // null: everybody's minimum
		Until   string `json:"until"`
		Reason  string `json:"reason"`
	}
	if err := readJSON(w, r, &req, 4<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	if strings.TrimSpace(req.Reason) == "" {
		s.writeErr(w, bad("write why, so you remember later"))
		return
	}
	if req.Until != "" && req.Until < lagosDate(s.now()) {
		s.writeErr(w, bad("the last day of the price is already over"))
		return
	}
	if err := s.control.SetOwnPrice(r.Context(), t.ID, req.Price, req.Minimum, req.Until); err != nil {
		s.writeErr(w, err)
		return
	}
	detail := "everybody's price again"
	if req.Price != nil {
		detail = Naira(*req.Price) + " per room"
		if req.Minimum != nil {
			detail += ", minimum " + Naira(*req.Minimum)
		}
		if req.Until != "" {
			detail += ", until " + req.Until
		}
	}
	s.control.RecordAdmin(r.Context(), a, "billing_price", t.ID, detail+": "+req.Reason)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// adminBillPaid settles an open bill that was paid outside Paystack, such as
// by bank transfer or cash. If the owner also pays online, that second
// payment is flagged for a refund like any other.
func (s *Server) adminBillPaid(w http.ResponseWriter, r *http.Request, a Admin) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	var req struct {
		Invoice int64  `json:"invoice"`
		Months  int    `json:"months"`
		Reason  string `json:"reason"`
	}
	if err := readJSON(w, r, &req, 4<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	ctx := r.Context()
	sub, err := s.control.Subscription(ctx, t.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	inv, err := s.control.Invoice(ctx, req.Invoice)
	switch {
	case err != nil:
	case inv.TenantID != t.ID:
		err = bad("that bill belongs to another hotel")
	case inv.PeriodStart != sub.DueDate:
		err = &hotel.Error{Code: "conflict", Msg: "this bill is already paid or no longer applies; reload the page"}
	case strings.TrimSpace(req.Reason) == "":
		err = bad("write how it was paid, such as the bank and the transfer's reference")
	case req.Months != 1 && (req.Months != 12 || inv.YearKobo == 0):
		err = bad("this bill can be paid for one month%s", map[bool]string{true: " or a year"}[inv.YearKobo > 0])
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	done, err := s.settleBill(ctx, t, inv, req.Months, "hand", strings.TrimSpace(req.Reason))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if !done {
		s.writeErr(w, &hotel.Error{Code: "conflict", Msg: "this bill is already paid or cancelled; reload the page"})
		return
	}
	paid, _ := s.control.Invoice(ctx, inv.ID)
	s.control.RecordAdmin(ctx, a, "billing_paid", t.ID, fmt.Sprintf("bill %d, %s for %s: %s", inv.ID, Naira(paid.AmountKobo), plural(paid.Months, "month"), req.Reason))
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
	today := lagosDate(s.now())
	plan, planErr := s.planShown(ctx, t.ID, sub, set, today)
	var own map[string]any
	if sub.OwnPrice.Valid {
		own = map[string]any{"price_per_room_kobo": sub.OwnPrice.Int64, "until": sub.OwnUntil}
		if sub.OwnMinimum.Valid {
			own["minimum_kobo"] = sub.OwnMinimum.Int64
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"plan": plan, "plan_error": planErr, "own": own, "founding": sub.Founding, "yearly": sub.Yearly,
		"state": billingState(sub, today, set.GraceDays), "trial": sub.Trial, "free": sub.Free, "due_date": sub.DueDate,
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
