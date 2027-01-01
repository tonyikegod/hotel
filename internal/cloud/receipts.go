package cloud

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"hms/internal/hotel"
	"hms/internal/qr"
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
	Tenant      Tenant
	Contact     hotelContact
	Booking     hotel.Booking
	Lines       []receiptLine
	Total       int64 // the whole bill, taxes included
	Tax         int64
	Paid        int64
	Balance     int64
	Company     int64
	Link        string
	Token       string
	Printed     string
	VerifyURL   string
	Fingerprint string
	Logo        []byte
	LogoURL     string
	Account     *transferAccount // where to pay what is left, if the hotel takes transfers
	Proof       string           // WhatsApp to the hotel, once they have
	Cancel      cancelAsk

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

// ShareURL contains only the private link, not guest names, amounts or phone numbers.
// The guest chooses the recipient in WhatsApp; GHMS sends nothing automatically.
func (rc receipt) ShareURL() string {
	return "https://wa.me/?" + url.Values{"text": {"My hotel receipt: " + rc.Link}}.Encode()
}

// VerifyQR renders a separate verification capability, never the private token.
func (rc receipt) VerifyQR() template.HTML {
	if rc.VerifyURL == "" {
		return ""
	}
	svg, _ := qr.SVG(rc.VerifyURL)
	return template.HTML(svg)
}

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
	rc.Company = f.CompanyKobo
	rc.Total, rc.Refunded = rc.Balance+rc.Paid+f.CompanyKobo, f.RefundsKobo
	for _, c := range f.Companies { // not paid by the guest, and not owed by them either
		rc.Lines = append(rc.Lines, receiptLine{What: "Charged to " + c.Company, Ref: c.TheirRef, Kobo: c.Kobo, When: prettyDate(c.Date)})
	}
	if rc.Contact.HasLogo {
		_, rc.Logo, _ = h.LogoImage(ctx)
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
	if err := s.issueReceipt(r.Context(), &rc); err != nil {
		s.log.Error("receipt not given a code", "err", err) // it is still shown, without one
	}
	if !asPDF {
		if len(rc.Logo) > 0 {
			rc.LogoURL = "/h/" + rc.Tenant.Slug + "/logo"
			if t, ok := s.hostTenant(r); ok && t.ID == rc.Tenant.ID {
				rc.LogoURL = "/logo"
			}
		}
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
	paper, ok := receiptPaperFor(r.URL.Query().Get("paper"))
	if !ok {
		http.Error(w, "Choose A4, 58 mm or 80 mm receipt paper", http.StatusBadRequest)
		return
	}
	pdf := receiptPDFForPaper(rc, paper)
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="receipt-`+rc.Booking.Ref+paper.suffix+`.pdf"`)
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
