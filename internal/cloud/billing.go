package cloud

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"hms/internal/hotel"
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
// The prices themselves are in billing_price.go (T185).
//
// One goroutine (billingLoop) looks at every hotel each hour (rule 13). It
// reads all subscriptions and open bills at once and goes further only into
// the hotels where something is to be done. Every step is safe to repeat
// (rule 9): bills are unique per period, a payment settles a bill only once,
// a card is charged at most once a day and never while an earlier charge is
// still unknown, and each reminder is sent once per channel. Reminders wait
// until the money is done, so a slow email or SMS company can't hold up bills.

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

// addMonths is addMonth n times.
func addMonths(d string, anchor, n int) string {
	for range n {
		d = addMonth(d, anchor)
	}
	return d
}

// billAmount is a month at everybody's price, never below the minimum.
func billAmount(rooms int, set BillingSettings) int64 {
	return planFor(set, Subscription{}, "").month(rooms)
}

// nextDue is the due date after a bill is paid on day today. Normally the
// next month simply follows. A hotel that pays after it was suspended starts
// a fresh month on the day it pays, so it never pays for days it could not
// use.
func nextDue(inv Invoice, sub Subscription, today string, graceDays int) (string, int) {
	if today >= addDays(inv.PeriodStart, graceDays) {
		return addMonths(today, dayOf(today), max(1, inv.Months)), dayOf(today)
	}
	return inv.PeriodEnd, sub.AnchorDay
}

// ---- the loop ----

// countRows keeps what SQLite plans its searches with up to date (T155).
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

// billRun is what one run did, for the console.
type billRun struct {
	At       string `json:"at"`
	TookMS   int64  `json:"took_ms"`
	Hotels   int    `json:"hotels"`
	Looked   int    `json:"looked"` // hotels where something was to be done
	Bills    int    `json:"bills"`
	Errors   int    `json:"errors"`
	Messages int    `json:"messages"`
	Unsent   int    `json:"unsent"` // tried again on the next run

	cardTrouble int // charges in a row whose outcome we didn't hear
	queue       []reminder
}

type billRunKey struct{}

// runOf is the billing run ctx belongs to, or nil outside one.
func runOf(ctx context.Context) *billRun {
	r, _ := ctx.Value(billRunKey{}).(*billRun)
	return r
}

const paystackTries = 3 // failures in a row before Paystack is left alone until the next run

// RunBilling looks at every hotel once: finds out about payments that never
// reported back, issues bills that are due within a week, charges saved cards
// on the due date, moves hotels between trial, active, past due and
// suspended, and sends reminders. Safe to run any number of times, and to be
// cut off anywhere: the next run goes on from there.
func (s *Server) RunBilling(ctx context.Context) error {
	run := &billRun{At: stamp(s.now())}
	began := time.Now()
	err := s.runBilling(context.WithValue(ctx, billRunKey{}, run), run)
	if err == nil {
		// Other billing work may go on meanwhile: each reminder is claimed
		// before it is sent.
		s.sendReminders(ctx, run)
	}
	run.TookMS = time.Since(began).Milliseconds()
	s.lastBilling.Store(run)
	return err
}

func (s *Server) runBilling(ctx context.Context, run *billRun) error {
	s.billingMu.Lock()
	defer s.billingMu.Unlock()
	set, err := s.control.BillingSettings(ctx)
	if err != nil {
		return err
	}
	if err := s.control.EnsureSubscriptions(ctx, set.TrialDays); err != nil {
		return err
	}
	today := lagosDate(s.now())
	if err := s.noteRooms(ctx, today); err != nil {
		// Not a reason to stop: a bill counts the rooms again itself.
		s.log.Error("keeping room counts", "err", err)
	}
	s.askAboutPayments(ctx)

	tenants, err := s.control.ListTenants(ctx)
	if err != nil {
		return err
	}
	subs, err := s.control.Subscriptions(ctx)
	if err != nil {
		return err
	}
	open, err := s.control.OpenInvoices(ctx)
	if err != nil {
		return err
	}
	for _, t := range tenants {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		run.Hotels++
		inv, isOpen := open[t.ID]
		if sub, ok := subs[t.ID]; ok && quiet(t, sub, isOpen && inv.PeriodStart == sub.DueDate, set, today) {
			continue
		}
		run.Looked++
		if err := s.billHotelSafely(ctx, t, set); err != nil {
			run.Errors++
			s.log.Error("billing", "hotel", t.Slug, "err", err)
		}
	}
	return nil
}

