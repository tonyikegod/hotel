package cloud

import (
	_ "embed"
	"hms/internal/websec"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"hms/internal/auth"
	"hms/internal/hotel"
)

// The platform admin console (/admin/): the operator's view of every hotel.
// Admin accounts are separate from hotel owners and are created on the
// server with `hms cloud -create-admin EMAIL`. Every action is written to
// admin_audit.

const adminPageSize = 50

//go:embed admin_web/index.html
var adminSource string

//go:embed admin_web/pager.html
var adminPager string

//go:embed admin_web/guide.html
var adminGuide string

//go:embed admin_web/guide.js
var adminGuideScript []byte

//go:embed admin_web/site.html
var adminSiteHTML string

//go:embed admin_web/site.js
var adminSiteScript []byte

var adminHTML = []byte(strings.ReplaceAll(strings.Replace(adminSource, "<!-- guide -->", adminGuide+adminSiteHTML, 1), "<!-- pager -->", adminPager))

func (s *Server) adminRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /admin/{$}", s.adminPage)
	m.HandleFunc("GET /admin/admin.js", s.adminJS)
	for name, script := range map[string][]byte{"guide.js": adminGuideScript, "site.js": adminSiteScript} {
		m.HandleFunc("GET /admin/"+name, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			w.Write(script)
		})
	}
	m.HandleFunc("GET /admin", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/admin/", http.StatusFound) })
	m.HandleFunc("POST /admin/api/login", s.adminLogin)
	m.HandleFunc("GET /admin/api/me", s.reviewerAuth(s.adminMe))
	m.HandleFunc("GET /admin/api/totals", s.adminAuth(s.adminTotals))
	m.HandleFunc("GET /admin/api/hotels", s.adminAuth(s.adminHotels))
	m.HandleFunc("GET /admin/api/hotels/{id}/audit", s.adminAuth(s.adminHotelAudit))
	m.HandleFunc("POST /admin/api/hotels/{id}/suspend", s.adminAuth(s.adminSuspend))
	m.HandleFunc("POST /admin/api/hotels/{id}/reset-owner", s.adminAuth(s.adminResetOwner))
	m.HandleFunc("POST /admin/api/hotels/{id}/pairing-code", s.adminAuth(s.adminPairingCode))
	m.HandleFunc("GET /admin/api/audit", s.adminAuth(s.adminAudit))
	m.HandleFunc("GET /admin/api/operations", s.adminAuth(s.adminOperations))
	m.HandleFunc("GET /admin/api/tasks", s.adminAuth(s.adminTasks))
	m.HandleFunc("POST /admin/api/tasks", s.adminAuth(s.adminTasks))
	m.HandleFunc("GET /admin/api/delivery", s.adminAuth(s.adminDelivery))
	m.HandleFunc("POST /admin/api/delivery", s.adminAuth(s.adminDelivery))
	m.HandleFunc("POST /admin/api/delivery/test", s.adminAuth(s.adminDeliveryTest))
	m.HandleFunc("GET /admin/console.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(consoleCSS)
	})
	s.adminBillingRoutes(m)
	s.siteRoutes(m)
}

//go:embed admin_web/console.css
var consoleCSS []byte

//go:embed admin_web/admin.js
var adminScript []byte

func (s *Server) adminPage(w http.ResponseWriter, r *http.Request) {
	websec.Set(w, websec.App)
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(adminHTML)
}

func (s *Server) adminJS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(adminScript)
}

// adminAuth checks the admin token and that the admin still exists, on
// every request (rule 11).
func (s *Server) adminAuth(next func(http.ResponseWriter, *http.Request, Admin)) http.HandlerFunc {
	return s.adminAs(false, next)
}

// reviewerAuth also lets in admins who only check hotel guide records (T77).
func (s *Server) reviewerAuth(next func(http.ResponseWriter, *http.Request, Admin)) http.HandlerFunc {
	return s.adminAs(true, next)
}

