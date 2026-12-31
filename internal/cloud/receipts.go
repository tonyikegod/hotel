package cloud

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"hms/internal/hotel"
)

// Receipts for guests (T73): a private page per booking, linked from the SMS
// and email, with a PDF to download. Every figure is read from the hotel's
// bill when the page opens, so a voided payment or a refund shows at once,
// and whoever is shown a receipt can open its address to check it is real.

// receiptLink is a booking's receipt address, made the first time it's asked
// for. "" if it can't be saved, so nobody is sent a link that doesn't work.
func (s *Server) receiptLink(ctx context.Context, tenant int64, ref string) string {
	if _, err := s.control.db.ExecContext(ctx, `INSERT INTO receipts(token,tenant_id,booking_ref,created_at,days) VALUES(?,?,?,?,?) ON CONFLICT DO NOTHING`,
		shortToken(), tenant, ref, stamp(s.now()), s.linkDays()); err != nil {
		s.log.Error("receipt link", "err", err)
		return ""
	}
	var token string
	if s.control.db.QueryRowContext(ctx, `SELECT token FROM receipts WHERE tenant_id=? AND booking_ref=?`, tenant, ref).Scan(&token) != nil {
		return ""
	}
	return s.cfg.PublicURL + "/r/" + token
}

type receiptLine struct {
	When, What, Ref string
	Kobo            int64 // a refund is negative
}

type receipt struct {
	Tenant  Tenant
	Contact hotelContact
	Booking hotel.Booking
	Lines   []receiptLine
	Total   int64 // the whole bill, taxes included
	Tax     int64
	Paid    int64
	Balance int64
	Link    string
	Token   string
	Printed string
	Account *transferAccount // where to pay what is left, if the hotel takes transfers
	Proof   string           // WhatsApp to the hotel, once they have
	Cancel  cancelAsk

	Refunded     int64 // what the hotel has recorded as given back
	HelpAnswered bool  // T188: an answer the guest hasn't opened
	HelpOpen     int
	Review       removedReview // T195
}

// StayState is where the booking stands in the hotel's own records, in words
// for the guest. Payment is said apart: money received is not a room, and
// asking to cancel is not cancelled.
type StayState struct{ Title, Text, Tone string }

func (rc receipt) State() StayState {
	switch rc.Booking.Status {
	case "confirmed":
		return StayState{"Confirmed", "The room is booked for you.", "ok"}
	case "checked_in":
		return StayState{"You are checked in", "", "ok"}
	case "checked_out":
		return StayState{"Stay completed", "", ""}
	case "cancelled":
		return StayState{"Cancelled", "This booking is cancelled, so no room is kept for you.", "bad"}
	case "no_show":
		return StayState{"Marked as not arrived", "The hotel recorded that you did not arrive, so no room is kept for you.", "bad"}
	case "hold":
		return StayState{"Not confirmed yet", "The room is held for a short time while the payment is checked.", "warn"}
	}
	return StayState{"Ask the hotel", "We can't say where this booking stands.", "warn"}
}

// Ended says no more money is expected: a cancelled or no-show booking.
func (rc receipt) Ended() bool {
	return rc.Booking.Status == "cancelled" || rc.Booking.Status == "no_show"
}

// Owed is what the hotel's bill says goes back to the guest.
func (rc receipt) Owed() int64 { return max(-rc.Balance, 0) }

var methodWords = map[string]string{"cash": "Cash", "pos": "Card (POS)", "transfer": "Bank transfer", "paystack": "Online (Paystack)", "other": "Other"}

func (s *Server) receipt(ctx context.Context, token string) (receipt, error) {
	rc := receipt{Token: token, Link: s.cfg.PublicURL + "/r/" + token, Printed: s.now().In(lagos()).Format("2 Jan 2006, 3:04pm")}
	var tenant int64
	var ref, until string
	var days int
	if s.control.db.QueryRowContext(ctx, `SELECT tenant_id,booking_ref,days,until FROM receipts WHERE token=?`, token).Scan(&tenant, &ref, &days, &until) != nil {
		return rc, hotel.ErrNotFound
	}
	t, err := s.control.TenantByID(ctx, tenant)
	if err != nil {
		return rc, err
	}
	h, err := s.hotelDB(t)
	if err != nil {
		return rc, err
	}
	f, err := h.StayFolio(ctx, ref)
	if err != nil {
		return rc, err
	}
	if s.linkEnded(days, until, f.Booking.CheckOut) {
		rc.Tenant = t // only for the way back in: nothing of the booking
		return rc, errLinkEnded
	}
	rc.Tenant, rc.Contact, rc.Booking = t, s.contactFor(ctx, t), f.Booking
	for _, l := range f.Lines {
		if l.Voided || (l.Kind != "payment" && l.Kind != "refund") {
			continue
		}
		x := receiptLine{What: methodWords[l.Method], Ref: l.Reference, Kobo: l.AmountKobo}
		if x.What == "" {
			x.What = "Payment"
		}
		if l.Kind == "refund" {
			x.What, x.Kobo = "Refund: "+x.What, -x.Kobo
		}
		if at, err := time.Parse(time.RFC3339, l.CreatedAt); err == nil {
			x.When = at.In(lagos()).Format("2 Jan 2006, 3:04pm")
		}
		rc.Lines = append(rc.Lines, x)
	}
	rc.Tax, rc.Paid, rc.Balance = f.TaxKobo, f.PaymentsKobo-f.RefundsKobo, f.BalanceKobo
	rc.Total, rc.Refunded = rc.Balance+rc.Paid+f.CompanyKobo, f.RefundsKobo
	for _, c := range f.Companies { // not paid by the guest, and not owed by them either
		rc.Lines = append(rc.Lines, receiptLine{What: "Charged to " + c.Company, Ref: c.TheirRef, Kobo: c.Kobo, When: prettyDate(c.Date)})
	}
	return rc, nil
}

