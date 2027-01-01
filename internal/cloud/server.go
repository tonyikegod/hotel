// Package cloud is the VPS side: signups, each hotel's public booking page,
// the owner API, and the link that hotel servers dial into.
package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"hms/internal/auth"
	"hms/internal/backup"
	"hms/internal/guide"
	"hms/internal/hotel"
	"hms/internal/link"
	"hms/internal/staffapi"
	"hms/internal/update"
	"hms/internal/websec"
)

// Config for the VPS server.
type Config struct {
	ReleaseSource     string       // public signed release directory on the VPS only
	CalendarClient    *http.Client // injectable calendar transport
	IndexNowURL       string       // for tests; empty is the real IndexNow
	GoogleIndexingURL string       // for tests; empty is Google's Indexing API (T154)
	AIURL             string       // for tests; empty is the real service of the hotel checker
	DataDir           string
	// BaseDomain is the platform domain without port, e.g. "ghms.ng". It is
	// also the platform's name in pages, SMS and emails (Brand).
	// Hotels get <slug>.<BaseDomain>, and also <BaseDomain>/h/<slug>/.
	BaseDomain string
	// PublicURL is how users reach the platform, e.g. "https://ghms.ng".
	PublicURL string
	// Secret signs owner sessions. At least 32 characters.
	Secret string
	// TrustProxy uses X-Forwarded-For for client IPs (set when behind Caddy).
	TrustProxy bool
	// PreviousSecrets still verify sessions signed before HMS_SECRET was
	// changed, until they expire (HMS_SECRET_PREVIOUS). Nothing new is signed
	// with them.
	PreviousSecrets []string

	// Paystack enables "pay now" for hotels that have a subaccount.
	Paystack *Paystack
	// AllowMerchantStaging is for controlled tests; it never enables checkout routing.
	AllowMerchantStaging bool

	Lease      time.Duration // default link.Lease
	PollWait   time.Duration // default link.PollWait
	HoldTTL    time.Duration // default 15 minutes
	RPCTimeout time.Duration // default 8 seconds
	// LinkDays is how many days after check-out a guest's private link stops
	// working, for links made from then on; 0 is never (T197).
	LinkDays int
	// HelpKeepDays is how many days the words of a closed request for help
	// are kept; 0 is for good (T193).
	HelpKeepDays int
	// ReviewAppeals lets a guest ask once for a second look at their review
	// after ghms.ng removed it (T195).
	ReviewAppeals bool
	// DeliveryEvery is how often paid bookings are retried for offline hotels.
	DeliveryEvery time.Duration // default 10 seconds
	// WaitEvery is how often guests waiting for a room are checked (T126),
	// and TelegramWait how long one read of the bot's messages waits.
	WaitEvery    time.Duration // default 5 minutes
	TelegramWait time.Duration // default 50 seconds

	// Telegram enables owner alerts. TelegramBot is the bot's @username,
	// shown to owners when they set alerts up.
	Telegram          *Telegram
	TelegramBot       string
	AlertEvery        time.Duration // default 30 seconds
	OfflineAlertAfter time.Duration // default 10 minutes
	// OpenHotels is how many hotels' databases to keep open at once, about;
	// 0 sets it by the memory (T104). HotelIdle closes one unused this long after
	// it was written to; default 5 minutes.
	OpenHotels int
	HotelIdle  time.Duration
	SummaryAt  time.Duration // morning summary time after local midnight; default 8h

	// CloseEvery is how often hotels without their own server PC are checked
	// for an automatic end-of-day close; default 5 minutes.
	CloseEvery time.Duration

	// ReportEvery is how often the owners' daily and weekly emails are
	// checked for being due (T30); default 1 minute.
	ReportEvery time.Duration

	// Guest confirmations (either or both).
	SMS  *Termii
	OTP  codeSender
	Mail *Mailer

	// BackupDir receives a nightly copy of control.db and every hotel
	// database (BackupDir/YYYY-MM-DD/); empty turns nightly backups off.
	// BackupAt is the time after Lagos midnight (default 03:00).
	BackupDir string
	BackupAt  time.Duration
	// BackupS3 also uploads each nightly backup off the VPS (optional).
	BackupS3 *backup.S3

	// Hotel events (T28): events older than EventDelayedAfter are marked as
	// delayed (default 2 minutes); older than EventMaxAge are not sent
	// (default 6 hours).
	EventDelayedAfter time.Duration
	EventMaxAge       time.Duration
	// BillingEvery is how often subscriptions are checked (default 1 hour).
	BillingEvery time.Duration
	// Now is the clock for billing (tests move it); default time.Now.
	Now func() time.Time
}