func (s *Server) adminAs(anyRole bool, next func(http.ResponseWriter, *http.Request, Admin)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := s.signer.Verify(auth.BearerToken(r.Header.Get("Authorization")))
		if err != nil || c.Kind != "admin" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "please log in"})
			return
		}
		a, err := s.control.AdminByID(r.Context(), c.UserID)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "please log in"})
			return
		}
		if a.Role != "super" && !anyRole {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "your account can't do this"})
			return
		}
		next(w, r, a)
	}
}

func (s *Server) adminLogin(w http.ResponseWriter, r *http.Request) {
	if !s.limiter.allow("admin-login|" + s.clientIP(r)) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many attempts"})
		return
	}
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := readJSON(w, r, &req, 4<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	account := accountKey("admin", req.Email)
	if s.loginBlocked(w, r, account) {
		return
	}
	a, err := s.control.CheckAdmin(r.Context(), req.Email, req.Password)
	if err != nil {
		s.loginFailed(r, account)
		s.log.Warn("admin login failed", "email", req.Email, "ip", s.clientIP(r))
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
		return
	}
	if a.MFA {
		if req.Code == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "type the code from your authenticator app", "need_code": true})
			return
		}
		if err := s.useTOTP(r.Context(), a, req.Code); err != nil {
			s.loginFailed(r, account)
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": err.Error(), "need_code": true})
			return
		}
	}
	s.accountFails.Clear(account)
	s.control.RecordAdmin(r.Context(), a, "login", 0, s.clientIP(r))
	token := s.signer.Sign(auth.Claims{Kind: "admin", UserID: a.ID}, 8*time.Hour)
	writeJSON(w, http.StatusOK, map[string]any{"token": token})
}

func (s *Server) adminMe(w http.ResponseWriter, r *http.Request, a Admin) {
	writeJSON(w, http.StatusOK, a)
}

// adminHotel is one row of the hotel list.
type adminHotel struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	Slug            string `json:"slug"`
	City            string `json:"city"`
	Phone           string `json:"phone"`
	Mode            string `json:"mode"`
	OwnerEmail      string `json:"owner_email"`
	HotelURL        string `json:"hotel_url"`
	Online          bool   `json:"online"`
	LastSeen        string `json:"last_seen,omitempty"`
	OfflineLong     bool   `json:"offline_long"` // hotel PC silent for 24 hours or more, or never connected
	Rooms           int    `json:"rooms"`
	BookingsMonth   int    `json:"bookings_month"`
	Photos          int    `json:"photos"`      // booking-page photos (T26)
	PhotoBytes      int64  `json:"photo_bytes"` // disk they use on the VPS
	StatsError      string `json:"stats_error,omitempty"`
	Paystack        string `json:"paystack"` // ready, no_subaccount, off
	BookingOpen     bool   `json:"booking_open"`
	ClosedReason    string `json:"closed_reason,omitempty"`
	Suspended       bool   `json:"suspended"`
	SuspendedReason string `json:"suspended_reason,omitempty"`
	SuspendedAt     string `json:"suspended_at,omitempty"`
	BillingState    string `json:"billing_state"` // free, trial, active, past_due, suspended (T04, T70)
	BillingDue      string `json:"billing_due,omitempty"`
	CreatedAt       string `json:"created_at"`
}

func (s *Server) adminRow(t Tenant, owner string, st hotelStats, now time.Time) adminHotel {
	row := adminHotel{
		ID: t.ID, Name: t.Name, Slug: t.Slug, City: t.City, Phone: t.Phone, Mode: t.Mode, OwnerEmail: owner,
		HotelURL: s.HotelURL(t.Slug), Rooms: st.Rooms, BookingsMonth: st.BookingsMonth, StatsError: st.Err,
		Suspended: t.Suspended, SuspendedReason: t.SuspendedReason, SuspendedAt: t.SuspendedAt, CreatedAt: t.CreatedAt,
	}
	switch {
	case !t.PayOnline:
		row.Paystack = "off"
	case t.PaystackSubaccount == "":
		row.Paystack = "no_subaccount"
	default:
		row.Paystack = "ready"
	}
	if t.Mode == "cloud" {
		row.Online = true
	} else {
		row.Online = s.hub.Online(t.ID)
		ls := s.lastSeen(t)
		if !ls.IsZero() {
			row.LastSeen = ls.UTC().Format(time.RFC3339)
		}
		row.OfflineLong = !row.Online && (ls.IsZero() || now.Sub(ls) >= 24*time.Hour)
	}
	row.BookingOpen, row.ClosedReason = s.bookingOpen(t)
	row.BillingState = t.BillingState
	return row
}

