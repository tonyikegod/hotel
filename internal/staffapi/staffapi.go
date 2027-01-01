// Package staffapi is the staff app (API + web screens) for one hotel. The
// hotel server mounts it at "/", and the VPS mounts it at
// /h/<slug>/staff/ for cloud-only hotels. Same code, same screens.
package staffapi

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"hms/docs/guide"
	"hms/internal/websec"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"hms/internal/auth"
	"hms/internal/hotel"
	"hms/internal/store"
	"hms/internal/tuya"
)

//go:embed web
var webFS embed.FS

// Options wires the API to one hotel.
type Options struct {
	Hotel  *hotel.Hotel
	Signer *auth.Signer
	// TenantID is 0 on a hotel server. On the VPS it is the hotel's ID, and
	// a staff token only works for the hotel that issued it.
	TenantID int64
	// HotelName for the screens.
	HotelName func(ctx context.Context) string
	// VerifyURL is where a printed register's code can be checked on the
	// platform (T132), or "" when it can't be (a hotel computer not paired).
	VerifyURL func(ctx context.Context, code string) string
	// Status adds connection details to /api/v1/status.
	Status       func(ctx context.Context) map[string]any
	Computer     func(context.Context) map[string]any
	Update       func(context.Context) (string, error)
	Restart      func()
	NeedsRestart func() bool
	// OnlineBooking reads and sets the hotel's own online-booking switch.
	OnlineBooking    func(ctx context.Context) bool
	SetOnlineBooking func(ctx context.Context, on bool) error
	// Power switches room breakers. Only the hotel server has it (devices
	// are on the hotel's own network); nil on the VPS.
	Power PowerControl
	// Backups is the hotel PC's "Back up now"; nil on the VPS, which backs
	// up every hotel itself.
	Backups Backups
	// Content is the booking page's photos and house rules (T63), kept on
	// the VPS; nil on a hotel PC that isn't paired.
	Content PropertyContent
	// Help is the hotel's guests' requests for help (T190), kept on the VPS.
	Help GuestHelp
	Log  *slog.Logger
	// LoginFails counts wrong passwords per address. The VPS shares one
	// across every hotel (and its owner and admin logins); a hotel PC gets
	// its own. Usernames are locked in the hotel's database (T06).
	LoginFails *auth.Throttle
	// ClientIP finds the caller's address; the VPS reads it from its proxy.
	ClientIP func(*http.Request) string
}

// Staff login limit per address when the caller doesn't share a counter:
// enough for a hotel whose staff share one internet connection to mistype.
const (
	LoginFailsPerIP = 30
	LoginWindow     = 15 * time.Minute
	// MaxBody caps every request; JSON bodies are capped tighter in readJSON.
	MaxBody = 4 << 20
)

// PowerControl switches and checks smart breakers.
type PowerControl interface {
	ImportProject(context.Context, tuya.Project) (int, error)
	ForgetProject(context.Context) error
	Discovered(context.Context) ([]hotel.PowerDevice, error)
	Switch(ctx context.Context, id int64, on bool, by hotel.Actor, reason string, length time.Duration) error
	// Automatic gives a device back to booking control before its time.
	Automatic(ctx context.Context, id int64, by hotel.Actor) error
	Check(ctx context.Context, id int64) (string, error)
	// Clean switches an empty room's power on for cleaning, for a while (T31).
	Clean(ctx context.Context, roomID int64, by hotel.Actor) (hotel.PowerAllowance, error)
	MoreCleaning(ctx context.Context, roomID int64, by hotel.Actor) (hotel.PowerAllowance, error)
	CleaningDone(ctx context.Context, roomID int64, by hotel.Actor) error
	// RoomOff and Bulk switch several devices, a few at a time (T32).
	RoomOff(ctx context.Context, roomID int64, by hotel.Actor, reason string, length time.Duration) ([]hotel.PowerResult, error)
	Bulk(ctx context.Context, ids []int64, on bool, by hotel.Actor, reason string, length time.Duration) ([]hotel.PowerResult, error)
}

// API is an http.Handler.
type API struct {
	o    Options
	mux  *http.ServeMux
	seen onceList      // changes already made, by the number the app gave them (once.go)
	big  chan struct{} // room for the reports being worked out now (atOnce)
}

// atOnce is how many reports one hotel works out at the same time (T237). A
// person who sees nothing yet presses again, and each press is another year
// of sales to add up: enough of them would use every connection to the
// hotel's records and leave none for a check-in. The rest wait their turn,
// and one whose screen has gone is dropped before it starts.
const atOnce = 3