// Server is the VPS application.
type Server struct {
	setup        setupStore // the Windows setup file (setupfile.go)
	pushes       pushQueue  // what hotels' PCs send, as much as memory allows
	releaseDisk  update.Disk
	releaseMu    sync.Mutex
	releases     map[string]releaseInfo // verified release builds (updates.go)
	releaseSlots chan struct{}          // limits simultaneous release downloads
	metrics      activity
	directory    catalogue
	joined       atomic.Pointer[joinedFacts] // T210
	freeRooms    freeRooms                   // T162
	cfg          Config
	control      *Control
	hub          *Hub
	signer       *auth.Signer
	tmpl         *template.Template
	limiter      *rateLimiter
	formLimit    *rateLimiter // many people behind one phone network share an address (T151)
	// Wrong passwords: per address, shared by staff, owner and admin logins
	// (so guesses can't be spread over hotels or login pages), and per
	// owner or admin email. Staff usernames are locked in each hotel's own
	// database (T06).
	ipFails, accountFails *auth.Throttle
	alerts                *alerter
	guests                *guestSender
	backups               *backup.Job
	log                   *slog.Logger
	mux                   *http.ServeMux

	hotels *hotelPool // the hotels' own databases (hotelpool.go)
	mu     sync.Mutex
	staff  map[int64]*staffapi.API

	delivery     providers
	figures      figures         // admin console: keeps hotel_figures up to date
	life         context.Context // ends when the server closes
	endLife      context.CancelFunc
	slow         requestTimes // how long answers take (admin_system.go)
	guide        *guide.Store // hotels that haven't signed up (T77), in a database of their own
	guideLimit   *rateLimiter
	crawlerLimit *rateLimiter // confirmed search engines (crawlers.go)
	crawlers     crawlerCheck // which addresses really are search engines
	suggestLimit *rateLimiter
	errs         *keptErrors  // for the admin console (health.go)
	billedAt     atomic.Int64 // when subscriptions were last checked
	startedAt    time.Time
	indexNow     indexNow
	siteNow      atomic.Pointer[SiteSettings]
	siteSave     sync.Mutex
	guideKept    answers
	visits       visitCounts
	photoMu      sync.Mutex
	photoBusy    bool // a photo worker runs (photo_admin.go)
	photoDone    sync.WaitGroup
	photoAsked   bool          // there may be new work for it
	checkNow     chan struct{} // wakes the hotel checker (T90)
	locateNow    chan struct{} // wakes the position finder (T111)
	locate       locateIndex
	held         heldData
	spaceMu      sync.Mutex // the photos' room on the disk (T92)
	spaceKept    map[string]any
	spaceAt      time.Time

	mapMu       sync.Mutex
	mapNow      *ownMap   // our own map file, opened when first needed (ownmap.go)
	mapBad      time.Time // date of a map file found damaged
	seenMu      sync.Mutex
	troubled    map[int64]string    // what each hotel PC last said was wrong (T241)
	seenSaved   map[int64]time.Time // when last_seen_at was last written, per hotel
	events      eventQueue          // hotels with new events to send (T28)
	eventsMu    sync.Mutex
	billingMu   sync.Mutex // one billing run at a time
	lastBilling atomic.Pointer[billRun]
	reportMu    sync.Mutex // one email report run at a time (T30)
}

