package cloud

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"

	"hms/internal/hotel"
	"hms/internal/qr"
)

// The front desk QR card (T73). The hotel prints it once and stands it on
// the desk. Guests scan it to find their booking, pay into the hotel's
// account, get their receipt or book, with nothing to type but their code.

// deskURL is what the card's QR code holds: short, as a code takes 62
// characters at most.
func (s *Server) deskURL(t Tenant) string { return s.HotelURL(t.Slug) + "d" }

// deskPage is what a guest sees after scanning; POST looks up a booking.
func (s *Server) deskPage(w http.ResponseWriter, r *http.Request, t Tenant, prefix string) {
	w.Header().Set("Cache-Control", "no-store")
	status, msg, sent := http.StatusOK, "", false
	lost := r.Method == http.MethodPost && r.FormValue("do") == "lost" // T188
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		to := ""
		if !s.limiter.allow("find|" + t.Slug + "|" + s.clientIP(r)) {
			status, msg = http.StatusTooManyRequests, "Too many tries. Please wait a minute, or ask at the front desk."
		} else if lost {
			email := plainEmail(r.FormValue("email"))
			switch {
			case r.FormValue("email") != "" && email == "":
				status, msg = http.StatusBadRequest, "Check the email address."
			case email == "" && NigerianNumber(r.FormValue("phone")) == "":
				status, msg = http.StatusBadRequest, "Write the phone number like 0803 123 4567."
			default:
				s.sendLostCode(t, r.FormValue("phone"), email)
				sent = true
			}
		} else if to = s.findBooking(r, t, prefix); to == "" {
			// The same words whichever part is wrong, so codes can't be guessed.
			status, msg = http.StatusNotFound, "We can't find that booking. Check the code and use the phone number you booked with."
		}
		if msg == "" && !lost {
			http.Redirect(w, r, to, http.StatusSeeOther)
			return
		}
	}
	s.page(w, status, "desk", map[string]any{"Tenant": t, "Base": prefix + "/", "Error": msg, "Code": r.FormValue("code"), "Phone": r.FormValue("phone"),
		"Lost": lost, "Sent": sent, "CanSend": s.canTell(t) && s.smsProvider().enabled(), "CanMail": s.canTell(t) && s.emailProvider().enabled(), "Email": r.FormValue("email"),
		"WhatsApp": s.whatsappLink(r.Context(), t, "Hello "+t.Name+", I need help at the front desk.")})
}

// sendLostCode sends a guest the link to their stays here, to the phone or
// the email they booked with. The page says the same thing whether or not
// there is one, and the looking up happens after it has answered, so neither
// the words nor the time taken tell anyone who is staying. One message for a
// booking in a day: this can't run up a bill or pester someone.
func (s *Server) sendLostCode(t Tenant, phone, email string) {
	if !s.canTell(t) || email == "" && !s.smsProvider().enabled() || email != "" && !s.emailProvider().enabled() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(s.life, 20*time.Second)
		defer cancel()
		h, err := s.hotelDB(t)
		if err != nil {
			return
		}
		find, by := h.StaysByPhone, phone
		if email != "" {
			find, by = h.StaysByEmail, email
		}
		refs, err := find(ctx, by)
		if err != nil {
			s.log.Error("lost booking code", "err", err)
			return
		}
		for _, ref := range refs {
			b, err := h.Stay(ctx, ref)
			if err != nil {
				continue
			}
			j := guestJob{tenant: t.ID, purpose: "lost_code", booking: ref, dedupe: fmt.Sprintf("lost|%d|%s|%s", t.ID, ref, lagosDate(s.now())), Hotel: t.Name}
			// Only to the phone or email the booking itself was made with.
			switch {
			case email != "" && strings.EqualFold(strings.TrimSpace(b.Guest.Email), email):
				j.Email, j.dedupe = strings.TrimSpace(b.Guest.Email), j.dedupe+"|email"
			case email == "" && NigerianNumber(b.Guest.Phone) == NigerianNumber(phone):
				j.Phone = b.Guest.Phone
			default:
				continue
			}
			link := s.freshLink(ctx, t.ID, b)
			if link == "" {
				continue
			}
			stay := prettyDate(b.CheckIn) + " to " + prettyDate(b.CheckOut)
			if j.Email != "" {
				j.Subject = "Your booking " + ref
				j.Mail = fmt.Sprintf("Dear %s,\n\nYou asked for your booking at %s.\n\nReference: %s\nStay: %s\n\nSee it here:\n%s\n\nIf you didn't ask for this, you can ignore it.\n", b.Guest.Name, t.Name, ref, stay, link)
			} else {
				j.SMS = fitBest(t.Name, "{hotel}: your booking "+ref+", "+stay+". See it here: "+link, "{hotel}: your booking "+ref+": "+link)
			}
			s.guests.add(j)
		}
	}()
}

