package cloud

import (
	"context"
	"fmt"
	"hms/internal/auth"
	"hms/internal/hotel"
	"hms/internal/link"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Parse complete all-day calendar snapshots only. iTIP scheduling messages
// (CANCEL, REQUEST, REPLY…) may contain only some events, so they must never
// replace the saved feed. METHOD:PUBLISH is different: Google Calendar and
// other ordinary exports put it on the whole calendar at a calendar's address.
// Refusing those would stop new bookings elsewhere from blocking the room.
// Unsupported or incomplete input leaves every previous block in force.
func readCalendar(data string) ([]hotel.Block, error) {
	const maxEvents = 2000
	invalid := bad("invalid or unsupported calendar")
	if len(data) > 1<<20 {
		return nil, invalid
	}
	data = strings.TrimPrefix(data, "\ufeff")
	data = strings.ReplaceAll(data, "\r\n", "\n")
	if strings.ContainsRune(data, '\r') || strings.ContainsRune(data, 0) {
		return nil, invalid
	}
	// Unfold content lines before interpreting properties (RFC 5545).
	data = strings.NewReplacer("\n ", "", "\n\t", "").Replace(strings.Trim(data, "\n"))
	lines := strings.Split(data, "\n")
	if len(lines) < 3 || !strings.EqualFold(lines[0], "BEGIN:VCALENDAR") || !strings.EqualFold(lines[len(lines)-1], "END:VCALENDAR") {
		return nil, invalid
	}
	var events []hotel.Block
	var item hotel.Block
	var version, method, inside, zone bool
	var count int
	var status, transparency string
	seen := make(map[string]bool)
	for _, line := range lines[1 : len(lines)-1] {
		if line == "" {
			continue
		}
		p, value, ok := strings.Cut(line, ":")
		if !ok || p == "" {
			return nil, invalid
		}
		name, params, hasParams := strings.Cut(p, ";")
		name = strings.ToUpper(name)
		if name == "" {
			return nil, invalid
		}
		// Time zone rules come with many exports and say nothing about whole days.
		if zone {
			zone = name != "END" || !strings.EqualFold(value, "VTIMEZONE")
			continue
		}
		if name == "BEGIN" && !inside && !hasParams && strings.EqualFold(value, "VTIMEZONE") {
			zone = true
			continue
		}
		switch name {
		case "BEGIN":
			if inside || hasParams || !strings.EqualFold(value, "VEVENT") || count >= maxEvents {
				return nil, invalid
			}
			count++
			inside = true
			item = hotel.Block{}
			status, transparency = "", ""
		case "END":
			if !inside || hasParams || !strings.EqualFold(value, "VEVENT") {
				return nil, invalid
			}
			inside = false
			// Validate cancelled events too. An incomplete cancellation or a
			// duplicate UID is not evidence that other reservations vanished.
			if item.UID == "" || item.Start == "" || item.End <= item.Start || seen[item.UID] {
				return nil, invalid
			}
			seen[item.UID] = true
			if status != "CANCELLED" {
				events = append(events, item)
			}
		case "VERSION":
			if inside || version || hasParams || value != "2.0" {
				return nil, invalid
			}
			version = true
		case "METHOD":
			// Any other method is a message about some events, not a snapshot.
			if inside || method || hasParams || !strings.EqualFold(value, "PUBLISH") {
				return nil, invalid
			}
			method = true
		case "RRULE", "RDATE", "EXDATE", "EXRULE", "RECURRENCE-ID", "DURATION":
			return nil, invalid
		case "STATUS":
			if !inside || status != "" || hasParams {
				return nil, invalid
			}
			status = strings.ToUpper(value)
			if status != "CANCELLED" && status != "CONFIRMED" && status != "TENTATIVE" {
				return nil, invalid
			}
		case "TRANSP":
			// Whole-day events are often exported as TRANSPARENT ("free"), also
			// by booking tools. The dates still block, as they always have here:
			// a blocked day can be opened again, a room sold twice can't.
			if !inside || transparency != "" || hasParams || !strings.EqualFold(value, "OPAQUE") && !strings.EqualFold(value, "TRANSPARENT") {
				return nil, invalid
			}
			transparency = value
		case "UID":
			if !inside || strings.TrimSpace(value) == "" || item.UID != "" {
				return nil, invalid
			}
			item.UID = auth.HashToken(value)
		case "DTSTART", "DTEND":
			// Some existing exports omit VALUE=DATE. Accept the same
			// unambiguous eight-digit date, but not TZID or another type.
			if !inside || hasParams && !strings.EqualFold(params, "VALUE=DATE") {
				return nil, invalid
			}
			d, err := time.Parse("20060102", value)
			if err != nil {
				return nil, invalid
			}
			if name == "DTSTART" {
				if item.Start != "" {
					return nil, invalid
				}
				item.Start = d.Format("2006-01-02")
			} else {
				if item.End != "" {
					return nil, invalid
				}
				item.End = d.Format("2006-01-02")
			}
		}
	}
	if inside || zone || !version {
		return nil, invalid
	}
	return events, nil
}

type calendarFeed struct {
	ID       int64  `json:"id"`
	TenantID int64  `json:"-"`
	RoomID   int64  `json:"room_id"`
	Channel  string `json:"channel"`
	URL      string `json:"-"`
	Status   string `json:"status"`
}

func (s *Server) ownerCalendars(w http.ResponseWriter, r *http.Request, t Tenant) {
	ctx := r.Context()
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	rooms, err := h.ListRooms(ctx)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == "GET" {
		rows, err := s.control.db.QueryContext(ctx, "SELECT id,room_id,channel,status FROM calendar_feeds WHERE tenant_id=? ORDER BY room_id,channel LIMIT 2000", t.ID)
		if err != nil {
			s.writeErr(w, err)
			return
		}
		defer rows.Close()
		feeds := []calendarFeed{}
		for rows.Next() {
			var f calendarFeed
			if err := rows.Scan(&f.ID, &f.RoomID, &f.Channel, &f.Status); err != nil {
				s.writeErr(w, err)
				return
			}
			feeds = append(feeds, f)
		}
		if err := rows.Err(); err != nil {
			s.writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"rooms": rooms, "feeds": feeds})
		return
	}
	var req struct {
		RoomID         int64 `json:"room_id"`
		Channel, URL   string
		Rotate, Remove bool
	}
	if err := readJSON(w, r, &req, 8<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	valid := false
	for _, room := range rooms {
		if room.ID == req.RoomID {
			valid = true
			break
		}
	}
	if !valid {
		s.writeErr(w, bad("choose a room"))
		return
	}
	if req.Rotate {
		token := auth.RandomToken(32)
		_, err = s.control.db.ExecContext(ctx, `INSERT INTO calendar_exports(tenant_id,room_id,token_hash,updated_at) VALUES(?,?,?,?) ON CONFLICT(tenant_id,room_id) DO UPDATE SET token_hash=excluded.token_hash,updated_at=excluded.updated_at`, t.ID, req.RoomID, auth.HashToken(token), s.control.ts())
		if err != nil {
			s.writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]string{"link": s.cfg.PublicURL + "/calendar/" + token + ".ics"})
		return
	}
	if !hotel.ValidChannel(req.Channel) {
		s.writeErr(w, bad("choose the booking site"))
		return
	}
	if req.Remove {
		_, err = s.control.db.ExecContext(ctx, `UPDATE calendar_feeds SET url='',status='Removal pending',updated_at=? WHERE tenant_id=? AND room_id=? AND channel=?`, s.control.ts(), t.ID, req.RoomID, req.Channel)
	} else {
		u, e := url.Parse(req.URL)
		if e != nil || u.User != nil || u.Hostname() == "" || u.Scheme != "https" || s.cfg.CalendarClient == nil && u.Port() != "" && u.Port() != "443" || len(req.URL) > 4096 {
			s.writeErr(w, bad("paste a secure calendar URL"))
			return
		}
		_, err = s.control.db.ExecContext(ctx, `INSERT INTO calendar_feeds(tenant_id,room_id,channel,url,updated_at) VALUES(?,?,?,?,?) ON CONFLICT(tenant_id,room_id,channel) DO UPDATE SET url=excluded.url,status='Waiting',updated_at=excluded.updated_at`, t.ID, req.RoomID, req.Channel, req.URL, s.control.ts())
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) exportCalendar(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	token, ok := strings.CutSuffix(name, ".ics")
	var tid, room int64
	if !ok || s.control.db.QueryRowContext(r.Context(), "SELECT tenant_id,room_id FROM calendar_exports WHERE token_hash=?", auth.HashToken(token)).Scan(&tid, &room) != nil {
		http.NotFound(w, r)
		return
	}
	t, err := s.control.TenantByID(r.Context(), tid)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	dates, err := h.BusyDates(r.Context(), room)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprint(w, "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//ghms.ng//Hotel availability//EN\r\n")
	stamp := time.Now().UTC().Format("20060102T150405Z")
	for _, d := range dates {
		// The UID's "@allhotel.ng" stays: travel sites match events by UID,
		// and a new one would look like every blocked night was replaced.
		fmt.Fprintf(w, "BEGIN:VEVENT\r\nUID:%d-%s@allhotel.ng\r\nDTSTAMP:%s\r\nDTSTART;VALUE=DATE:%s\r\nDTEND;VALUE=DATE:%s\r\nSUMMARY:Unavailable\r\nEND:VEVENT\r\n", tid, d.UID, stamp, strings.ReplaceAll(d.Start, "-", ""), strings.ReplaceAll(d.End, "-", ""))
	}
	fmt.Fprint(w, "END:VCALENDAR\r\n")
}

func calendarClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				ip = ip.Unmap()
				if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
					continue
				}
				if ip.Is4() {
					b := ip.As4()
					if b[0] == 100 && b[1] >= 64 && b[1] <= 127 {
						continue
					}
				}
				return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			}
			return nil, bad("expected a public calendar")
		},
	}}
}