// New opens the databases and builds the routes.
func New(cfg Config) (*Server, error) {
	if cfg.Lease == 0 {
		cfg.Lease = link.Lease
	}
	if cfg.PollWait == 0 {
		cfg.PollWait = link.PollWait
	}
	if cfg.HoldTTL == 0 {
		cfg.HoldTTL = 15 * time.Minute
	}
	if cfg.RPCTimeout == 0 {
		cfg.RPCTimeout = 8 * time.Second
	}
	if cfg.WaitEvery == 0 {
		cfg.WaitEvery = 5 * time.Minute
	}
	if cfg.TelegramWait == 0 {
		cfg.TelegramWait = 50 * time.Second
	}
	if cfg.DeliveryEvery == 0 {
		cfg.DeliveryEvery = 10 * time.Second
	}
	if cfg.AlertEvery == 0 {
		cfg.AlertEvery = 30 * time.Second
	}
	if cfg.OfflineAlertAfter == 0 {
		cfg.OfflineAlertAfter = 10 * time.Minute
	}
	if cfg.CloseEvery == 0 {
		cfg.CloseEvery = 5 * time.Minute
	}
	if cfg.ReportEvery == 0 {
		cfg.ReportEvery = time.Minute
	}
	if cfg.SummaryAt == 0 {
		cfg.SummaryAt = 8 * time.Hour
	}
	cfg.BaseDomain = strings.ToLower(cfg.BaseDomain)
	setBrand(cfg.BaseDomain) // T65: the platform's name is its domain, e.g. ghms.ng
	cfg.PublicURL = strings.TrimRight(cfg.PublicURL, "/")
	signer, err := auth.NewSigner(cfg.Secret, cfg.PreviousSecrets...)
	if err != nil {
		return nil, fmt.Errorf("HMS_SECRET: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(cfg.DataDir, "tenants"), 0o750); err != nil {
		return nil, err
	}
	control, err := openControl(filepath.Join(cfg.DataDir, "control.db"))
	if err != nil {
		return nil, err
	}
	guideStore, err := guide.Open(filepath.Join(cfg.DataDir, "guide"))
	if err != nil {
		control.close()
		return nil, err
	}
	s := &Server{
		guide:        guideStore,
		checkNow:     make(chan struct{}, 1),
		locateNow:    make(chan struct{}, 1),
		guideLimit:   newRateLimiter(90, time.Minute),
		crawlerLimit: newRateLimiter(crawlerAllowance, time.Minute),
		suggestLimit: newRateLimiter(300, time.Minute), // phones often share an address
		startedAt:    time.Now(),
		releaseSlots: make(chan struct{}, releaseDownloads),
		pushes:       pushQueue{free: pushMemory, wait: pushWait},
		setup:        setupStore{slots: make(chan struct{}, setupDownloads)},
		releaseDisk:  update.RealDisk,
		cfg:          cfg,
		control:      control,
		hub:          newHub(cfg.Lease),
		signer:       signer,
		tmpl:         parseTemplates(),
		limiter:      newRateLimiter(8, time.Minute),
		formLimit:    newRateLimiter(60, time.Minute), // sign-up steps and job codes
		ipFails:      auth.NewThrottle(LoginFailsPerIP, LoginWindow),
		accountFails: auth.NewThrottle(LoginFailsPerAccount, LoginWindow),
		errs:         &keptErrors{},
		staff:        map[int64]*staffapi.API{},
	}
	s.hotels = newHotelPool(filepath.Join(cfg.DataDir, "tenants"), typedOpenHotels(cfg.OpenHotels), cfg.HotelIdle, s.kickEvents)
	s.freeRooms = freeRooms{all: map[int64]hotel.OpenNights{}, stale: map[int64]bool{}, upTo: map[int64]int64{}} // T162
	s.hotels.onChange = s.freeRooms.mark
	s.life, s.endLife = context.WithCancel(context.Background())
	s.log = slog.New(keepErrors{slog.Default().Handler(), s.errs})
	guideStore.OfferAll = s.offerAll // site maps follow the admin console setting (T136)
	if err := s.loadSite(context.Background()); err != nil {
		s.log.Error("site settings", "err", err) // our own words are used, and no trackers
	}
	s.alerts = newAlerter(control.db, s.bot, s.log)
	if e := s.loadDelivery(); e != nil {
		control.close()
		guideStore.Close()
		return nil, e
	}
	s.guests = newGuestSender(s)
	s.routes()
	return s, nil
}

// Close closes every open database.
func (s *Server) Close() {
	s.endLife()
	s.photoDone.Wait()
	s.figures.mu.Lock()
	counting := s.figures.running
	s.figures.mu.Unlock()
	if counting != nil {
		<-counting
	}
	s.alerts.close()
	s.guests.stop()
	<-s.guests.done
	s.hotels.close()
	s.saveVisits(context.Background())
	s.guide.Close()
	s.control.close()
}

// hotelDB is the hotel's database on the VPS, opened when first asked for.
func (s *Server) hotelDB(t Tenant) (*hotel.Hotel, error) {
	return s.hotels.get(t.ID)
}

// staffAPI is the staff app of a cloud-only hotel.
func (s *Server) staffAPI(t Tenant) (*staffapi.API, error) {
	h, err := s.hotelDB(t)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if api := s.staff[t.ID]; api != nil {
		return api, nil
	}
	id := t.ID
	current := func(ctx context.Context) Tenant {
		cur, err := s.control.TenantByID(ctx, id)
		if err != nil {
			return t
		}
		return cur
	}
	api := staffapi.New(staffapi.Options{
		Hotel: h, Signer: s.signer, TenantID: id, Log: s.log,
		LoginFails: s.ipFails, ClientIP: s.clientIP,
		HotelName: func(ctx context.Context) string { return current(ctx).Name },
		VerifyURL: func(ctx context.Context, code string) string { return s.HotelURL(current(ctx).Slug) + "v/" + code },
		Status: func(ctx context.Context) map[string]any {
			return map[string]any{"guest_help": s.helpToAnswer(ctx, id), "mode": "cloud", "paired": true, "online": true,
				"online_booking_live": current(ctx).BookingEnabled, "slug": current(ctx).Slug}
		},
		OnlineBooking:    func(ctx context.Context) bool { return current(ctx).BookingEnabled },
		SetOnlineBooking: func(ctx context.Context, on bool) error { return s.control.SetBookingEnabled(ctx, id, on) },
		Content:          staffContent{s: s, id: id}, // T63
		Help:             staffHelp{s, id},           // T190
	})
	s.staff[id] = api
	return api, nil
}

func (s *Server) routes() {
	m := http.NewServeMux()
	m.HandleFunc("GET /api/suggest", s.suggest)
	m.HandleFunc("GET /admin/api/health", s.adminMay("health", s.adminHealth))
	m.HandleFunc("GET /{$}", s.landing)
	s.platformRoutes(m)
	m.HandleFunc("GET "+setupAddress, s.downloadSetup)
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	m.HandleFunc("GET /tls/allow", s.tlsAllow)

	// Path-style hotel pages: /h/<slug>/...
	m.HandleFunc("GET /h/{slug}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/h/"+r.PathValue("slug")+"/", http.StatusMovedPermanently)
	})
	m.HandleFunc("/h/{slug}/{rest...}", func(w http.ResponseWriter, r *http.Request) {
		t, err := s.control.TenantBySlug(r.Context(), r.PathValue("slug"))
		if err != nil {
			s.page(w, http.StatusNotFound, "message", map[string]any{"Title": "Hotel not found", "Text": "Check the web address and try again."})
			return
		}
		s.serveHotel(w, r, t, "/h/"+t.Slug, "/"+r.PathValue("rest"))
	})

	// Paystack server-to-server notifications.
	m.HandleFunc("POST /paystack/webhook", s.paystackWebhook)

	// Hotel servers.
	m.HandleFunc("POST "+link.PathPair, s.edgePair)
	m.HandleFunc("GET "+link.PathPoll, s.edgeAuth(s.edgePoll))
	m.HandleFunc("POST "+link.PathReply, s.edgeAuth(s.edgeReply))
	m.HandleFunc("GET "+link.PathState, s.edgeAuth(s.edgeState))
	m.HandleFunc("POST "+link.PathChanges, s.edgeAuth(s.edgeChanges))
	m.HandleFunc("GET "+link.PathSnapshot, s.edgeAuth(s.edgeSnapshot))
	m.HandleFunc("GET "+update.Path+"{target}", s.edgeAuth(s.release))
	s.edgeHelpRoutes(m)    // T190
	s.edgeContentRoutes(m) // T63: a hotel PC's staff change the booking page's photos and rules

	// Hotel owners (remote dashboard).
	// Platform admin console.
	m.Handle("GET /admin/assets/", http.StripPrefix("/admin/assets", staffapi.Assets()))
	s.adminRoutes(m)
	s.guideRoutes(m) // T77
	s.guideAdminRoutes(m)
	s.visitRoutes(m)
	s.transferRoutes(m) // T73: bank transfers and receipts

	m.Handle("GET /owner/assets/", http.StripPrefix("/owner/assets", staffapi.Assets()))
	m.HandleFunc("GET /owner/{$}", s.ownerPage)
	s.ownerScriptRoutes(m) // owner.js, owner_page.js, owner_alerts.js, ...
	s.ownerAlertRoutes(m)
	s.jobOwnerRoutes(m) // T137
	s.jobRoutes(m)
	s.ownerReportRoutes(m) // T30
	s.ownerBillingRoutes(m)
	m.HandleFunc("GET /owner", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/owner/", http.StatusFound) })
	m.HandleFunc("POST /owner/api/login", s.ownerLogin)
	m.HandleFunc("GET /owner/api/brand", s.ownerBrand)
	m.HandleFunc("GET /owner/api/today", s.ownerAuth(s.ownerToday))
	m.HandleFunc("GET /owner/api/board", s.ownerAuth(s.ownerBoard))
	m.HandleFunc("GET /owner/api/audit", s.ownerAuth(s.ownerAudit))
	m.HandleFunc("GET /owner/api/shifts", s.ownerAuth(s.ownerShifts))
	m.HandleFunc("GET /owner/api/status", s.ownerAuth(s.ownerStatus))
	m.HandleFunc("GET /owner/api/report", s.ownerAuth(s.ownerReport))
	m.HandleFunc("GET /owner/api/overview", s.ownerAuth(s.ownerOverview)) // T96
	m.HandleFunc("GET /owner/api/notices", s.ownerAuth(s.ownerNotices))
	m.HandleFunc("GET /owner/api/energy", s.ownerAuth(s.ownerEnergy))
	m.HandleFunc("GET /owner/api/export.zip", s.ownerAuth(s.ownerExport))
	m.HandleFunc("GET /calendar/{name}", s.exportCalendar)
	m.HandleFunc("GET /owner/api/calendars", s.ownerAuth(s.ownerCalendars))
	m.HandleFunc("POST /owner/api/calendars", s.ownerAuth(s.ownerCalendars))
	m.HandleFunc("GET /owner/api/bookings", s.ownerAuth(s.ownerBookings))
	m.HandleFunc("GET /owner/api/payments", s.ownerAuth(s.ownerPayments))
	m.HandleFunc("POST /owner/api/pairing-code", s.ownerAuth(s.ownerPairingCode))
	m.HandleFunc("POST /owner/api/settings", s.ownerAuth(s.ownerSettings))
	m.HandleFunc("GET /owner/api/merchant-candidate", s.ownerAuth(s.ownerMerchantCandidate))
	m.HandleFunc("POST /owner/api/merchant-candidate", s.ownerAuth(s.ownerMerchantCandidate))
	m.HandleFunc("POST /owner/api/password", s.ownerAuth(s.ownerChangePassword)) // T130
	m.HandleFunc("GET /owner/api/staff", s.ownerAuth(s.ownerStaffList))
	m.HandleFunc("POST /owner/api/staff/{id}/password", s.ownerAuth(s.ownerStaffPassword))
	m.HandleFunc("POST /owner/api/telegram-test", s.ownerAuth(s.ownerTelegramTest))
	m.HandleFunc("POST /owner/api/room-types", s.ownerAuth(s.ownerSaveRoomType))
	m.HandleFunc("POST /owner/api/rooms", s.ownerAuth(s.ownerSaveRoom))
	m.HandleFunc("GET /owner/api/page", s.ownerAuth(s.ownerPageGet))
	m.HandleFunc("POST /owner/api/page", s.ownerAuth(s.ownerPageSave))
	m.HandleFunc("GET /owner/api/social", s.ownerAuth(s.ownerSocial)) // T239
	m.HandleFunc("POST /owner/api/social", s.ownerAuth(s.ownerSocial))
	m.HandleFunc("GET /owner/api/announcements", s.ownerAuth(s.ownerAnnouncements)) // T66
	m.HandleFunc("POST /owner/api/announcements", s.ownerAuth(s.ownerSaveAnnouncement))
	m.HandleFunc("DELETE /owner/api/announcements/{id}", s.ownerAuth(s.ownerDeleteAnnouncement))
	m.HandleFunc("POST /owner/api/announcements/{id}/photo", s.ownerAuth(s.ownerPostPhoto)) // T125
	m.HandleFunc("DELETE /owner/api/announcements/{id}/photo", s.ownerAuth(s.ownerPostPhoto))
	m.HandleFunc("POST /owner/api/photos", s.ownerAuth(s.ownerPhotoUpload))
	m.HandleFunc("DELETE /owner/api/photos/{id}", s.ownerAuth(s.ownerPhotoDelete))
	m.HandleFunc("POST /owner/api/photos/{id}/label", s.ownerAuth(s.ownerPhotoLabel)) // T127
	s.mux = m
}

