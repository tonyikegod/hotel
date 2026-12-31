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
	"sync"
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
		return "", errors.New("Telegram connection failed")
	}
	defer resp.Body.Close()
	var out struct {
		OK     bool `json:"ok"`
		Result struct {
			Username string `json:"username"`
		} `json:"result"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out)
	if resp.StatusCode != 200 || !out.OK {
		return "", errors.New("Telegram rejected the request")
	}
	return out.Result.Username, nil
}

// A small fixed number of independent workers prevents one stalled owner
// chat from delaying every hotel. Hash by chat to preserve the order of
// incident and recovery notices for the same recipient.
const (
	alertWorkers   = 4
	alertQueueSize = 500
)

// alerter queues messages so a slow Telegram never slows a booking down.
type alerter struct {
	bot  func() botSettings
	once sync.Once
	ctx  context.Context
	stop context.CancelFunc
	q    [alertWorkers]chan alertMsg
	log  func(msg string, args ...any)
}

type alertMsg struct {
	tg         *Telegram
	chat, text string
	silent     bool
}

func newAlerter(bot func() botSettings, log func(string, ...any)) *alerter {
	ctx, stop := context.WithCancel(context.Background())
	a := &alerter{bot: bot, ctx: ctx, stop: stop, log: log}
	for i := range a.q {
		a.q[i] = make(chan alertMsg, alertQueueSize/alertWorkers)
	}
	return a
}

func (a *alerter) send(chatID, text string) { a.sendOpt(chatID, text, false) }

func (a *alerter) sendOpt(chatID, text string, silent bool) {
	a.enqueue(a.bot().Telegram, chatID, text, silent)
}
func (a *alerter) enqueue(tg *Telegram, chatID, text string, silent bool) {
	if !tg.enabled() || chatID == "" || a.ctx.Err() != nil {
		return
	}
	a.once.Do(func() {
		for _, q := range a.q {
			go a.run(q)
		}
	})
	select {
	case <-a.ctx.Done():
	case a.q[alertShard(chatID)] <- alertMsg{tg, chatID, text, silent}:
	default:
		a.log("alert queue full; dropping message")
	}
}

func alertShard(chatID string) int {
	// FNV-1a over the complete ID (negative group IDs are valid too).
	var hash uint32 = 2166136261
	for i := range len(chatID) {
		hash ^= uint32(chatID[i])
		hash *= 16777619
	}
	return int(hash % alertWorkers)
}

func (a *alerter) run(q <-chan alertMsg) {
	for a.ctx.Err() == nil {
		var m alertMsg
		select {
		case <-a.ctx.Done():
			return
		case m = <-q:
		}
		for attempt := 0; attempt < 3; attempt++ {
			ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
			err := m.tg.send(ctx, m.chat, m.text, m.silent)
			cancel()
			if err == nil {
				break
			}
			a.log("telegram send failed", "err", err, "attempt", attempt+1)
			if attempt < 2 {
				select {
				case <-a.ctx.Done():
					return
				case <-time.After(time.Duration(attempt+1) * 3 * time.Second):
				}
			}
		}
	}
}

// alert sends a message to a hotel's owner, if they turned alerts on.
func (s *Server) alert(t Tenant, text string) {
	if cur, err := s.control.TenantByID(context.Background(), t.ID); err == nil {
		t = cur
	}
	if billingSuspended(t) {
		return // alerts stop while the subscription is unpaid (owner's decision, T04)
	}
	s.alerts.send(t.TelegramChatID, t.Name+"\n"+text)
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
	var mu sync.Mutex
	offline := map[int64]bool{}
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
		for _, t := range tenants {
			if t.Mode == "edge" {
				seen := s.hub.LastSeen(t.ID)
				down := !seen.IsZero() && !s.hub.Online(t.ID) && time.Since(seen) > s.cfg.OfflineAlertAfter
				mu.Lock()
				switch {
				case down && !offline[t.ID]:
					offline[t.ID] = true
					s.alertKind(t, "offline", fmt.Sprintf("Hotel system OFFLINE since %s (Lagos time). Online booking is paused. "+
						"Check the hotel computer, its power and the internet.", seen.In(lagos()).Format("15:04")))
				case !down && offline[t.ID] && s.hub.Online(t.ID):
					delete(offline, t.ID)
					s.alertKind(t, "offline", "Hotel system is back ONLINE. Online booking has resumed.")
				}
				mu.Unlock()
			}
			s.maybeSummary(ctx, t)
		}
	}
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
	if ok, _ := s.control.ClaimSummary(ctx, t.ID, today); ok {
		s.alertKind(t, "summary", text)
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
