package cloud

import (
	"context"
	"encoding/json"
	"errors"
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
//  2. We create a 'pending' payment and send the guest to Paystack.
//  3. Paystack sends the guest back (return page) and also calls our webhook.
//     Whichever comes first verifies the payment and marks it 'paid'.
//  4. We ask the hotel's system to confirm the booking and put the payment on
//     the bill. If the hotel is offline right then, the payment stays 'paid'
//     and the delivery loop retries until the hotel is back.
//  5. If the room was lost meanwhile, the payment becomes 'refund_needed' and
//     shows in the owner's dashboard and on the guest's bill. It is settled
//     when the bill, or Paystack, shows the money went back (guest_money.go).
//  6. When nobody tells us about a checkout, we ask Paystack ourselves before
//     calling it abandoned (T192).

func (s *Server) payOnline(t Tenant) bool {
	return s.cfg.Paystack.enabled() && t.PayOnline && t.PaystackSubaccount != ""
}

func checkoutStarted() error {
	return &hotel.Error{Code: "conflict", Msg: "This checkout has already started. Check your original payment page or contact the hotel before paying again."}
}

// startPayment holds a room, records the payment and returns the Paystack URL.
func (s *Server) startPayment(ctx context.Context, t Tenant, req hotel.HoldRequest, returnURL string) (string, error) {
	if err := canPayOnline(req.Guest); err != nil {
		return "", err
	}
	b, err := s.holdRoom(ctx, t, req)
	if err != nil {
		return "", err
	}
	if b.Status != "hold" || b.PaymentRef != "" || b.RoomTypeID != req.RoomTypeID || b.CheckIn != req.CheckIn || b.CheckOut != req.CheckOut {
		return "", checkoutStarted()
	}
	return s.checkout(ctx, t, b, req.Guest, returnURL)
}

func canPayOnline(g hotel.Guest) error {
	if !strings.Contains(g.Email, "@") {
		return &hotel.Error{Code: "invalid", Msg: "an email address is needed to pay online"}
	}
	return nil
}

// checkout records the payment for a booking just held, one room or several,
// and returns the Paystack URL. A booking has one payment at most.
func (s *Server) checkout(ctx context.Context, t Tenant, b hotel.Booking, guest hotel.Guest, returnURL string) (string, error) {
	amount := b.GrandTotalKobo // room + taxes
	if amount == 0 {
		amount = b.TotalKobo
	}
	p := Payment{TenantID: t.ID, BookingRef: b.Ref, Reference: "HMS-" + strconv.FormatInt(t.ID, 10) + "-" + auth.RandomToken(9),
		AmountKobo: amount, Email: guest.Email, GuestName: guest.Name, Subaccount: t.PaystackSubaccount}
	if err := s.control.CreatePayment(ctx, p); err != nil {
		return "", err
	}
	url, err := s.cfg.Paystack.Initialize(ctx, p.Email, p.AmountKobo, p.Reference, returnURL, p.Subaccount,
		map[string]any{"hotel": t.Slug, "booking_ref": b.Ref})
	if err != nil {
		s.log.Error("paystack initialize", "tenant", t.Slug, "err", err)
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
	by := ""
	transfer := strings.HasPrefix(p.Reference, "TRF-") // T73: the owner saw it arrive
	if transfer {
		by = "owner"
	}
	if t.Mode == "cloud" {
		h, herr := s.hotelDB(t)
		if herr != nil {
			return
		}
		name := by
		if name == "" {
			name = "online"
		}
		b, err = h.ConfirmBy(ctx, p.BookingRef, p.billReference(), p.AmountKobo, hotel.Actor{Name: name})
	} else {
		err = s.hub.Call(ctx, t.ID, link.MethodConfirm,
			link.ConfirmParams{Ref: p.BookingRef, PaymentRef: p.billReference(), AmountKobo: p.AmountKobo, By: by}, &b, s.cfg.RPCTimeout)
	}
	switch code := hotel.CodeOf(err); {
	case err == nil:
		// The message is queued before the payment is marked done: a crash in
		// between repeats this step, and the queue takes each message once.
		if err := s.tellGuestPaid(t, b, "paid", p.AmountKobo); err != nil {
			return
		}
		if ok, _ := s.control.SetPaymentStatus(ctx, p.Reference, "confirmed", ""); !ok {
			return
		}
		s.log.Info("payment confirmed", "hotel", t.Slug, "booking", p.BookingRef, "reference", p.Reference)
		if !transfer { // the owner has just confirmed a transfer themselves
			s.alertKind(t, "booking", bookingAlert(b, true))
		}
	case code == "hold_lost" || code == "not_held" || code == "not_found":
		gb := hotel.Booking{Ref: p.BookingRef, Guest: hotel.Guest{Name: p.GuestName, Email: p.Email}}
		if h, herr := s.hotelDB(t); herr == nil {
			if rb, gerr := h.Stay(ctx, p.BookingRef); gerr == nil {
				gb.Guest.Phone = rb.Guest.Phone
			}
		}
		if ok, _ := s.control.SetPaymentStatus(ctx, p.Reference, "refund_needed", err.Error()); !ok {
			return
		}
		s.log.Warn("paid booking could not be kept; refund needed", "hotel", t.Slug, "booking", p.BookingRef, "err", err)
		s.refundDue(t, p, gb, p.AmountKobo)
	default:
		// Offline or timeout: stays 'paid'; the delivery loop tries again.
		s.control.SetPaymentStatus(ctx, p.Reference, "paid", err.Error())
	}
}

// refundDue tells the owner and the guest that money came for a room that
// was gone by then.
func (s *Server) refundDue(t Tenant, p Payment, b hotel.Booking, got int64) {
	s.alertKind(t, "refund", fmt.Sprintf("REFUND NEEDED: %s paid %s (ref %s) but booking %s could not be kept, because the room was taken.",
		p.GuestName, Naira(got), p.Reference, p.BookingRef))
	b.TotalKobo, b.GrandTotalKobo = got, 0
	s.tellGuest(t, b, "refund")
}

// Start runs background work: delivering paid bookings to hotels that were
// offline, and tidying abandoned checkouts.
func (s *Server) Start(ctx context.Context) {
	go s.watchAlerts(ctx)
	go s.healthLoop(ctx)
	s.startBackups(ctx)
	go s.closeLoop(ctx)
	go s.hotels.loop(ctx)
	go s.cleanAllMedia(ctx)
	go s.eventLoop(ctx)
	go s.directoryLoop(ctx)
	go s.calendarLoop(ctx)
	go s.billingLoop(ctx)
	go s.reportLoop(ctx)    // T30
	go s.transferLoop(ctx)  // T73
	go s.checkLoop(s.life)  // T90
	go s.locateLoop(s.life) // T111
	go s.botInbox(ctx)      // T126: guests asking to be told of a free room
	go s.waitLoop(ctx)
	s.workPhotos() // T89: goes on with a job that was cut off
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
			s.askAboutCheckouts(ctx)
			if time.Since(last) > 6*s.cfg.DeliveryEvery { // once a minute
				s.followRefunds(ctx)
				last = time.Now()
			}
		}
	}()
}