// turn waits for room for one more report, or says the asker has gone.
func (a *API) turn(ctx context.Context) bool {
	select {
	case a.big <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func isReport(r *http.Request) bool {
	return r.Method == http.MethodGet && (strings.HasPrefix(r.URL.Path, "/api/v1/reports/") || strings.HasPrefix(r.URL.Path, "/api/v1/accounts/"))
}

type handler func(http.ResponseWriter, *http.Request, hotel.Staff)

// New builds the routes.
func New(o Options) *API {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.LoginFails == nil {
		o.LoginFails = auth.NewThrottle(LoginFailsPerIP, LoginWindow)
	}
	if o.ClientIP == nil {
		o.ClientIP = func(r *http.Request) string {
			if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
				return host
			}
			return r.RemoteAddr
		}
	}
	a := &API{o: o, big: make(chan struct{}, atOnce)}
	m := &routeMux{ServeMux: http.NewServeMux()}

	files := Assets()
	handbook := http.StripPrefix("/help", http.FileServer(http.FS(guide.Files)))
	m.Handle("GET /", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/help/") {
			handbook.ServeHTTP(w, r)
			return
		}
		files.ServeHTTP(w, r)
	}))

	// Each route needs one permission (hotel.Permissions); PermAny is any
	// signed-in person. The defaults match the role groups used before T15.

	m.HandleFunc("POST /api/v1/auth/login", a.login)
	m.HandleFunc("GET /api/v1/welcome", a.welcome)          // T65: the sign-in screen's hotel name and logo
	m.HandleFunc("GET /api/v1/welcome/logo", a.welcomeLogo) // no sign-in: both are on the public booking page
	m.HandleFunc("POST /api/v1/auth/password", a.pending(hotel.PermAny, a.changePassword))
	m.HandleFunc("POST /api/v1/auth/sign-out-everywhere", a.with(hotel.PermAny, a.signOutEverywhere))
	m.HandleFunc("GET /api/v1/me", a.pending(hotel.PermAny, a.me))
	m.HandleFunc("GET /api/v1/status", a.pending(hotel.PermAny, a.status))
	m.HandleFunc("GET /api/v1/computer", a.with(hotel.PermComputer, a.computer))
	m.HandleFunc("POST /api/v1/computer/update", a.with(hotel.PermUpdate, a.updateNow))
	m.HandleFunc("GET /api/v1/today", a.with(hotel.PermDeskToday, a.today))
	m.HandleFunc("GET /api/v1/board", a.with(hotel.PermRoomsView, a.board))
	m.HandleFunc("POST /api/v1/rooms/{id}/housekeeping", a.with(hotel.PermHKWork, a.housekeeping))
	a.billRoutes(m)
	m.HandleFunc("GET /api/v1/export.zip", a.with(hotel.PermExport, a.exportData))
	a.roomLogRoutes(m)
	a.housekeepingRoutes(m) // T18: tasks, inspection and supplies
	a.maintenanceRoutes(m)  // T19: maintenance requests
	a.roleRoutes(m)         // T15: roles, permissions and supervisor approval
	a.shiftRoutes(m)        // T16: cash shifts and the cashier close-out
	a.notificationRoutes(m) // T27: the bell

	m.HandleFunc("GET /api/v1/room-types", a.with(hotel.PermRoomsView, a.listRoomTypes))
	m.HandleFunc("POST /api/v1/room-types", a.with(hotel.PermRatesManage, a.saveRoomType))
	m.HandleFunc("GET /api/v1/rooms", a.with(hotel.PermRoomsView, a.listRooms))
	m.HandleFunc("POST /api/v1/rooms", a.with(hotel.PermRatesManage, a.saveRoom))

	m.HandleFunc("GET /api/v1/availability", a.with(hotel.PermBookingView, a.availability))
	m.HandleFunc("GET /api/v1/free-rooms", a.with(hotel.PermBookingView, a.freeRooms))
	m.HandleFunc("GET /api/v1/quote", a.with(hotel.PermBookingView, a.quote))
	m.HandleFunc("GET /api/v1/seasons", a.with(hotel.PermBookingView, a.listSeasons))
	m.HandleFunc("POST /api/v1/seasons", a.with(hotel.PermRatesManage, a.saveSeason))
	m.HandleFunc("GET /api/v1/taxes", a.with(hotel.PermAny, a.listTaxes))
	m.HandleFunc("POST /api/v1/taxes", a.with(hotel.PermRatesManage, a.saveTax))
	m.HandleFunc("GET /api/v1/bookings", a.with(hotel.PermBookingView, a.listBookings))
	m.HandleFunc("GET /api/v1/bookings/search", a.with(hotel.PermBookingView, a.searchBookings))
	m.HandleFunc("GET /api/v1/calendar", a.with(hotel.PermBookingView, a.calendar))
	m.HandleFunc("GET /api/v1/guests", a.with(hotel.PermGuestManage, a.searchGuests))
	m.HandleFunc("GET /api/v1/guests/{id}", a.with(hotel.PermGuestManage, a.guestProfile))
	m.HandleFunc("POST /api/v1/guests/{id}", a.with(hotel.PermGuestManage, a.updateGuest))
	m.HandleFunc("POST /api/v1/guests/{id}/merge", a.with(hotel.PermGuestMerge, a.mergeGuests))
	m.HandleFunc("POST /api/v1/bookings", a.with(hotel.PermBookingManage, a.createBooking))
	m.HandleFunc("GET /api/v1/bookings/{ref}", a.with(hotel.PermBookingView, a.folio))
	m.HandleFunc("POST /api/v1/bookings/{ref}/receipts/{id}/pdf", a.with(hotel.PermFolioPost, a.paymentReceiptPDF))
	m.HandleFunc("POST /api/v1/bookings/{ref}/folio", a.with(hotel.PermFolioPost, a.addLine))
	m.HandleFunc("POST /api/v1/bookings/{ref}/transfer-received", a.with(hotel.PermFolioPost, a.transferReceived)) // T73
	m.HandleFunc("POST /api/v1/bookings/{ref}/folio/{id}/void", a.with(hotel.PermFolioVoid, a.voidLine))
	m.HandleFunc("POST /api/v1/bookings/{ref}/change", a.with(hotel.PermBookingManage, a.changeStay))
	m.HandleFunc("POST /api/v1/bookings/{ref}/invoices", a.with(hotel.PermInvoiceManage, a.createInvoice))
	m.HandleFunc("GET /api/v1/invoices", a.with(hotel.PermInvoiceManage, a.listInvoices))
	m.HandleFunc("GET /api/v1/invoices/{number}", a.with(hotel.PermInvoiceManage, a.getInvoice))
	m.HandleFunc("POST /api/v1/invoices/{number}/status", a.with(hotel.PermInvoiceManage, a.invoiceStatus))
	m.HandleFunc("POST /api/v1/bookings/{ref}/late-checkout", a.with(hotel.PermBookingManage, a.lateCheckout))
	m.HandleFunc("GET /api/v1/bookings/{ref}/registration", a.with(hotel.PermBookingView, a.getRegistration))
	m.HandleFunc("POST /api/v1/bookings/{ref}/registration", a.with(hotel.PermBookingManage, a.saveRegistration))
	m.HandleFunc("GET /api/v1/register", a.with(hotel.PermGuestRegister, a.register))
	m.HandleFunc("GET /api/v1/register.pdf", a.with(hotel.PermGuestRegister, a.registerPDF)) // T131
	a.groupRoutes(m)                                                                         // groups.go: group and multi-room bookings
	m.HandleFunc("POST /api/v1/bookings/{ref}/{action}", a.with(hotel.PermBookingManage, a.bookingAction))

	m.HandleFunc("GET /api/v1/outlets", a.with(hotel.PermAny, a.listOutlets))
	m.HandleFunc("POST /api/v1/outlets", a.with(hotel.PermMenuManage, a.saveOutlet))
	m.HandleFunc("GET /api/v1/menu", a.with(hotel.PermAny, a.listMenu))
	m.HandleFunc("POST /api/v1/menu", a.with(hotel.PermMenuManage, a.saveMenuItem))
	m.HandleFunc("GET /api/v1/in-house", a.with(hotel.PermPOSSell, a.inHouse))
	m.HandleFunc("GET /api/v1/orders/open", a.with(hotel.PermPOSSell, a.openOrders))
	m.HandleFunc("GET /api/v1/orders/closed", a.with(hotel.PermPOSSell, a.closedOrders))
	m.HandleFunc("POST /api/v1/orders", a.with(hotel.PermPOSSell, a.openOrder))
	m.HandleFunc("GET /api/v1/orders/{ref}", a.with(hotel.PermPOSSell, a.getOrder))
	m.HandleFunc("POST /api/v1/orders/{ref}/receipt.pdf", a.with(hotel.PermPOSSell, a.orderReceiptPDF))
	m.HandleFunc("POST /api/v1/orders/{ref}/items", a.with(hotel.PermPOSSell, a.addItem))
	m.HandleFunc("POST /api/v1/orders/{ref}/lines/{id}/void", a.with(hotel.PermPOSSell, a.voidOrderLine))
	m.HandleFunc("POST /api/v1/orders/{ref}/pay", a.with(hotel.PermPOSSell, a.payOrder))
	m.HandleFunc("POST /api/v1/orders/{ref}/charge", a.with(hotel.PermPOSSell, a.chargeOrder))
	m.HandleFunc("POST /api/v1/orders/{ref}/void", a.with(hotel.PermPOSVoid, a.voidOrder))
	m.HandleFunc("GET /api/v1/kitchen/service", a.with(hotel.PermDispatch, a.service))
	m.HandleFunc("GET /api/v1/kitchen/served", a.with(hotel.PermKitchen, a.recentServed))
	m.HandleFunc("POST /api/v1/kitchen/run/{id}", a.with(hotel.PermDispatch, a.dispatch))
	m.HandleFunc("GET /api/v1/kitchen/report", a.with(hotel.PermKitchenReport, a.kitchenReport))
	m.HandleFunc("GET /api/v1/kitchen/printer/{id}", a.with(hotel.PermMenuManage, a.printer))
	m.HandleFunc("POST /api/v1/kitchen/printer/{id}", a.with(hotel.PermMenuManage, a.printer))
	m.HandleFunc("GET /api/v1/kitchen", a.with(hotel.PermKitchen, a.kitchen))
	m.HandleFunc("POST /api/v1/kitchen/lines/{id}", a.with(hotel.PermKitchen, a.kitchenStatus))
	a.posExtraRoutes(m) // pos_extras.go: T22 tables, holds, splits, discounts, categories
	m.HandleFunc("GET /api/v1/departments", a.with(hotel.PermStockRequest, a.departments))
	m.HandleFunc("POST /api/v1/departments", a.with(hotel.PermStockRequest, a.departments))
	m.HandleFunc("GET /api/v1/stock", a.with(hotel.PermStockManage, a.listStock))
	m.HandleFunc("POST /api/v1/stock", a.with(hotel.PermStockManage, a.saveStock))
	m.HandleFunc("POST /api/v1/stock/{id}/move", a.with(hotel.PermStockManage, a.moveStock))
	m.HandleFunc("GET /api/v1/stock/{id}/moves", a.with(hotel.PermStockManage, a.stockMoves))

	a.contentRoutes(m) // content.go (T63)
	a.helpRoutes(m)    // guesthelp.go (T190)
	m.HandleFunc("GET /api/v1/power", a.with(hotel.PermPowerView, a.listPower))
	m.HandleFunc("GET /api/v1/power/discovered", a.with(hotel.PermPowerManage, a.discoveredPower))
	m.HandleFunc("GET /api/v1/power/energy", a.with(hotel.PermPowerManage, a.powerEnergy))
	m.HandleFunc("POST /api/v1/power/project", a.with(hotel.PermPowerManage, a.tuyaSetup))
	m.HandleFunc("DELETE /api/v1/power/project", a.with(hotel.PermPowerManage, a.tuyaSetup))
	m.HandleFunc("POST /api/v1/power", a.with(hotel.PermPowerManage, a.savePower))
	m.HandleFunc("POST /api/v1/power/import", a.with(hotel.PermPowerManage, a.importPower))
	m.HandleFunc("POST /api/v1/power/{id}/switch", a.with(hotel.PermPowerOverride, a.switchPower))
	m.HandleFunc("POST /api/v1/power/{id}/automatic", a.with(hotel.PermPowerOverride, a.automaticPower))
	m.HandleFunc("POST /api/v1/power/{id}/check", a.with(hotel.PermPowerSwitch, a.checkPower))
	a.powerIncidentRoutes(m) // T31
	a.powerBulkRoutes(m)     // T32

	m.HandleFunc("GET /api/v1/backup", a.with(hotel.PermBackup, a.backupStatus))
	m.HandleFunc("POST /api/v1/backup", a.with(hotel.PermBackup, a.backupNow))

	m.HandleFunc("GET /api/v1/reports/summary", a.with(hotel.PermReportView, a.report))
	m.HandleFunc("GET /api/v1/reports/payments", a.with(hotel.PermReportView, a.paymentsReport))
	m.HandleFunc("GET /api/v1/reports/sales", a.with(hotel.PermReportView, a.salesReport))
	m.HandleFunc("GET /api/v1/reports/stock", a.with(hotel.PermReportView, a.stockReport))
	m.HandleFunc("GET /api/v1/reports/taxes", a.with(hotel.PermReportView, a.taxReport))
	m.HandleFunc("GET /api/v1/reports/sources", a.with(hotel.PermReportView, a.sourcesReport))
	m.HandleFunc("GET /api/v1/reports/csv/{name}", a.with(hotel.PermReportView, a.reportCSV))
	a.expenseRoutes(m)    // expenses.go: expenses and the profit view
	a.bankRoutes(m)       // bank.go: bank statements checked against the books
	a.booksRoutes(m)      // books.go: the accounts and QuickBooks
	a.ledgerRoutes(m)     // ledger.go: statements, journals, closing months (T164)
	a.departmentRoutes(m) // finance.go: stock in money, profit by department, salaries (T225 to T227)
	a.planningRoutes(m)   // planning.go: orders, equipment, budgets, cash differences (T223)
	a.partyRoutes(m)      // parties.go: companies on credit and suppliers (T222)
	m.HandleFunc("GET /api/v1/audit", a.with(hotel.PermAuditView, a.audit))
	m.HandleFunc("GET /api/v1/staff", a.with(hotel.PermStaffManage, a.listStaff))
	m.HandleFunc("POST /api/v1/staff", a.with(hotel.PermStaffManage, a.createStaff))
	m.HandleFunc("POST /api/v1/staff/{id}", a.with(hotel.PermStaffManage, a.updateStaff))
	m.HandleFunc("POST /api/v1/staff/{id}/unlock", a.with(hotel.PermStaffManage, a.unlockStaff))
	m.HandleFunc("POST /api/v1/staff/{id}/sign-out", a.with(hotel.PermStaffManage, a.signOutStaff))
	m.HandleFunc("POST /api/v1/settings/online-booking", a.with(hotel.PermSettingsManage, a.setOnlineBooking))
	m.HandleFunc("GET /api/v1/settings/invoice", a.with(hotel.PermPOSSell, a.getInvoiceSettings))
	m.HandleFunc("POST /api/v1/settings/invoice", a.with(hotel.PermSettingsManage, a.setInvoiceSettings))
	m.HandleFunc("GET /api/v1/settings/checkout", a.with(hotel.PermSettingsView, a.getCheckoutRules))
	m.HandleFunc("POST /api/v1/settings/checkout", a.with(hotel.PermSettingsManage, a.setCheckoutRules))
	m.HandleFunc("GET /api/v1/settings/cancellation", a.with(hotel.PermSettingsView, a.getCancelRules))
	m.HandleFunc("POST /api/v1/settings/cancellation", a.with(hotel.PermSettingsManage, a.setCancelRules))
	m.HandleFunc("GET /api/v1/bookings/{ref}/cancel-quote", a.with(hotel.PermBookingManage, a.cancelQuote))
	m.HandleFunc("GET /api/v1/day-close", a.with(hotel.PermDayClose, a.dayClosePage))
	m.HandleFunc("POST /api/v1/day-close", a.with(hotel.PermDayClose, a.closeDay))
	m.HandleFunc("GET /api/v1/day-closes/{date}", a.with(hotel.PermDayClose, a.dayCloseFor))
	m.HandleFunc("GET /api/v1/profile", a.with(hotel.PermAny, a.getProfile))
	m.HandleFunc("POST /api/v1/profile", a.with(hotel.PermSettingsManage, a.saveContact))
	m.HandleFunc("POST /api/v1/profile/logo", a.with(hotel.PermSettingsManage, a.setLogo))
	m.HandleFunc("DELETE /api/v1/profile/logo", a.with(hotel.PermSettingsManage, a.removeLogo))
	m.HandleFunc("GET /api/v1/settings/day-close", a.with(hotel.PermSettingsView, a.getDayCloseSettings))
	m.HandleFunc("POST /api/v1/settings/day-close", a.with(hotel.PermSettingsManage, a.setDayCloseSettings))
	m.HandleFunc("GET /api/v1/settings/registration", a.with(hotel.PermSettingsView, a.getRegistrationSettings))
	m.HandleFunc("POST /api/v1/settings/registration", a.with(hotel.PermSettingsManage, a.setRegistrationSettings))
	a.mux = m.ServeMux
	return a
}