// ServeHTTP sends <slug>.<base domain> to that hotel's pages and everything
// else to the platform routes.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w, timed := s.slow.start(w, r)
	defer timed()
	defer s.caught(w, r)
	// Public pages by default; the staff app, owner dashboard and admin
	// console replace the policy with websec.App.
	websec.Set(w, websec.Page)
	if strings.HasPrefix(s.cfg.PublicURL, "https://") {
		websec.HSTS(w)
	}
	// www.ghms.ng shows the same pages as ghms.ng: send it to the one
	// address, so search engines and shared links see one copy (T107).
	if s.wwwHost(r.Host) && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		http.Redirect(w, r, strings.TrimSuffix(s.cfg.PublicURL, "/")+r.URL.RequestURI(), http.StatusMovedPermanently)
		return
	}
	limit := int64(MaxBody)
	switch {
	case strings.HasPrefix(r.URL.Path, "/edge/v1/"):
		limit = MaxEdgeBody // change-log pushes from hotel PCs
	case r.URL.Path == "/owner/api/photos",
		strings.HasPrefix(r.URL.Path, "/owner/api/announcements/") && strings.HasSuffix(r.URL.Path, "/photo"): // T125: a post's photo
		limit = MaxPhotoUpload + 4096 // a photo for the booking page
	case strings.HasSuffix(r.URL.Path, "/api/v1/content/photos") && r.Method == http.MethodPost:
		limit = staffapi.MaxPhotoBody // T63: a photo from the staff app (made smaller by the app first)
	case r.URL.Path == "/signup/photo":
		limit = signupPhotoMax*MaxPhotoUpload + 64<<10 // photos at sign-up (T121): shrunk by the page, whole without script
	case r.URL.Path == "/admin/api/site/picture":
		limit = 8 << 20
	}
	if !websec.LimitBody(w, r, limit) {
		return
	}
	if slug, ok := s.subdomain(r.Host); ok {
		t, err := s.control.TenantBySlug(r.Context(), slug)
		if err != nil {
			s.page(w, http.StatusNotFound, "message", map[string]any{"Title": "Hotel not found", "Text": "Check the web address and try again."})
			return
		}
		// The hotel's own address (firsthotel.ghms.ng) also has its owner
		// login and dashboard, with the hotel's name and logo (T65).
		switch p := r.URL.Path; {
		case p == "/owner":
			http.Redirect(w, r, "/owner/", http.StatusFound)
			return
		case p == asset("hotel.css") || p == "/platform_web/logo.svg" || strings.HasPrefix(p, "/owner/") || strings.HasPrefix(p, "/fonts/") || strings.HasPrefix(p, "/h/"+t.Slug+"/"):
			s.mux.ServeHTTP(w, r)
			return
		}
		s.serveHotel(w, r, t, "", r.URL.Path)
		return
	}
	if _, pattern := s.mux.Handler(r); pattern == "" && pageAddress(r) {
		// A mistyped or old address on the platform got Go's plain-text
		// "404 page not found", with no way back (T166).
		s.noPage(w, r)
		return
	}
	s.mux.ServeHTTP(w, r)
}

