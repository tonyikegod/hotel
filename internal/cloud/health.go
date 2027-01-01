package cloud

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"hms/internal/disk"
)

// System health for the admin console (T84): what would otherwise be noticed
// only when something is already lost. It looks when asked and once an hour,
// and tells the platform's Telegram when something turns bad.

type check struct {
	Name  string `json:"name"`
	State string `json:"state"` // ok, warn, bad or off
	Text  string `json:"text"`
}

func size(b int64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(b)/(1<<20))
	}
	return fmt.Sprintf("%d KB", b>>10)
}

func (s *Server) health(ctx context.Context) (list []check) {
	add := func(name, state, text string) { list = append(list, check{name, state, text}) }
	now := s.now()
	// A count that can't be read must not look like "none".
	count := func(db *sql.DB, to any, query string, args ...any) {
		if err := db.QueryRowContext(ctx, query, args...).Scan(to); err != nil {
			s.log.Error("health check", "err", err)
		}
	}

	if s.backups == nil {
		add("Nightly backup", "bad", "Switched off. Set HMS_BACKUP_DIR.")
	} else {
		b := s.backups.Status()
		switch {
		case b.LastOK.IsZero():
			state := "warn"
			if time.Since(s.startedAt) > 26*time.Hour {
				state = "bad"
			}
			add("Nightly backup", state, "None made yet. "+b.LastError)
		case now.Sub(b.LastOK) > 26*time.Hour:
			add("Nightly backup", "bad", "The last good one is from "+lagosTime(stamp(b.LastOK))+". "+b.LastError)
		default:
			text := "Last good one " + lagosTime(stamp(b.LastOK))
			if b.LastBytes > 0 {
				text += ", " + size(b.LastBytes)
			}
			add("Nightly backup", "ok", text+". Each copy is opened and checked as it is made.")
		}
		switch {
		case s.cfg.BackupS3 == nil:
			add("Copy away from the server", "warn", "Not set up. If the server is lost, its backups are lost with it.")
		case b.UploadError != "":
			add("Copy away from the server", "bad", b.UploadError)
		default:
			add("Copy away from the server", "ok", "On.")
		}
		if b.MediaError != "" {
			add("Photo backup", "warn", b.MediaError)
		}
	}

	if free, ok := disk.Free(s.cfg.DataDir); ok {
		state := "ok"
		if free < 1<<30 {
			state = "bad"
		} else if free < 5<<30 {
			state = "warn"
		}
		add("Space on the server", state, size(int64(free))+" free.")
	}

	start := time.Now()
	var tenants int
	err := s.control.db.QueryRowContext(ctx, `SELECT count(*) FROM tenants`).Scan(&tenants)
	took := time.Since(start)
	var used int64
	for _, f := range []string{"control.db", "guide/guide.db"} {
		if st, err := os.Stat(filepath.Join(s.cfg.DataDir, f)); err == nil {
			used += st.Size()
		}
	}
	switch {
	case err != nil:
		add("Database", "bad", err.Error())
	case took > 500*time.Millisecond:
		add("Database", "warn", fmt.Sprintf("Slow: %d ms to answer.", took.Milliseconds()))
	default:
		add("Database", "ok", "Answering. "+size(used)+" for the platform and the directory.")
	}

	list = append(list, s.computersCheck(ctx, now))
	list = append(list, s.guests.check(ctx, now))
	list = append(list, s.alerts.check(ctx, now))

	var stuck, refunds int
	count(s.control.db, &stuck, `SELECT count(*) FROM payments WHERE status='paid' AND updated_at<?`, stamp(now.Add(-time.Hour)))
	count(s.control.db, &refunds, `SELECT count(*) FROM payments WHERE status='refund_needed' AND refunded_kobo<amount_kobo`)
	var odd int
	count(s.control.db, &odd, `SELECT count(*) FROM payments WHERE problem!=''`)
	state := "ok"
	if stuck+refunds+odd > 0 {
		state = "warn"
	}
	add("Payments", state, fmt.Sprintf("%d paid but not yet confirmed by the hotel for over an hour, %d waiting for a refund, %d where the money doesn't fit.", stuck, refunds, odd))

	if at := s.billedAt.Load(); at > 0 || time.Since(s.startedAt) > 2*time.Hour {
		last := time.Unix(at, 0)
		if now.Sub(last) > 3*time.Hour {
			add("Subscriptions check", "bad", "Has not run for over 3 hours.")
		} else {
			add("Subscriptions check", "ok", "Ran "+lagosTime(stamp(last))+".")
		}
	}

	if d, err := s.control.CheckBilling(ctx); err != nil {
		add("Subscription records", "warn", "Could not be checked.")
	} else if d.total() > 0 {
		add("Subscription records", "warn", fmt.Sprintf("%d paid twice, %d paid but not shown on the bill, %d bills without their payment, %d card payments still unknown after 3 days, %d hotels behind their last payment. Look at Subscriptions, Failed payments.",
			d.PaidTwice, d.PaidNotShown, d.NoPayment, d.Unknown, d.Behind))
	} else {
		add("Subscription records", "ok", "Bills, payments and hotels agree.")
	}

	var lost int
	count(s.guide.DB, &lost, `SELECT count(*) FROM imports WHERE status='failed' AND finished_at>=?`, stamp(now.Add(-7*24*time.Hour)))
	if lost > 0 {
		add("Hotel imports", "warn", fmt.Sprintf("%d failed in the last 7 days. See Hotel guide, Imports.", lost))
	}

	var quiet int // a worker that stopped writing
	count(s.guide.DB, &quiet, `SELECT count(*) FROM imports WHERE status='running' AND beat_at<?`, stamp(now.Add(-10*time.Minute)))
	var running int
	count(s.guide.DB, &running, `SELECT count(*) FROM imports WHERE status='running'`)
	if quiet > 0 {
		add("Import worker", "warn", "An import has written nothing for 10 minutes. It goes on by itself from its last saved record within a few minutes. If it doesn't, look at hms-directory on the server.")
	} else if running > 0 {
		add("Import worker", "ok", "Working. See Import centre.")
	}
	list = append(list, s.loadChecks()...)

	n, _ := s.errs.since(time.Now().Add(-24 * time.Hour))
	switch {
	case n == 0:
		add("Errors", "ok", "None in the last 24 hours.")
	case n < 20:
		add("Errors", "warn", fmt.Sprintf("%d in the last 24 hours. See below.", n))
	default:
		add("Errors", "bad", fmt.Sprintf("%d in the last 24 hours. See below.", n))
	}
	return list
}

