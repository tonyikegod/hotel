package cloud

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// hotelStats are figures read from one hotel's database file.
type hotelStats struct {
	Rooms         int
	BookingsMonth int
	Err           string
}

// figures keeps hotel_figures up to date for the admin console. It works only
// when somebody is looking, so the console costs nothing otherwise (rule 13).
type figures struct {
	mu      sync.Mutex // held for a moment only, never while files are read
	at      time.Time  // when the last full look finished
	running chan struct{}
	broken  int // hotels whose file couldn't be read last time
}

const (
	figuresTTL     = 2 * time.Minute
	figuresReaders = 4 // files open at once
)

// lagosMonth returns the current month in Lagos as [from, to) in RFC 3339
// UTC, matching how created_at is stored.
func lagosMonth(now time.Time) (from, to, label string) {
	loc, err := time.LoadLocation("Africa/Lagos")
	if err != nil {
		loc = time.FixedZone("WAT", 3600)
	}
	l := now.In(loc)
	first := time.Date(l.Year(), l.Month(), 1, 0, 0, 0, 0, loc)
	return first.UTC().Format(time.RFC3339), first.AddDate(0, 1, 0).UTC().Format(time.RFC3339), first.Format("January 2006")
}

// figuresState is what the console says about how fresh the figures are.
type figuresState struct {
	At       string `json:"at"` // "" while they are counted for the first time
	Counting bool   `json:"counting"`
	Broken   int    `json:"broken"`
}