// pageAddress is a request a person's browser makes for a page: not an API,
// a hotel PC's link, a dashboard's own routes or a file such as a picture,
// which keep a short answer.
func pageAddress(r *http.Request) bool {
	p := r.URL.Path
	if r.Method != http.MethodGet && r.Method != http.MethodHead || strings.Contains(path.Base(p), ".") {
		return false
	}
	for _, pre := range []string{"/api/", "/edge/", "/owner/", "/admin/", "/staff/", "/v1/"} {
		if strings.HasPrefix(p, pre) {
			return false
		}
	}
	return true
}

// wwwHost says whether the request came to www. in front of the platform's
// own address, when that address is where the site lives (PublicURL).
func (s *Server) wwwHost(hostport string) bool {
	host := strings.ToLower(hostport)
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = strings.ToLower(h)
	}
	if s.cfg.BaseDomain == "" || host != "www."+s.cfg.BaseDomain {
		return false
	}
	u, err := url.Parse(s.cfg.PublicURL)
	return err == nil && strings.EqualFold(u.Hostname(), s.cfg.BaseDomain)
}

// hostTenant is the hotel whose own address the request came to, if any.
func (s *Server) hostTenant(r *http.Request) (Tenant, bool) {
	slug, ok := s.subdomain(r.Host)
	if !ok {
		return Tenant{}, false
	}
	t, err := s.control.TenantBySlug(r.Context(), slug)
	return t, err == nil
}

