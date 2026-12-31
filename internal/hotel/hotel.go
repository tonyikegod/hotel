// Package hotel is the core of one hotel: rooms, bookings, holds, reports and
// the change log. The same code runs on the hotel's own server (edge mode)
// and on the VPS (cloud-only hotels, and replicas of edge hotels).
package hotel

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"hms/internal/store"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Hotel wraps one hotel's SQLite database.
type Hotel struct {
	db *sql.DB
	// mu serialises writes. "Is the room free?" and "book it" must happen as
	// one step, and SQLite allows one writer per file anyway.
	mu sync.Mutex
	// grantMu keeps staff, role and permission changes one at a time, each
	// checked against the changer's permissions as they are at that moment
	// (T94). Taken before mu, never while holding it.
	grantMu sync.Mutex

	// Now is the clock (replaceable in tests).
	Now func() time.Time
	// Location is the hotel's time zone, used to decide what "today" is.
	Location *time.Location
	// OnChange, if set, is called after every commit: a change made here, or
	// one received from the hotel PC. It must return at once.
	OnChange func()
	// OnRoomEvent, if set, is called after a guest checks in ("check_in") or
	// out ("check_out"). The hotel server uses it to switch room power.
	OnRoomEvent func(roomID int64, event string)
	// OnEvent, if set, is called after a commit that recorded an event (see
	// events.go). The VPS uses it to send alerts for cloud-only hotels.
	OnEvent func()
	idle    atomic.Int64 // connections kept between requests (KeepIdle)
	restMu  sync.Mutex
	// closeNext is when AutoClose has something to look at again, so the
	// check once a minute doesn't open the file each time (T104). Kept in
	// memory only; zero means look now.
	closeMu   sync.Mutex
	closeNext time.Time
	closeSeq  int // counts changes of the day-close settings
	// eventPending is set (under mu) by event() during a write.
	eventPending bool
}

func (h *Hotel) roomEvent(roomID int64, event string) {
	if h.OnRoomEvent != nil && roomID != 0 {
		go h.OnRoomEvent(roomID, event)
	}
}

// Open opens or creates a hotel database and applies migrations.
func Open(path string) (*Hotel, error) {
	db, err := store.Open(path)
	if err != nil {
		return nil, err
	}
	return ready(db)
}

// OpenSmall is Open for a server that has many hotels open at once: a
// smaller page cache, and one connection kept between requests (T104).
func OpenSmall(path string) (*Hotel, error) {
	db, err := store.OpenSmall(path)
	if err != nil {
		return nil, err
	}
	h, err := ready(db)
	if err == nil {
		h.KeepIdle(1)
	}
	return h, err
}

// ready brings the database up to date and wraps it.
func ready(db *sql.DB) (*Hotel, error) {
	sub, err := fs.Sub(migrationsFS, "migrations")
	if err != nil {
		db.Close()
		return nil, err
	}
	if err := store.Migrate(db, sub); err != nil {
		db.Close()
		return nil, err
	}
	loc, err := time.LoadLocation("Africa/Lagos")
	if err != nil {
		loc = time.UTC
	}
	h := &Hotel{db: db, Now: time.Now, Location: loc}
	if err := h.logBackfills(); err != nil {
		db.Close()
		return nil, err
	}
	return h, nil
}

// Close closes the database.
func (h *Hotel) Close() error { return h.db.Close() }

// KeepIdle sets how many unused connections stay open between requests.
func (h *Hotel) KeepIdle(n int) {
	h.idle.Store(int64(n))
	h.db.SetMaxIdleConns(n)
}

// Rest closes the connections nobody is using, and with the last of them the
// file and its memory. Work that is running keeps its connection; the next
// call opens one again. Safe at any time, from any goroutine (T104).
func (h *Hotel) Rest() {
	h.restMu.Lock()
	defer h.restMu.Unlock()
	h.db.SetMaxIdleConns(-1)
	h.db.SetMaxIdleConns(int(max(h.idle.Load(), 1)))
}

// Conns is how many connections are open now, in use or not.
func (h *Hotel) Conns() int { return h.db.Stats().OpenConnections }

// Error is a business-rule error with a stable code that can cross the
// network between the VPS and the hotel server.
type Error struct {
	Code string
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

// Is matches on Code, so errors.Is(err, ErrInvalid) works for any message.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.Code == e.Code
}

