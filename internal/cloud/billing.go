package cloud

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"hms/internal/store"
)

// Hotel subscriptions (T04).
//
// The owner's decisions:
//   - each hotel pays a price per active room each month, with an optional
//     monthly minimum, both set by the platform admin (billing_settings);
//   - a free first year (T83; 30 days before) and 3 days of grace after a bill falls due (both
//     editable by the admin);
//   - owners pay with a Paystack link, or a saved card is charged
//     automatically on the due date;
//   - reminders go by email, SMS and Telegram;
//   - unpaid after the grace period, a hotel's online booking, guest
//     messages and owner alerts stop, and the owner dashboard shows only the
//     billing page. The hotel PC, syncing and the staff app keep working
//     (rule 1): an unpaid hotel never loses its data or its daily work;
//   - a price change applies from each hotel's next bill.
//
// One goroutine (billingLoop) looks at every hotel each hour (rule 13). It
// opens a hotel's database only to count rooms when a bill is issued, once a
// month. Every step is safe to repeat (rule 9): bills are unique per period,
// a payment settles a bill only once, a card is charged at most once a day,
// and each reminder is sent once per channel.

const (
	billDaysAhead = 7 // bills are issued this many days before they fall due
	subRefPrefix  = "sub-"
)

func (s *Server) now() time.Time {
	if s.cfg.Now != nil {
		return s.cfg.Now()
	}
	return time.Now()
}

// ---- dates (YYYY-MM-DD in Lagos) ----

func lagosDate(t time.Time) string { return t.In(lagos()).Format("2006-01-02") }

func parseDay(d string) time.Time {
	t, err := time.Parse("2006-01-02", d)
	if err != nil {
		return time.Time{}
	}
	return t
}

func addDays(d string, n int) string { return parseDay(d).AddDate(0, 0, n).Format("2006-01-02") }

func dayOf(d string) int { return parseDay(d).Day() }

// addMonth returns the billing day in the month after d: the anchor day,
// or the last day of that month if it is shorter (31 Jan -> 28 Feb -> 31 Mar).
func addMonth(d string, anchor int) string {
	t := parseDay(d)
	first := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 1, 0)
	last := first.AddDate(0, 1, -1).Day()
	return time.Date(first.Year(), first.Month(), min(anchor, last), 0, 0, 0, 0, time.UTC).Format("2006-01-02")
}

// billingState works out a hotel's state on a given day.
func billingState(sub Subscription, today string, graceDays int) string {
	switch {
	case sub.Free:
		return "free"
	case today < sub.DueDate && sub.Trial:
		return "trial"
	case today < sub.DueDate:
		return "active"
	case today >= addDays(sub.DueDate, graceDays):
		return "suspended"
	}
	return "past_due"
}

// billAmount is rooms x price, but never below the monthly minimum.
func billAmount(rooms int, set BillingSettings) int64 {
	return max(int64(rooms)*set.PricePerRoomKobo, set.MinimumKobo)
}

// nextDue is the due date after a bill is paid on day today. Normally the
// next month simply follows. A hotel that pays after it was suspended starts
// a fresh month on the day it pays, so it never pays for days it could not
// use.
func nextDue(inv Invoice, sub Subscription, today string, graceDays int) (string, int) {
	if today >= addDays(inv.PeriodStart, graceDays) {
		return addMonth(today, dayOf(today)), dayOf(today)
	}
	return inv.PeriodEnd, sub.AnchorDay
}

// ---- the loop ----

// countRows keeps what SQLite plans its searches with up to date (T153).
func (s *Server) countRows(ctx context.Context) {
	for name, db := range map[string]*sql.DB{"control": s.control.db, "directory": s.guide.DB} {
		if err := store.Count(ctx, db); err != nil && ctx.Err() == nil {
			s.log.Warn("counting rows for faster searches", "database", name, "err", err)
		}
	}
}