// routeMux records every pattern it is given, so tests can check every route
// (for example that no route answers another hotel's token).
type routeMux struct{ *http.ServeMux }

var (
	routesMu sync.Mutex
	routes   = map[string]bool{}
)

func (m *routeMux) HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request)) {
	m.record(pattern)
	m.ServeMux.HandleFunc(pattern, h)
}

func (m *routeMux) Handle(pattern string, h http.Handler) {
	m.record(pattern)
	m.ServeMux.Handle(pattern, h)
}

func (m *routeMux) record(pattern string) {
	routesMu.Lock()
	routes[pattern] = true
	routesMu.Unlock()
}

// Routes lists every route pattern the staff API has registered, sorted.
func Routes() []string {
	routesMu.Lock()
	defer routesMu.Unlock()
	out := make([]string, 0, len(routes))
	for p := range routes {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	websec.Set(w, websec.App)
	if !websec.LimitBody(w, r, MaxBody) {
		return
	}
	a.mux.ServeHTTP(w, r)
}

// ---- plumbing ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// wantsPage reads ?page= and ?size=. Screens that don't ask for a page get
// the whole (capped) list they always did.
func wantsPage(r *http.Request) (page, size int, ok bool) {
	q := r.URL.Query()
	return atoi(q.Get("page")), atoi(q.Get("size")), q.Has("page")
}

// readJSON decodes the body; an empty body leaves v unchanged.
func readJSON(w http.ResponseWriter, r *http.Request, v any) error {
	return readJSONUpTo(w, r, v, 64<<10)
}

func readJSONUpTo(w http.ResponseWriter, r *http.Request, v any, most int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, most)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		return &hotel.Error{Code: "invalid", Msg: "bad JSON: " + err.Error()}
	}
	return nil
}

