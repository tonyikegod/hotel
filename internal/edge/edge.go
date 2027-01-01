// Package edge is the server that runs at the hotel. It is the source of
// truth for that hotel: it works with no internet, and while it is online it
// keeps the VPS copy up to date and answers online booking requests.
package edge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"hms/internal/auth"
	"hms/internal/hotel"
	"hms/internal/link"
	"hms/internal/staffapi"
	"hms/internal/update"
)

// Config for a hotel server.
type Config struct {
	Restart    func()
	UpdateTime string
	DataDir    string
	Listen     string // actual staff server listen address
	// CloudURL is the platform, e.g. https://ghms.ng. It is saved at
	// pairing time, so it only needs to be given once.
	CloudURL string
	// PairCode is the one-time code from signup (or the owner dashboard).
	PairCode string
	// Restore fills this (empty) machine from the VPS copy after pairing:
	// for replacing a hotel PC that died or was stolen.
	Restore bool
	// Label names this machine in the owner's dashboard.
	Label string
	// AdminPassword for the first staff account; random if empty.
	AdminPassword string
	// HoldTTL is how long an online hold keeps a room while the guest pays.
	HoldTTL time.Duration
	// PollWait must match the VPS (default link.PollWait).
	PollWait time.Duration
	// Client is the HTTP client for the VPS (default has sensible timeouts).
	Client *http.Client

	// Power control: switch-off delay after check-out (default 2 minutes),
	// how often to check empty rooms (default 10 minutes), and the device
	// port (default 6668; tests change it).
	PowerOffDelay   time.Duration
	PowerSweepEvery time.Duration
	// PowerHealthEvery controls read-only checks between energy/tamper sweeps.
	// Defaults to 15s; an explicit PowerSweepEvery keeps the old cadence unless set.
	PowerHealthEvery time.Duration
	// CleaningAllowance is how long housekeeping's cleaning power stays on
	// in an empty room (default 30 minutes, T31).
	CleaningAllowance time.Duration
	// ScheduleEvery is how often power schedules are looked at (default 30s, T32).
	ScheduleEvery time.Duration
	TuyaPort      int

	// BackupDir receives a nightly copy of hotel.db (BackupDir/YYYY-MM-DD/);
	// empty turns nightly backups off ("Back up now" to a chosen folder
	// still works). BackupAt is the time after Lagos midnight (default 03:00).
	BackupDir string
	BackupAt  time.Duration
	// CloseEvery is how often the automatic end-of-day close is checked
	// (default 1 minute). It only does anything when the hotel switched it on.
	CloseEvery time.Duration
}

// Server is the hotel server.
type Server struct {
	updating   sync.Mutex
	activity   sync.RWMutex
	restarting atomic.Bool
	cfg        Config
	Hotel      *hotel.Hotel
	signer     *auth.Signer
	client     *http.Client
	log        *slog.Logger
	api        *staffapi.API
	power      *power
	backup     *backups
	notify     chan struct{}

	// GeneratedPassword is set when the first admin password was generated
	// and must be shown to the person installing the system.
	GeneratedPassword string
	// AdminName is who signs in first after a restore, when the hotel's
	// admin isn't called "admin".
	AdminName string

	mu         sync.Mutex
	lastPollOK time.Time
	helpCount  helpCount // guesthelp.go (T190)
	linkErr    string
	// syncBlocked says why uploads to the VPS are stopped. Unlike linkErr,
	// a successful poll does not clear it: the problem is with the data,
	// not the connection, so staff must keep seeing it.
	syncBlocked string
	pushedSeq   int64
	troubles    troubles
}