func (s *Server) billingLoop(ctx context.Context) {
	every := s.cfg.BillingEvery
	if every == 0 {
		every = time.Hour
	}
	counted := ""
	for {
		if day := lagosDate(s.now()); day != counted { // at the start, then once a day
			counted = day
			s.countRows(ctx)
		}
		s.purgeDrafts(ctx)
		if err := s.RunBilling(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("billing run", "err", err)
		} else {
			s.billedAt.Store(s.now().Unix())
		}
		s.watchHealth(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// RunBilling looks at every hotel once: issues bills that are due within a
// week, charges saved cards on the due date, moves hotels between trial,
// active, past due and suspended, and sends reminders. Safe to run any
// number of times.
func (s *Server) RunBilling(ctx context.Context) error {
	s.billingMu.Lock()
	defer s.billingMu.Unlock()
	set, err := s.control.BillingSettings(ctx)
	if err != nil {
		return err
	}
	if err := s.control.EnsureSubscriptions(ctx, set.TrialDays); err != nil {
		return err
	}
	tenants, err := s.control.ListTenants(ctx)
	if err != nil {
		return err
	}
	for _, t := range tenants {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.billHotel(ctx, t, set); err != nil {
			s.log.Error("billing", "hotel", t.Slug, "err", err)
		}
	}
	return nil
}

func (s *Server) billHotel(ctx context.Context, t Tenant, set BillingSettings) error {
	sub, err := s.control.Subscription(ctx, t.ID)
	if err != nil {
		return err
	}
	if sub.Free { // T70: no bills, charges or notices
		if t.BillingState != "free" {
			return s.control.SetBillingState(ctx, t.ID, "free")
		}
		return nil
	}
	today := lagosDate(s.now())
	inv, open, err := s.control.OpenInvoice(ctx, t.ID, sub.DueDate)
	if err != nil {
		return err
	}
	if !open && today >= addDays(sub.DueDate, -billDaysAhead) {
		if inv, open, err = s.issueBill(ctx, t, sub, set); err != nil {
			return err
		}
		if open && inv.AmountKobo == 0 {
			// Nothing to pay (no price set, or no rooms and no minimum).
			if _, err := s.settleBill(ctx, t, inv, "free", ""); err != nil {
				return err
			}
			return nil
		}
	}
	if open && today >= sub.DueDate && sub.AutoCharge && sub.CardAuth != "" {
		if paid := s.chargeCard(ctx, t, sub, inv, today); paid {
			return nil
		}
	}
	state := billingState(sub, today, set.GraceDays)
	if state != t.BillingState {
		if err := s.control.SetBillingState(ctx, t.ID, state); err != nil {
			return err
		}
		s.log.Info("billing state", "hotel", t.Slug, "from", t.BillingState, "to", state)
		t.BillingState = state
	}
	if !open {
		s.trialEnding(ctx, t, sub, set, today)
		return nil
	}
	switch state {
	case "past_due":
		s.billNotice(ctx, t, "overdue", inv, sub)
	case "suspended":
		s.billNotice(ctx, t, "suspended", inv, sub)
	}
	return nil
}

// issueBill creates the bill for the period starting at the due date. Rooms
// are counted from the hotel's database now; the amount is then fixed.
func (s *Server) issueBill(ctx context.Context, t Tenant, sub Subscription, set BillingSettings) (Invoice, bool, error) {
	// A bill may exist already (paid or voided): never issue a second one.
	existing, err := s.control.Invoices(ctx, t.ID, 3)
	if err != nil {
		return Invoice{}, false, err
	}
	for _, i := range existing {
		if i.PeriodStart == sub.DueDate {
			return i, i.Status == "open", nil
		}
	}
	st := s.readHotelStats(ctx, t.ID, "", "")
	if st.Err != "" {
		return Invoice{}, false, fmt.Errorf("counting rooms: %s", st.Err)
	}
	inv, created, err := s.control.IssueInvoice(ctx, Invoice{
		TenantID: t.ID, PeriodStart: sub.DueDate, PeriodEnd: addMonth(sub.DueDate, sub.AnchorDay),
		Rooms: st.Rooms, PricePerRoomKobo: set.PricePerRoomKobo, AmountKobo: billAmount(st.Rooms, set),
	})
	if err != nil {
		return Invoice{}, false, err
	}
	if created && inv.AmountKobo > 0 {
		s.log.Info("bill issued", "hotel", t.Slug, "amount_kobo", inv.AmountKobo, "due", inv.PeriodStart)
		s.billNotice(ctx, t, "due_soon", inv, sub)
	}
	return inv, inv.Status == "open", nil
}

// settleBill marks a bill paid and reactivates the hotel at once. It
// returns false if the bill was already paid (a repeated webhook, or a
// second payment).
func (s *Server) settleBill(ctx context.Context, t Tenant, inv Invoice, by, reference string) (bool, error) {
	sub, err := s.control.Subscription(ctx, t.ID)
	if err != nil {
		return false, err
	}
	set, err := s.control.BillingSettings(ctx)
	if err != nil {
		return false, err
	}
	today := lagosDate(s.now())
	due, anchor := nextDue(inv, sub, today, set.GraceDays)
	ok, err := s.control.SettleInvoice(ctx, inv, by, reference, due, anchor)
	if err != nil || !ok {
		return ok, err
	}
	sub.DueDate, sub.AnchorDay, sub.Trial = due, anchor, false
	// A first payment may also have extended the due date.
	if current, e := s.control.Subscription(ctx, t.ID); e == nil {
		sub = current
		due = current.DueDate
	}
	state := billingState(sub, today, set.GraceDays)
	if err := s.control.SetBillingState(ctx, t.ID, state); err != nil {
		return true, err
	}
	s.log.Info("bill paid", "hotel", t.Slug, "by", by, "amount_kobo", inv.AmountKobo, "next_due", due)
	if inv.AmountKobo > 0 {
		s.billNotice(ctx, t, "paid", inv, sub)
	}
	return true, nil
}

// chargeCard charges the saved card for an open bill, at most once a day.
func (s *Server) chargeCard(ctx context.Context, t Tenant, sub Subscription, inv Invoice, today string) bool {
	if !s.cfg.Paystack.enabled() {
		return false
	}
	ref := fmt.Sprintf("%s%d-card-%s", subRefPrefix, inv.ID, today)
	added, err := s.control.AddAttempt(ctx, Attempt{Reference: ref, InvoiceID: inv.ID, Kind: "card"})
	if err != nil || !added {
		return false // already tried today
	}
	card := Card{Code: sub.CardAuth, Email: sub.CardEmail}
	res, err := s.cfg.Paystack.ChargeCard(ctx, card, inv.AmountKobo, ref,
		map[string]any{"kind": "subscription", "tenant_id": t.ID, "invoice_id": inv.ID})
	switch {
	case err != nil:
		// Not known whether the bank took the money: leave the attempt
		// pending. If it did, the webhook settles the bill.
		s.log.Error("charging saved card", "hotel", t.Slug, "reference", ref, "err", err)
		return false
	case res.Status == "success" && res.Amount >= inv.AmountKobo:
		paid, _ := s.billingPaid(ctx, ref, res)
		return paid
	case res.Status == "failed":
		why := res.GatewayResponse
		if why == "" {
			why = "declined"
		}
		s.control.SetAttempt(ctx, ref, "failed", why)
		s.billNoticeExtra(ctx, t, "card_failed", inv, sub, why, today)
	}
	return false
}

// billingPaid applies a successful Paystack charge for a subscription. It is
// called by the webhook, the return page and the card charge, in any order
// and any number of times; the bill is settled exactly once. A second
// payment for a bill already paid is kept as refund_needed.
func (s *Server) billingPaid(ctx context.Context, ref string, ch paystackCharge) (bool, error) {
	a, err := s.control.AttemptByReference(ctx, ref)
	if err != nil {
		return false, err
	}
	inv, err := s.control.Invoice(ctx, a.InvoiceID)
	if err != nil {
		return false, err
	}
	if ch.Amount < inv.AmountKobo {
		s.log.Error("subscription payment lower than the bill", "reference", ref, "got", ch.Amount, "want", inv.AmountKobo)
		return false, nil
	}
	t, err := s.control.TenantByID(ctx, inv.TenantID)
	if err != nil {
		return false, err
	}
	by := map[string]string{"link": "link", "card": "card"}[a.Kind]
	ok, err := s.settleBill(ctx, t, inv, by, ref)
	if err != nil {
		return false, err
	}
	if ok {
		s.control.SetAttempt(ctx, ref, "success", "")
		if card := ch.card(); card.Reusable && card.Code != "" && card.Channel == "card" && card.Email != "" {
			if err := s.control.SaveCard(ctx, t.ID, card.Code, card.Label(), card.Email); err != nil {
				s.log.Error("saving card", "hotel", t.Slug, "err", err)
			}
		}
		return true, nil
	}
	cur, _ := s.control.Invoice(ctx, inv.ID)
	if cur.PaidReference == ref {
		return false, nil // the same payment reported again
	}
	// A different payment for a bill that was already paid.
	if changed, _ := s.control.SetAttempt(ctx, ref, "refund_needed", "bill already paid"); changed {
		s.log.Error("subscription paid twice: refund needed", "hotel", t.Slug, "reference", ref, "invoice", inv.ID)
	}
	return false, nil
}

// billingWebhook handles charge.success for subscription references.
func (s *Server) billingWebhook(ctx context.Context, body []byte) {
	var ev struct {
		Data paystackCharge `json:"data"`
	}
	if json.Unmarshal(body, &ev) != nil || ev.Data.Status != "success" {
		return
	}
	if _, err := s.billingPaid(ctx, ev.Data.Reference, ev.Data); err != nil {
		s.log.Error("subscription webhook", "reference", ev.Data.Reference, "err", err)
	}
}

// startPayLink opens a Paystack checkout for the hotel's open bill.
func (s *Server) startPayLink(ctx context.Context, t Tenant, inv Invoice) (string, error) {
	if !s.cfg.Paystack.enabled() {
		return "", bad("online payment is not set up on this platform yet; please contact support")
	}
	email, err := s.checkoutEmail(ctx, t.ID)
	if err != nil {
		return "", err
	}
	b := make([]byte, 6)
	rand.Read(b)
	ref := fmt.Sprintf("%s%d-link-%s", subRefPrefix, inv.ID, hex.EncodeToString(b))
	if _, err := s.control.AddAttempt(ctx, Attempt{Reference: ref, InvoiceID: inv.ID, Kind: "link"}); err != nil {
		return "", err
	}
	return s.cfg.Paystack.Initialize(ctx, email, inv.AmountKobo, ref, s.cfg.PublicURL+"/owner/billing/return", "",
		map[string]any{"kind": "subscription", "tenant_id": t.ID, "invoice_id": inv.ID})
}

// ---- effects of an unpaid subscription ----

// billingSuspended says whether cloud features are stopped for non-payment.
func billingSuspended(t Tenant) bool { return t.BillingState == "suspended" }

// ownerAllowedWhileUnpaid lists what an owner can still reach while the
// subscription is suspended: their status and the billing page.
func ownerAllowedWhileUnpaid(path string) bool {
	return path == "/owner/api/status" || strings.HasPrefix(path, "/owner/api/billing")
}