// plainEmail is an address tidied for comparing, or "" when it isn't one.
func plainEmail(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if a, err := mail.ParseAddress(s); err != nil || a.Address != s || len(s) > 160 {
		return ""
	}
	return s
}

// findBooking gives the page for a booking code and the phone it was booked
// with: where to pay while a transfer is open, and the receipt otherwise.
func (s *Server) findBooking(r *http.Request, t Tenant, prefix string) string {
	ref := strings.ToUpper(strings.Join(strings.Fields(r.FormValue("code")), ""))
	typed := ref
	if len(ref) == 6 {
		ref = "BK-" + ref
	}
	phone := NigerianNumber(r.FormValue("phone"))
	h, err := s.hotelDB(t)
	if err != nil || phone == "" {
		return ""
	}
	b, err := h.Stay(r.Context(), ref)
	if hotel.CodeOf(err) == "not_found" && typed != ref { // six letters alone: several rooms, perhaps
		ref = "GR-" + typed
		b, err = h.Stay(r.Context(), ref)
	}
	if err != nil || NigerianNumber(b.Guest.Phone) != phone {
		return ""
	}
	if x, err := s.oneTransfer(r.Context(), `p.reference=?`, payReference(t.ID, ref)); err == nil && x.State != "confirmed" {
		return prefix + "/pay/transfer/" + x.Token
	}
	_, token, ok := strings.Cut(s.freshLink(r.Context(), t.ID, b), "/r/")
	if !ok {
		return ""
	}
	return prefix + "/receipt/" + token
}

// deskCard is the card to print.
func (s *Server) deskCard(w http.ResponseWriter, r *http.Request, t Tenant, prefix string) {
	svg, err := qr.SVG(s.deskURL(t))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	a, _ := s.transferAccount(r.Context(), t.ID)
	s.page(w, http.StatusOK, "desk_card", map[string]any{"Tenant": t, "Logo": s.contactFor(r.Context(), t).HasLogo, "Base": prefix + "/",
		"QR": template.HTML(svg), "URL": strings.TrimPrefix(s.deskURL(t), "https://"), "Pay": a.ready()})
}

// cancelTransfer is the guest giving the room up before paying.
func (s *Server) cancelTransfer(w http.ResponseWriter, r *http.Request, t Tenant, prefix, token string) {
	x, err := s.oneTransfer(r.Context(), `x.token=? AND p.tenant_id=?`, token, t.ID)
	if err == nil && s.closeTransfer(r.Context(), x, "cancelled", true) {
		s.freeRoom(r.Context(), t, x)
		s.alertKind(t, "booking", fmt.Sprintf("%s cancelled booking %s before paying. The room is free again.", x.GuestName, x.BookingRef))
	}
	http.Redirect(w, r, prefix+"/pay/transfer/"+token, http.StatusSeeOther)
}

// ---- more for the owner ----

const extraTime = 2 * time.Hour

// ownerTransferMoreTime gives a guest two more hours. The hotel's system is
// already holding the room for a day past the first deadline, so this needs
// no word from it, and can't run past that day.
func (s *Server) ownerTransferMoreTime(w http.ResponseWriter, r *http.Request, t Tenant) {
	x, ok := s.ownerTransfer(w, r, t)
	if !ok {
		return
	}
	made, err := time.Parse(time.RFC3339, x.CreatedAt)
	by, err2 := time.Parse(time.RFC3339, x.PayBy)
	if err := errors.Join(err, err2); err != nil {
		s.writeErr(w, err)
		return
	}
	until := by.Add(extraTime)
	if x.State != "waiting" {
		s.writeErr(w, bad("this booking is no longer waiting for the guest to pay"))
		return
	}
	if until.After(made.Add(transferGrace)) {
		s.writeErr(w, bad("the room can't be kept any longer. Ask the guest to book again"))
		return
	}
	if _, err := s.control.db.ExecContext(r.Context(), `UPDATE transfers SET pay_by=? WHERE payment_id=? AND pay_by=? AND closed_at IS NULL`, stamp(until), x.ID, x.PayBy); err != nil {
		s.writeErr(w, err)
		return
	}
	if x, ok = s.ownerTransfer(w, r, t); ok {
		writeJSON(w, http.StatusOK, x)
	}
}

// mostResends stops one booking from using up the SMS wallet.
const mostResends = 3