// allRows builds every hotel's row. Stats come from the cache (see
// hotelStatsFor); everything else is live.
func (s *Server) allRows(r *http.Request) ([]adminHotel, time.Time, error) {
	ctx := r.Context()
	tenants, err := s.control.ListTenants(ctx)
	if err != nil {
		return nil, time.Time{}, err
	}
	owners, err := s.control.OwnerEmails(ctx)
	if err != nil {
		return nil, time.Time{}, err
	}
	ids := make([]int64, len(tenants))
	for i, t := range tenants {
		ids[i] = t.ID
	}
	stats, at := s.hotelStatsFor(ctx, ids, r.URL.Query().Get("fresh") == "1")
	media, err := s.control.MediaUsage(ctx)
	if err != nil {
		return nil, time.Time{}, err
	}
	subs, err := s.control.Subscriptions(ctx)
	if err != nil {
		return nil, time.Time{}, err
	}
	now := time.Now()
	rows := make([]adminHotel, len(tenants))
	for i, t := range tenants {
		rows[i] = s.adminRow(t, owners[t.ID], stats[t.ID], now)
		rows[i].Photos, rows[i].PhotoBytes = media[t.ID].Photos, media[t.ID].Bytes
		rows[i].BillingDue = subs[t.ID].DueDate
	}
	return rows, at, nil
}