func (a *API) fail(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch hotel.CodeOf(err) {
	case "invalid":
		status = http.StatusBadRequest
	case "not_found":
		status = http.StatusNotFound
	case "too_much", "wrong_total", "note_needed", "not_balanced":
		status = http.StatusBadRequest
	case "not_yours", "own_room", "approval_required", "approval_refused", "not_allowed":
		status = http.StatusForbidden
	case "offline":
		status = http.StatusServiceUnavailable
	case "no_answer", "must_stay_on", "sold_out", "needs_confirm", "conflict", "hold_lost", "bad_state", "not_held", "balance_due", "registration_incomplete", "room_occupied", "room_not_ready", "room_out_of_order", "too_early", "day_closed", "already_exported",
		"table_busy", "out_of_stock", "over_limit", "already_there", "not_received", "closed", "do_not_disturb":
		status = http.StatusConflict
	}
	msg := err.Error()
	if status == http.StatusInternalServerError {
		a.o.Log.Error("staff api", "err", err)
		msg = "That did not work. Please try again. If it keeps happening, tell the person who looks after the hotel's computer."
		if store.Busy(err) {
			status, msg = http.StatusServiceUnavailable, "The hotel's computer is busy. Please press the button again."
		}
	}
	writeJSON(w, status, map[string]string{"code": hotel.CodeOf(err), "error": msg})
}

