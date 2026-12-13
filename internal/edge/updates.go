package edge

import (
	"context"
	"fmt"
	"hash/fnv"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"hms/internal/hotel"
	"hms/internal/update"
)

// updateTime is when this PC checks for updates (Lagos time). Unless the
// operator set HMS_UPDATE_TIME, each hotel gets its own minute between 02:00
// and 04:59, so 200 hotels don't all download from the VPS at once.
func (s *Server) updateTime(ctx context.Context) string {
	if s.cfg.UpdateTime != "" {
		return s.cfg.UpdateTime
	}
	_, token := s.linkConfig(ctx)
	return spreadTime(token)
}

func spreadTime(seed string) string {
	if seed == "" {
		return "03:30"
	}
	h := fnv.New32a()
	h.Write([]byte(seed))
	m := 2*60 + int(h.Sum32()%180)
	return fmt.Sprintf("%02d:%02d", m/60, m%60)
}

func (s *Server) updateLoop(ctx context.Context) {
	lagos := time.FixedZone("WAT", 3600)
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	last := ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			now := time.Now().In(lagos)
			if now.Format("15:04") != s.updateTime(ctx) || now.Format("2006-01-02") == last {
				continue
			}
			last = now.Format("2006-01-02")
			s.install(ctx, false)
			if s.restarting.Load() {
				s.cfg.Restart()
				return
			}
		}
	}
}

func (s *Server) install(ctx context.Context, manual bool) (string, error) {
	if !s.updating.TryLock() {
		return "An update check is already in progress", nil
	}
	defer s.updating.Unlock()
	base, token := s.linkConfig(ctx)
	if s.cfg.Restart == nil || update.Key() == nil || base == "" || token == "" {
		return "Updates need a paired PC running a signed build", nil
	}
	url := strings.TrimRight(base, "/") + update.Path + update.Target() + "?after=" + strconv.FormatUint(update.Current(), 10)
	// A release is about 25 MB: allow a slow hotel line (and waiting for a
	// free download slot on the VPS) plenty of time.
	b, err := update.Fetch(ctx, &http.Client{Timeout: 30 * time.Minute, Transport: s.client.Transport}, url, token)
	if err != nil {
		return "Cannot check now. The hotel will continue working.", err
	}
	if len(b) == 0 {
		return "Already up to date", nil
	}
	id, _, err := update.Verify(update.Key(), update.Target(), b)
	if err != nil || id <= update.Current() {
		return "Release signature or build number refused", update.ErrInvalid
	}
	if !manual {
		s.activity.Lock()
		defer s.activity.Unlock()
		open, err := s.Hotel.OpenCashShift(ctx)
		if err != nil || open {
			return "Cash shift open. Waiting for another night.", err
		}
	}
	if err := update.Write(filepath.Join(update.Folder(s.cfg.DataDir), "pending"), b, 0600); err != nil {
		return "Cannot save update", err
	}
	s.restarting.Store(true)
	if !manual {
		_ = s.Hotel.Audit(ctx, hotel.Actor{Name: "system"}, "update", "hotel PC", strconv.FormatUint(id, 10))
	}
	return "Update verified. The server is restarting.", nil
}