// New opens the hotel database, creates the first admin and, when given a
// pairing code, pairs with the VPS.
func New(ctx context.Context, cfg Config) (*Server, error) {
	if cfg.HoldTTL == 0 {
		cfg.HoldTTL = 15 * time.Minute
	}
	if cfg.PollWait == 0 {
		cfg.PollWait = link.PollWait
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: cfg.PollWait + 20*time.Second}
	}
	if cfg.Label == "" {
		cfg.Label, _ = os.Hostname()
	}
	if cfg.AdminPassword != "" {
		if err := auth.PasswordRule(cfg.AdminPassword); err != nil {
			return nil, why(WhyPassword, err)
		}
	}
	_, noDir := os.Stat(cfg.DataDir)
	_, noData := os.Stat(filepath.Join(cfg.DataDir, "hotel.db"))
	if err := os.MkdirAll(cfg.DataDir, 0o750); err != nil {
		return nil, err
	}
	h, err := hotel.Open(filepath.Join(cfg.DataDir, "hotel.db"))
	if err != nil {
		return nil, err
	}
	if cfg.PowerOffDelay == 0 {
		cfg.PowerOffDelay = 2 * time.Minute
	}
	if cfg.CloseEvery == 0 {
		cfg.CloseEvery = time.Minute
	}
	if cfg.PowerHealthEvery <= 0 {
		cfg.PowerHealthEvery = cfg.PowerSweepEvery
		if cfg.PowerHealthEvery <= 0 {
			cfg.PowerHealthEvery = 15 * time.Second
		}
	}
	if cfg.PowerSweepEvery <= 0 {
		cfg.PowerSweepEvery = 10 * time.Minute
	}
	if cfg.ScheduleEvery == 0 {
		cfg.ScheduleEvery = 30 * time.Second
	}
	if cfg.CleaningAllowance == 0 {
		cfg.CleaningAllowance = 30 * time.Minute
	}
	s := &Server{cfg: cfg, Hotel: h, client: cfg.Client, log: slog.Default(), notify: make(chan struct{}, 1)}
	s.power = newPower(s, cfg.PowerOffDelay, cfg.CleaningAllowance)
	s.backup = newBackups(s)
	h.OnChange = s.kick
	h.OnRoomEvent = s.power.roomEvent

	// Session secret: generated once, kept only on this machine.
	secret, err := h.Meta(ctx, "session_secret")
	if err != nil {
		return nil, err
	}
	if secret == "" {
		secret = auth.RandomToken(32)
		if err := h.SetMeta(ctx, "session_secret", secret); err != nil {
			return nil, err
		}
	}
	if s.signer, err = auth.NewSigner(secret); err != nil {
		return nil, err
	}

	pw := cfg.AdminPassword
	if n, err := h.StaffCount(ctx); err != nil {
		return nil, err
	} else if n == 0 {
		if pw == "" {
			pw = auth.RandomToken(9)
			s.GeneratedPassword = pw
		}
		id, err := h.CreateStaff(ctx, "admin", pw, "admin")
		if err == nil && cfg.AdminPassword == "" {
			// A generated password is shown once on screen: replace it at first login.
			err = h.RequirePasswordChange(ctx, id)
		}
		if err != nil {
			return nil, fmt.Errorf("create admin: %w", err)
		}
	}

	if cfg.PairCode != "" {
		if cfg.CloudURL == "" {
			return nil, errors.New("-cloud is required with -pair")
		}
		if cfg.Restore {
			// Look before the code is spent: it works once.
			if used, err := h.HasRecords(ctx); err != nil {
				return nil, err
			} else if used {
				h.Close()
				return nil, why(WhyDataInUse, errors.New("restore failed: this computer already has hotel data; restore into a new, empty data folder"))
			}
		}
		if err := s.pair(ctx); err != nil {
			if os.IsNotExist(noData) {
				forget(cfg.DataDir, h, os.IsNotExist(noDir))
			} else {
				h.Close()
			}
			return nil, fmt.Errorf("pairing failed: %w", err)
		}
		if err := s.fill(ctx, pw); err != nil {
			return nil, err
		}
	} else if half, err := h.Meta(ctx, hotel.MetaRestoring); err != nil {
		return nil, err
	} else if half != "" {
		// Connected, but the records had not all come: carry on from there
		// with the token it already has.
		if err := s.fill(ctx, cfg.AdminPassword); err != nil {
			return nil, err
		}
	} else if cfg.Restore {
		return nil, errors.New("-restore needs -cloud and a new -pair code from the owner dashboard")
	}
	// Settings moved into the shared profile by migration 0014 reach the VPS
	// copy once. This runs after any restore, which needs an empty change log.
	if err := h.LogProfileOnce(ctx); err != nil {
		return nil, fmt.Errorf("hotel profile: %w", err)
	}
	s.routes()
	return s, nil
}