func (a *API) ok(w http.ResponseWriter, v any, err error) {
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// with checks the token, re-reads the staff record (so disabling someone or
// changing their role or permissions takes effect at once) and checks the
// permission.
func (a *API) with(p hotel.Perm, next handler) http.HandlerFunc {
	return a.guard(p, next, false)
}

// pending is for the few routes a person may use before replacing a
// password that must be changed: who am I, status, and changing it.
func (a *API) pending(p hotel.Perm, next handler) http.HandlerFunc {
	return a.guard(p, next, true)
}

func (a *API) guard(p hotel.Perm, next handler, allowPending bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := a.o.Signer.Verify(auth.BearerToken(r.Header.Get("Authorization")))
		if err != nil || c.Kind != "staff" || c.TenantID != a.o.TenantID {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "please log in"})
			return
		}
		st, err := a.o.Hotel.GetStaff(r.Context(), c.UserID)
		// A changed password, a reset or "sign out everywhere" raises the
		// version, which ends every older session.
		if err != nil || !st.Active || c.Version != st.TokenVersion {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "please log in"})
			return
		}
		if st.MustChangePassword && !allowPending {
			writeJSON(w, http.StatusForbidden, map[string]string{"code": "password_change_required",
				"error": "choose a new password first"})
			return
		}
		if !st.Can(p) {
			a.noPermission(w, p)
			return
		}
		if isReport(r) {
			if !a.turn(r.Context()) {
				return
			}
			defer func() { <-a.big }()
		}
		if allowPending { // a new password answers with a new token: never kept
			next(w, r, st)
			return
		}
		a.once(w, r, st, next)
	}
}

// noPermission answers a request the person's permissions don't allow.
func (a *API) noPermission(w http.ResponseWriter, p hotel.Perm) {
	writeJSON(w, http.StatusForbidden, map[string]string{"code": "no_permission", "permission": string(p),
		"error": "You don't have permission for this (" + hotel.PermLabel(p) + "). Ask an admin."})
}

