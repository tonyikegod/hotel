package cloud

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"hms/internal/auth"
	"hms/internal/hotel"
	"hms/internal/link"
)

// Online payment flow
//
//  1. Guest picks "Pay now". The hotel's system holds a room (15 minutes).
//  2. We create a 'pending' payment and send the guest to the hotel's provider.
//  3. The provider sends the guest back (return page) and may call our webhook.
//     Whichever comes first verifies the payment and marks it 'paid'.
//  4. We ask the hotel's system to confirm the booking and put the payment on
//     the bill. If the hotel is offline right then, the payment stays 'paid'
//     and the delivery loop retries until the hotel is back.
//  5. If the room was lost meanwhile, the payment becomes 'refund_needed' and
//     shows in the owner's dashboard and on the guest's bill.

func (s *Server) payOnline(t Tenant) bool {
	return t.PayOnline
}

// startPayment holds a room, records the payment and returns the checkout URL.
func (s *Server) startPayment(ctx context.Context, t Tenant, req hotel.HoldRequest, returnURL string) (string, error) {
	if strings.TrimSpace(req.Guest.Email) == "" || !strings.Contains(req.Guest.Email, "@") {
		return "", &hotel.Error{Code: "invalid", Msg: "an email address is needed to pay online"}
	}
	p := Payment{TenantID: t.ID}
	m, err := s.gateway(ctx, &p)
	if err != nil {
		return "", bad("Online payment is unavailable. Please choose pay at hotel.")
	}
	b, err := s.holdRoom(ctx, t, req)
	if err != nil {
		return "", err
	}
	if b.Status != "hold" {
		return "", bad("This reservation is no longer on hold. Please check its status.")
	}
	amount := b.GrandTotalKobo // room + taxes
	if amount == 0 {
		amount = b.TotalKobo
	}
	p.BookingRef = b.Ref
	p.Reference = "HMS-" + strconv.FormatInt(t.ID, 10) + "-" + p.Provider + "-" + strings.ReplaceAll(auth.RandomToken(15), "_", "-")
	p.AmountKobo = amount
	p.Email = req.Guest.Email
	p.GuestName = req.Guest.Name
	if err := s.control.CreatePayment(ctx, p); err != nil {
		// A retry may be using the same hold as an open checkout.
		// Never release that hold or issue a second provider reference.
		return "", bad("This checkout could not start. Check for an existing payment before trying again.")
	}
	url, err := s.checkout(ctx, m, p, returnURL+"?checkout="+p.Reference)
	if err != nil {
		s.control.SetPaymentStatus(ctx, p.Reference, "abandoned", "checkout unavailable")
		s.log.Warn("checkout unavailable", "hotel", t.Slug, "provider", p.Provider)
		s.releaseHold(t, b.Ref)
		return "", &hotel.Error{Code: "offline", Msg: "online payment is not available right now; please choose pay at hotel or try again"}
	}
	return url, nil
}

func (s *Server) releaseHold(t Tenant, ref string) {
	ctx, cancel := context.WithTimeout(context.Background(), s.cfg.RPCTimeout)
	defer cancel()
	if t.Mode == "cloud" {
		if h, err := s.hotelDB(t); err == nil {
			h.Release(ctx, ref)
		}
		return
	}
	s.hub.Call(ctx, t.ID, link.MethodRelease, link.RefParams{Ref: ref}, nil, s.cfg.RPCTimeout)
}

// deliver confirms a paid booking on the hotel's system and records the
// outcome. Safe to call more than once for the same payment.
func (s *Server) deliver(ctx context.Context, p Payment) {
	t, err := s.control.TenantByID(ctx, p.TenantID)
	if err != nil {
		return
	}
	var b hotel.Booking
	if t.Mode == "cloud" {
		h, herr := s.hotelDB(t)
		if herr != nil {
			return
		}
		b, err = h.Confirm(ctx, p.BookingRef, p.Reference, p.AmountKobo)
	} else {
		err = s.hub.Call(ctx, t.ID, link.MethodConfirm,
			link.ConfirmParams{Ref: p.BookingRef, PaymentRef: p.Reference, AmountKobo: p.AmountKobo}, &b, s.cfg.RPCTimeout)
	}
	switch code := hotel.CodeOf(err); {
	case err == nil:
		s.control.SetPaymentStatus(ctx, p.Reference, "confirmed", "")
		s.log.Info("online payment confirmed", "hotel", t.Slug, "booking", p.BookingRef, "reference", p.Reference)
		s.alertKind(t, "booking", bookingAlert(b, true))
		s.tellGuest(t, b, "paid")
	case code == "hold_lost" || code == "not_held" || code == "not_found":
		s.control.SetPaymentStatus(ctx, p.Reference, "refund_needed", err.Error())
		s.log.Warn("paid booking could not be kept; refund needed", "hotel", t.Slug, "booking", p.BookingRef, "err", err)
		s.alertKind(t, "refund", fmt.Sprintf("REFUND NEEDED: %s paid %s online (ref %s) but booking %s could not be kept: %s",
			p.GuestName, Naira(p.AmountKobo), p.Reference, p.BookingRef, err.Error()))
		gb := hotel.Booking{Ref: p.BookingRef, Guest: hotel.Guest{Name: p.GuestName, Email: p.Email}, TotalKobo: p.AmountKobo}
		if h, herr := s.hotelDB(t); herr == nil {
			if rb, gerr := h.GetBooking(ctx, p.BookingRef); gerr == nil {
				gb.Guest.Phone = rb.Guest.Phone
			}
		}
		s.tellGuest(t, gb, "refund")
	default:
		// Offline or timeout: stays 'paid'; the delivery loop tries again.
		s.control.SetPaymentStatus(ctx, p.Reference, "paid", err.Error())
	}
}