func (s *Server) calendarLoop(ctx context.Context) {
	tick := time.NewTicker(15 * time.Minute)
	defer tick.Stop()
	for {
		s.SyncCalendars(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// SyncCalendars scans feeds in small batches, releasing the control database
// before waiting for an external site or the hotel's long poll.
func (s *Server) SyncCalendars(ctx context.Context) {
	client := s.cfg.CalendarClient
	if client == nil {
		client = calendarClient()
		defer client.CloseIdleConnections()
	}
	var after int64
	for ctx.Err() == nil {
		rows, err := s.control.db.QueryContext(ctx, "SELECT id,tenant_id,room_id,channel,url FROM calendar_feeds WHERE id>? ORDER BY id LIMIT 50", after)
		if err != nil {
			return
		}
		var batch []calendarFeed
		for rows.Next() {
			var f calendarFeed
			if err := rows.Scan(&f.ID, &f.TenantID, &f.RoomID, &f.Channel, &f.URL); err != nil {
				rows.Close()
				return
			}
			batch = append(batch, f)
			after = f.ID
		}
		rows.Close()
		if len(batch) == 0 {
			return
		}
		for _, f := range batch {
			if ctx.Err() != nil {
				return
			}
			status := s.syncCalendar(ctx, client, f)
			if status == "OK" && f.URL == "" {
				s.control.db.ExecContext(ctx, "DELETE FROM calendar_feeds WHERE id=? AND url=''", f.ID)
			} else {
				s.control.db.ExecContext(ctx, "UPDATE calendar_feeds SET status=?,updated_at=? WHERE id=? AND url=?", status, s.control.ts(), f.ID, f.URL)
			}
		}
	}
}
func (s *Server) syncCalendar(ctx context.Context, client *http.Client, f calendarFeed) string {
	t, err := s.control.TenantByID(ctx, f.TenantID)
	if err != nil {
		return "Unavailable"
	}
	if t.Mode == "edge" && !s.hub.Online(t.ID) {
		return "Waiting for hotel PC"
	}
	params := hotel.FeedBlocks{FeedID: f.ID, RoomID: f.RoomID, Channel: f.Channel}
	if f.URL != "" {
		fetch, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(fetch, "GET", f.URL, nil)
		if err != nil {
			return "Invalid URL"
		}
		res, err := client.Do(req)
		if err != nil {
			return "Download failed"
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return "Download failed"
		}
		data, err := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
		if err != nil || len(data) > 1<<20 {
			return "Check file size"
		}
		params.Events, err = readCalendar(string(data))
		if err != nil {
			return "Check calendar format"
		}
	}
	var current string
	if s.control.db.QueryRowContext(ctx, "SELECT url FROM calendar_feeds WHERE id=?", f.ID).Scan(&current) != nil || current != f.URL {
		return "Waiting"
	}
	var clashes []hotel.Clash
	if t.Mode == "edge" {
		err = s.hub.Call(ctx, t.ID, link.MethodSyncBlocks, params, &clashes, s.cfg.RPCTimeout)
	} else {
		h, e := s.hotelDB(t)
		if e != nil {
			return "Unavailable"
		}
		clashes, err = h.SyncBlocks(ctx, params)
	}
	if err != nil {
		return "Retry pending"
	}
	for _, c := range clashes {
		s.alert(t, doubleSaleAlert(c))
	}
	return "OK"
}

// doubleSaleAlert tells the owner a travel site sold dates a guest already has.
func doubleSaleAlert(c hotel.Clash) string {
	return fmt.Sprintf("Possible double booking: room %s\n%s reserved %s → %s, but %s (%s) already has the room for %s → %s.\nCall %s or move one guest.",
		c.Room, c.Channel, prettyDate(c.Start), prettyDate(c.End), c.Booking, c.Guest, prettyDate(c.CheckIn), prettyDate(c.CheckOut), c.Channel)
}
