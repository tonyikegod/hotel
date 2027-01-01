package cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"hms/internal/hotel"
)

// Telegram sends messages through the platform's bot.
type Telegram struct {
	Token   string // from @BotFather
	BaseURL string // default https://api.telegram.org
	Client  *http.Client
}

func (t *Telegram) enabled() bool { return t != nil && t.Token != "" }

// Send posts a plain-text message to a chat.
func (t *Telegram) Send(ctx context.Context, chatID, text string) error {
	return t.send(ctx, chatID, text, false)
}

// send posts a message; silent ones arrive without a sound (quiet hours).
func (t *Telegram) send(ctx context.Context, chatID, text string, silent bool) error {
	_, err := t.call(ctx, "sendMessage", map[string]any{"chat_id": chatID, "text": text, "disable_web_page_preview": true, "disable_notification": silent})
	return err
}
func (t *Telegram) identify(ctx context.Context) (string, error) {
	name, err := t.call(ctx, "getMe", map[string]any{})
	if err != nil || name == "" {
		return "", errors.New("unknown bot")
	}
	return "@" + name, nil
}
func (t *Telegram) call(ctx context.Context, method string, payload any) (string, error) {
	base := t.BaseURL
	if base == "" {
		base = "https://api.telegram.org"
	}
	client := t.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/bot"+t.Token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return "", errors.New("invalid Telegram request")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", &telegramError{code: 0, why: "Telegram connection failed"} // never the address: it holds the token
	}
	defer resp.Body.Close()
	var out struct {
		OK         bool `json:"ok"`
		Code       int  `json:"error_code"`
		Parameters struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
		Result struct {
			Username string `json:"username"`
		} `json:"result"`
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (64<<10)+1))
	if err != nil || len(data) > 64<<10 || json.Unmarshal(data, &out) != nil {
		code := resp.StatusCode
		if code == http.StatusOK {
			code = 0
		}
		return "", &telegramError{code: code, why: "invalid Telegram response"}
	}
	if resp.StatusCode != 200 || !out.OK {
		code := out.Code
		if code == 0 && resp.StatusCode != 200 {
			code = resp.StatusCode
		}
		return "", &telegramError{code: code, why: "Telegram rejected the request", wait: time.Duration(min(max(out.Parameters.RetryAfter, 0), 3600)) * time.Second}
	}
	return out.Result.Username, nil
}

// alert sends a message to a hotel's owner, if they turned alerts on.
func (s *Server) alert(t Tenant, text string) {
	if cur, err := s.control.TenantByID(context.Background(), t.ID); err == nil {
		t = cur
	}
	if billingSuspended(t) {
		return // alerts stop while the subscription is unpaid (owner's decision, T04)
	}
	s.alerts.put(ownerNote{tenant: t.ID, chat: t.TelegramChatID, text: t.Name + "\n" + text})
}

func bookingAlert(b hotel.Booking, paid bool) string {
	how := "Pay at hotel"
	if paid {
		how = "Paid online"
	}
	total := b.GrandTotalKobo
	if total == 0 {
		total = b.TotalKobo
	}
	return fmt.Sprintf("New online booking %s\n%s · %s\n%s → %s\n%s (%s)",
		b.Ref, b.Guest.Name, b.Guest.Phone, prettyDate(b.CheckIn), prettyDate(b.CheckOut), Naira(total), how)
}

// watchAlerts tells owners when their hotel's system has been offline for a
// while and when it comes back, and sends the morning summary.
func (s *Server) watchAlerts(ctx context.Context) {
	tick := time.NewTicker(s.cfg.AlertEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if !s.bot().enabled() {
			continue
		}
		tenants, err := s.control.TenantsWithAlerts(ctx)
		if err != nil {
			continue
		}
		if err := s.tellTroubles(ctx, tenants); err != nil && ctx.Err() == nil {
			s.log.Error("hotel computer alert", "err", err)
		}
		told, err := s.outagesTold(ctx)
		if err != nil {
			continue
		}
		for _, t := range tenants {
			if t.Mode == "edge" {
				if err := s.watchOutage(ctx, t, told); err != nil && ctx.Err() == nil {
					s.log.Error("offline alert", "hotel", t.Slug, "err", err)
				}
			}
			s.maybeSummary(ctx, t)
		}
	}
}

// outagesTold is when each hotel whose owner knows of an outage was last seen.
func (s *Server) outagesTold(ctx context.Context) (map[int64]string, error) {
	rows, err := s.control.db.QueryContext(ctx, `SELECT tenant_id, since FROM hotel_outages`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var since string
		if err := rows.Scan(&id, &since); err != nil {
			return nil, err
		}
		out[id] = since
	}
	return out, rows.Err()
}

