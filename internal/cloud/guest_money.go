package cloud

// Guests' payments on Paystack, after the checkout (T192): asking about the
// ones nobody told us of, checking that the hotel's own account got the
// money, and following money on its way back.
//
// Nothing here moves money. It reads what Paystack says and what the hotel's
// bill says, and writes down what it found.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"hms/internal/hotel"
)

// askAfter is when Paystack is asked about a checkout nobody told us of,
// counted from the checkout and then from each clear "not paid". After the
// last one it is abandoned. A guest may pay by bank transfer long after
// leaving the page, and a notice can be lost.
var askAfter = []time.Duration{3 * time.Minute, 7 * time.Minute, 20 * time.Minute, 90 * time.Minute, 4 * time.Hour}

const (
	askAgain   = 10 * time.Minute // when Paystack can't be reached
	askAtMost  = 3 * 24 * time.Hour
	asksATime  = 10 // a round; there is one every ten seconds
	refundsFor = 90 * 24 * time.Hour
)

func (s *Server) askNow(ctx context.Context, id int64) error {
	_, err := s.control.db.ExecContext(ctx, `UPDATE payments SET ask_at=? WHERE id=? AND status IN ('pending','abandoned')`, stamp(s.now()), id)
	return err
}

// askAboutCheckouts asks about the checkouts whose time has come.
func (s *Server) askAboutCheckouts(ctx context.Context) {
	now := stamp(s.now())
	if !s.cfg.Paystack.enabled() { // nobody to ask any more
		s.control.db.ExecContext(ctx, `UPDATE payments SET status='abandoned',ask_at='',updated_at=? WHERE ask_at!='' AND status='pending' AND method='paystack' AND created_at<?`,
			now, stamp(s.now().Add(-askAtMost)))
		return
	}
	list, err := s.control.payments(ctx, `ask_at!='' AND ask_at<=? AND method='paystack' AND status IN ('pending','abandoned') ORDER BY ask_at LIMIT ?`, now, asksATime)
	if err != nil {
		s.log.Error("payments to ask about", "err", err)
		return
	}
	for _, p := range list {
		if ctx.Err() != nil {
			return
		}
		s.askAboutCheckout(ctx, p)
	}
}

// askAboutCheckout asks Paystack about one payment and acts on the answer. Safe to
// call at any time and more than once.
func (s *Server) askAboutCheckout(ctx context.Context, p Payment) {
	c, err := s.cfg.Paystack.verifyBooking(ctx, p.Reference)
	now := s.now()
	var no *paystackSaidNo
	unknownThere := errors.As(err, &no) && (no.Code == http.StatusNotFound || no.Code == http.StatusBadRequest || no.Code == http.StatusOK)
	at, _ := time.Parse(time.RFC3339, p.CreatedAt)
	clearNegative := (c.Status == "abandoned" || c.Status == "failed") && c.Reference == p.Reference
	waiting := err == nil && c.Status != "success" && !clearNegative
	switch {
	case err != nil && !unknownThere, waiting && now.Sub(at) >= askAtMost:
		// No answer says nothing about the money: never "not paid".
		if err != nil {
			s.log.Error("paystack verify", "payment_id", p.ID, "err", err)
		}
		if now.Sub(at) > askAtMost {
			s.paymentProblem(ctx, p, "no_answer", 0)
			return
		}
		s.control.db.ExecContext(ctx, `UPDATE payments SET ask_at=? WHERE id=? AND status IN ('pending','abandoned')`, stamp(now.Add(askAgain)), p.ID)
	case err == nil && c.Status == "success":
		got := c.account()
		switch {
		case !c.matches(p):
			s.paymentProblem(ctx, p, "amount", c.Amount)
		case p.Subaccount != "" && got != "" && got != p.Subaccount:
			s.paymentProblem(ctx, p, "account", c.Amount)
		default:
			problem := ""
			if p.Subaccount != "" && got == "" {
				// The guest paid exactly what we asked, to our Paystack. They keep
				// their room; whether the hotel got its share is for a person.
				problem = "account_unknown"
			}
			if ok, _ := s.control.MarkPaid(ctx, p.Reference, problem); ok {
				if problem != "" {
					s.tellPlatform(fmt.Sprintf("Check a guest payment: Paystack didn't say which hotel account got %s (ref %s).", Naira(p.AmountKobo), p.Reference))
				}
				p.Status = "paid"
				s.deliver(ctx, p)
			}
		}
	default: // Pending and unfamiliar states never prove nonpayment.
		next, status := "", "abandoned"
		if p.Asked+1 < len(askAfter) {
			next, status = stamp(now.Add(askAfter[p.Asked+1])), p.Status
		} else if waiting {
			next, status = stamp(now.Add(askAfter[len(askAfter)-1])), "pending"
		}
		// The page the guest came back to asks too; only a due question counts.
		s.control.db.ExecContext(ctx, `UPDATE payments SET status=?,ask_at=?,asked=asked+1,updated_at=CASE WHEN status!=? THEN ? ELSE updated_at END
			WHERE id=? AND asked=? AND ask_at!='' AND ask_at<=? AND status IN ('pending','abandoned')`, status, next, status, stamp(now), p.ID, p.Asked, stamp(now))
	}
}