// ownerTransferResend sends the guest their link again.
func (s *Server) ownerTransferResend(w http.ResponseWriter, r *http.Request, t Tenant) {
	x, ok := s.ownerTransfer(w, r, t)
	if !ok {
		return
	}
	if !s.canTell(t) {
		s.writeErr(w, bad("messages to guests are off. Turn them on under Settings, or use WhatsApp"))
		return
	}
	var n int
	if err := s.control.db.QueryRowContext(r.Context(), `SELECT count(*) FROM guest_outbox WHERE tenant_id=? AND booking_ref=? AND dedupe LIKE '%|again%'`, t.ID, x.BookingRef).Scan(&n); err != nil {
		s.writeErr(w, err)
		return
	}
	if n >= mostResends {
		s.writeErr(w, bad("already sent again %d times. Please call the guest or use WhatsApp", mostResends))
		return
	}
	again := "|again" + strconv.Itoa(n+1) // two taps at once make one message
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	b, err := h.GetBooking(r.Context(), x.BookingRef)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	switch x.State {
	case "waiting":
		err = s.tellHowToPay(t, b, x, again)
	case "confirmed":
		f, e := h.Folio(r.Context(), x.BookingRef)
		if e != nil {
			s.writeErr(w, e)
			return
		}
		b.GrandTotalKobo = f.BalanceKobo + x.AmountKobo
		err = s.tellGuestAgain(t, b, "paid", x.AmountKobo, again)
	default:
		err = bad("there is nothing to send for this booking now")
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"left": mostResends - n - 1})
}

// guestWhatsApp opens WhatsApp to the guest with their link written out,
// which costs the hotel nothing.
func (s *Server) guestWhatsApp(t Tenant, x transfer) string {
	to := NigerianNumber(x.Phone)
	if to == "" {
		return ""
	}
	text := ""
	switch x.State {
	case "waiting":
		text = fmt.Sprintf("Hello %s, please pay %s by %s to keep booking %s at %s. Account details: %s/t/%s", x.GuestName, Naira(x.DueKobo), lagosTime(x.PayBy), x.BookingRef, t.Name, s.cfg.PublicURL, x.Token)
	case "confirmed":
		text = fmt.Sprintf("Hello %s, we have received %s for booking %s at %s. Thank you. Your receipt: %s", x.GuestName, Naira(x.AmountKobo), x.BookingRef, t.Name, x.Receipt)
	default:
		text = fmt.Sprintf("Hello %s, this is %s about booking %s.", x.GuestName, t.Name, x.BookingRef)
	}
	return "https://wa.me/" + to + "?text=" + url.QueryEscape(text)
}

// ownerTransfersCSV is a month of bank transfers for the hotel's accounts.
func (s *Server) ownerTransfersCSV(w http.ResponseWriter, r *http.Request, t Tenant) {
	from, err := time.ParseInLocation("2006-01", r.URL.Query().Get("month"), lagos())
	if err != nil {
		s.writeErr(w, bad("choose a month"))
		return
	}
	list, err := s.transfers(r.Context(), `p.tenant_id=? AND p.created_at>=? AND p.created_at<? ORDER BY p.id`, t.ID, stamp(from), stamp(from.AddDate(0, 1, 0)))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="bank-transfers-`+from.Format("2006-01")+`.csv"`)
	w.Write([]byte("\xef\xbb\xbf")) // Excel then reads names with accents correctly
	out := csv.NewWriter(w)
	out.Write([]string{"Booked", "Booking", "Guest", "Phone", "Amount due (NGN)", "Amount received (NGN)", "Result", "Last change", "Paid into"})
	words := map[string]string{"waiting": "Not paid yet", "check": "To check", "received": "Received, confirming", "confirmed": "Received", "refund_needed": "Refund the guest",
		"expired": "Not paid in time", "not_received": "Not received", "cancelled": "Cancelled by guest"}
	when := func(at string) string {
		if x, err := time.Parse(time.RFC3339, at); err == nil {
			return x.In(lagos()).Format("2006-01-02 15:04")
		}
		return at
	}
	for _, x := range list {
		var got int64
		if x.State == "received" || x.State == "confirmed" || x.State == "refund_needed" {
			got = x.AmountKobo
		}
		out.Write([]string{when(x.CreatedAt), x.BookingRef, sheetText(x.GuestName), sheetText(x.Phone), wholeNaira(x.DueKobo), wholeNaira(got), words[x.State], when(x.UpdatedAt), sheetText(x.Bank + " " + x.AccountNumber)})
	}
	out.Flush()
}

func wholeNaira(kobo int64) string { return fmt.Sprintf("%d.%02d", kobo/100, kobo%100) }

// sheetText stops a spreadsheet from running a guest's "name" as a formula.
func sheetText(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// balanceAccount is the account to show a guest who still owes money on a
// booking that is going ahead, such as a walk-in paying at the desk.
func (s *Server) balanceAccount(r *http.Request, rc receipt) *transferAccount {
	if rc.Balance <= 0 || (rc.Booking.Status != "confirmed" && rc.Booking.Status != "checked_in") {
		return nil
	}
	if a, err := s.transferAccount(r.Context(), rc.Tenant.ID); err == nil && a.ready() {
		return &a
	}
	return nil
}