// quiet says that there is nothing to do for a hotel today, from what was
// read for all of them at once.
func quiet(t Tenant, sub Subscription, open bool, set BillingSettings, today string) bool {
	if sub.Free {
		return t.BillingState == "free"
	}
	early := billDaysAhead
	if sub.Trial {
		early = trialWordDays
	}
	return !open && today < addDays(sub.DueDate, -early) && t.BillingState == billingState(sub, today, set.GraceDays)
}

// billHotelSafely keeps a fault with one hotel from stopping everybody's.
func (s *Server) billHotelSafely(ctx context.Context, t Tenant, set BillingSettings) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("stopped by a fault: %v", p)
		}
	}()
	return s.billHotel(ctx, t, set)
}

// billHotel does what is due for one hotel. It reads the subscription again:
// the hotel may have paid since the run began.
func (s *Server) billHotel(ctx context.Context, t Tenant, set BillingSettings) error {
	sub, err := s.control.Subscription(ctx, t.ID)
	if err != nil {
		return err
	}
	if sub.Free { // T70: no bills, charges or notices
		if t.BillingState != "free" {
			_, err = s.control.SetBillingStateFor(ctx, sub, "free")
		}
		return err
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
			if _, err := s.settleBill(ctx, t, inv, 1, "free", ""); err != nil {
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
		changed, err := s.control.SetBillingStateFor(ctx, sub, state)
		if err != nil {
			return err
		}
		if !changed {
			return nil // paid or given free days this very moment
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
	default: // also when the first try to send it failed
		s.billNotice(ctx, t, "due_soon", inv, sub)
	}
	return nil
}

// issueBill creates the bill for the period starting at the due date. Rooms
// and prices are fixed from then on.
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
	rooms, _, day, err := s.roomsToBill(ctx, t.ID, set, lagosDate(s.now()))
	if err != nil {
		return Invoice{}, false, err
	}
	inv, created, err := s.control.IssueInvoice(ctx, planFor(set, sub, sub.DueDate).bill(t.ID, sub.DueDate, sub.AnchorDay, rooms, day))
	if err != nil {
		return Invoice{}, false, err
	}
	if created && inv.AmountKobo > 0 {
		if run := runOf(ctx); run != nil {
			run.Bills++
		}
		s.log.Info("bill issued", "hotel", t.Slug, "rooms", inv.Rooms, "amount_kobo", inv.AmountKobo, "due", inv.PeriodStart)
	}
	return inv, inv.Status == "open", nil
}

// settleBill marks a bill paid, for a month or the year offered on it, and reactivates the hotel at once. It
// returns false if the bill was already paid (a repeated webhook, or a
// second payment).
func (s *Server) settleBill(ctx context.Context, t Tenant, inv Invoice, months int, by, reference string) (bool, error) {
	sub, err := s.control.Subscription(ctx, t.ID)
	if err != nil {
		return false, err
	}
	set, err := s.control.BillingSettings(ctx)
	if err != nil {
		return false, err
	}
	today := lagosDate(s.now())
	inv = inv.choose(months, sub.AnchorDay)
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
	s.log.Info("bill paid", "hotel", t.Slug, "by", by, "amount_kobo", inv.AmountKobo, "months", inv.Months, "next_due", due)
	if inv.AmountKobo > 0 {
		s.billNotice(ctx, t, "paid", inv, sub)
	}
	return true, nil
}

// chargeCard charges the saved card for an open bill, at most once a day.
func (s *Server) chargeCard(ctx context.Context, t Tenant, sub Subscription, inv Invoice, today string) bool {
	run := runOf(ctx)
	if !s.cfg.Paystack.enabled() || run != nil && run.cardTrouble >= paystackTries {
		return false
	}
	// A charge we never heard back from may have taken the money. Never
	// charge again before Paystack has said what became of it.
	if old, waiting, err := s.control.PendingCard(ctx, inv.ID); err != nil {
		return false
	} else if waiting {
		switch paid, known := s.askAbout(ctx, old); {
		case paid:
			return true
		case !known:
			return false
		}
	}
	if sub.Yearly {
		inv = inv.choose(12, sub.AnchorDay)
	}
	ref := fmt.Sprintf("%s%d-card-%s", subRefPrefix, inv.ID, today)
	added, err := s.control.AddAttempt(ctx, Attempt{Reference: ref, InvoiceID: inv.ID, Kind: "card", Amount: inv.AmountKobo, Months: inv.Months})
	if err != nil || !added {
		return false // already tried today
	}
	card := Card{Code: sub.CardAuth, Email: sub.CardEmail}
	res, err := s.cfg.Paystack.ChargeCard(ctx, card, inv.AmountKobo, ref,
		map[string]any{"kind": "subscription", "tenant_id": t.ID, "invoice_id": inv.ID})
	if run != nil {
		if err != nil {
			run.cardTrouble++
		} else {
			run.cardTrouble = 0
		}
	}
	switch {
	case err != nil:
		// Not known whether the bank took the money: leave the attempt
		// pending. If it did, the webhook settles the bill, or the next run
		// asks Paystack.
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
	want := inv.AmountKobo
	if a.Amount > 0 {
		want = a.Amount
	}
	if ch.Reference != ref || ch.Currency != "NGN" {
		// Not this payment, or not naira: 45,000 of another money isn't ₦45,000.
		s.log.Error("subscription payment doesn't match the bill", "reference", ref, "answered", ch.Reference, "currency", ch.Currency)
		if ch.Reference == ref && ch.Currency != "" { // without one we don't know: the next run asks Paystack
			s.control.SetAttempt(ctx, ref, "refund_needed", "paid in "+ch.Currency+", not naira")
		}
		return false, nil
	}
	if ch.Amount < want {
		s.log.Error("subscription payment lower than the bill", "reference", ref, "got", ch.Amount, "want", want)
		s.control.SetAttempt(ctx, ref, "refund_needed", "less was paid than the bill")
		return false, nil
	}
	t, err := s.control.TenantByID(ctx, inv.TenantID)
	if err != nil {
		return false, err
	}
	by := map[string]string{"link": "link", "card": "card"}[a.Kind]
	ok, err := s.settleBill(ctx, t, inv, a.Months, by, ref)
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

// billingWebhook handles charge.success for subscription references. An error
// means it could not be recorded, and Paystack should send it again.
func (s *Server) billingWebhook(ctx context.Context, body []byte) error {
	var ev struct {
		Data paystackCharge `json:"data"`
	}
	if json.Unmarshal(body, &ev) != nil || ev.Data.Status != "success" {
		return nil
	}
	_, err := s.billingPaid(ctx, ev.Data.Reference, ev.Data)
	if errors.Is(err, hotel.ErrNotFound) {
		return nil // not one of ours: sending it again changes nothing
	}
	if err != nil {
		s.log.Error("subscription webhook", "reference", ev.Data.Reference, "err", err)
	}
	return err
}

// askAboutPayments asks Paystack about payments that never reported back: a
// webhook can be lost while the server restarts. It stops early when Paystack
// itself is in trouble.
func (s *Server) askAboutPayments(ctx context.Context) {
	if !s.cfg.Paystack.enabled() {
		return
	}
	list, err := s.control.PendingAttempts(ctx, 200)
	if err != nil {
		s.log.Error("reading unfinished payments", "err", err)
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	trouble := 0
	for _, a := range list {
		if cctx.Err() != nil || trouble >= paystackTries {
			return
		}
		if _, err := s.askPaystack(cctx, a); err != nil {
			trouble++
		} else {
			trouble = 0
		}
	}
}

// askAbout is askPaystack for a card charge: whether it paid the bill, and
// whether its outcome is known at all.
func (s *Server) askAbout(ctx context.Context, a Attempt) (paid, known bool) {
	status, err := s.askPaystack(ctx, a)
	if run := runOf(ctx); err != nil && run != nil {
		run.cardTrouble++
	}
	return status == "success", err == nil && status != ""
}

// askPaystack finds out what became of a payment and applies it. The answer
// is success, failed, or "" while it is still not known.
func (s *Server) askPaystack(ctx context.Context, a Attempt) (string, error) {
	ch, err := s.cfg.Paystack.VerifyCharge(ctx, a.Reference)
	switch {
	case err != nil && strings.Contains(strings.ToLower(err.Error()), "not found"):
		// It never reached Paystack, so no money moved.
		s.control.SetAttempt(ctx, a.Reference, "failed", "never reached the bank")
		return "failed", nil
	case err != nil:
		s.log.Warn("asking about a payment", "reference", a.Reference, "err", err)
		return "", err
	case ch.Status == "success":
		if _, err := s.billingPaid(ctx, a.Reference, ch); err != nil {
			return "", err
		}
		return "success", nil
	case ch.Status == "failed", ch.Status == "reversed", ch.Status == "abandoned" && a.Kind == "card":
		why := ch.GatewayResponse
		if why == "" {
			why = "did not go through"
		}
		s.control.SetAttempt(ctx, a.Reference, "failed", why)
		return "failed", nil
	}
	s.control.Looked(ctx, a.Reference) // an open checkout page can still be paid
	return "", nil
}

// startPayLink opens a Paystack checkout for the hotel's open bill, for the
// months chosen on inv.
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
	if _, err := s.control.AddAttempt(ctx, Attempt{Reference: ref, InvoiceID: inv.ID, Kind: "link", Amount: inv.AmountKobo, Months: inv.Months}); err != nil {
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
