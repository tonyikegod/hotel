package cloud

import (
	"context"
	"strconv"
	"time"

	"hms/internal/hotel"
)

// closeLoop runs the automatic end-of-day close for hotels that have no
// server PC: their data lives here. Hotels with their own PC close the day
// there; the VPS never writes into their copy.
//
// One goroutine checks every hotel in turn. A check reads two settings, so
// a hotel that hasn't switched the automatic close on costs next to nothing.
func (s *Server) closeLoop(ctx context.Context) {
	tick := time.NewTicker(s.cfg.CloseEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		tenants, err := s.control.TenantsInMode(ctx, "cloud")
		if err != nil {
			continue
		}
		for _, t := range tenants {
			if ctx.Err() != nil {
				return
			}
			h, err := s.hotelDB(t)
			if err != nil {
				continue
			}
			done, err := h.AutoClose(ctx)
			if err != nil && ctx.Err() == nil {
				s.log.Error("automatic day close", "tenant", t.Slug, "err", err)
			}
			for _, c := range done {
				s.log.Info("day closed automatically", "tenant", t.Slug, "date", c.Date)
			}
		}
	}
}

// dayCloseLines adds the close of `date` to the morning summary: who closed
// it and when, and the guests the desk needs to look at.
func dayCloseLines(c hotel.DayClose) []string {
	who := "by " + c.ClosedBy
	if c.Automatic {
		who = "automatically"
	}
	at := c.CreatedAt
	if t, err := time.Parse(time.RFC3339, c.CreatedAt); err == nil {
		at = t.In(lagos()).Format("15:04")
	}
	lines := []string{"Day closed " + who + " at " + at + " (figures as closed)"}
	if len(c.NoShows) > 0 {
		lines = append(lines, "Marked as no-shows: "+guestNames(c.NoShows))
	}
	if len(c.NotArrived) > 0 {
		lines = append(lines, "Not arrived, still open: "+guestNames(c.NotArrived))
	}
	if len(c.Overstays) > 0 {
		lines = append(lines, "Still in after their departure date: "+guestNames(c.Overstays))
	}
	return lines
}

func guestNames(items []hotel.DayCloseItem) string {
	out := ""
	for i, it := range items {
		if i == 5 {
			return out + ", +" + strconv.Itoa(len(items)-5) + " more"
		}
		if i > 0 {
			out += ", "
		}
		out += it.Guest + " (room " + it.Room + ")"
	}
	return out
}