// switches are the features the server's settings turn on. They are changed
// on the server, not here, so nobody with a stolen login can open one.
func (s *Server) switches() []map[string]any {
	on := func(name string, v bool, how string) map[string]any {
		return map[string]any{"name": name, "on": v, "how": how}
	}
	return []map[string]any{
		on("Hotel directory, open to the public", guideOn(), "HMS_DIRECTORY"),
		on("Owners can claim a listed hotel", claimsOn(), "HMS_DIRECTORY_CLAIMS"),
		on("Invitations to listed hotels", invitesOn(), "HMS_DIRECTORY_INVITES"),
		on("Online card payments", s.cfg.Paystack.enabled(), "HMS_PAYSTACK_SECRET"),
		on("SMS", s.smsProvider().enabled(), "Integrations"),
		on("Email", s.emailProvider().enabled(), "Integrations"),
		on("Our own map", s.ourMap() != nil, "map file"),
		on("Sign-up test mode: codes on screen, hotels join free", s.signupTesting(), "HMS_SIGNUP_TEST"),
	}
}

func (s *Server) adminHealth(w http.ResponseWriter, r *http.Request, a Admin) {
	w.Header().Set("Cache-Control", "no-store")
	_, errs := s.errs.since(time.Time{})
	writeJSON(w, http.StatusOK, map[string]any{"system": s.system(r.Context()), "checks": s.health(r.Context()), "switches": s.switches(), "errors": errs, "started": stamp(s.startedAt), "build": assetBuild})
}

const (
	healthEvery = 5 * time.Minute  // how often the platform looks at itself
	healthFine  = 10 * time.Minute // how long something must be well again to say so
)

// healthLoop looks a minute after the start, then every few minutes, so a
// full disk or a stopped SMS account is told within minutes (T241).
func (s *Server) healthLoop(ctx context.Context) {
	wait := time.Minute
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = healthEvery
		s.watchHealth(ctx)
	}
}

// watchHealth tells the platform's owner when something turns bad, again
// once a day while it stays bad, and when it is over. What was told is kept
// in the database: a restart repeats nothing and forgets nothing. Nothing is
// called told until it is in the queue.
func (s *Server) watchHealth(ctx context.Context) {
	if b := s.bot(); b.chat == "" || !b.enabled() {
		return // nobody to tell
	}
	if err := s.tellHealth(ctx, s.health(ctx)); err != nil && ctx.Err() == nil {
		s.log.Error("health warnings", "err", err)
	}
}