func (s *Server) subdomain(hostport string) (string, bool) {
	host := strings.ToLower(hostport)
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = strings.ToLower(h)
	}
	suffix := "." + s.cfg.BaseDomain
	if s.cfg.BaseDomain == "" || !strings.HasSuffix(host, suffix) {
		return "", false
	}
	slug := strings.TrimSuffix(host, suffix)
	if slug == "" || strings.Contains(slug, ".") || slug == "www" {
		return "", false
	}
	return slug, true
}

// tlsAllow answers Caddy's on-demand TLS question (deploy/linux/Caddyfile):
// may it get a certificate for this name? Yes for the platform domain, its
// www name and every hotel's own address; no for anything else, so made-up
// names can't make the VPS ask for certificates. It reveals only whether a
// hotel address exists, which its page already shows.
func (s *Server) tlsAllow(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSuffix(r.URL.Query().Get("domain"), "."))
	ok := s.cfg.BaseDomain != "" && (name == s.cfg.BaseDomain || name == "www."+s.cfg.BaseDomain)
	if !ok {
		if slug, sub := s.subdomain(name); sub {
			_, err := s.control.TenantBySlug(r.Context(), slug)
			ok = err == nil
		}
	}
	if !ok {
		http.Error(w, "not a hotel address", http.StatusNotFound)
		return
	}
	w.Write([]byte("ok"))
}

