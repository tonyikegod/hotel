package cloud

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"hms/internal/auth"
	"hms/internal/hotel"
	"hms/internal/link"
)

// Bank transfers to the hotel's own account (T73), for hotels that don't use
// Paystack. The platform never touches the money and never guesses: only the
// hotel can say that a transfer arrived.
//
//  1. The guest picks "Bank transfer". The hotel's system holds the room and
//     the guest gets a private page with the account, the amount and the
//     booking code, also by SMS, as their banking app may close the browser.
//  2. The guest pays, then taps "I have paid: send proof on WhatsApp", which
//     tells the owner and keeps the room until the hotel answers.
//  3. The hotel checks its bank account and taps "Money received", in the
//     owner dashboard or at the front desk. The payment goes on the bill, the
//     booking is confirmed and the guest gets an SMS with a receipt link.
//  4. With no word from the guest in time, the room is freed. Money that
//     arrives later can still be confirmed: the room is kept if it is free,
//     and otherwise the owner is told a refund is due.

// transferGrace is how long past the guest's deadline the hotel's system
// keeps the room, so a transfer the guest has reported can be checked the
// next morning. Unreported ones are freed at the deadline.
const transferGrace = 24 * time.Hour

// How long a guest may have to pay.
var transferHours = map[int]bool{1: true, 2: true, 4: true, 6: true, 12: true, 24: true}

type transferAccount struct {
	Enabled       bool   `json:"enabled"`
	Bank          string `json:"bank"`
	AccountNumber string `json:"account_number"`
	AccountName   string `json:"account_name"`
	Hours         int    `json:"hours"`
}

func (a transferAccount) ready() bool { return a.Enabled && a.AccountNumber != "" }

func (s *Server) transferAccount(ctx context.Context, tenant int64) (transferAccount, error) {
	a := transferAccount{Hours: 2}
	err := s.control.db.QueryRowContext(ctx, `SELECT enabled,bank,account_number,account_name,hours FROM transfer_accounts WHERE tenant_id=?`, tenant).
		Scan(&a.Enabled, &a.Bank, &a.AccountNumber, &a.AccountName, &a.Hours)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return a, err
}

// transfer is one payment by bank transfer.
type transfer struct {
	Payment
	Token         string `json:"-"`
	Phone         string `json:"phone"`
	DueKobo       int64  `json:"due_kobo"`
	Bank          string `json:"bank"`
	AccountNumber string `json:"account_number"`
	AccountName   string `json:"account_name"`
	PayBy         string `json:"pay_by"`
	ClaimedAt     string `json:"claimed_at"`
	ClosedAs      string `json:"closed_as"`
	// State is the one word the screens use: waiting (for the guest), check
	// (the guest says it's paid), received (on its way to the bill),
	// confirmed, refund_needed, expired, not_received or cancelled (by the
	// guest, before paying).
	State string `json:"state"`
	// SMS is how the message to the guest is doing.
	SMS      string `json:"sms"`
	WhatsApp string `json:"whatsapp,omitempty"` // to the guest, with their link
	Receipt  string `json:"receipt,omitempty"`
}

const transferCols = `p.id,p.tenant_id,p.booking_ref,p.reference,p.amount_kobo,p.email,p.guest_name,p.status,p.attempts,p.last_error,p.created_at,p.updated_at,
	x.token,x.phone,x.due_kobo,x.bank,x.account_number,x.account_name,x.pay_by,coalesce(x.claimed_at,''),x.closed_as`