var (
	ErrInvalid  = &Error{"invalid", "invalid request"}
	ErrNotFound = &Error{"not_found", "not found"}
	ErrSoldOut  = &Error{"sold_out", "no room of that type is free for those dates"}
	ErrConflict = &Error{"conflict", "that room is already booked for those dates"}
	ErrNotHeld  = &Error{"not_held", "booking is not on hold"}
	ErrHoldLost = &Error{"hold_lost", "the hold expired and the room was taken; refund needed"}
	ErrBadState = &Error{"bad_state", "booking cannot change to that status"}
	ErrClosed   = &Error{"closed", "online booking is switched off for this hotel"}
)

func invalid(format string, a ...any) error {
	return &Error{"invalid", fmt.Sprintf(format, a...)}
}

// CodeOf returns the business error code of err, or "internal".
func CodeOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return "internal"
}

// FromCode rebuilds an error received over the network.
func FromCode(code, msg string) error {
	return &Error{Code: code, Msg: msg}
}

// write runs fn in a transaction while holding the write lock.
func (h *Hotel) write(ctx context.Context, fn func(tx *sql.Tx) error) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		h.eventPending = false
		return err
	}
	if err := tx.Commit(); err != nil {
		h.eventPending = false
		return err
	}
	if h.OnChange != nil {
		h.OnChange()
	}
	if h.eventPending {
		h.eventPending = false
		if h.OnEvent != nil {
			h.OnEvent()
		}
	}
	return nil
}

// reading opens a transaction that only reads: one steady picture of the
// records for a report made of several queries. It must be read-only, since
// any other transaction takes the hotel's one place to write as it begins
// (see _txlock in internal/store): a long report opened that way kept the
// front desk waiting, and past ten seconds its saves failed (T237).
func (h *Hotel) reading(ctx context.Context) (*sql.Tx, error) {
	return h.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
}

func (h *Hotel) now() time.Time { return h.Now().UTC().Truncate(time.Second) }

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339) }

const dateLayout = "2006-01-02"

// Today is the hotel's local date.
func (h *Hotel) Today() string { return h.Now().In(h.Location).Format(dateLayout) }

// stay validates a check-in/check-out pair and returns the number of nights.
func (h *Hotel) stay(in, out string, noPast bool) (int, error) {
	ci, err := time.Parse(dateLayout, in)
	if err != nil {
		return 0, invalid("check-in must be a date like 2026-01-31")
	}
	co, err := time.Parse(dateLayout, out)
	if err != nil {
		return 0, invalid("check-out must be a date like 2026-01-31")
	}
	if !co.After(ci) {
		return 0, invalid("check-out must be after check-in")
	}
	nights := int(co.Sub(ci).Hours() / 24)
	if nights > 365 {
		return 0, invalid("a stay can be at most 365 nights")
	}
	if noPast && in < h.Today() {
		return 0, invalid("check-in cannot be in the past")
	}
	return nights, nil
}

// Meta reads a key from the meta table ("" if missing).
func (h *Hotel) Meta(ctx context.Context, key string) (string, error) {
	var v string
	err := h.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetMeta writes a key to the meta table. Meta is local and never replicated.
func (h *Hotel) SetMeta(ctx context.Context, key, value string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := h.db.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	if strings.HasPrefix(key, "day_close_") {
		h.closeMu.Lock() // AutoClose looks at the new setting at once
		h.closeNext = time.Time{}
		h.closeSeq++
		h.closeMu.Unlock()
	}
	return err
}

func setMetaTx(tx *sql.Tx, key, value string) error {
	_, err := tx.Exec(`INSERT INTO meta (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// Readable booking references, without look-alike characters (0/O, 1/I).
const refAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

func newRef(tx *sql.Tx) (string, error) { return newCode(tx, "BK-", "bookings") }

func newCode(tx *sql.Tx, prefix, table string) (string, error) {
	for range 10 {
		b := make([]byte, 6)
		rand.Read(b)
		for i := range b {
			b[i] = refAlphabet[int(b[i])%len(refAlphabet)]
		}
		ref := prefix + string(b)
		var one int
		err := tx.QueryRow(`SELECT 1 FROM `+table+` WHERE ref = ?`, ref).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return ref, nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", errors.New("could not generate a unique booking reference")
}