// lookAtFigures starts a new count if the last one is old. Only one runs at a
// time; everybody else reads what is there. With wait it returns when a count
// that began after the call is done, or the request ends.
func (s *Server) lookAtFigures(ctx context.Context, wait bool) figuresState {
	f := &s.figures
	f.mu.Lock()
	if wait && f.running != nil { // one that began earlier may have missed the newest change
		running := f.running
		f.mu.Unlock()
		select {
		case <-running:
		case <-ctx.Done():
			return figuresState{Counting: true}
		}
		f.mu.Lock()
	}
	if f.running == nil && (wait || time.Since(f.at) > figuresTTL) {
		done := make(chan struct{})
		f.running = done
		go func() { // not the request's context: a closed tab must not leave half a count
			ctx, cancel := context.WithTimeout(s.life, 10*time.Minute)
			defer cancel()
			broken, err := s.countFigures(ctx)
			if err != nil && ctx.Err() == nil {
				s.log.Error("counting hotel figures", "err", err)
			}
			f.mu.Lock()
			if err == nil {
				f.at, f.broken = time.Now(), broken
			}
			f.running = nil
			f.mu.Unlock()
			close(done)
		}()
	}
	running := f.running
	f.mu.Unlock()
	if running != nil && wait {
		select {
		case <-running:
		case <-ctx.Done():
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	st := figuresState{Counting: f.running != nil, Broken: f.broken}
	if !f.at.IsZero() {
		st.At = stamp(f.at)
	}
	return st
}

// countFigures reads the hotels whose file changed since the last look.
func (s *Server) countFigures(ctx context.Context) (broken int, err error) {
	from, to, _ := lagosMonth(s.now())
	type job struct {
		id   int64
		mark string
	}
	rows, err := s.control.db.QueryContext(ctx, `SELECT t.id, f.mark, f.month, f.err FROM tenants t LEFT JOIN hotel_figures f ON f.tenant_id=t.id`)
	if err != nil {
		return 0, err
	}
	var todo []job
	for rows.Next() {
		var id int64
		var mark, month, bad sql.NullString
		if err := rows.Scan(&id, &mark, &month, &bad); err != nil {
			rows.Close()
			return 0, err
		}
		if now := s.fileMark(id); !mark.Valid || bad.String != "" || mark.String != now || month.String != from {
			todo = append(todo, job{id, now})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	type result struct {
		job
		st hotelStats
	}
	jobs, results := make(chan job), make(chan result)
	var readers sync.WaitGroup
	for range figuresReaders {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for j := range jobs {
				results <- result{j, s.readHotelStats(ctx, j.id, from, to)}
			}
		}()
	}
	go func() {
		defer func() { close(jobs); readers.Wait(); close(results) }()
		for _, j := range todo {
			select {
			case jobs <- j:
			case <-ctx.Done():
				return
			}
		}
	}()
	// Saved in small groups, so no write holds the control database for long.
	var group []result
	save := func() error {
		if len(group) == 0 {
			return nil
		}
		tx, err := s.control.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for _, r := range group {
			if _, err := tx.Exec(`INSERT INTO hotel_figures(tenant_id,rooms,bookings,month,err,mark,read_at) VALUES(?,?,?,?,?,?,?)
			 ON CONFLICT(tenant_id) DO UPDATE SET rooms=excluded.rooms,bookings=excluded.bookings,month=excluded.month,err=excluded.err,mark=excluded.mark,read_at=excluded.read_at`,
				r.id, r.st.Rooms, r.st.BookingsMonth, from, r.st.Err, r.mark, stamp(s.now())); err != nil {
				return err
			}
		}
		group = group[:0]
		return tx.Commit()
	}
	for r := range results {
		if ctx.Err() != nil || err != nil {
			continue // a read that was cut off says nothing about the hotel
		}
		if r.st.Err != "" {
			broken++
		}
		if group = append(group, r); len(group) == 100 {
			err = save()
		}
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = save()
	}
	return broken, err
}

// fileMark changes whenever the hotel's file does. It opens nothing.
func (s *Server) fileMark(id int64) (mark string) {
	for _, end := range []string{"", "-wal"} {
		if st, err := os.Stat(s.hotelFile(id) + end); err == nil && st.Size() > 0 {
			mark += fmt.Sprintf("%d.%d ", st.ModTime().UnixNano(), st.Size())
		}
	}
	return mark
}

func (s *Server) hotelFile(id int64) string {
	return filepath.Join(s.cfg.DataDir, "tenants", fmt.Sprintf("%d.db", id))
}

// readHotelStats opens a short-lived connection to one hotel's file rather
// than the cached Hotel, so viewing the console does not leave 200 hotel
// databases open on the VPS (rule 13). WAL lets it read alongside writers.
func (s *Server) readHotelStats(ctx context.Context, id int64, from, to string) hotelStats {
	path := s.hotelFile(id)
	if _, err := os.Stat(path); err != nil {
		return hotelStats{} // never opened yet: no rooms, no bookings
	}
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return hotelStats{Err: err.Error()}
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var st hotelStats
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM rooms WHERE active = 1`).Scan(&st.Rooms); err != nil {
		return hotelStats{Err: "cannot read rooms"}
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM bookings
		WHERE created_at >= ? AND created_at < ? AND status NOT IN ('hold', 'cancelled')`, from, to).Scan(&st.BookingsMonth); err != nil {
		return hotelStats{Err: "cannot read bookings"}
	}
	return st
}

// noteSeen saves when a hotel PC last polled, at most every 10 minutes per
// hotel, so "last seen" survives a VPS restart without a write per poll.
func (s *Server) noteSeen(ctx context.Context, tenantID int64) {
	now := time.Now()
	s.seenMu.Lock()
	if s.seenSaved == nil {
		s.seenSaved = map[int64]time.Time{}
	}
	last, ok := s.seenSaved[tenantID]
	if ok && now.Sub(last) < 10*time.Minute {
		s.seenMu.Unlock()
		return
	}
	s.seenSaved[tenantID] = now
	s.seenMu.Unlock()
	if err := s.control.NoteSeen(ctx, tenantID, now); err != nil {
		s.log.Warn("saving last seen", "tenant", tenantID, "err", err)
	}
}

// lastSeen is the live time from the hub, or the saved one after a restart.
func (s *Server) lastSeen(t Tenant) time.Time {
	if ls := s.hub.LastSeen(t.ID); !ls.IsZero() {
		return ls
	}
	if t.LastSeenAt != "" {
		if ts, err := time.Parse(time.RFC3339, t.LastSeenAt); err == nil {
			return ts
		}
	}
	return time.Time{}
}