func (s *Server) transfers(ctx context.Context, where string, args ...any) ([]transfer, error) {
	rows, err := s.control.db.QueryContext(ctx, `SELECT `+transferCols+` FROM transfers x JOIN payments p ON p.id=x.payment_id WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []transfer{}
	for rows.Next() {
		var x transfer
		if err := rows.Scan(&x.ID, &x.TenantID, &x.BookingRef, &x.Reference, &x.AmountKobo, &x.Email, &x.GuestName, &x.Status, &x.Attempts, &x.LastError,
			&x.CreatedAt, &x.UpdatedAt, &x.Token, &x.Phone, &x.DueKobo, &x.Bank, &x.AccountNumber, &x.AccountName, &x.PayBy, &x.ClaimedAt, &x.ClosedAs); err != nil {
			return nil, err
		}
		switch {
		case x.Status == "paid":
			x.State = "received"
		case x.Status == "confirmed" || x.Status == "refund_needed":
			x.State = x.Status
		case x.ClosedAs != "":
			x.State = x.ClosedAs
		case x.ClaimedAt != "":
			x.State = "check"
		default:
			x.State = "waiting"
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Server) oneTransfer(ctx context.Context, where string, args ...any) (transfer, error) {
	list, err := s.transfers(ctx, where+` LIMIT 1`, args...)
	if err != nil {
		return transfer{}, err
	}
	if len(list) == 0 {
		return transfer{}, hotel.ErrNotFound
	}
	return list[0], nil
}

// shortToken is a private link's secret: 12 characters, about 59 bits, with
// none that are easily confused or that an SMS would change.
func shortToken() string {
	b := make([]byte, 0, 12)
	for buf := make([]byte, 32); len(b) < 12; {
		rand.Read(buf)
		for _, c := range buf {
			if int(c) < 256-256%len(codeAlphabet) && len(b) < 12 {
				b = append(b, codeAlphabet[int(c)%len(codeAlphabet)])
			}
		}
	}
	return string(b)
}

// payReference is a transfer's reference on the platform, where booking
// codes of different hotels can be the same.
func payReference(tenant int64, bookingRef string) string {
	return "TRF-" + strconv.FormatInt(tenant, 10) + "-" + bookingRef
}

// billReference is a payment's reference on the hotel's bill.
func (p Payment) billReference() string {
	if strings.HasPrefix(p.Reference, "TRF-") {
		return hotel.TransferRef(p.BookingRef)
	}
	return p.Reference
}

// startTransfer holds a room and records what the guest is to pay.
func (s *Server) startTransfer(ctx context.Context, t Tenant, req hotel.HoldRequest) (transfer, error) {
	a, err := s.transferAccount(ctx, t.ID)
	if err != nil {
		return transfer{}, err
	}
	if !a.ready() {
		return transfer{}, bad("This hotel doesn't take bank transfers here. Please choose another way to pay.")
	}
	if NigerianNumber(req.Guest.Phone) == "" {
		return transfer{}, bad("Enter a mobile number that can get an SMS, like 0803 123 4567. Your confirmation and receipt go there.")
	}
	window := time.Duration(a.Hours) * time.Hour
	req.TransferMinutes = int((window + transferGrace) / time.Minute)
	b, err := s.holdRoom(ctx, t, req)
	if err != nil {
		return transfer{}, err
	}
	ref := payReference(t.ID, b.Ref)
	if x, err := s.oneTransfer(ctx, `p.reference=?`, ref); err == nil {
		return x, nil // the form sent twice: the same page (rule 9)
	}
	if b.Status != "hold" {
		return transfer{}, bad("This booking has already been made. Check your messages, or start again for another room.")
	}
	due := b.GrandTotalKobo // room + taxes
	if due == 0 {
		due = b.TotalKobo
	}
	now := s.now()
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO payments(tenant_id,booking_ref,reference,amount_kobo,email,guest_name,status,method,created_at,updated_at)
			VALUES(?,?,?,?,?,?,'pending','transfer',?,?)`, t.ID, b.Ref, ref, due, b.Guest.Email, b.Guest.Name, stamp(now), stamp(now))
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		_, err = tx.Exec(`INSERT INTO transfers(payment_id,token,phone,due_kobo,bank,account_number,account_name,pay_by) VALUES(?,?,?,?,?,?,?,?)`,
			id, shortToken(), b.Guest.Phone, due, a.Bank, a.AccountNumber, a.AccountName, stamp(now.Add(window)))
		return err
	})
	if err != nil {
		if x, e := s.oneTransfer(ctx, `p.reference=?`, ref); e == nil {
			return x, nil // two copies of the form at the same moment
		}
		s.releaseHold(t, b.Ref)
		return transfer{}, err
	}
	x, err := s.oneTransfer(ctx, `p.reference=?`, ref)
	if err != nil {
		return x, err
	}
	s.alertKind(t, "booking", fmt.Sprintf("New online booking %s, waiting for a bank transfer of %s by %s. %s, %s, %s to %s.",
		b.Ref, Naira(due), lagosTime(x.PayBy), b.Guest.Name, b.RoomType, shortDate(b.CheckIn), shortDate(b.CheckOut)))
	s.tellHowToPay(t, b, x, "")
	return x, nil
}

