package cloud

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"hms/internal/link"
)

// What a hotel's own computer says is wrong with it (T241). It says so in the
// poll it sends anyway, so nothing more is asked of it and an idle hotel costs
// nothing. Being connected isn't being well: a computer can answer every poll
// while its records have stopped reaching us.

// troubleText is each trouble in words: for the owner, and for the line that
// says it is over. A kind that isn't here is never kept or shown.
var troubleText = map[string]struct{ text, over string }{
	link.TroubleCopy: {"The hotel computer's records are not reaching ghms.ng, so this dashboard and its figures are behind. The hotel can go on working. Contact support.",
		"The hotel computer's records reach ghms.ng again. The dashboard is catching up."},
	link.TroubleBackup: {"The hotel computer has not made a backup for more than 2 days. On that computer open Setup, Backups & data, and press Back up now.",
		"The hotel computer has made a backup again."},
	link.TroubleDisk: {"The hotel computer's disk is nearly full. If it fills up, the hotel can't save new work. Delete files that aren't needed on that computer.",
		"The hotel computer has enough space again."},
}

// trouble is one trouble as the owner and the console see it.
type trouble struct {
	Kind  string `json:"kind"`
	Since string `json:"since"`
	Text  string `json:"text"`
}

// noteTroubles keeps what a poll says. It writes only when that changes.
func (s *Server) noteTroubles(ctx context.Context, t Tenant, said string) {
	var now []string
	if len(said) <= 100 {
		for _, k := range strings.Split(said, ",") {
			if _, ok := troubleText[k]; ok && !slices.Contains(now, k) {
				now = append(now, k)
			}
		}
	}
	slices.Sort(now)
	key := strings.Join(now, ",")
	s.seenMu.Lock()
	if s.troubled == nil {
		s.troubled = map[int64]string{}
	}
	was, known := s.troubled[t.ID]
	s.seenMu.Unlock()
	if known && was == key {
		return
	}
	if err := s.saveTroubles(ctx, t, now); err != nil {
		if ctx.Err() == nil {
			s.log.Error("hotel computer's troubles not kept", "hotel", t.Slug, "err", err)
		}
		return // the next poll tries again
	}
	s.seenMu.Lock()
	s.troubled[t.ID] = key
	s.seenMu.Unlock()
}

func (s *Server) saveTroubles(ctx context.Context, t Tenant, now []string) error {
	old, err := s.hotelTroubles(ctx, t.ID)
	if err != nil {
		return err
	}
	at := stamp(time.Now())
	for _, k := range now {
		if _, err := s.control.db.ExecContext(ctx, `INSERT INTO hotel_troubles(tenant_id,kind,since) VALUES(?,?,?) ON CONFLICT DO NOTHING`, t.ID, k, at); err != nil {
			return err
		}
	}
	for _, o := range old {
		if slices.Contains(now, o.Kind) {
			continue
		}
		if o.told {
			// Queued before the row goes, under a name of its own: stopping
			// between the two repeats nothing.
			if err := s.alertOnce(t, "hotel_pc", fmt.Sprintf("well|%d|%s|%s", t.ID, o.Kind, o.Since), troubleText[o.Kind].over); err != nil {
				return err
			}
		}
		if _, err := s.control.db.ExecContext(ctx, `DELETE FROM hotel_troubles WHERE tenant_id=? AND kind=?`, t.ID, o.Kind); err != nil {
			return err
		}
	}
	return nil
}

type keptTrouble struct {
	trouble
	tenant int64
	told   bool
}