// paymentProblem puts a payment aside for a person. The room is not confirmed
// and the guest is told not to pay again.
func (s *Server) paymentProblem(ctx context.Context, p Payment, problem string, got int64) {
	res, err := s.control.db.ExecContext(ctx, `UPDATE payments SET problem=?,ask_at='',status='pending',updated_at=? WHERE id=? AND status IN ('pending','abandoned') AND problem!=?`,
		problem, stamp(s.now()), p.ID, problem)
	if err != nil {
		s.log.Error("payment problem", "payment_id", p.ID, "err", err)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return // said already
	}
	why := map[string]string{"amount": "Paystack shows " + Naira(got) + ", not the " + Naira(p.AmountKobo) + " asked for (or not in naira)",
		"account": "the money went to another hotel's Paystack account", "no_answer": "Paystack gave no final answer within three days"}[problem]
	s.log.Warn("guest payment needs a person", "payment_id", p.ID, "problem", problem)
	s.tellPlatform("Check a guest payment: " + why + " (ref " + p.Reference + ").")
	if t, err := s.control.TenantByID(ctx, p.TenantID); err == nil {
		s.alertKind(t, "refund", fmt.Sprintf("Payment to check: %s, booking %s: %s. The room is not confirmed. %s is looking at it.", p.GuestName, p.BookingRef, why, Brand()))
	}
}

func (s *Server) tellPlatform(text string) {
	s.alerts.put(ownerNote{chat: s.bot().chat, text: Brand() + " · " + text})
}

// ---- money on its way back ----

// refundStates are Paystack's words for a refund, and ours.
var refundStates = map[string]string{"refund.pending": "sent", "refund.processing": "sent", "refund.needs-attention": "needs_details", "refund.processed": "confirmed", "refund.failed": "failed"}

// refundMove says whether a refund in one state may take another: notices come
// late, twice and out of order. Confirmed is final. A failed one can still be
// tried again and succeed.
func refundMove(from, to string) bool {
	switch from {
	case "confirmed":
		return false
	case "failed":
		return to == "confirmed"
	}
	return from != to
}