func actor(st hotel.Staff) hotel.Actor { return hotel.Actor{ID: st.ID, Name: st.Display()} }

func (a *API) record(r *http.Request, st hotel.Staff, action, subject, details string) {
	if err := a.o.Hotel.Audit(r.Context(), actor(st), action, subject, details); err != nil {
		a.o.Log.Error("audit", "err", err)
	}
}

func monthRange(h *hotel.Hotel, r *http.Request) (string, string) {
	from, to := r.URL.Query().Get("from"), r.URL.Query().Get("to")
	if from != "" && to != "" {
		return from, to
	}
	today, _ := time.Parse("2006-01-02", h.Today())
	first := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC)
	return first.Format("2006-01-02"), first.AddDate(0, 1, 0).Format("2006-01-02")
}

// ---- handlers ----

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	ip := "ip|" + auth.Network(a.o.ClientIP(r))
	if wait := a.o.LoginFails.Wait(ip); wait > 0 {
		websec.TooMany(w, wait)
		return
	}
	st, err := a.o.Hotel.CheckStaff(r.Context(), req.Username, req.Password)
	if err != nil {
		if hotel.CodeOf(err) == "internal" {
			a.fail(w, err)
			return
		}
		a.o.LoginFails.Fail(ip)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"code": hotel.CodeOf(err), "error": err.Error()})
		return
	}
	token := a.token(st)
	a.record(r, st, "login", st.Username, "")
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "staff": st})
}

// welcome tells the sign-in screen which hotel this is: its name and
// whether it has a logo (T65). Nothing secret: both are on the booking page.
func (a *API) welcome(w http.ResponseWriter, r *http.Request) {
	name := ""
	if a.o.HotelName != nil {
		name = a.o.HotelName(r.Context())
	}
	_, logo, err := a.o.Hotel.LogoImage(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"hotel": name, "logo": err == nil && len(logo) > 0})
}

func (a *API) welcomeLogo(w http.ResponseWriter, r *http.Request) {
	mime, data, err := a.o.Hotel.LogoImage(r.Context())
	if err != nil || len(data) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Write(data)
}

func (a *API) me(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	name := ""
	if a.o.HotelName != nil {
		name = a.o.HotelName(r.Context())
	}
	writeJSON(w, http.StatusOK, map[string]any{"staff": st, "hotel": name, "today": a.o.Hotel.Today()})
}

func (a *API) status(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	out := map[string]any{}
	if a.o.Status != nil {
		out = a.o.Status(r.Context())
	}
	if a.o.OnlineBooking != nil {
		out["online_booking_enabled"] = a.o.OnlineBooking(r.Context())
	}
	out["power_control"] = a.o.Power != nil
	// An open screen follows a permission given or taken away (#272).
	out["perms"] = st.Perms
	writeJSON(w, http.StatusOK, out)
}

// todayAnswer is the front desk's day, plus what guests in the hotel still
// owe for those who may take payments (T57). Without folio.post, owing is
// left out, so the screen can tell "not shown to you" from "nobody owes".
//
// The hotel's takings today (rooms and bar) are for those who may see
// reports and takings (report.view); for anyone else they are left out of
// the answer, not sent as zero (T94).
type todayAnswer struct {
	hotel.Today
	Owing             *hotel.InHouseOwing `json:"owing,omitempty"`
	PaymentsTodayKobo *int64              `json:"payments_today_kobo,omitempty"`
	PosSalesTodayKobo *int64              `json:"pos_sales_today_kobo,omitempty"`
}

func (a *API) today(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	t, err := a.o.Hotel.TodayView(r.Context())
	if err != nil {
		a.fail(w, err)
		return
	}
	out := todayAnswer{Today: t}
	if st.Can(hotel.PermReportView) {
		out.PaymentsTodayKobo, out.PosSalesTodayKobo = &t.PaymentsTodayKobo, &t.PosSalesTodayKobo
	}
	if st.Can(hotel.PermFolioPost) {
		o, err := a.o.Hotel.InHouseOwing(r.Context())
		if err != nil {
			a.fail(w, err)
			return
		}
		out.Owing = &o
	}
	a.ok(w, out, nil)
}

func (a *API) board(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	b, err := a.o.Hotel.RoomBoard(r.Context())
	if !st.Can(hotel.PermBookingView) {
		// A housekeeper needs to know that someone is in or coming, not who.
		for i := range b {
			for _, g := range []*hotel.BoardBooking{b[i].Current, b[i].Arrival} {
				if g != nil {
					g.Guest, g.Ref = "", ""
				}
			}
		}
	}
	a.ok(w, b, err)
}