// payReturn is where Paystack sends the guest back.
func (s *Server) payReturn(w http.ResponseWriter, r *http.Request, t Tenant, prefix string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	ref := r.URL.Query().Get("reference")
	if ref == "" {
		ref = r.URL.Query().Get("trxref")
	}
	p, err := s.control.PaymentByReference(r.Context(), ref)
	if err != nil || p.TenantID != t.ID {
		s.page(w, http.StatusNotFound, "message", map[string]any{"Title": "Payment not found", "Text": "We could not find that payment."})
		return
	}
	if (p.Status == "pending" || p.Status == "abandoned") && s.cfg.Paystack.enabled() {
		s.askAboutCheckout(r.Context(), p) // never trust the redirect alone
		if current, e := s.control.PaymentByReference(r.Context(), ref); e == nil {
			p = current
		}
	}
	data := map[string]any{"Tenant": t, "Base": prefix + "/", "Payment": p}
	switch p.Status {
	case "confirmed":
		var b hotel.Booking
		h, err := s.hotelDB(t)
		if err == nil {
			b, err = h.Stay(r.Context(), p.BookingRef)
		}
		if err != nil {
			// Edge hotel: the VPS copy may lag a second behind.
			b = hotel.Booking{Ref: p.BookingRef, Guest: hotel.Guest{Name: p.GuestName}, TotalKobo: p.AmountKobo}
		}
		s.bookedPage(w, r, t, prefix, b, true)
	default:
		s.page(w, http.StatusOK, "pay_status", data)
	}
}

// paystackWebhook receives Paystack's server-to-server notifications.
func (s *Server) paystackWebhook(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.Paystack.enabled() {
		http.NotFound(w, r)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil || !s.cfg.Paystack.VerifyWebhook(body, r.Header, time.Now()) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var ev struct {
		Event string          `json:"event"`
		Raw   json.RawMessage `json:"data"`
		Data  bookingCharge   `json:"-"`
	}
	if json.Unmarshal(body, &ev) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	// Each kind of notice has its own fields: a refund's amount comes in quotes.
	if ev.Event == "charge.success" && json.Unmarshal(ev.Raw, &ev.Data) != nil {
		w.WriteHeader(http.StatusBadRequest)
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
	if strings.HasPrefix(ev.Event, "refund.") {
		if err := s.refundNotice(r.Context(), ev.Event, body); err != nil {
			s.log.Error("refund notice", "err", err)
			http.Error(w, "Retry later", http.StatusServiceUnavailable)
		}
		return
	}
	if ev.Event != "charge.success" {
		return
	}
	if strings.HasPrefix(ev.Data.Reference, subRefPrefix) {
		if s.billingWebhook(r.Context(), body) != nil {
			http.Error(w, "Retry later", http.StatusServiceUnavailable)
		}
		return
	}
	p, err := s.control.PaymentByReference(r.Context(), ev.Data.Reference)
	if errors.Is(err, hotel.ErrNotFound) {
		return
	}
	if err != nil {
		http.Error(w, "Retry later", http.StatusServiceUnavailable)
		return
	}
	if p.Status != "pending" && p.Status != "abandoned" {
		return // told again
	}
	if !ev.Data.matches(p) || p.Subaccount != "" && ev.Data.account() != p.Subaccount {
		// Something doesn't fit, or the notice doesn't say which account got
		// the money. Written down before Paystack is thanked, then asked.
		if err := s.askNow(r.Context(), p.ID); err != nil {
			http.Error(w, "Retry later", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			s.askAboutCheckout(ctx, p)
		}()
		return
	}
	// Acknowledge only after durable recording. The delivery loop can
	// recover a paid booking even if this process stops before delivery.
	ok, err := s.control.MarkPaid(r.Context(), p.Reference, "")
	if err != nil {
		http.Error(w, "Retry later", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
	if ok {
		p.Status = "paid"
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), s.cfg.RPCTimeout+5*time.Second)
			defer cancel()
			s.deliver(ctx, p)
		}()
	}
}