// hotelTroubles lists a hotel's troubles, or everybody's when tenant is 0.
func (s *Server) hotelTroubles(ctx context.Context, tenant int64) ([]keptTrouble, error) {
	rows, err := s.control.db.QueryContext(ctx, `SELECT tenant_id,kind,since,told_at!='' FROM hotel_troubles WHERE ?1=0 OR tenant_id=?1 ORDER BY since,tenant_id,kind`, tenant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []keptTrouble
	for rows.Next() {
		var k keptTrouble
		if err := rows.Scan(&k.tenant, &k.Kind, &k.Since, &k.told); err != nil {
			return nil, err
		}
		k.Text = troubleText[k.Kind].text
		out = append(out, k)
	}
	return out, rows.Err()
}

// ownerTroubles is what the owner's dashboard shows.
func (s *Server) ownerTroubles(ctx context.Context, t Tenant) []trouble {
	out := []trouble{}
	if t.Mode != "edge" {
		return out
	}
	list, err := s.hotelTroubles(ctx, t.ID)
	if err != nil {
		s.log.Error("hotel computer's troubles", "hotel", t.Slug, "err", err)
	}
	for _, k := range list {
		out = append(out, k.trouble)
	}
	return out
}

// tellTroubles tells owners of troubles that have lasted as long as an outage
// has to (10 minutes), once each. A hotel that is offline is told of that
// instead.
func (s *Server) tellTroubles(ctx context.Context, tenants []Tenant) error {
	list, err := s.hotelTroubles(ctx, 0)
	if err != nil || len(list) == 0 {
		return err
	}
	by := map[int64]Tenant{}
	for _, t := range tenants {
		by[t.ID] = t
	}
	for _, k := range list {
		t, ok := by[k.tenant]
		since, err := time.Parse(time.RFC3339, k.Since)
		if k.told || !ok || t.Mode != "edge" || err != nil || time.Since(since) <= s.cfg.OfflineAlertAfter || !s.hub.Online(t.ID) {
			continue
		}
		if err := s.alertOnce(t, "hotel_pc", fmt.Sprintf("trouble|%d|%s|%s", t.ID, k.Kind, k.Since), k.Text); err != nil {
			return err
		}
		if _, err := s.control.db.ExecContext(ctx, `UPDATE hotel_troubles SET told_at=? WHERE tenant_id=? AND kind=? AND since=?`, stamp(time.Now()), k.tenant, k.Kind, k.Since); err != nil {
			return err
		}
	}
	return nil
}

// computersCheck is the line about hotels' own computers in System health.
func (s *Server) computersCheck(ctx context.Context, now time.Time) check {
	c := check{"Hotel computers", "ok", ""}
	tenants, err := s.control.TenantsInMode(ctx, "edge")
	if err != nil {
		return check{"Hotel computers", "warn", "Could not be checked."}
	}
	list, err := s.hotelTroubles(ctx, 0)
	if err != nil {
		return check{"Hotel computers", "warn", "Could not be checked."}
	}
	names, paired, on, gone := map[int64]string{}, 0, 0, []string{}
	for _, t := range tenants {
		names[t.ID] = t.Name
		seen := s.lastSeen(t)
		switch {
		case seen.IsZero():
			continue // never connected
		case s.hub.Online(t.ID):
			on++
		case now.Sub(seen) > 24*time.Hour:
			gone = append(gone, t.Name)
		}
		paired++
	}
	if paired == 0 {
		c.Text = "None connected yet."
		return c
	}
	c.Text = fmt.Sprintf("%d of %d connected.", on, paired)
	say := func(hotels []string, what string) {
		if len(hotels) == 0 {
			return
		}
		c.State = "warn"
		more := ""
		if n := len(hotels); n > 3 {
			hotels, more = hotels[:3], fmt.Sprintf(" and %d more", n-3)
		}
		c.Text += " " + what + ": " + strings.Join(hotels, ", ") + more + "."
	}
	say(gone, "Not heard from for over a day")
	kinds := map[string][]string{}
	for _, k := range list {
		if name := names[k.tenant]; name != "" {
			kinds[k.Kind] = append(kinds[k.Kind], name)
		}
	}
	say(kinds[link.TroubleCopy], "Records not reaching us")
	say(kinds[link.TroubleBackup], "No backup for 2 days")
	say(kinds[link.TroubleDisk], "Disk nearly full")
	return c
}
