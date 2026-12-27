package cloud

import (
	"embed"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"hms/internal/hotel"
	"hms/internal/staffapi"
	"hms/internal/websec"
)

// The platform admin console (/admin/): the operator's view of every hotel.
// Admin accounts are separate from hotel owners and are created on the
// server with `hms cloud -create-admin EMAIL`. Every action is written to
// admin_audit.

//go:embed admin_web
var adminWeb embed.FS

// What every list shows while it loads, and when the server didn't answer.
const adminWaiting = `<div class="note bad" x-show="err" role="alert"><span x-text="err+(d?' This is what we had at '+fmtHour(at)+'.':'')"></span><button type="button" @click="reload()">Try again</button></div><div x-show="loading&&!d" role="status" aria-label="Loading"><span class="skel"></span><span class="skel"></span><span class="skel"></span></div>`

// adminFiles is the console: one page, its scripts and its styles. Each is
// asked for by its fingerprint and kept by the browser until it changes.
var adminFiles = sync.OnceValue(func() http.Handler {
	read := func(name string) []byte {
		b, err := adminWeb.ReadFile("admin_web/" + name)
		if err != nil {
			panic(err)
		}
		return b
	}
	page := strings.Replace(string(read("index.html")), "<!-- guide -->", string(read("guide.html"))+string(read("tools.html"))+string(read("site.html")), 1)
	page = strings.ReplaceAll(page, "<!-- waiting -->", adminWaiting)
	return staffapi.Bundle(map[string][]byte{"index.html": []byte(page), "admin.js": read("admin.js"), "guide.js": read("guide.js"), "tools.js": read("tools.js"), "locate.js": read("locate.js"), "site.js": read("site.js"), "pindesk.js": read("pindesk.js"), "console.css": read("console.css")})
})

func (s *Server) adminRoutes(m *http.ServeMux) {
	files := http.StripPrefix("/admin", adminFiles())
	m.HandleFunc("GET /admin/{$}", func(w http.ResponseWriter, r *http.Request) {
		websec.Set(w, websec.App)
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		files.ServeHTTP(w, r)
	})
	for _, name := range []string{"admin.js", "guide.js", "tools.js", "locate.js", "site.js", "pindesk.js", "console.css"} {
		m.Handle("GET /admin/"+name, files)
	}
	m.HandleFunc("GET /admin", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/admin/", http.StatusFound) })
	m.HandleFunc("POST /admin/api/login", s.adminLogin)
	m.HandleFunc("GET /admin/api/me", s.adminMay("", s.adminMe))
	for _, x := range []struct {
		area, route string
		h           func(http.ResponseWriter, *http.Request, Admin)
	}{
		{"hotels", "GET /admin/api/summary", s.adminSummary},
		{"hotels", "GET /admin/api/hotels", s.adminHotels},
		{"hotels", "GET /admin/api/hotels/{id}", s.adminHotel},
		{"hotels", "GET /admin/api/areas", s.adminAreas},
		{"hotels", "GET /admin/api/places", s.adminPlaces},
		{"", "GET /admin/api/export/{what}", s.adminExport}, // checks the area of each file itself
		{"all", "GET /admin/api/totals", s.adminTotals},
		{"all", "GET /admin/api/operations", s.adminOperations},
		{"support", "GET /admin/api/hotels/{id}/audit", s.adminHotelAudit},
		{"all", "POST /admin/api/hotels/{id}/suspend", s.sure(s.adminSuspend)},
		{"support", "POST /admin/api/hotels/{id}/reset-owner", s.sure(s.adminResetOwner)},
		{"support", "POST /admin/api/hotels/{id}/pairing-code", s.sure(s.adminPairingCode)},
		{"all", "GET /admin/api/audit", s.adminAudit},
		{"support", "GET /admin/api/tasks", s.adminTasks},
		{"support", "POST /admin/api/tasks", s.adminTasks},
		{"", "GET /admin/api/list/{what}", s.adminPlainList}, // checks the area of each list itself
		{"support", "POST /admin/api/enquiries/{id}", s.answerEnquiry},
		{"support", "POST /admin/api/jobs/remove", s.adminRemoveJobPost}, // T137: like removing a review
		{"support", "GET /admin/api/jobs/queue", s.adminJobQueue},        // T152
		{"support", "POST /admin/api/jobs/fine", s.adminClearJob},
		{"support", "GET /admin/api/jobs/insights", s.adminJobInsights},
		{"all", "GET /admin/api/jobs/settings", s.adminJobSettings},
		{"all", "POST /admin/api/jobs/settings", s.sure(s.adminJobSettings)},
		{"money", "POST /admin/api/jobs/boosts/{id}/refunded", s.adminBoostSettled},
		{"money", "GET /admin/api/payments", s.adminPayments},
		{"money", "GET /admin/api/ledger", s.adminLedger},
		{"all", "GET /admin/api/delivery", s.adminDelivery},
		{"all", "POST /admin/api/delivery", s.sure(s.adminDelivery)},
		{"all", "POST /admin/api/delivery/test", s.adminDeliveryTest},
		{"all", "GET /admin/api/delivery/dns", s.adminMailDNS}, // T118
		{"all", "GET /admin/api/signup-checks", s.adminSignupChecks},
		{"all", "POST /admin/api/signup-checks", s.sure(s.adminSignupChecks)},
	} {
		m.HandleFunc(x.route, s.adminMay(x.area, x.h))
	}
	s.accessRoutes(m)
	s.adminBillingRoutes(m)
	s.siteRoutes(m)
	s.toolRoutes(m)
	s.locateRoutes(m) // T111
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
	token, err := s.openSession(r.Context(), r, a)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": token})
}

func (s *Server) adminMe(w http.ResponseWriter, r *http.Request, a Admin) {
	writeJSON(w, http.StatusOK, map[string]any{"id": a.ID, "email": a.Email, "role": a.Role, "mfa": a.MFA, "can": a.areas()})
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
