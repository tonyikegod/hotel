package cloud

// Waiting for a room (T126). When a guest's dates are sold out, the hotel's
// page offers "Tell me on Telegram when a room is free". The link opens the
// platform's bot with the wait written into its start code, so the page
// stores nothing and runs no script. The bot (one goroutine reading its
// messages) records the wait; another goroutine looks every few minutes at
// the waits still open and, when a room is free for those dates, sends the
// guest the booking link. Nothing is booked or held for them: whoever books
// first gets the room.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Limits for waits.
const (
	maxWaitsPerChat = 5  // open waits one Telegram chat may have
	maxWaitNights   = 30 // longest stay a wait may be for
	waitAhead       = 365
)

var waitCode = regexp.MustCompile(`^w([0-9a-z]{1,10})-([0-9a-z]{1,10})-(\d{8})-(\d{1,2})$`)

// waitStart is the bot's start code for a wait: hotel, room type (0 for
// any), check-in day and nights, in Telegram's 64 allowed characters.
func waitStart(tenantID, typeID int64, checkIn string, nights int) string {
	return fmt.Sprintf("w%s-%s-%s-%d", strconv.FormatInt(tenantID, 36), strconv.FormatInt(typeID, 36), strings.ReplaceAll(checkIn, "-", ""), nights)
}

func parseWaitStart(code string) (tenantID, typeID int64, checkIn, checkOut string, ok bool) {
	m := waitCode.FindStringSubmatch(code)
	if m == nil {
		return
	}
	tenantID, err1 := strconv.ParseInt(m[1], 36, 64)
	typeID, err2 := strconv.ParseInt(m[2], 36, 64)
	in, err3 := time.Parse("20060102", m[3])
	nights, _ := strconv.Atoi(m[4])
	if err1 != nil || err2 != nil || err3 != nil || tenantID <= 0 || typeID < 0 || nights < 1 || nights > maxWaitNights {
		return
	}
	return tenantID, typeID, in.Format("2006-01-02"), in.AddDate(0, 0, nights).Format("2006-01-02"), true
}

// waitLink is the page's "Tell me on Telegram" link, "" when the platform
// has no Telegram bot.
func (s *Server) waitLink(tenantID, typeID int64, checkIn string, nights int) string {
	bot := s.bot()
	name := strings.TrimPrefix(bot.username, "@")
	if !bot.enabled() || name == "" || nights < 1 || nights > maxWaitNights {
		return ""
	}
	return "https://t.me/" + name + "?start=" + waitStart(tenantID, typeID, checkIn, nights)
}

// ---- the bot's messages ----

type tgUpdate struct {
	UpdateID int64 `json:"update_id"`
	Message  *struct {
		Text string `json:"text"`
		From struct {
			ID  int64 `json:"id"`
			Bot bool  `json:"is_bot"`
		} `json:"from"`
		Forward json.RawMessage `json:"forward_origin"`
		Contact *struct {
			User  int64  `json:"user_id"`
			Phone string `json:"phone_number"`
		} `json:"contact"`
		Chat struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
		} `json:"chat"`
	} `json:"message"`
}