// tellHowToPay sends the guest the link to their payment page. again names a
// repeat the owner asked for.
func (s *Server) tellHowToPay(t Tenant, b hotel.Booking, x transfer, again string) error {
	if !s.canTell(t) {
		return nil
	}
	page := s.cfg.PublicURL + "/t/" + x.Token
	return s.guests.add(guestJob{tenant: t.ID, purpose: "transfer", booking: b.Ref, dedupe: "booking|" + x.Reference + "|transfer" + again,
		Phone: b.Guest.Phone, Email: b.Guest.Email, Hotel: t.Name, Subject: "Pay for your booking at " + t.Name + " (" + b.Ref + ")",
		SMS: fitBest(t.Name, "{hotel}: to keep booking "+b.Ref+", pay "+smsMoney(x.DueKobo)+" by "+lagosTime(x.PayBy)+". Account details: "+page),
		Mail: fmt.Sprintf("Dear %s,\n\nWe are holding %s for you from %s to %s.\n\nTo keep booking %s, pay %s by bank transfer by %s. The account details are on your private page:\n%s\n\nAfter paying, send your proof from that page.\n\n%s\n",
			b.Guest.Name, b.RoomType, prettyDate(b.CheckIn), prettyDate(b.CheckOut), b.Ref, Naira(x.DueKobo), lagosTime(x.PayBy), page, t.Name)})
}

func (s *Server) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.control.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// lagosTime writes a moment as guests read it: "4:30pm, 20 Dec".
func lagosTime(at string) string {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return at
	}
	return t.In(lagos()).Format("3:04pm, 2 Jan")
}

// transferPage is the guest's private page, and its "I have paid" link.
func (s *Server) transferPage(w http.ResponseWriter, r *http.Request, t Tenant, prefix, token string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex")
	ctx := r.Context()
	token, paid := strings.CutSuffix(token, "/paid")
	x, err := s.oneTransfer(ctx, `x.token=? AND p.tenant_id=?`, token, t.ID)
	if err != nil {
		s.page(w, http.StatusNotFound, "message", map[string]any{"Title": "Booking not found", "Text": "Check the link in your SMS, or call the hotel."})
		return
	}
	proof := s.proofLink(ctx, t, x)
	if paid {
		s.claimTransfer(ctx, t, x)
		if proof == "" {
			proof = prefix + "/pay/transfer/" + token
		}
		http.Redirect(w, r, proof, http.StatusSeeOther)
		return
	}
	data := map[string]any{"Tenant": t, "Base": prefix + "/", "X": x, "PayBy": lagosTime(x.PayBy), "Contact": s.contactFor(ctx, t),
		"Paid": prefix + "/pay/transfer/" + token + "/paid", "WhatsApp": proof != "",
		"Left": max(0, x.DueKobo-x.AmountKobo)}
	if x.State == "confirmed" {
		data["Receipt"] = s.shownLink(ctx, t.ID, x.BookingRef)
	}
	if h, err := s.hotelDB(t); err == nil {
		if b, err := h.GetBooking(ctx, x.BookingRef); err == nil {
			data["Booking"] = b
		}
	}
	s.page(w, http.StatusOK, "transfer", data)
}

// proofLink opens WhatsApp to the hotel with the message already written.
func (s *Server) proofLink(ctx context.Context, t Tenant, x transfer) string {
	return s.whatsappLink(ctx, t, fmt.Sprintf("Hello %s, I have paid %s by bank transfer for booking %s (%s). Here is my proof of payment.",
		t.Name, Naira(x.DueKobo), x.BookingRef, x.GuestName))
}

// whatsappLink opens a chat with the hotel, or "" when it has no number.
func (s *Server) whatsappLink(ctx context.Context, t Tenant, text string) string {
	var to string
	s.control.db.QueryRowContext(ctx, `SELECT whatsapp FROM public_pages WHERE tenant_id=?`, t.ID).Scan(&to)
	if to = NigerianNumber(to); to == "" {
		to = NigerianNumber(s.contactFor(ctx, t).Phone)
	}
	if to == "" {
		return ""
	}
	return "https://wa.me/" + to + "?text=" + url.QueryEscape(text)
}

