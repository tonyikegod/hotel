package cloud

import (
	"embed"
	"hms/internal/fastweb"
	"hms/internal/staffapi"
	"hms/internal/websec"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"

	"hms/internal/auth"
	"hms/internal/hotel"
)

func (s *Server) ownerAuth(next func(http.ResponseWriter, *http.Request, Tenant)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := s.signer.Verify(auth.BearerToken(r.Header.Get("Authorization")))
		if err != nil || c.Kind != "owner" || s.control.db.QueryRowContext(r.Context(), `SELECT 1 FROM owners WHERE id=? AND tenant_id=? AND version=?`, c.UserID, c.TenantID, c.Version).Scan(new(int)) != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "please log in"})
			return
		}
		t, err := s.control.TenantByID(r.Context(), c.TenantID)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "please log in"})
			return
		}
		if billingSuspended(t) && !ownerAllowedWhileUnpaid(r.URL.Path) {
			writeJSON(w, http.StatusPaymentRequired, map[string]string{"code": "payment_required",
				"error": "your subscription is unpaid: pay it under Subscription to use the dashboard again"})
			return
		}
		next(w, r, t)
	}
}

func (s *Server) ownerLogin(w http.ResponseWriter, r *http.Request) {
	if !s.limiter.allow("login|" + s.clientIP(r)) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many attempts"})
		return
	}
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := readJSON(w, r, &req, 4<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	if p := mobile(req.Email); p != "" {
		req.Email = p
	}
	account := accountKey("owner", req.Email)
	if s.loginBlocked(w, r, account) {
		return
	}
	ownerID, tenantID, version, err := s.control.CheckOwner(r.Context(), req.Email, req.Password)
	if err != nil {
		s.loginFailed(r, account)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
		return
	}
	s.accountFails.Clear(account)
	token := s.signer.Sign(auth.Claims{Kind: "owner", TenantID: tenantID, UserID: ownerID, Version: version}, 12*time.Hour)
	writeJSON(w, http.StatusOK, map[string]any{"token": token})
}

func (s *Server) ownerStatus(w http.ResponseWriter, r *http.Request, t Tenant) {
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	seq, _ := h.ReplicaSeq(r.Context())
	open, why := s.bookingOpen(t)
	if t.Suspended {
		why = "Online booking has been suspended by the platform. Please contact support."
	} else if billingSuspended(t) {
		why = "Online booking is suspended because the subscription is unpaid. Pay under Subscription to restore it."
	}
	var lastSeen string
	if ls := s.hub.LastSeen(t.ID); !ls.IsZero() {
		lastSeen = ls.UTC().Format(time.RFC3339)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tenant":        t,
		"hotel_url":     s.HotelURL(t.Slug),
		"online":        t.Mode == "cloud" || s.hub.Online(t.ID),
		"last_seen":     lastSeen,
		"booking_open":  open,
		"closed_reason": why,
		"replica_seq":   seq,
		"paystack":      s.cfg.Paystack.enabled(),
		"telegram":      s.cfg.Telegram.enabled(),
		"telegram_bot":  s.cfg.TelegramBot,
		"guest_sms":     s.smsProvider().enabled(),
		"guest_email":   s.emailProvider().enabled(),
	})
}

// dateRange reads from/to (YYYY-MM-DD), defaulting to the current month.
func dateRange(r *http.Request, h *hotel.Hotel) (string, string) {
	from, to := r.URL.Query().Get("from"), r.URL.Query().Get("to")
	if from == "" || to == "" {
		today, _ := time.Parse("2006-01-02", h.Today())
		first := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC)
		from, to = first.Format("2006-01-02"), first.AddDate(0, 1, 0).Format("2006-01-02")
	}
	return from, to
}

func (s *Server) ownerReport(w http.ResponseWriter, r *http.Request, t Tenant) {
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	from, to := dateRange(r, h)
	rep, err := h.Report(r.Context(), from, to)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) ownerBookings(w http.ResponseWriter, r *http.Request, t Tenant) {
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	from, to := dateRange(r, h)
	if ref := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("code"))); ref != "" {
		if len(ref) == 6 {
			ref = "BK-" + ref
		}
		b, err := h.GetBooking(r.Context(), ref)
		if err != nil {
			s.writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, []hotel.Booking{b})
		return
	}
	list, err := h.ListBookings(r.Context(), from, to, r.URL.Query().Get("status"))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if list == nil {
		list = []hotel.Booking{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) ownerPairingCode(w http.ResponseWriter, r *http.Request, t Tenant) {
	if t.Mode != "edge" {
		s.writeErr(w, &hotel.Error{Code: "invalid", Msg: "cloud-only hotels do not use a hotel server"})
		return
	}
	code, err := s.control.NewPairingCode(r.Context(), t.ID, 24*time.Hour)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"code": code, "expires_in_hours": 24})
}

