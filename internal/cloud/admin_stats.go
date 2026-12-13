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

// hotelStats are figures read from each hotel's database for the admin
// console.
type hotelStats struct {
	Rooms         int
	BookingsMonth int
	Err           string
}

// statsCache holds hotelStats for every hotel. It is filled on demand when
// the admin console asks, from the request's own goroutine, and reused for
// statsTTL, so the console costs nothing while nobody is looking (rule 13).
type statsCache struct {
	mu    sync.Mutex
	at    time.Time
	month string
	stats map[int64]hotelStats
}

const statsTTL = 2 * time.Minute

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

// hotelStatsFor returns the stats of every hotel in ids, scanning their
// database files if the cache is stale or fresh is set.
func (s *Server) hotelStatsFor(ctx context.Context, ids []int64, fresh bool) (map[int64]hotelStats, time.Time) {
	c := &s.stats
	c.mu.Lock()
	defer c.mu.Unlock()
	from, to, month := lagosMonth(time.Now())
	if !fresh && c.stats != nil && c.month == month && time.Since(c.at) < statsTTL {
		missing := false
		for _, id := range ids {
			if _, ok := c.stats[id]; !ok {
				missing = true
				break
			}
		}
		if !missing {
			return c.stats, c.at
		}
	}
	stats := make(map[int64]hotelStats, len(ids))
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		stats[id] = s.readHotelStats(ctx, id, from, to)
	}
	c.stats, c.at, c.month = stats, time.Now(), month
	return stats, c.at
}

// readHotelStats opens a short-lived connection to one hotel's file rather
// than the cached Hotel, so viewing the console does not leave 200 hotel
// databases open on the VPS (rule 13). WAL lets it read alongside writers.
func (s *Server) readHotelStats(ctx context.Context, id int64, from, to string) hotelStats {
	path := filepath.Join(s.cfg.DataDir, "tenants", fmt.Sprintf("%d.db", id))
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