func (s *Server) tellHealth(ctx context.Context, list []check) error {
	type row struct{ since, told, fine string }
	rows, err := s.control.db.QueryContext(ctx, `SELECT name,since,told_at,fine_at FROM health_told`)
	if err != nil {
		return err
	}
	defer rows.Close()
	told := map[string]row{}
	for rows.Next() {
		var name string
		var r row
		if err := rows.Scan(&name, &r.since, &r.told, &r.fine); err != nil {
			return err
		}
		told[name] = r
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	now := s.now()
	ago := func(at string) time.Duration {
		t, _ := time.Parse(time.RFC3339, at)
		return now.Sub(t)
	}
	set := func(query string, args ...any) error {
		_, err := s.control.db.ExecContext(ctx, query, args...)
		return err
	}
	for _, c := range list {
		if s.backups == nil && c.Name == "Nightly backup" { // off on purpose
			continue
		}
		was, known := told[c.Name]
		switch {
		case c.State == "bad" && (!known || ago(was.told) > 24*time.Hour):
			if !known {
				was.since = stamp(now)
			}
			if err := s.tellPlatformOnce("bad|"+c.Name+"|"+was.since+"|"+stamp(now), Brand()+" needs attention. "+c.Name+": "+c.Text); err != nil {
				return err
			}
			if err := set(`INSERT INTO health_told(name,since,told_at) VALUES(?1,?2,?3) ON CONFLICT(name) DO UPDATE SET told_at=?3,fine_at=''`, c.Name, was.since, stamp(now)); err != nil {
				return err
			}
		case c.State == "bad" && was.fine != "":
			if err := set(`UPDATE health_told SET fine_at='' WHERE name=?`, c.Name); err != nil {
				return err
			}
		case c.State != "bad" && known && was.fine == "":
			if err := set(`UPDATE health_told SET fine_at=? WHERE name=?`, stamp(now), c.Name); err != nil {
				return err
			}
		case c.State != "bad" && known && ago(was.fine) >= healthFine:
			if err := s.tellPlatformOnce("fine|"+c.Name+"|"+was.since, Brand()+": "+c.Name+" is no longer in trouble. "+c.Text); err != nil {
				return err
			}
			if err := set(`DELETE FROM health_told WHERE name=?`, c.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

// ---- errors, kept in memory for the console ----

type keptError struct {
	At   string `json:"at"`
	Text string `json:"text"`
	when time.Time
}

// keptErrors is the last 100 errors since the program started.
type keptErrors struct {
	sync.Mutex
	list []keptError
}

func (k *keptErrors) since(t time.Time) (n int, newest []keptError) {
	k.Lock()
	defer k.Unlock()
	newest = []keptError{}
	for i := len(k.list) - 1; i >= 0; i-- {
		if k.list[i].when.After(t) {
			n++
			newest = append(newest, k.list[i])
		}
	}
	return n, newest
}

// keepErrors passes every line on to the server's log, and keeps the errors.
type keepErrors struct {
	slog.Handler
	kept *keptErrors
}

func (h keepErrors) Handle(ctx context.Context, r slog.Record) error {
	if r.Level >= slog.LevelError {
		text := r.Message
		r.Attrs(func(a slog.Attr) bool {
			if a.Key != "stack" {
				text += " · " + a.Key + ": " + a.Value.String()
			}
			return true
		})
		h.kept.Lock()
		h.kept.list = append(h.kept.list, keptError{At: r.Time.UTC().Format(time.RFC3339), Text: clip(text, 300), when: r.Time})
		if n := len(h.kept.list); n > 100 {
			h.kept.list = h.kept.list[n-100:]
		}
		h.kept.Unlock()
	}
	return h.Handler.Handle(ctx, r)
}

func (h keepErrors) WithAttrs(a []slog.Attr) slog.Handler {
	return keepErrors{h.Handler.WithAttrs(a), h.kept}
}

func (h keepErrors) WithGroup(name string) slog.Handler {
	return keepErrors{h.Handler.WithGroup(name), h.kept}
}

// caught turns a crash in one request into an error page for that visitor
// and a line in the log, with the path but never the query, which may hold a
// search or a place.
func (s *Server) caught(w http.ResponseWriter, r *http.Request) {
	p := recover()
	if p == nil {
		return
	}
	if p == http.ErrAbortHandler {
		panic(p)
	}
	path := r.URL.Path
	if strings.HasPrefix(path, "/r/") || strings.HasPrefix(path, "/reset/") || strings.HasPrefix(path, "/review/") || strings.HasPrefix(path, "/stop/") || strings.Contains(path, "/pay/") || strings.Contains(path, "/receipt/") {
		path = path[:strings.LastIndex(path[:len(path)-1], "/")+1] + "…" // a private link
	}
	s.log.Error("a page crashed", "path", path, "why", fmt.Sprint(p), "stack", string(debug.Stack()))
	http.Error(w, "Something went wrong. Please try again.", http.StatusInternalServerError)
}