func (a *API) housekeeping(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var req struct {
		Status string `json:"status"`
		Note   string `json:"note"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	if req.Status == "inspected" && !supervisor(st) {
		// Inspection is someone else's check of the cleaning (T18).
		a.fail(w, &hotel.Error{Code: "own_room", Msg: "a supervisor marks rooms as inspected"})
		return
	}
	number, err := a.o.Hotel.SetHousekeeping(r.Context(), id, req.Status, req.Note)
	if err != nil {
		a.fail(w, err)
		return
	}
	a.record(r, st, "housekeeping", "room "+number, req.Status+" "+req.Note)
	writeJSON(w, http.StatusOK, map[string]string{"status": req.Status})
}

func (a *API) listRoomTypes(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.ListRoomTypes(r.Context(), false)
	if list == nil {
		list = []hotel.RoomType{}
	}
	a.ok(w, list, err)
}

func (a *API) saveRoomType(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var rt hotel.RoomType
	if err := readJSON(w, r, &rt); err != nil {
		a.fail(w, err)
		return
	}
	rt, err := a.o.Hotel.SaveRoomType(r.Context(), rt)
	if err == nil {
		a.record(r, st, "room_type_saved", rt.Name, "rate "+strconv.FormatInt(rt.RateKobo/100, 10))
	}
	a.ok(w, rt, err)
}

func (a *API) listRooms(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.ListRooms(r.Context())
	if list == nil {
		list = []hotel.Room{}
	}
	a.ok(w, list, err)
}

func (a *API) saveRoom(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var room hotel.Room
	if err := readJSON(w, r, &room); err != nil {
		a.fail(w, err)
		return
	}
	room, err := a.o.Hotel.SaveRoom(r.Context(), room)
	if err == nil {
		a.record(r, st, "room_saved", "room "+room.Number, "")
	}
	a.ok(w, room, err)
}

func (a *API) availability(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	q := r.URL.Query()
	list, err := a.o.Hotel.Availability(r.Context(), q.Get("check_in"), q.Get("check_out"), false)
	a.ok(w, list, err)
}

func (a *API) freeRooms(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	q := r.URL.Query()
	list, err := a.o.Hotel.FreeRoomsExcept(r.Context(), q.Get("check_in"), q.Get("check_out"), q.Get("except"))
	a.ok(w, list, err)
}

func (a *API) listBookings(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	from, to := monthRange(a.o.Hotel, r)
	if q := r.URL.Query(); q.Has("page") { // one page, no cap, with the total (T95)
		pg, err := a.o.Hotel.BookingsPage(r.Context(), from, to, q.Get("status"), q.Get("q"), atoi(q.Get("page")), atoi(q.Get("size")))
		a.ok(w, pg, err)
		return
	}
	list, err := a.o.Hotel.ListBookings(r.Context(), from, to, r.URL.Query().Get("status"))
	if list == nil {
		list = []hotel.Booking{}
	}
	a.ok(w, list, err)
}

func (a *API) searchBookings(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.SearchBookings(r.Context(), r.URL.Query().Get("q"))
	// The search at the top of every screen shows six as the person types.
	if n := atoi(r.URL.Query().Get("limit")); n > 0 && n < len(list) {
		list = list[:n]
	}
	a.ok(w, list, err)
}

// overrideRequest comes with a check-in or room move when the desk asks a
// manager to allow a room that isn't clean yet (T102).
type overrideRequest struct {
	OverrideReason string          `json:"override_reason"`
	Approval       *hotel.Approval `json:"approval"`
}

// override is the manager's decision, or nil when none was asked for. It is
// checked here on the server whatever the screen showed.
func (a *API) override(r *http.Request, st hotel.Staff, q overrideRequest) (*hotel.RoomOverride, error) {
	if q.OverrideReason == "" {
		return nil, nil
	}
	return a.o.Hotel.ApproveRoomOverride(r.Context(), st, q.OverrideReason, q.Approval)
}

func (a *API) createBooking(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		hotel.DeskBooking
		overrideRequest
	}
	err := readJSON(w, r, &req)
	if err == nil {
		req.Override, err = a.override(r, st, req.overrideRequest)
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	d := req.DeskBooking
	d.By = actor(st)
	b, err := a.o.Hotel.CreateDeskBooking(r.Context(), d)
	if err == nil {
		a.record(r, st, "booking_created", b.Ref, b.Guest.Name+" room "+b.RoomNumber+" "+b.CheckIn+"→"+b.CheckOut)
	}
	a.ok(w, b, err)
}

func (a *API) folio(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	f, err := a.o.Hotel.Folio(r.Context(), r.PathValue("ref"))
	a.ok(w, f, err)
}

// transferReceived: the front desk has seen a guest's bank transfer arrive.
func (a *API) transferReceived(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		AmountKobo int64 `json:"amount_kobo"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	ref := r.PathValue("ref")
	f, err := a.o.Hotel.ConfirmTransfer(r.Context(), ref, req.AmountKobo, actor(st))
	if err == nil {
		a.record(r, st, "transfer_received", ref, strconv.FormatInt(req.AmountKobo/100, 10))
	}
	a.ok(w, f, err)
}

func (a *API) addLine(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		hotel.FolioLine
		Approval *hotel.Approval `json:"approval"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	l := req.FolioLine
	approved := ""
	if l.Kind == "discount" || l.Kind == "refund" {
		if !st.Can(hotel.PermFolioDiscount) {
			a.noPermission(w, hotel.PermFolioDiscount)
			return
		}
		var err error
		if approved, err = a.o.Hotel.CheckApproval(r.Context(), st, hotel.ApproveDiscount, l.AmountKobo, req.Approval); err != nil {
			a.fail(w, err)
			return
		}
	}
	f, err := a.o.Hotel.AddFolioLine(r.Context(), r.PathValue("ref"), l, actor(st))
	if err == nil && !f.Repeated {
		a.record(r, st, "folio_"+l.Kind, r.PathValue("ref"), l.Description+" "+l.Method+" "+strconv.FormatInt(l.AmountKobo/100, 10)+approvedBy(approved))
	}
	a.ok(w, f, err)
}

// approvedBy is added to an audit entry when a supervisor approved it.
func approvedBy(name string) string {
	if name == "" {
		return ""
	}
	return " (approved by " + name + ")"
}

func (a *API) voidLine(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var req struct {
		Reason   string          `json:"reason"`
		Approval *hotel.Approval `json:"approval"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	// The line's amount decides whether a supervisor must approve.
	before, err := a.o.Hotel.Folio(r.Context(), r.PathValue("ref"))
	if err != nil {
		a.fail(w, err)
		return
	}
	var amount int64
	for _, l := range before.Lines {
		if l.ID == id && !l.Voided {
			amount = l.AmountKobo
		}
	}
	approved := ""
	if amount > 0 {
		if approved, err = a.o.Hotel.CheckApproval(r.Context(), st, hotel.ApproveVoid, amount, req.Approval); err != nil {
			a.fail(w, err)
			return
		}
	}
	f, err := a.o.Hotel.VoidFolioLine(r.Context(), r.PathValue("ref"), id, req.Reason, actor(st))
	if err == nil {
		a.record(r, st, "folio_void", r.PathValue("ref"), "line "+r.PathValue("id")+": "+req.Reason+approvedBy(approved))
	}
	a.ok(w, f, err)
}

func (a *API) bookingAction(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	ctx, ref, action := r.Context(), r.PathValue("ref"), r.PathValue("action")
	var req struct {
		Force  bool   `json:"force"`
		Reason string `json:"reason"`
		overrideRequest
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	var b hotel.Booking
	var err error
	switch action {
	case "check-in":
		var ov *hotel.RoomOverride
		if ov, err = a.override(r, st, req.overrideRequest); err == nil {
			b, err = a.o.Hotel.CheckInOverride(ctx, ref, ov)
		}
	case "arrived": // here, and waiting for the room to be cleaned
		b, err = a.o.Hotel.MarkArrived(ctx, ref)
	case "check-out":
		if req.Force && !st.Can(hotel.PermCheckoutOwing) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "only an admin can check out a guest who still owes money. Take the payment first, or ask an admin"})
			return
		}
		b, err = a.o.Hotel.CheckOut(ctx, ref, req.Force)
	case "cancel":
		b, err = a.o.Hotel.Cancel(ctx, ref, strings.TrimSpace(req.Reason))
	case "no-show":
		b, err = a.o.Hotel.NoShow(ctx, ref)
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown action"})
		return
	}
	if err == nil {
		details := req.Reason
		if req.Force {
			details = "forced with balance owing"
		}
		if b.CancelFeeKobo > 0 { // kept under the cancellation rule (T64)
			details = strings.TrimSpace(details + " kept " + strconv.FormatInt(b.CancelFeeKobo/100, 10))
		}
		a.record(r, st, strings.ReplaceAll(action, "-", "_"), ref, details)
	}
	a.ok(w, b, err)
}