// refundNotice writes down what a signed notice says about a refund.
func (s *Server) refundNotice(ctx context.Context, event string, body []byte) error {
	state := refundStates[event]
	var ev struct {
		Data struct {
			Transaction string          `json:"transaction_reference"`
			Refund      *string         `json:"refund_reference"`
			Amount      json.RawMessage `json:"amount"` // a number, or a number in quotes
			Currency    string          `json:"currency"`
		} `json:"data"`
	}
	if state == "" || json.Unmarshal(body, &ev) != nil {
		return nil // nothing we can read; asking for it again wouldn't help
	}
	amount, err := strconv.ParseInt(strings.Trim(string(ev.Data.Amount), `"`), 10, 64)
	p, perr := s.control.PaymentByReference(ctx, ev.Data.Transaction)
	if errors.Is(perr, hotel.ErrNotFound) {
		return nil // a subscription, an advert, or not ours
	}
	if perr != nil {
		return perr
	}
	if err != nil || amount <= 0 || ev.Data.Currency != "NGN" {
		s.log.Warn("refund notice that doesn't fit", "payment_id", p.ID)
		s.tellPlatform("Check a refund at Paystack: its notice has no amount in naira (ref " + p.Reference + ").")
		return nil
	}
	ref := ""
	if ev.Data.Refund != nil {
		ref = *ev.Data.Refund
	}
	now := stamp(s.now())
	tx, err := s.control.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A write first, so two notices at once wait for each other.
	if _, err := tx.ExecContext(ctx, `UPDATE payments SET updated_at=updated_at WHERE id=?`, p.ID); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,reference,state,amount_kobo FROM paystack_refunds WHERE payment_id=? ORDER BY id`, p.ID)
	if err != nil {
		return err
	}
	type refund struct {
		id         int64
		ref, state string
		amount     int64
	}
	var all []refund
	for rows.Next() {
		var x refund
		if err := rows.Scan(&x.id, &x.ref, &x.state, &x.amount); err != nil {
			rows.Close()
			return err
		}
		all = append(all, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	// Which refund is this about? By its name when both have one. The first
	// notices have none: then the unfinished one of the same amount, and when
	// there is none, one of that amount that says the same already.
	at := -1
	for i, x := range all {
		if ref != "" && x.ref == ref {
			if x.amount != amount {
				// Do not advance a different amount under the original identity.
				tx.Rollback()
				s.log.Warn("refund reference changed amount", "payment_id", p.ID)
				s.tellPlatform("Check conflicting refund amounts at Paystack for payment " + p.Reference + ".")
				return nil
			}
			at = i
		}
	}
	for i, x := range all {
		if at < 0 && x.amount == amount && (x.ref == "" || ref == "") && x.state != "confirmed" && refundMove(x.state, state) {
			at = i
		}
	}
	for i, x := range all {
		if at < 0 && ref == "" && x.amount == amount && (x.state == state || x.state == "confirmed") {
			at = i
		}
	}
	moved := true
	if at < 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO paystack_refunds(payment_id,amount_kobo,reference,state,created_at,updated_at) VALUES(?,?,?,?,?,?)`, p.ID, amount, ref, state, now, now); err != nil {
			return err
		}
	} else {
		x := all[at]
		if ref == "" {
			ref = x.ref
		}
		if moved = refundMove(x.state, state); !moved {
			state = x.state
		}
		if _, err := tx.ExecContext(ctx, `UPDATE paystack_refunds SET state=?,reference=?,updated_at=? WHERE id=?`, state, ref, now, x.id); err != nil {
			return err
		}
	}
	var back int64
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(sum(amount_kobo),0) FROM paystack_refunds WHERE payment_id=? AND state='confirmed'`, p.ID).Scan(&back); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE payments SET refunded_kobo=max(refunded_kobo,?) WHERE id=?`, back, p.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if !moved {
		return nil
	}
	t, err := s.control.TenantByID(ctx, p.TenantID)
	if err != nil {
		return nil // written down; only the telling is missing
	}
	switch state {
	case "confirmed":
		s.alertKind(t, "refund", fmt.Sprintf("Paystack paid %s back to %s (booking %s). Record it on the bill at the front desk, if that isn't done yet.", Naira(amount), p.GuestName, p.BookingRef))
	case "failed":
		s.alertKind(t, "refund", fmt.Sprintf("A refund of %s to %s (booking %s) FAILED at Paystack. The guest does not have the money.", Naira(amount), p.GuestName, p.BookingRef))
	}
	if state == "failed" || state == "needs_details" {
		s.tellPlatform("A guest refund at Paystack " + map[string]string{"failed": "failed", "needs_details": "needs the guest's bank details"}[state] + " (ref " + p.Reference + ").")
	}
	if back > p.AmountKobo {
		s.tellPlatform("Paystack refunded " + Naira(back) + " of a payment of " + Naira(p.AmountKobo) + " (ref " + p.Reference + "). Check it.")
	}
	return nil
}