// Start runs background work: delivering paid bookings to hotels that were
// offline, and tidying abandoned checkouts.
func (s *Server) Start(ctx context.Context) {
	go s.reconcileGuests(ctx)
	go s.watchAlerts(ctx)
	s.startBackups(ctx)
	go s.closeLoop(ctx)
	go s.cleanAllMedia(ctx)
	go s.eventLoop(ctx)
	go s.directoryLoop(ctx)
	go s.calendarLoop(ctx)
	go s.billingLoop(ctx)
	go s.reportLoop(ctx) // T30
	go func() {
		tick := time.NewTicker(s.cfg.DeliveryEvery)
		defer tick.Stop()
		last := time.Time{}
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			list, err := s.control.PaymentsToDeliver(ctx)
			if err != nil {
				continue
			}
			for _, p := range list {
				t, err := s.control.TenantByID(ctx, p.TenantID)
				if err == nil && (t.Mode == "cloud" || s.hub.Online(t.ID)) {
					s.deliver(ctx, p)
				}
			}
			if time.Since(last) > 10*time.Minute {
				s.control.AbandonStale(ctx, 6*time.Hour)
				if err := s.retireMerchants(ctx); err != nil {
					s.log.Warn("could not retire inactive merchant settings")
				}
				last = time.Now()
			}
		}
	}()
}

// payReturn is where The provider sends the guest back.
func (s *Server) payReturn(w http.ResponseWriter, r *http.Request, t Tenant, prefix string) {
	ref := r.URL.Query().Get("checkout")
	if ref == "" {
		ref = r.URL.Query().Get("reference")
	}
	if ref == "" {
		ref = r.URL.Query().Get("trxref")
	}
	p, err := s.control.PaymentByReference(r.Context(), ref)
	if err != nil || p.TenantID != t.ID {
		s.page(w, http.StatusNotFound, "message", map[string]any{"Title": "Payment not found", "Text": "We could not find that payment."})
		return
	}
	if p.Status == "pending" || p.Status == "abandoned" {
		s.verifyGuest(r.Context(), p)
		p, _ = s.control.PaymentByReference(r.Context(), ref)
	}
	data := map[string]any{"Tenant": t, "Base": prefix + "/", "Payment": p}
	switch p.Status {
	case "confirmed":
		h, _ := s.hotelDB(t)
		b, err := h.GetBooking(r.Context(), p.BookingRef)
		if err != nil {
			// Edge hotel: the VPS copy may lag a second behind.
			b = hotel.Booking{Ref: p.BookingRef, Guest: hotel.Guest{Name: p.GuestName}, TotalKobo: p.AmountKobo}
		}
		s.page(w, http.StatusOK, "booked", map[string]any{"Tenant": t, "Booking": b, "Base": prefix + "/", "Paid": true})
	default:
		s.page(w, http.StatusOK, "pay_status", data)
	}
}

// paystackWebhook receives Paystack's server-to-server notifications.
func (s *Server) paystackWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		w.WriteHeader(400)
		return
	}
	var ev struct {
		Event string `json:"event"`
		Data  struct {
			Reference string `json:"reference"`
			Amount    int64  `json:"amount"`
			Status    string `json:"status"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &ev) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if strings.HasPrefix(ev.Data.Reference, "HMS-") {
		p, e := s.control.PaymentByReference(r.Context(), ev.Data.Reference)
		if e != nil || p.Provider != "paystack" {
			w.WriteHeader(401)
			return
		}
		ps := s.cfg.Paystack
		if p.GatewayID != 0 {
			m, e := s.gateway(r.Context(), &p)
			if e != nil {
				w.WriteHeader(401)
				return
			}
			ps = s.guestPaystack(m)
		}
		if !ps.enabled() || !ps.VerifyWebhook(body, r.Header, time.Now()) {
			w.WriteHeader(401)
			return
		}
		if ev.Event == "charge.success" && ev.Data.Status == "success" && ev.Data.Amount == p.AmountKobo && !s.verifyGuest(r.Context(), p) {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(200)
		return
	}
	if !s.cfg.Paystack.enabled() || !s.cfg.Paystack.VerifyWebhook(body, r.Header, time.Now()) {
		w.WriteHeader(401)
		return
	}
	if ev.Event == "charge.success" && ev.Data.Status == "success" && strings.HasPrefix(ev.Data.Reference, "feat-") {
		if err := s.featurePaid(r.Context(), ev.Data.Reference, ev.Data.Amount); err != nil {
			http.Error(w, "Retry later", 500)
			return
		}
		w.WriteHeader(200)
		return
	}
	w.WriteHeader(http.StatusOK) // acknowledge quickly; work continues below
	if ev.Event != "charge.success" {
		return
	}
	if strings.HasPrefix(ev.Data.Reference, subRefPrefix) {
		s.billingWebhook(r.Context(), body) // a hotel's subscription (T04)
		return
	}
}