// updates reads the bot's new messages, waiting up to wait for one.
func (t *Telegram) updates(ctx context.Context, offset int64, wait time.Duration) ([]tgUpdate, error) {
	base := t.BaseURL
	if base == "" {
		base = "https://api.telegram.org"
	}
	client := t.Client
	if client == nil {
		client = &http.Client{Timeout: wait + 15*time.Second}
	}
	u := fmt.Sprintf("%s/bot%s/getUpdates?offset=%d&timeout=%d&allowed_updates=%%5B%%22message%%22%%5D", strings.TrimRight(base, "/"), t.Token, offset, int(wait.Seconds()))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("telegram inbox connection failed")
	}
	defer resp.Body.Close()
	var out struct {
		OK     bool       `json:"ok"`
		Result []tgUpdate `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil || !out.OK {
		return nil, fmt.Errorf("telegram: getUpdates refused (%d)", resp.StatusCode)
	}
	return out.Result, nil
}

// botInbox is the single consumer for guest room waits and the private hotel desk.
func (s *Server) botInbox(ctx context.Context) {
	var offset int64
	var previous *Telegram
	pause := 30 * time.Second
	for ctx.Err() == nil {
		bot := s.bot()
		if !bot.enabled() {
			sleep(ctx, time.Minute)
			continue
		}
		if previous != nil && previous.Token != bot.Token {
			offset = 0
		}
		previous = bot.Telegram
		list, err := bot.Telegram.updates(ctx, offset, s.cfg.TelegramWait)
		if err != nil {
			if ctx.Err() == nil {
				s.log.Warn("telegram inbox", "err", err, "retry_in", pause)
			}
			sleep(ctx, pause)
			pause = min(pause*2, 15*time.Minute) // e.g. a webhook set on the bot: don't keep asking
			continue
		}
		pause = 30 * time.Second
		for _, u := range list {
			if current := s.bot(); !current.enabled() || current.Token != bot.Token {
				break
			}
			offset = u.UpdateID + 1
			if u.Message == nil || u.Message.Chat.Type != "private" || u.Message.Chat.ID <= 0 || u.Message.From.Bot || len(u.Message.Forward) != 0 {
				continue
			}
			chat := strconv.FormatInt(u.Message.Chat.ID, 10)
			if u.Message.From.ID == u.Message.Chat.ID && s.hotelCommand(ctx, bot, chat, u) {
				continue
			}
			if reply := s.botReply(ctx, chat, strings.TrimSpace(u.Message.Text)); reply != "" {
				s.alerts.put(ownerNote{chat: chat, text: reply, useful: 15 * time.Minute})
			}
		}
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// botReply answers one message from a guest.
func (s *Server) botReply(ctx context.Context, chat, text string) string {
	cmd, arg, _ := strings.Cut(text, " ")
	switch strings.ToLower(cmd) {
	case "/stop":
		res, err := s.control.db.ExecContext(ctx, `DELETE FROM room_waits WHERE chat_id = ? AND told_at = ''`, chat)
		if err != nil {
			return "Something went wrong. Please try again."
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return "You are not waiting for any rooms."
		}
		return "Done. I won't message you about rooms any more."
	case "/start":
		tid, typeID, in, out, ok := parseWaitStart(strings.TrimSpace(arg))
		if !ok {
			return "Hello! On a hotel's page on " + Brand() + ", tap \"Tell me on Telegram\" when your dates are full, and I'll message you here when a room is free."
		}
		return s.addWait(ctx, chat, tid, typeID, in, out)
	}
	return "Send /stop to stop room alerts."
}

func (s *Server) addWait(ctx context.Context, chat string, tid, typeID int64, in, out string) string {
	t, err := s.control.TenantByID(ctx, tid)
	if err != nil {
		return "That hotel isn't on " + Brand() + " any more."
	}
	today := s.now().In(lagos()).Format("2006-01-02")
	if in < today || in > s.now().In(lagos()).AddDate(0, 0, waitAhead).Format("2006-01-02") {
		return "Those dates have passed. Choose new dates on the hotel's page."
	}
	room := "a room"
	if typeID > 0 {
		h, err := s.hotelDB(t)
		if err != nil {
			return "Something went wrong. Please try again."
		}
		types, err := h.ListRoomTypes(ctx, true)
		if err != nil {
			return "Something went wrong. Please try again."
		}
		name := ""
		for _, rt := range types {
			if rt.ID == typeID && rt.SellOnline {
				name = rt.Name
			}
		}
		if name == "" {
			return "That room isn't sold online any more. Choose another on the hotel's page."
		}
		room = "a " + name
	}
	var open int
	s.control.db.QueryRowContext(ctx, `SELECT count(*) FROM room_waits WHERE chat_id = ? AND told_at = ''`, chat).Scan(&open)
	if open >= maxWaitsPerChat {
		return fmt.Sprintf("You are already waiting for %d rooms, the most at once. Send /stop to start again.", open)
	}
	_, err = s.control.db.ExecContext(ctx, `INSERT INTO room_waits (tenant_id, room_type_id, check_in, check_out, chat_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT DO UPDATE SET told_at = ''`, tid, typeID, in, out, chat, stamp(s.now()))
	if err != nil {
		return "Something went wrong. Please try again."
	}
	return fmt.Sprintf("Okay! I'll message you when %s at %s is free from %s to %s. Nothing is held for you: book quickly when I do.\n\nSend /stop to stop.",
		room, t.Name, shortDay(in), shortDay(out))
}

func shortDay(d string) string {
	if x, err := time.Parse("2006-01-02", d); err == nil {
		return x.Format("Mon 2 Jan")
	}
	return d
}

// ---- telling guests ----

// waitLoop looks at the open waits every few minutes.
func (s *Server) waitLoop(ctx context.Context) {
	tick := time.NewTicker(s.cfg.WaitEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if err := s.checkWaits(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("room waits", "err", err)
		}
	}
}

// checkWaits tells each guest waiting for dates that now have a free room,
// once, and forgets waits whose dates have passed.
func (s *Server) checkWaits(ctx context.Context) error {
	bot := s.bot()
	today := s.now().In(lagos()).Format("2006-01-02")
	if _, err := s.control.db.ExecContext(ctx, `DELETE FROM room_waits WHERE check_in < ?`, today); err != nil {
		return err
	}
	if !bot.enabled() {
		return nil
	}
	type wait struct {
		id, tenant, typeID int64
		in, out, chat      string
	}
	rows, err := s.control.db.QueryContext(ctx, `SELECT id, tenant_id, room_type_id, check_in, check_out, chat_id FROM room_waits
		WHERE told_at = '' ORDER BY tenant_id, id LIMIT 2000`)
	if err != nil {
		return err
	}
	var list []wait
	for rows.Next() {
		var w wait
		if err := rows.Scan(&w.id, &w.tenant, &w.typeID, &w.in, &w.out, &w.chat); err != nil {
			rows.Close()
			return err
		}
		list = append(list, w)
	}
	rows.Close()
	for _, w := range list {
		t, err := s.control.TenantByID(ctx, w.tenant)
		if err != nil {
			continue
		}
		if open, _ := s.bookingOpen(t); !open {
			continue // the page couldn't take the booking now anyway
		}
		h, err := s.hotelDB(t)
		if err != nil {
			continue
		}
		opts, err := h.Availability(ctx, w.in, w.out, true)
		if err != nil {
			continue
		}
		var free []string
		var firstID int64
		for _, o := range opts {
			if o.Free > 0 && (w.typeID == 0 || o.ID == w.typeID) {
				free = append(free, fmt.Sprintf("%s (%s a night)", o.Name, strings.ReplaceAll(Naira(o.AvgNightKobo), "₦", "N")))
				if firstID == 0 {
					firstID = o.ID
				}
			}
		}
		if len(free) == 0 {
			continue
		}
		link := fmt.Sprintf("%s?check_in=%s&check_out=%s#room-%d", s.HotelURL(t.Slug), w.in, w.out, firstID)
		msg := fmt.Sprintf("Good news: a room is free at %s from %s to %s.\n\n%s\n\nBook here before someone else does:\n%s",
			t.Name, shortDay(w.in), shortDay(w.out), strings.Join(free, "\n"), link)
		// Queued first, under its own name, so stopping here can't lose it.
		if err := s.alerts.put(ownerNote{tenant: t.ID, chat: w.chat, dedupe: fmt.Sprintf("room_wait|%d", w.id), text: msg, useful: 6 * time.Hour}); err != nil {
			return err
		}
		if _, err := s.control.db.ExecContext(ctx, `UPDATE room_waits SET told_at = ? WHERE id = ? AND told_at = ''`, stamp(s.now()), w.id); err != nil {
			return err
		}
	}
	return nil
}