// claimTransfer notes the guest's word that they have paid. It proves
// nothing; it only asks the hotel to look and keeps the room meanwhile.
func (s *Server) claimTransfer(ctx context.Context, t Tenant, x transfer) {
	res, err := s.control.db.ExecContext(ctx, `UPDATE transfers SET claimed_at=? WHERE payment_id=? AND claimed_at IS NULL AND closed_at IS NULL`, stamp(s.now()), x.ID)
	if err != nil {
		s.log.Error("transfer claim", "err", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 1 && x.Status == "pending" {
		s.alertKind(t, "transfer", fmt.Sprintf("%s says they have paid %s for booking %s (%s). Check your bank account, not only the proof, then tap Money received under Payments: %sowner/",
			x.GuestName, Naira(x.DueKobo), x.BookingRef, x.Phone, s.HotelURL(t.Slug)))
	}
}

// transferLoop does the waiting: frees rooms nobody paid for, notices
// transfers confirmed at the front desk, and reminds owners once. It costs
// nothing for hotels with no transfer open (rule 13).
func (s *Server) transferLoop(ctx context.Context) {
	tick := time.NewTicker(s.cfg.DeliveryEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if err := s.RunTransfers(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("bank transfers", "err", err)
		}
	}
}

// RunTransfers is one round of transferLoop (also called by tests).
func (s *Server) RunTransfers(ctx context.Context) error {
	now := s.now()
	open, err := s.transfers(ctx, `p.status='pending' OR (x.closed_at IS NOT NULL AND x.released=0) ORDER BY x.pay_by LIMIT 500`)
	if err != nil {
		return err
	}
	for _, x := range open {
		t, err := s.control.TenantByID(ctx, x.TenantID)
		if err != nil {
			continue
		}
		if x.Status == "pending" && s.settledAtDesk(ctx, t, x) {
			continue
		}
		switch {
		case x.ClosedAs != "":
			s.freeRoom(ctx, t, x)
		case x.ClaimedAt == "" && x.PayBy <= stamp(now):
			if s.closeTransfer(ctx, x, "expired", true) {
				s.freeRoom(ctx, t, x)
				s.tellNotPaid(t, x)
			}
		case x.ClaimedAt != "" && x.ClaimedAt <= stamp(now.Add(-time.Hour)):
			res, err := s.control.db.ExecContext(ctx, `UPDATE transfers SET reminded_at=? WHERE payment_id=? AND reminded_at IS NULL`, stamp(now), x.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 1 {
				s.alertKind(t, "transfer", fmt.Sprintf("Still waiting for you: %s reported a transfer of %s for booking %s over an hour ago. Please check your bank account and answer under Payments.",
					x.GuestName, Naira(x.DueKobo), x.BookingRef))
			}
		}
	}
	return nil
}

// closeTransfer ends a transfer without money. Only one caller succeeds, and
// none once the hotel has said the money arrived. unclaimed closes it only
// if the guest still hasn't reported paying.
func (s *Server) closeTransfer(ctx context.Context, x transfer, as string, unclaimed bool) bool {
	ok := false
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE transfers SET closed_at=?,closed_as=? WHERE payment_id=? AND closed_at IS NULL AND (?=0 OR claimed_at IS NULL)
			AND EXISTS(SELECT 1 FROM payments WHERE id=payment_id AND status='pending')`, stamp(s.now()), as, x.ID, unclaimed)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		ok = true
		_, err = tx.Exec(`UPDATE payments SET status='abandoned',updated_at=? WHERE id=? AND status='pending'`, stamp(s.now()), x.ID)
		return err
	})
	if err != nil {
		s.log.Error("close transfer", "err", err)
		return false
	}
	return ok
}

// freeRoom releases a closed transfer's room. A hotel PC that is offline is
// asked again later; its own clock frees the room in any case.
func (s *Server) freeRoom(ctx context.Context, t Tenant, x transfer) {
	var err error
	if t.Mode == "cloud" {
		h, e := s.hotelDB(t)
		if e != nil {
			return
		}
		_, err = h.Release(ctx, x.BookingRef)
	} else {
		if !s.hub.Online(t.ID) {
			return
		}
		err = s.hub.Call(ctx, t.ID, link.MethodRelease, link.RefParams{Ref: x.BookingRef}, nil, s.cfg.RPCTimeout)
	}
	if c := hotel.CodeOf(err); err == nil || c == "bad_state" || c == "not_held" || c == "not_found" {
		s.control.db.ExecContext(ctx, `UPDATE transfers SET released=1 WHERE payment_id=?`, x.ID)
	}
}

func (s *Server) tellNotPaid(t Tenant, x transfer) {
	if !s.canTell(t) {
		return
	}
	call := ""
	if p := s.contactFor(context.Background(), t).Phone; p != "" {
		call = " Already paid? Call " + p
	}
	text := "{hotel}: we have not seen your transfer for booking " + x.BookingRef + ", so the room was released."
	s.guests.add(guestJob{tenant: t.ID, purpose: "not_paid", booking: x.BookingRef, dedupe: "booking|" + x.Reference + "|not_paid", Phone: x.Phone, Email: x.Email, Hotel: t.Name,
		Subject: "Booking " + x.BookingRef + " was released", SMS: fitBest(t.Name, text+call, text),
		Mail: fmt.Sprintf("Dear %s,\n\nWe have not seen your bank transfer for booking %s, so the room was released.%s\n\n%s\n", x.GuestName, x.BookingRef, call, t.Name)})
}

// settledAtDesk looks in the VPS copy for a transfer the front desk has
// already answered, finishes it here and tells the guest.
func (s *Server) settledAtDesk(ctx context.Context, t Tenant, x transfer) bool {
	h, err := s.hotelDB(t)
	if err != nil {
		return false
	}
	f, err := h.Folio(ctx, x.BookingRef)
	if err != nil {
		return false // not in the copy yet
	}
	var got int64
	for _, l := range f.Lines {
		if l.Kind == "payment" && !l.Voided && l.Reference == x.billReference() {
			got += l.AmountKobo
		}
	}
	b := f.Booking
	switch {
	case got > 0 && (b.Status == "confirmed" || b.Status == "checked_in" || b.Status == "checked_out"):
		if err := s.tellGuestPaid(t, b, "paid", got); err != nil {
			return false // queue the message first; tried again in a moment
		}
		s.settle(ctx, x, "confirmed", got, "")
		return true
	case got > 0 && b.Status == "cancelled" && b.CancelReason == "paid_after_expiry":
		s.settle(ctx, x, "refund_needed", got, "the room was taken before the transfer was confirmed")
		s.refundDue(t, x.Payment, b, got)
		return true
	case got == 0 && b.Status == "cancelled" && b.CancelReason != "hold_expired" && b.CancelReason != "released":
		s.closeTransfer(ctx, x, "not_received", false) // staff cancelled it
		return true
	}
	return false
}

func (s *Server) settle(ctx context.Context, x transfer, status string, got int64, why string) {
	if _, err := s.control.db.ExecContext(ctx, `UPDATE payments SET status=?,amount_kobo=?,last_error=?,updated_at=? WHERE id=? AND status IN ('pending','abandoned','paid')`,
		status, got, why, stamp(s.now()), x.ID); err != nil {
		s.log.Error("settle transfer", "err", err)
	}
}

// ---- the owner's side ----

func (s *Server) transferRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /owner/api/transfers", s.ownerAuth(s.ownerTransfers))
	m.HandleFunc("POST /owner/api/transfers/account", s.ownerAuth(s.ownerTransferAccount))
	m.HandleFunc("POST /owner/api/transfers/{id}/received", s.ownerAuth(s.ownerTransferReceived))
	m.HandleFunc("POST /owner/api/transfers/{id}/not-received", s.ownerAuth(s.ownerTransferNotReceived))
	m.HandleFunc("POST /owner/api/transfers/{id}/more-time", s.ownerAuth(s.ownerTransferMoreTime))
	m.HandleFunc("POST /owner/api/transfers/{id}/resend", s.ownerAuth(s.ownerTransferResend))
	m.HandleFunc("GET /owner/api/transfers.csv", s.ownerAuth(s.ownerTransfersCSV))
	m.HandleFunc("POST /owner/api/receipt-sms", s.ownerAuth(s.ownerReceiptSMS))
	// Short links for SMS.
	m.HandleFunc("GET /t/{token}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		x, err := s.oneTransfer(r.Context(), `x.token=?`, r.PathValue("token"))
		var t Tenant
		if err == nil {
			t, err = s.control.TenantByID(r.Context(), x.TenantID)
		}
		if err != nil {
			s.page(w, http.StatusNotFound, "message", map[string]any{"Title": "Booking not found", "Text": "Check the link in your SMS, or call the hotel."})
			return
		}
		http.Redirect(w, r, s.HotelURL(t.Slug)+"pay/transfer/"+x.Token, http.StatusFound)
	})
	m.HandleFunc("GET /v/{code}", s.verifyReceiptPage)
	m.HandleFunc("GET /r/{token}", func(w http.ResponseWriter, r *http.Request) { s.receiptPage(w, r, r.PathValue("token"), false) })
	m.HandleFunc("POST /r/{token}/cancel", s.askCancel)
	m.HandleFunc("GET /owner/api/cancel-requests", s.ownerAuth(s.ownerCancelRequests))
	m.HandleFunc("POST /owner/api/cancel-requests", s.ownerAuth(s.ownerCancelRequests))
	m.HandleFunc("GET /r/{token}/stay.ics", s.stayCalendar)
	m.HandleFunc("GET /r/{token}/receipt.pdf", func(w http.ResponseWriter, r *http.Request) { s.receiptPage(w, r, r.PathValue("token"), true) })
}

func (s *Server) ownerTransfers(w http.ResponseWriter, r *http.Request, t Tenant) {
	a, err := s.transferAccount(r.Context(), t.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	// What needs an answer comes first, then the newest.
	list, err := s.transfers(r.Context(), `p.tenant_id=? ORDER BY p.status='pending' AND x.claimed_at IS NOT NULL DESC, p.status='pending' DESC, p.id DESC LIMIT 100`, t.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	for i := range list {
		purpose := map[string]string{"confirmed": "paid", "refund_needed": "refund", "expired": "not_paid", "not_received": "not_paid"}[list[i].State]
		if purpose == "" {
			purpose = "transfer"
		}
		list[i].SMS = s.messageState(r.Context(), t.ID, list[i].BookingRef, purpose)
		if list[i].State == "confirmed" {
			list[i].Receipt = s.receiptLink(r.Context(), t.ID, list[i].BookingRef)
		}
		list[i].WhatsApp = s.guestWhatsApp(t, list[i])
	}
	var receipts bool
	s.control.db.QueryRowContext(r.Context(), `SELECT receipt_sms FROM tenants WHERE id=?`, t.ID).Scan(&receipts)
	writeJSON(w, http.StatusOK, map[string]any{"account": a, "items": list, "receipt_sms": receipts, "desk_card": s.HotelURL(t.Slug) + "desk-card"})
}

var accountDigits = regexp.MustCompile(`^\d{10}$`)

// ownerTransferAccount saves the account guests pay into. Changing it could
// send guests' money to a thief, so it needs the owner's password again and
// the owner is told by SMS and Telegram.
func (s *Server) ownerTransferAccount(w http.ResponseWriter, r *http.Request, t Tenant) {
	var in struct {
		transferAccount
		Password string `json:"password"`
	}
	if err := readJSON(w, r, &in, 4<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	ctx := r.Context()
	old, err := s.transferAccount(ctx, t.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	a := in.transferAccount
	a.Bank, a.AccountName = strings.Join(strings.Fields(a.Bank), " "), strings.Join(strings.Fields(a.AccountName), " ")
	a.AccountNumber = strings.ReplaceAll(strings.TrimSpace(a.AccountNumber), " ", "")
	moved := a.Bank != old.Bank || a.AccountNumber != old.AccountNumber || a.AccountName != old.AccountName
	switch {
	case !transferHours[a.Hours]:
		err = bad("choose how long guests have to pay")
	case !moved && !a.Enabled:
	case a.Bank == "" || len(a.Bank) > 60:
		err = bad("enter the bank's name")
	case !accountDigits.MatchString(a.AccountNumber):
		err = bad("a Nigerian account number has 10 digits")
	case a.AccountName == "" || len(a.AccountName) > 100:
		err = bad("enter the account name exactly as the bank shows it")
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if moved {
		account := "transfer|" + strconv.FormatInt(t.ID, 10)
		if s.loginBlocked(w, r, account) {
			return
		}
		var hash string
		if err := s.control.db.QueryRowContext(ctx, `SELECT pass_hash FROM owners WHERE tenant_id=?`, t.ID).Scan(&hash); err != nil || !auth.CheckPassword(hash, in.Password) {
			s.loginFailed(r, account)
			s.writeErr(w, bad("enter your dashboard password to change the bank account"))
			return
		}
		s.accountFails.Clear(account)
	}
	if _, err := s.control.db.ExecContext(ctx, `INSERT INTO transfer_accounts(tenant_id,enabled,bank,account_number,account_name,hours,updated_at) VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(tenant_id) DO UPDATE SET enabled=excluded.enabled,bank=excluded.bank,account_number=excluded.account_number,account_name=excluded.account_name,hours=excluded.hours,updated_at=excluded.updated_at`,
		t.ID, a.Enabled, a.Bank, a.AccountNumber, a.AccountName, a.Hours, stamp(s.now())); err != nil {
		s.writeErr(w, err)
		return
	}
	if moved {
		end := a.AccountNumber[len(a.AccountNumber)-4:]
		s.alertKind(t, "transfer", "The bank account guests pay into was changed to "+a.Bank+", ending "+end+". If this wasn't you, change your password and contact "+Brand()+" now.")
		var phone string
		s.control.db.QueryRowContext(ctx, `SELECT coalesce(phone,'') FROM owners WHERE tenant_id=?`, t.ID).Scan(&phone)
		if phone != "" {
			s.guests.add(guestJob{tenant: t.ID, purpose: "account_changed", Phone: phone, Hotel: t.Name,
				SMS: fitBest(t.Name, Brand()+": the account guests of {hotel} pay into now ends "+end+". Not you? Change your password now.")})
		}
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) ownerTransfer(w http.ResponseWriter, r *http.Request, t Tenant) (transfer, bool) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	x, err := s.oneTransfer(r.Context(), `p.id=? AND p.tenant_id=?`, id, t.ID)
	if err != nil {
		s.writeErr(w, err)
		return x, false
	}
	return x, true
}

// ownerTransferReceived: the owner has seen the money in the bank account.
func (s *Server) ownerTransferReceived(w http.ResponseWriter, r *http.Request, t Tenant) {
	var in struct {
		AmountKobo int64 `json:"amount_kobo"`
	}
	if err := readJSON(w, r, &in, 1<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	x, ok := s.ownerTransfer(w, r, t)
	if !ok {
		return
	}
	if in.AmountKobo <= 0 || in.AmountKobo > x.DueKobo {
		s.writeErr(w, bad("enter the amount that arrived, up to %s", Naira(x.DueKobo)))
		return
	}
	if !s.settledAtDesk(r.Context(), t, x) { // the front desk may have been first
		res, err := s.control.db.ExecContext(r.Context(), `UPDATE payments SET status='paid',amount_kobo=?,updated_at=? WHERE id=? AND status IN ('pending','abandoned')`, in.AmountKobo, stamp(s.now()), x.ID)
		if err != nil {
			s.writeErr(w, err)
			return
		}
		if n, _ := res.RowsAffected(); n == 1 { // a second tap changes nothing
			p := x.Payment
			p.Status, p.AmountKobo = "paid", in.AmountKobo
			// Finish even if the owner's phone loses its connection. If the
			// hotel is offline the delivery loop carries on later.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), s.cfg.RPCTimeout+5*time.Second)
			defer cancel()
			s.deliver(ctx, p)
		}
	}
	x, ok = s.ownerTransfer(w, r, t)
	if ok {
		writeJSON(w, http.StatusOK, x)
	}
}

func (s *Server) ownerTransferNotReceived(w http.ResponseWriter, r *http.Request, t Tenant) {
	x, ok := s.ownerTransfer(w, r, t)
	if !ok {
		return
	}
	if !s.settledAtDesk(r.Context(), t, x) && s.closeTransfer(r.Context(), x, "not_received", false) {
		s.freeRoom(r.Context(), t, x)
		s.tellNotPaid(t, x)
	}
	if x, ok = s.ownerTransfer(w, r, t); ok {
		writeJSON(w, http.StatusOK, x)
	}
}

func (s *Server) ownerReceiptSMS(w http.ResponseWriter, r *http.Request, t Tenant) {
	var in struct {
		On bool `json:"on"`
	}
	if err := readJSON(w, r, &in, 1<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	if _, err := s.control.db.ExecContext(r.Context(), `UPDATE tenants SET receipt_sms=? WHERE id=?`, in.On, t.ID); err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, in)
}