// followRefunds looks at the bill of each payment still waiting for a refund:
// when staff have recorded the money going back, the matter is closed. Only
// open ones are read, so a hotel with none costs nothing.
func (s *Server) followRefunds(ctx context.Context) {
	list, err := s.control.payments(ctx, `status='refund_needed' AND refunded_kobo<amount_kobo AND created_at>? ORDER BY updated_at LIMIT 100`, stamp(s.now().Add(-refundsFor)))
	if err != nil {
		s.log.Error("open refunds", "err", err)
		return
	}
	for _, p := range list {
		if back := s.paidBackOnBill(ctx, p); back > p.RefundedKobo {
			if _, err := s.control.db.ExecContext(ctx, `UPDATE payments SET refunded_kobo=?,updated_at=? WHERE id=? AND refunded_kobo<?`, back, stamp(s.now()), p.ID, back); err != nil {
				s.log.Error("refund on the bill", "payment_id", p.ID, "err", err)
			}
		}
	}
}

// paidBackOnBill is how much of a payment the hotel's own bill shows as given
// back: its refunds, or less when the guest used some of the money there.
func (s *Server) paidBackOnBill(ctx context.Context, p Payment) int64 {
	t, err := s.control.TenantByID(ctx, p.TenantID)
	if err != nil {
		return 0
	}
	h, err := s.hotelDB(t)
	if err != nil {
		return 0
	}
	f, err := h.StayFolio(ctx, p.BookingRef)
	if err != nil {
		return 0
	}
	return min(f.RefundsKobo, p.AmountKobo)
}

// adminPayment lets finance staff deal with a payment put aside: ask Paystack
// again, or close it with a note once it is sorted out by hand.
func (s *Server) adminPayment(w http.ResponseWriter, r *http.Request, a Admin) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in struct{ Do, Note string }
	if err := readJSON(w, r, &in, 4<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	list, err := s.control.payments(r.Context(), `id=? AND method='paystack' AND problem!=''`, id)
	if err == nil && len(list) == 0 {
		err = hotel.ErrNotFound
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	p := list[0]
	note := strings.TrimSpace(in.Note)
	switch in.Do {
	case "ask":
		if p.Status != "pending" && p.Status != "abandoned" {
			s.writeErr(w, bad("this payment is on the bill already. Check the account at Paystack, then close it with a note"))
			return
		}
		if err := s.control.RecordAdmin(r.Context(), a, "payment_ask", p.TenantID, p.Reference); err != nil {
			s.writeErr(w, err)
			return
		}
		if _, err := s.control.db.ExecContext(r.Context(), `UPDATE payments SET problem='',ask_at=? WHERE id=?`, stamp(s.now()), p.ID); err != nil {
			s.writeErr(w, err)
			return
		}
		s.askAboutCheckout(r.Context(), p)
	case "close":
		if note == "" || len([]rune(note)) > 300 {
			s.writeErr(w, bad("say in a few words how it was sorted out"))
			return
		}
		if err := s.control.RecordAdmin(r.Context(), a, "payment_close", p.TenantID, p.Reference+": "+note); err != nil {
			s.writeErr(w, err)
			return
		}
		if _, err := s.control.db.ExecContext(r.Context(), `UPDATE payments SET problem='',ask_at='',last_error=?,status=CASE WHEN status='pending' THEN 'abandoned' ELSE status END,updated_at=? WHERE id=?`,
			"closed by "+Brand()+": "+note, stamp(s.now()), p.ID); err != nil {
			s.writeErr(w, err)
			return
		}
	default:
		s.writeErr(w, bad("ask or close"))
		return
	}
	if list, err = s.control.payments(r.Context(), `id=?`, id); err != nil || len(list) != 1 {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list[0])
}