// ownerSettings changes any of: booking_enabled, pay_online, paystack_subaccount.
func (s *Server) ownerSettings(w http.ResponseWriter, r *http.Request, t Tenant) {
	var req struct {
		BookingEnabled     *bool   `json:"booking_enabled"`
		PayOnline          *bool   `json:"pay_online"`
		PaystackSubaccount *string `json:"paystack_subaccount"`
		TelegramChatID     *string `json:"telegram_chat_id"`
		WhatsApp           *bool   `json:"whatsapp"`
		WhatsAppTemplate   string  `json:"whatsapp_template"`
		NotifyGuests       *bool   `json:"notify_guests"`
	}
	if err := readJSON(w, r, &req, 4<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	ctx := r.Context()
	if req.WhatsApp != nil {
		name := strings.TrimSpace(req.WhatsAppTemplate)
		if sms := s.smsProvider(); *req.WhatsApp && (!sms.enabled() || sms.WhatsAppDevice == "" || sms.templateID(name) == "") {
			s.writeErr(w, bad("ask the platform for an approved WhatsApp template name and sender"))
			return
		}
		if !*req.WhatsApp {
			name = ""
		}
		if _, err := s.control.db.ExecContext(ctx, "UPDATE tenants SET whatsapp=?,whatsapp_template=? WHERE id=?", *req.WhatsApp, name, t.ID); err != nil {
			s.writeErr(w, err)
			return
		}
	}
	if req.BookingEnabled != nil {
		if err := s.control.SetBookingEnabled(ctx, t.ID, *req.BookingEnabled); err != nil {
			s.writeErr(w, err)
			return
		}
	}
	if req.PayOnline != nil || req.PaystackSubaccount != nil {
		pay, sub := t.PayOnline, t.PaystackSubaccount
		if req.PayOnline != nil {
			pay = *req.PayOnline
		}
		if req.PaystackSubaccount != nil {
			sub = *req.PaystackSubaccount
		}
		if err := s.control.SetPayments(ctx, t.ID, pay, sub); err != nil {
			s.writeErr(w, err)
			return
		}
	}
	if req.NotifyGuests != nil {
		if err := s.control.SetNotifyGuests(ctx, t.ID, *req.NotifyGuests); err != nil {
			s.writeErr(w, err)
			return
		}
	}
	if req.TelegramChatID != nil {
		if err := s.control.SetTelegram(ctx, t.ID, *req.TelegramChatID); err != nil {
			s.writeErr(w, err)
			return
		}
	}
	cur, err := s.control.TenantByID(ctx, t.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cur)
}

// ownerTelegramTest sends a test message straight away, so the owner knows
// the chat ID is right.
func (s *Server) ownerTelegramTest(w http.ResponseWriter, r *http.Request, t Tenant) {
	if !s.cfg.Telegram.enabled() || t.TelegramChatID == "" {
		s.writeErr(w, &hotel.Error{Code: "invalid", Msg: "save your Telegram chat ID first"})
		return
	}
	if err := s.cfg.Telegram.Send(r.Context(), t.TelegramChatID, t.Name+"\nAlerts are working. You will get online bookings, payments, offline warnings and a morning summary here."); err != nil {
		s.writeErr(w, &hotel.Error{Code: "invalid", Msg: "Telegram did not accept the message. Press Start on the bot first, then check the chat ID. (" + err.Error() + ")"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"sent": true})
}

func (s *Server) ownerPayments(w http.ResponseWriter, r *http.Request, t Tenant) {
	list, err := s.control.ListPayments(r.Context(), t.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// Rooms and rates have one owner. For hotels with their own server that is
// the hotel server; editing them here too would create two versions.
var errEdgeOwned = &hotel.Error{Code: "bad_state", Msg: "this hotel manages rooms on its own hotel server"}

func (s *Server) ownerSaveRoomType(w http.ResponseWriter, r *http.Request, t Tenant) {
	if t.Mode != "cloud" {
		s.writeErr(w, errEdgeOwned)
		return
	}
	var rt hotel.RoomType
	if err := readJSON(w, r, &rt, 16<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	rt, err = h.SaveRoomType(r.Context(), rt)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rt)
}

func (s *Server) ownerSaveRoom(w http.ResponseWriter, r *http.Request, t Tenant) {
	if t.Mode != "cloud" {
		s.writeErr(w, errEdgeOwned)
		return
	}
	var room hotel.Room
	if err := readJSON(w, r, &room, 16<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	room, err = h.SaveRoom(r.Context(), room)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, room)
}

//go:embed owner_web/index.html
var ownerHTML []byte

// The dashboard's scripts: owner.js, plus one file per tab that has its own
// code (owner_page.js, owner_alerts.js, ...). Each is served at /owner/<name>,
// so a new tab needs only its file and a <script> line in index.html.
//
//go:embed owner_web/*.js
var ownerScripts embed.FS

func (s *Server) ownerPage(w http.ResponseWriter, r *http.Request) {
	websec.Set(w, websec.App)
	ownerPageFile().Serve(w, r, "no-cache")
}

// ownerPageFile is the dashboard page with a fingerprint on each of its
// script and style links (owner.js?v=…, assets/app.css?v=…), worked out
// once at start-up. A browser keeps those files for a year and fetches a
// new copy only when the file itself changes; the page is checked on every
// visit, which costs a 304 when nothing changed (T61).
var ownerPageFile = sync.OnceValue(func() *fastweb.File {
	page := ownerLinks.ReplaceAllStringFunc(string(ownerHTML), func(m string) string {
		sub := ownerLinks.FindStringSubmatch(m)
		v := ""
		if name, ok := strings.CutPrefix(sub[2], "assets/"); ok {
			v = staffapi.AssetVersion(name)
		} else if f := ownerScriptFiles()[sub[2]]; f != nil {
			v = f.Short
		}
		if v == "" {
			return m
		}
		return sub[1] + `="` + sub[2] + "?v=" + v + `"`
	})
	return fastweb.NewFile("index.html", []byte(page))
})

var ownerLinks = regexp.MustCompile(`(src|href)="((?:assets/)?[a-z0-9_.-]+\.(?:js|css))"`)

// ownerScriptFiles holds the dashboard's scripts in memory.
var ownerScriptFiles = sync.OnceValue(func() map[string]*fastweb.File {
	out := map[string]*fastweb.File{}
	names, _ := fs.Glob(ownerScripts, "owner_web/*.js")
	for _, n := range names {
		b, _ := ownerScripts.ReadFile(n)
		out[path.Base(n)] = fastweb.NewFile(path.Base(n), b)
	}
	return out
})

// ownerJS is the dashboard's script, kept out of the page so the page can
// forbid inline script.
func (s *Server) ownerJS(w http.ResponseWriter, r *http.Request) {
	f := ownerScriptFiles()[path.Base(r.URL.Path)]
	if f == nil {
		http.NotFound(w, r)
		return
	}
	cc := "no-cache"
	if fastweb.Versioned(r, f) {
		cc = fastweb.Immutable
	}
	f.Serve(w, r, cc)
}

// ownerScriptRoutes serves every script in owner_web/.
func (s *Server) ownerScriptRoutes(m *http.ServeMux) {
	names, _ := fs.Glob(ownerScripts, "owner_web/*.js")
	for _, n := range names {
		m.HandleFunc("GET /owner/"+path.Base(n), s.ownerJS)
	}
}

// The owner sees the same figures as the front desk, read from the VPS copy.
func (s *Server) ownerToday(w http.ResponseWriter, r *http.Request, t Tenant) {
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	v, err := h.TodayView(r.Context())
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) ownerBoard(w http.ResponseWriter, r *http.Request, t Tenant) {
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	b, err := h.RoomBoard(r.Context())
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, b)
}

// ownerShifts lists the hotel's cash shifts for the month (T16), from the
// copy on the VPS: what each cashier should have had, what they counted,
// and the difference.
func (s *Server) ownerShifts(w http.ResponseWriter, r *http.Request, t Tenant) {
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	from, to := dateRange(r, h)
	list, err := h.ListShifts(r.Context(), from, to, 0)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) ownerAudit(w http.ResponseWriter, r *http.Request, t Tenant) {
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	list, err := h.ListAudit(r.Context(), 300)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) ownerEnergy(w http.ResponseWriter, r *http.Request, t Tenant) {
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	list, err := h.Energy(r.Context(), r.URL.Query().Get("day"))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}