func (a *API) report(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	from, to := monthRange(a.o.Hotel, r)
	rep, err := a.o.Hotel.Report(r.Context(), from, to)
	a.ok(w, rep, err)
}

// audit with ?page= answers one page of the whole log, with the total
// (T95); q, from and to narrow it. Without page it answers the newest 300,
// as older screens expect.
func (a *API) audit(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	q := r.URL.Query()
	if q.Has("page") {
		pg, err := a.o.Hotel.AuditPage(r.Context(), q.Get("q"), q.Get("from"), q.Get("to"), atoi(q.Get("page")), atoi(q.Get("size")))
		a.ok(w, pg, err)
		return
	}
	list, err := a.o.Hotel.ListAudit(r.Context(), 300)
	a.ok(w, list, err)
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

func (a *API) listStaff(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.ListStaff(r.Context())
	a.ok(w, list, err)
}

func (a *API) createStaff(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Username string `json:"username"`
		FullName string `json:"full_name"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	var id int64
	if !a.manage(w, r, st, "new login "+req.Username+" as "+req.Role,
		func(by hotel.Staff) error { return a.o.Hotel.CheckNewStaff(r.Context(), by, req.Role) },
		func() (err error) {
			id, err = a.o.Hotel.CreateStaffNamed(r.Context(), req.Username, req.FullName, req.Password, req.Role)
			return err
		}) {
		return
	}
	a.record(r, st, "staff_created", req.Username, req.Role)
	a.ok(w, map[string]any{"id": id}, nil)
}

func (a *API) updateStaff(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var req struct {
		FullName string `json:"full_name"`
		Role     string `json:"role"`
		Active   bool   `json:"active"`
		Password string `json:"password"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	details := req.Role
	if !req.Active {
		details += " (disabled)"
	}
	if req.Password != "" {
		details += " password reset"
	}
	if !a.manage(w, r, st, "staff "+r.PathValue("id")+": "+details,
		func(by hotel.Staff) error { return a.o.Hotel.CheckStaffChange(r.Context(), by, id, req.Role) },
		func() error {
			return a.o.Hotel.UpdateStaff(r.Context(), hotel.Staff{ID: id, FullName: req.FullName, Role: req.Role, Active: req.Active}, req.Password)
		}) {
		return
	}
	a.record(r, st, "staff_updated", "staff "+r.PathValue("id"), details)
	a.ok(w, map[string]any{"id": id}, nil)
}

func (a *API) setOnlineBooking(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	if a.o.SetOnlineBooking == nil {
		a.fail(w, &hotel.Error{Code: "invalid", Msg: "not available"})
		return
	}
	err := a.o.SetOnlineBooking(r.Context(), req.Enabled)
	if err == nil {
		a.record(r, st, "online_booking", "", strconv.FormatBool(req.Enabled))
	}
	a.ok(w, map[string]bool{"enabled": req.Enabled}, err)
}