// fill brings the hotel's records from the VPS copy, when this computer
// replaces one that broke. Staff passwords are never in that copy, so an
// admin of the hotel gets the password chosen here.
func (s *Server) fill(ctx context.Context, password string) error {
	half, err := s.Hotel.Meta(ctx, hotel.MetaRestoring)
	if err != nil || half == "" {
		return err
	}
	// They come in one piece or not at all, so if some are here all are.
	if here, err := s.Hotel.HasRecords(ctx); err != nil {
		return err
	} else if !here {
		if err := s.restore(ctx); err != nil {
			s.Hotel.Close()
			return why(WhyRestore, fmt.Errorf("restore failed: %w", err))
		}
	}
	if s.AdminName, err = s.Hotel.GiveAdminPassword(ctx, password); err != nil {
		return fmt.Errorf("admin after the restore: %w", err)
	}
	return s.Hotel.SetMeta(ctx, hotel.MetaRestoring, "")
}

// Close closes the database.
func (s *Server) Close() error { return s.Hotel.Close() }

// ServeHTTP serves the staff app on the hotel network.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.activity.RLock()
	defer s.activity.RUnlock()
	if r.URL.Path == "/healthz" && r.Method == http.MethodGet {
		// For setup: this port is answered by us, and by which build.
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"app":"ghms","build":%d}`, update.Current())
		return
	}
	if s.restarting.Load() {
		http.Error(w, "Restarting", http.StatusServiceUnavailable)
		return
	}
	s.api.ServeHTTP(w, r)
}

// Start runs the background work: hold expiry always; and, once paired,
// the poll loop (online bookings + presence) and the push loop (VPS copy).
func (s *Server) Start(ctx context.Context) {
	startDiscovery(ctx, s.cfg.Listen)
	if s.cfg.Restart != nil {
		go s.updateLoop(ctx)
	}
	go s.expiryLoop(ctx)
	go s.closeLoop(ctx)
	for _, port := range []int{6666, 6667, 7000} {
		go s.power.listen(ctx, port)
	}
	go s.power.monitorLoop(ctx, s.cfg.PowerSweepEvery, s.cfg.PowerHealthEvery)
	go s.power.scheduleLoop(ctx, s.cfg.ScheduleEvery)
	go s.backup.loop(ctx)
	if url, token := s.linkConfig(ctx); url != "" && token != "" {
		go s.pollLoop(ctx)
		go s.pushLoop(ctx)
	} else {
		s.log.Info("not paired with the cloud: running offline-only, online booking is off")
	}
}

func (s *Server) kick() {
	select {
	case s.notify <- struct{}{}:
	default:
	}
}

// closeLoop runs the automatic end-of-day close, when the hotel has it on.
// Each close is pushed to the VPS like any other change, and the owner's
// morning summary then uses its figures.
func (s *Server) closeLoop(ctx context.Context) {
	t := time.NewTicker(s.cfg.CloseEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		done, err := s.Hotel.AutoClose(ctx)
		if err != nil && ctx.Err() == nil {
			s.log.Error("automatic day close", "err", err)
		}
		for _, c := range done {
			s.log.Info("day closed automatically", "date", c.Date, "not_arrived", len(c.NotArrived))
		}
		if len(done) > 0 {
			s.kick()
		}
	}
}

func (s *Server) expiryLoop(ctx context.Context) {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		if n, err := s.Hotel.ExpireHolds(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("expire holds", "err", err)
		} else if n > 0 {
			s.log.Info("expired online holds", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Online reports whether the VPS can currently reach this hotel.
func (s *Server) Online() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.lastPollOK.IsZero() && time.Since(s.lastPollOK) < link.Lease
}