// HotelURL is the public address of a hotel's page.
func (s *Server) HotelURL(slug string) string {
	if s.cfg.BaseDomain != "" && !strings.Contains(s.cfg.PublicURL, "localhost") && !strings.Contains(s.cfg.PublicURL, "127.0.0.1") {
		scheme := "https"
		if strings.HasPrefix(s.cfg.PublicURL, "http://") {
			scheme = "http"
		}
		return scheme + "://" + slug + "." + s.cfg.BaseDomain + "/"
	}
	return s.cfg.PublicURL + "/h/" + slug + "/"
}

// ---- helpers ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func readJSON(w http.ResponseWriter, r *http.Request, v any, limit int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return &hotel.Error{Code: "invalid", Msg: "bad JSON: " + err.Error()}
	}
	return nil
}

// statusFor maps business errors to HTTP status codes.
func statusFor(err error) int {
	switch hotel.CodeOf(err) {
	case "invalid", link.PairWrong, link.PairUsed, link.PairExpired:
		return http.StatusBadRequest
	case "not_found":
		return http.StatusNotFound
	case "sold_out", "conflict", "hold_lost", "bad_state", "not_held":
		return http.StatusConflict
	case "offline", "closed":
		return http.StatusServiceUnavailable
	case "timeout":
		return http.StatusGatewayTimeout
	}
	if errors.Is(err, context.Canceled) {
		return 499
	}
	return http.StatusInternalServerError
}