// receiptPage shows a receipt, at /r/<token> and at the hotel's own address
// after the front desk QR card.
func (s *Server) receiptPage(w http.ResponseWriter, r *http.Request, token string, asPDF bool) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex")
	rc, err := s.receipt(r.Context(), token)
	if errors.Is(err, errLinkEnded) {
		s.page(w, http.StatusGone, "message", map[string]any{"Title": "This link has ended", "Text": "Private links stop some time after the stay. Open your booking again with its code and the phone you booked with.",
			"Link": s.HotelURL(rc.Tenant.Slug) + "d", "LinkText": "Find my booking"})
		return
	}
	if err != nil {
		if hotel.CodeOf(err) != "not_found" {
			s.log.Error("receipt", "err", err)
		}
		s.page(w, http.StatusNotFound, "message", map[string]any{"Title": "Receipt not found", "Text": "Check the link in your message. If you have just paid, wait a minute and try again, or ask the hotel."})
		return
	}
	if !asPDF {
		rc.Account = s.balanceAccount(r, rc)
		if rc.Account != nil {
			rc.Proof = s.whatsappLink(r.Context(), rc.Tenant, fmt.Sprintf("Hello %s, I have paid %s by bank transfer for booking %s (%s). Here is my proof of payment.",
				rc.Tenant.Name, Naira(rc.Balance), rc.Booking.Ref, rc.Booking.Guest.Name))
		}
		rc.HelpAnswered, rc.HelpOpen = s.helpWaiting(r.Context(), rc.Tenant.ID, rc.Booking.Ref)
		if r.PathValue("token") != "" { // only at our own address, where the form is answered
			rc.Cancel = s.cancelAsk(r.Context(), rc)
			rc.Review = s.removedReview(r.Context(), rc.Tenant.ID, rc.Booking.Ref)
		}
		s.page(w, http.StatusOK, "receipt", rc)
		return
	}
	pdf := receiptPDF(rc)
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="receipt-`+rc.Booking.Ref+`.pdf"`)
	w.Header().Set("Content-Length", fmt.Sprint(len(pdf)))
	w.Write(pdf)
}

var paidAmount = regexp.MustCompile(`(₦[\d,]+) by `)

// tellReceipt texts a receipt link for a payment staff took at the desk, for
// hotels that switched this on. Payments made online or by transfer have
// their receipt in the booking confirmation.
func (s *Server) tellReceipt(ctx context.Context, t Tenant, h *hotel.Hotel, e hotel.Event) {
	var on bool
	if s.control.db.QueryRowContext(ctx, `SELECT receipt_sms FROM tenants WHERE id=?`, t.ID).Scan(&on) != nil || !on || !s.canTell(t) {
		return
	}
	f, err := h.Folio(ctx, e.Subject)
	if err != nil {
		return // a group payment: many guests, one payer
	}
	// "Room 101: Ada Obi. ₦45,000 by cash, taken by Bisi"
	found := paidAmount.FindAllStringSubmatch(e.Details, -1)
	if found == nil {
		return
	}
	amount := found[len(found)-1][1]
	link := s.freshLink(ctx, t.ID, f.Booking)
	if link == "" {
		return
	}
	g := f.Booking.Guest
	short := "{hotel}: we received " + strings.Replace(amount, "₦", "N", 1) + " for booking " + e.Subject
	s.guests.add(guestJob{tenant: t.ID, purpose: "receipt", booking: e.Subject, dedupe: fmt.Sprintf("receipt|%d|%d", t.ID, e.ID), Phone: g.Phone, Email: g.Email, Hotel: t.Name,
		Subject: "Your receipt from " + t.Name, SMS: fitBest(t.Name, short+", "+f.Booking.RoomType+". Download your receipt: "+link+" Thank you.", short+". Receipt: "+link),
		Mail: fmt.Sprintf("Dear %s,\n\nWe received %s for booking %s. Thank you.\n\nSee or download your receipt:\n%s\n\n%s\n", g.Name, amount, e.Subject, link, t.Name)})
}

// ---- a small PDF, with no library (rule 12) ----

// pdfText keeps text to what the PDF's built-in font can show: Nigerian
// letters lose their dots and accents, and anything else becomes "?".
func pdfText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '₦':
			b.WriteString("NGN ")
		case r == '(' || r == ')' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r >= 32 && r < 127:
			b.WriteRune(r)
		case r >= 0x300 && r < 0x370: // combining accents
		case r == '’' || r == '‘':
			b.WriteByte('\'')
		case r == '–' || r == '—':
			b.WriteByte('-')
		case plainLetters[r] != 0:
			b.WriteRune(plainLetters[r])
		default:
			b.WriteByte('?')
		}
	}
	return b.String()
}

var plainLetters = func() map[rune]rune {
	m := map[rune]rune{}
	for plain, list := range map[rune]string{'a': "àáâãäåāăǎ", 'e': "èéêëēẹěẽ", 'i': "ìíîïīịǐĩ", 'o': "òóôõöōọǒ", 'u': "ùúûüūụǔũ", 'n': "ñńǹṅň", 's': "ṣśş", 'c': "ç", 'y': "ýÿ", 'k': "ƙ", 'b': "ɓ", 'd': "ɗ", 'g': "ğ",
		'A': "ÀÁÂÃÄÅĀ", 'E': "ÈÉÊËĒẸ", 'I': "ÌÍÎÏĪỊ", 'O': "ÒÓÔÕÖŌỌ", 'U': "ÙÚÛÜŪỤ", 'N': "ÑŃǸṄ", 'S': "ṢŚ", 'C': "Ç", 'K': "Ƙ", 'B': "Ɓ", 'D': "Ɗ"} {
		for _, r := range list {
			m[r] = plain
		}
	}
	return m
}()

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-3]) + "..."
	}
	return s
}

// receiptPDF draws a receipt on one A5 page. Very long bills keep the newest
// payments and say how many more the page has.
func receiptPDF(rc receipt) []byte {
	var c bytes.Buffer
	y := 550.0
	text := func(x, size float64, bold bool, s string) {
		font := "F1"
		if bold {
			font = "F2"
		}
		fmt.Fprintf(&c, "BT /%s %.0f Tf %.1f %.1f Td (%s) Tj ET\n", font, size, x, y, pdfText(s))
	}
	rule := func() { fmt.Fprintf(&c, "0.8 G 36 %.1f m 384 %.1f l S\n", y+4, y+4); y -= 14 }
	row := func(label, value string) { text(36, 10, false, label); text(150, 10, true, cut(value, 44)); y -= 17 }
	text(36, 16, true, cut(rc.Tenant.Name, 40))
	y -= 16
	for _, l := range []string{rc.Contact.Address, rc.Contact.Phone} {
		if l != "" {
			text(36, 9, false, cut(l, 75))
			y -= 13
		}
	}
	y -= 14
	text(36, 14, true, "Payment receipt")
	y -= 14
	rule()
	b := rc.Booking
	row("Booking", b.Ref)
	row("Guest", b.Guest.Name)
	row("Room", b.RoomType)
	row("Check-in", prettyDate(b.CheckIn))
	row("Check-out", prettyDate(b.CheckOut))
	y -= 4
	rule()
	text(36, 10, true, "Payments")
	y -= 17
	lines := rc.Lines
	const most = 9
	if len(lines) > most {
		text(36, 9, false, fmt.Sprintf("%d earlier payments are on the page below", len(lines)-most))
		y -= 15
		lines = lines[len(lines)-most:]
	}
	if len(lines) == 0 {
		text(36, 10, false, "No payment recorded yet")
		y -= 17
	}
	for _, l := range lines {
		text(36, 9, false, l.When)
		text(150, 9, false, cut(l.What, 26))
		text(290, 10, true, Naira(l.Kobo))
		y -= 15
	}
	y -= 4
	rule()
	total := func(label string, kobo int64) { text(150, 10, false, label); text(290, 11, true, Naira(kobo)); y -= 17 }
	total("Total bill", rc.Total)
	total("Paid", rc.Paid)
	switch {
	case rc.Balance > 0:
		total("Left to pay", rc.Balance)
	case rc.Balance < 0:
		total("Owed to guest", -rc.Balance)
	}
	y -= 10
	text(36, 8, false, "Check this receipt: "+rc.Link)
	y -= 12
	text(36, 8, false, "Printed "+rc.Printed+" - "+Brand())

	objects := []string{"<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 420 595]/Contents 4 0 R/Resources<</Font<</F1 5 0 R/F2 6 0 R>>>>>>",
		fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", c.Len(), c.String()),
		"<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding>>",
		"<</Type/Font/Subtype/Type1/BaseFont/Helvetica-Bold/Encoding/WinAnsiEncoding>>",
		"<</Title(Receipt " + pdfText(b.Ref) + ")/Producer(" + pdfText(Brand()) + ")>>"}
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	at := make([]int, len(objects))
	for i, o := range objects {
		at[i] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, n := range at {
		fmt.Fprintf(&out, "%010d 00000 n \n", n)
	}
	fmt.Fprintf(&out, "trailer\n<</Size %d/Root 1 0 R/Info %d 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, len(objects), xref)
	return out.Bytes()
}