// watchOutage tells an owner once that the hotel is offline and once that it
// is back. The message is queued before the outage is written down, under a
// name of its own, so stopping between the two repeats nothing (T221).
func (s *Server) watchOutage(ctx context.Context, t Tenant, told map[int64]string) error {
	since, known := told[t.ID]
	name := fmt.Sprintf("|%d|%s", t.ID, since)
	if s.hub.Online(t.ID) {
		if !known {
			return nil
		}
		if err := s.alertOnce(t, "offline", "online"+name, "Hotel system is back ONLINE. Online booking has resumed."); err != nil {
			return err
		}
		_, err := s.control.db.ExecContext(ctx, `DELETE FROM hotel_outages WHERE tenant_id = ?`, t.ID)
		return err
	}
	if known {
		return nil
	}
	seen := s.hub.LastSeen(t.ID)
	if seen.IsZero() {
		// Not heard from since this program started. It was there shortly
		// before, so it went away while the VPS was restarting; give it the
		// usual time to come back first.
		at, err := time.Parse(time.RFC3339, t.LastSeenAt)
		if err != nil || s.startedAt.Sub(at) > 24*time.Hour || time.Since(s.startedAt) <= s.cfg.OfflineAlertAfter {
			return nil
		}
		seen = at
	}
	if time.Since(seen) <= s.cfg.OfflineAlertAfter {
		return nil
	}
	since = stamp(seen)
	if err := s.alertOnce(t, "offline", fmt.Sprintf("offline|%d|%s", t.ID, since), fmt.Sprintf("Hotel system OFFLINE since %s (Lagos time). Online booking is paused. "+
		"Check the hotel computer, its power and the internet.", seen.In(lagos()).Format("15:04"))); err != nil {
		return err
	}
	_, err := s.control.db.ExecContext(ctx, `INSERT INTO hotel_outages (tenant_id, since, told_at) VALUES (?, ?, ?) ON CONFLICT (tenant_id) DO NOTHING`,
		t.ID, since, stamp(time.Now()))
	return err
}

func lagos() *time.Location {
	if loc, err := time.LoadLocation("Africa/Lagos"); err == nil {
		return loc
	}
	return time.UTC
}

// maybeSummary sends yesterday's figures once a day after SummaryAt.
func (s *Server) maybeSummary(ctx context.Context, t Tenant) {
	// Looked at every half minute for every hotel with alerts, so the hotel's
	// own database is opened only when its summary is due (T104).
	now := time.Now().In(lagos())
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if now.Sub(midnight) < s.cfg.SummaryAt {
		return
	}
	today := now.Format("2006-01-02")
	if t.LastSummary == today {
		return
	}
	h, err := s.hotelDB(t)
	if err != nil {
		return
	}
	text, err := s.summaryText(ctx, t, h, today)
	if err != nil {
		s.log.Error("summary", "tenant", t.Slug, "err", err)
		return
	}
	// The stable name makes a retry safe if claiming the day fails.
	if err := s.alertOnce(t, "summary", fmt.Sprintf("summary|%d|%s", t.ID, today), text); err != nil {
		return
	}
	if _, err := s.control.ClaimSummary(ctx, t.ID, today); err != nil && ctx.Err() == nil {
		s.log.Error("summary not recorded", "hotel", t.ID)
	}
}

func (s *Server) summaryText(ctx context.Context, t Tenant, h *hotel.Hotel, today string) (string, error) {
	d, _ := time.Parse("2006-01-02", today)
	yesterday := d.AddDate(0, 0, -1).Format("2006-01-02")
	rep, err := h.Report(ctx, yesterday, today)
	if err != nil {
		return "", err
	}
	// Once the hotel has closed the day, report the figures it closed with.
	var closeLines []string
	if c, err := h.DayCloseFor(ctx, yesterday); err == nil {
		rep, closeLines = c.Totals, dayCloseLines(c)
	} else if !errors.Is(err, hotel.ErrNotFound) {
		return "", err
	} else if recent, _ := h.DayCloses(ctx, 1); len(recent) > 0 {
		closeLines = []string{"Not closed yet: these figures may still change"}
	}
	tv, err := h.TodayView(ctx)
	if err != nil {
		return "", err
	}
	var received int64
	for _, v := range rep.Payments {
		received += v
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Morning summary for %s\n\n", prettyDate(yesterday))
	fmt.Fprintf(&b, "Occupancy: %.0f%% (%d of %d rooms)\n", rep.OccupancyPct, rep.SoldRoomNights, rep.Rooms)
	fmt.Fprintf(&b, "Room revenue: %s\n", Naira(rep.RevenueKobo))
	if rep.PosSalesKobo > 0 {
		outlets := make([]string, 0, len(rep.PosByOutlet))
		for name, v := range rep.PosByOutlet {
			outlets = append(outlets, name+" "+Naira(v))
		}
		sort.Strings(outlets)
		fmt.Fprintf(&b, "Bar & restaurant: %s (%s)\n", Naira(rep.PosSalesKobo), strings.Join(outlets, ", "))
	}
	fmt.Fprintf(&b, "Money received: %s\n", Naira(received))
	if rep.Cancelled+rep.NoShows > 0 {
		fmt.Fprintf(&b, "Cancelled: %d · No-shows: %d\n", rep.Cancelled, rep.NoShows)
	}
	for _, l := range closeLines {
		b.WriteString(l + "\n")
	}
	fmt.Fprintf(&b, "\nToday: %d arriving, %d leaving, %d in house\n", len(tv.Arrivals), len(tv.Departures), tv.InHouse)
	if tv.OutOfOrder > 0 {
		fmt.Fprintf(&b, "Out of order rooms: %d\n", tv.OutOfOrder)
	}
	if low, err := h.LowStock(ctx); err == nil && len(low) > 0 {
		names := []string{}
		for i, it := range low {
			if i == 6 {
				names = append(names, fmt.Sprintf("+%d more", len(low)-6))
				break
			}
			names = append(names, fmt.Sprintf("%s (%s %s)", it.Name, trimFloat(it.OnHand), it.Unit))
		}
		fmt.Fprintf(&b, "Low stock: %s\n", strings.Join(names, ", "))
	}
	if n, _ := s.control.CountRefundsNeeded(ctx, t.ID); n > 0 {
		fmt.Fprintf(&b, "Refunds waiting: %d online payment(s)\n", n)
	}
	if t.Mode == "edge" && !s.hub.Online(t.ID) {
		b.WriteString("\nNote: the hotel system is offline now; these figures are from its last sync.\n")
	}
	return b.String(), nil
}

func trimFloat(f float64) string {
	s := fmt.Sprintf("%.2f", f)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	return s
}