func (s *Server) writeErr(w http.ResponseWriter, err error) {
	status := statusFor(err)
	msg := err.Error()
	if status == http.StatusInternalServerError {
		s.log.Error("request failed", "err", err)
		msg = "something went wrong"
	}
	writeJSON(w, status, map[string]string{"code": hotel.CodeOf(err), "error": msg})
}

// Request size limits on the VPS. Handlers set tighter ones for their own
// JSON (a login is a few hundred bytes).
const (
	MaxBody     = 1 << 20  // anything a browser or Paystack sends
	MaxEdgeBody = 32 << 20 // a hotel PC's batch of changes
)

// Login limits: wrong passwords within LoginWindow.
const (
	LoginFailsPerIP      = 30
	LoginFailsPerAccount = 5
	LoginWindow          = 15 * time.Minute
)

// loginBlocked answers 429 when this address, or this owner's or admin's
// account, has had too many wrong passwords.
func (s *Server) loginBlocked(w http.ResponseWriter, r *http.Request, account string) bool {
	wait := max(s.ipFails.Wait("ip|"+s.network(r)), s.accountFails.Wait(account))
	if wait > 0 {
		websec.TooMany(w, wait)
		return true
	}
	return false
}

func (s *Server) loginFailed(r *http.Request, account string) {
	s.ipFails.Fail("ip|" + s.network(r))
	s.accountFails.Fail(account)
}

func accountKey(kind, email string) string {
	return kind + "|" + strings.ToLower(strings.TrimSpace(email))
}

// network is who a request counts as when tries are limited: the address, or
// for IPv6 the block it is in, which one visitor has all to themselves.
func (s *Server) network(r *http.Request) string { return auth.Network(s.clientIP(r)) }

func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.TrustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			return behindCloudflare(r, strings.TrimSpace(parts[len(parts)-1])) // T157
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return behindCloudflare(r, host)
}

// rateLimiter allows n events per window per key. It stops one visitor from
// holding every room with fake bookings.
type rateLimiter struct {
	mu     sync.Mutex
	n      int
	window time.Duration
	hits   map[string]*bucket
	swept  time.Time
}

const (
	limiterTidy = 10_000  // above this, forget old visitors now and then
	limiterMost = 100_000 // never remember more than this many
)

type bucket struct {
	start time.Time
	count int
}

func newRateLimiter(n int, window time.Duration) *rateLimiter {
	return &rateLimiter{n: n, window: window, hits: map[string]*bucket{}}
}

func (l *rateLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	// Once in a while, not at every request: with many new visitors at once
	// there is nothing to forget yet, and looking each time would hold up
	// everybody (T241).
	if len(l.hits) > limiterTidy && now.Sub(l.swept) > l.window/4 {
		l.swept = now
		for k, b := range l.hits {
			if now.Sub(b.start) > l.window {
				delete(l.hits, k)
			}
		}
	}
	b := l.hits[key]
	if b == nil || now.Sub(b.start) > l.window {
		if b == nil && len(l.hits) >= limiterMost {
			for k := range l.hits { // any one: the memory has an end
				delete(l.hits, k)
				break
			}
		}
		l.hits[key] = &bucket{start: now, count: 1}
		return true
	}
	b.count++
	return b.count <= l.n
}