// adminHotels lists hotels, 50 a page. q searches name, slug, city and
// owner email; filter is all, offline (24 h+), suspended or edge/cloud.
func (s *Server) adminHotels(w http.ResponseWriter, r *http.Request, a Admin) {
	rows, at, err := s.allRows(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	filter := r.URL.Query().Get("filter")
	var out []adminHotel
	for _, h := range rows {
		if q != "" && !strings.Contains(strings.ToLower(h.Name+" "+h.Slug+" "+h.City+" "+h.OwnerEmail), q) {
			continue
		}
		switch filter {
		case "offline":
			if !h.OfflineLong {
				continue
			}
		case "unpaid":
			if h.BillingState != "past_due" && h.BillingState != "suspended" {
				continue
			}
		case "suspended":
			if !h.Suspended {
				continue
			}
		case "edge", "cloud":
			if h.Mode != filter {
				continue
			}
		}
		out = append(out, h)
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	pages := (len(out) + adminPageSize - 1) / adminPageSize
	if page < 1 {
		page = 1
	}
	if pages > 0 && page > pages {
		page = pages
	}
	start := min((page-1)*adminPageSize, len(out))
	end := min(start+adminPageSize, len(out))
	list := out[start:end]
	if list == nil {
		list = []adminHotel{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"hotels": list, "total": len(out), "page": page, "pages": max(pages, 1),
		"stats_at": at.UTC().Format(time.RFC3339),
	})
}

func (s *Server) adminTotals(w http.ResponseWriter, r *http.Request, a Admin) {
	rows, at, err := s.allRows(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	from, to, month := lagosMonth(time.Now())
	tot := map[string]any{"month": month, "stats_at": at.UTC().Format(time.RFC3339)}
	var hotels, edge, cloudOnly, offlineLong, suspended, bookings, rooms, unpaid, trial int
	for _, h := range rows {
		hotels++
		if h.Mode == "edge" {
			edge++
		} else {
			cloudOnly++
		}
		if h.OfflineLong {
			offlineLong++
		}
		if h.BillingState == "past_due" || h.BillingState == "suspended" {
			unpaid++
		}
		if h.BillingState == "trial" {
			trial++
		}
		if h.Suspended {
			suspended++
		}
		bookings += h.BookingsMonth
		rooms += h.Rooms
	}
	n, kobo, refunds, err := s.control.PaymentTotals(r.Context(), from, to)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	tot["hotels"], tot["edge"], tot["cloud"], tot["rooms"] = hotels, edge, cloudOnly, rooms
	tot["offline_24h"], tot["suspended"], tot["bookings_month"] = offlineLong, suspended, bookings
	tot["payments_month"], tot["payments_month_kobo"], tot["refunds_needed"] = n, kobo, refunds
	tot["unpaid"], tot["trial"] = unpaid, trial
	subKobo, subRefunds, err := s.control.SubscriptionTotals(r.Context(), from, to)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	tot["subscriptions_month_kobo"], tot["subscription_refunds"] = subKobo, subRefunds
	tot["paystack"] = s.cfg.Paystack.enabled()
	writeJSON(w, http.StatusOK, tot)
}

func (s *Server) adminTenant(w http.ResponseWriter, r *http.Request) (Tenant, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.writeErr(w, hotel.ErrNotFound)
		return Tenant{}, false
	}
	t, err := s.control.TenantByID(r.Context(), id)
	if err != nil {
		s.writeErr(w, err)
		return Tenant{}, false
	}
	return t, true
}

// adminSuspend stops or restarts a hotel's new online bookings. The hotel
// PC, sync, the owner dashboard and the staff app are not affected, and
// guests already paying are still confirmed (owner's decision on T03).
func (s *Server) adminSuspend(w http.ResponseWriter, r *http.Request, a Admin) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	var req struct {
		Suspended bool   `json:"suspended"`
		Reason    string `json:"reason"`
	}
	if err := readJSON(w, r, &req, 4<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	req.Reason = strings.TrimSpace(req.Reason)
	if req.Suspended && req.Reason == "" {
		s.writeErr(w, bad("write why the hotel is suspended, so you remember later"))
		return
	}
	if len(req.Reason) > 300 {
		s.writeErr(w, bad("keep the reason under 300 characters"))
		return
	}
	if err := s.control.SetSuspended(r.Context(), t.ID, req.Suspended, req.Reason); err != nil {
		s.writeErr(w, err)
		return
	}
	action, details := "unsuspend", ""
	if req.Suspended {
		action, details = "suspend", req.Reason
	}
	if err := s.control.RecordAdmin(r.Context(), a, action, t.ID, details); err != nil {
		s.writeErr(w, err)
		return
	}
	s.log.Info("admin "+action, "admin", a.Email, "hotel", t.Slug)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// adminResetOwner gives the owner a new random password, shown once to the
// admin to pass on by phone. The password itself is never logged.
func (s *Server) adminResetOwner(w http.ResponseWriter, r *http.Request, a Admin) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	email, pw, err := s.control.ResetOwnerPassword(r.Context(), t.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if err := s.control.RecordAdmin(r.Context(), a, "reset_owner_password", t.ID, email); err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"email": email, "password": pw})
}

// adminPairingCode issues a new pairing code for a hotel's server (a new or
// replacement PC). The old PC keeps working until the new code is used.
func (s *Server) adminPairingCode(w http.ResponseWriter, r *http.Request, a Admin) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
	if t.Mode != "edge" {
		s.writeErr(w, bad("cloud-only hotels do not use a hotel server"))
		return
	}
	code, err := s.control.NewPairingCode(r.Context(), t.ID, 24*time.Hour)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if err := s.control.RecordAdmin(r.Context(), a, "pairing_code", t.ID, "valid 24 hours"); err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"code": code, "expires_in_hours": 24})
}

// adminHotelAudit shows the hotel's own activity log (from the VPS copy)
// and the admin actions taken on it. Viewing it is itself recorded, because
// it is a look into a hotel's private records.
func (s *Server) adminHotelAudit(w http.ResponseWriter, r *http.Request, a Admin) {
	t, ok := s.adminTenant(w, r)
	if !ok {
		return
	}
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
	if list == nil {
		list = []hotel.AuditEntry{}
	}
	adminList, err := s.control.ListAdminAudit(r.Context(), t.ID, 100)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	s.control.RecordAdmin(r.Context(), a, "view_audit", t.ID, "")
	writeJSON(w, http.StatusOK, map[string]any{"hotel": list, "admin": adminList})
}

func (s *Server) adminAudit(w http.ResponseWriter, r *http.Request, a Admin) {
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	list, err := s.control.adminAuditBefore(r.Context(), 0, 300, before)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}
