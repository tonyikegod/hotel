package cloud

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"hms/internal/auth"
)

// The queue of owner alerts (T221). It lives in control.db, so neither a
// restart nor hours without Telegram loses one.
//
//   - A chat's messages go out one at a time and in order: "back online" never
//     arrives before "offline", and a chat that is slow or refuses holds up
//     only itself.
//   - Each is tried again for hours, waiting longer each time, until it is
//     sent, Telegram says it never can be, or it is too old to be of use.
//   - When Telegram asks for a pause, or can't be reached at all, everything
//     waits; nothing is lost and nothing hammers it.
//
// Telegram has no way to say "I have this one already". If it takes a message
// and the VPS stops before noting that, the message can arrive twice; the
// other choice was to lose it. "Sent" means Telegram took it, not that a
// person read it.

const (
	alertSenders = 8                // chats written to at once
	alertUseful  = 12 * time.Hour   // after that, an alert says nothing useful
	alertsWait   = 300              // most that may wait for one chat
	alertsKept   = 7                // days a finished one is remembered
	alertRest    = 30 * time.Second // the pause when Telegram can't be reached
)

var alertRetry = []time.Duration{5 * time.Second, 15 * time.Second, time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour}

// telegramError is a refusal, without the address, which holds the token.
type telegramError struct {
	code int // 0: no answer
	why  string
	wait time.Duration
}

func (e *telegramError) Error() string { return e.why }

// ownerNote is one message to a Telegram chat.
type ownerNote struct {
	tenant int64
	chat   string
	dedupe string // what it is about; "" is always a new one
	text   string
	silent bool
	useful time.Duration // 0: alertUseful
}

type alerter struct {
	db   *sql.DB
	bot  func() botSettings
	log  *slog.Logger
	wake chan struct{}
	done chan struct{}
	stop context.CancelFunc
}

func newAlerter(db *sql.DB, bot func() botSettings, log *slog.Logger) *alerter {
	ctx, stop := context.WithCancel(context.Background())
	a := &alerter{db: db, bot: bot, log: log, wake: make(chan struct{}, 1), done: make(chan struct{}), stop: stop}
	go a.run(ctx)
	return a
}

func (a *alerter) close() {
	a.stop()
	<-a.done
}

// put queues a message. It never waits for Telegram.
func (a *alerter) put(n ownerNote) error {
	if n.chat == "" || !a.bot().enabled() {
		return nil
	}
	if n.dedupe == "" {
		n.dedupe = auth.RandomToken(12)
	}
	if n.useful == 0 {
		n.useful = alertUseful
	}
	now := time.Now()
	res, err := a.db.Exec(`INSERT INTO alert_outbox (tenant_id, chat, dedupe, text, silent, next_at, expires_at, created_at, updated_at)
		SELECT ?1, ?2, ?3, ?4, ?5, ?6, ?7, ?6, ?6
		WHERE (SELECT count(*) FROM alert_outbox WHERE chat = ?2 AND status = 'waiting') < ?8 ON CONFLICT (dedupe) DO NOTHING`,
		n.tenant, n.chat, n.dedupe, n.text, n.silent, stamp(now), stamp(now.Add(n.useful)), alertsWait)
	if err != nil {
		a.log.Error("owner alert not queued", "hotel", n.tenant, "err", err)
		return err
	}
	if c, _ := res.RowsAffected(); c == 0 {
		var have int
		if a.db.QueryRow(`SELECT count(*) FROM alert_outbox WHERE dedupe = ?`, n.dedupe).Scan(&have); have == 0 {
			a.log.Error("too many alerts wait for one chat; this one was not queued", "hotel", n.tenant)
		}
		return nil
	}
	select {
	case a.wake <- struct{}{}:
	default:
	}
	return nil
}

type dueAlert struct {
	id       int64
	tenant   int64
	chat     string
	text     string
	silent   bool
	attempts int
	expires  string
}

type alertResult struct {
	dueAlert
	err error
}

// run is the one place that decides what goes out next.
func (a *alerter) run(ctx context.Context) {
	defer close(a.done)
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	sent := make(chan alertResult)
	busy := map[string]bool{} // chats being written to now
	var rest, cleaned time.Time
	silences := 0 // messages in a row without any answer from Telegram
	defer func() {
		for range busy { // each send ends with ctx
			r := <-sent
			if r.err == nil {
				a.finish(r)
			}
		}
	}()
	for {
		if now := time.Now(); now.Sub(cleaned) > 6*time.Hour {
			cleaned = now
			a.db.ExecContext(ctx, `DELETE FROM alert_outbox WHERE status != 'waiting' AND updated_at < ?`, stamp(now.AddDate(0, 0, -alertsKept)))
		}
		if bot := a.bot(); bot.enabled() && len(busy) < alertSenders && time.Now().After(rest) {
			list, err := a.due(ctx, busy)
			if err != nil && ctx.Err() == nil {
				a.log.Error("owner alerts", "err", err)
			}
			for _, d := range list {
				busy[d.chat] = true
				go func() {
					c, cancel := context.WithTimeout(ctx, 15*time.Second)
					defer cancel()
					sent <- alertResult{d, bot.Telegram.send(c, d.chat, d.text, d.silent)}
				}()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-a.wake:
		case <-tick.C:
		case r := <-sent:
			delete(busy, r.chat)
			if ctx.Err() != nil && r.err != nil {
				return // stopping: tried again after the restart
			}
			var te *telegramError
			switch {
			case r.err == nil:
				silences = 0
			case errors.As(r.err, &te) && te.code == 429:
				rest = time.Now().Add(max(te.wait, time.Second))
			case errors.As(r.err, &te) && (te.code == 0 || te.code == 401 || te.code == 404 || te.code >= 500):
				if silences++; silences >= 5 {
					rest = time.Now().Add(alertRest)
				}
			}
			a.finish(r)
		}
	}
}

// due is the first waiting message of each chat that is free, oldest first.
func (a *alerter) due(ctx context.Context, busy map[string]bool) ([]dueAlert, error) {
	now := stamp(time.Now())
	var old bool // looked for first: an update takes the write lock even when it changes nothing
	if err := a.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM alert_outbox WHERE status = 'waiting' AND expires_at <= ?)`, now).Scan(&old); err != nil {
		return nil, err
	}
	if !old {
	} else if _, err := a.db.ExecContext(ctx, `UPDATE alert_outbox SET status = 'expired', text = '', updated_at = ?1 WHERE status = 'waiting' AND expires_at <= ?1`, now); err != nil {
		return nil, err
	}
	rows, err := a.db.QueryContext(ctx, `SELECT o.id, o.tenant_id, o.chat, o.text, o.silent, o.attempts, o.expires_at FROM alert_outbox o
		JOIN (SELECT min(id) AS id FROM alert_outbox WHERE status = 'waiting' GROUP BY chat) f ON f.id = o.id
		WHERE o.next_at <= ? ORDER BY o.next_at, o.id LIMIT ?`, now, alertSenders+len(busy))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []dueAlert
	for rows.Next() {
		var d dueAlert
		if err := rows.Scan(&d.id, &d.tenant, &d.chat, &d.text, &d.silent, &d.attempts, &d.expires); err != nil {
			return nil, err
		}
		if !busy[d.chat] && len(out)+len(busy) < alertSenders {
			out = append(out, d)
		}
	}
	return out, rows.Err()
}

func (a *alerter) finish(r alertResult) {
	now := time.Now()
	set := func(status, why string) {
		if _, err := a.db.Exec(`UPDATE alert_outbox SET status = ?, text = '', attempts = ?, last_error = ?, updated_at = ? WHERE id = ?`,
			status, r.attempts+1, why, stamp(now), r.id); err != nil {
			a.log.Error("owner alert not noted", "hotel", r.tenant, "err", err)
		}
	}
	if r.err == nil {
		set("sent", "")
		return
	}
	var te *telegramError
	if !errors.As(r.err, &te) {
		te = &telegramError{why: "not sent"}
	}
	if te.code == 400 || te.code == 403 { // this chat won't take it, today or tomorrow
		why := "blocked"
		if te.code == 400 {
			why = "chat not found"
		}
		a.log.Warn("owner alert refused", "hotel", r.tenant, "why", why)
		set("failed", why)
		return
	}
	why, wait := "no answer", max(te.wait, alertRetry[min(r.attempts, len(alertRetry)-1)])
	switch {
	case te.code == 429:
		why = "asked to wait"
	case te.code == 401 || te.code == 404:
		why = "bot not accepted"
	case te.code != 0:
		why = "telegram error"
	}
	if r.attempts == 0 || r.attempts == 5 {
		a.log.Warn("owner alert waits", "hotel", r.tenant, "why", why, "attempt", r.attempts+1)
	}
	a.db.Exec(`UPDATE alert_outbox SET attempts = ?, last_error = ?, next_at = ?, updated_at = ? WHERE id = ?`,
		r.attempts+1, why, stamp(now.Add(wait)), stamp(now), r.id)
}

// check is the line about owner alerts in System health.
func (a *alerter) check(ctx context.Context, now time.Time) check {
	var waiting, failed int
	var oldest string
	if err := a.db.QueryRowContext(ctx, `SELECT count(CASE WHEN status = 'waiting' THEN 1 END),
		coalesce(min(CASE WHEN status = 'waiting' THEN created_at END), ''),
		count(CASE WHEN status IN ('failed','expired') AND updated_at >= ? THEN 1 END) FROM alert_outbox`, stamp(now.Add(-24*time.Hour))).
		Scan(&waiting, &oldest, &failed); err != nil {
		return check{"Alerts to owners", "warn", "Could not be checked."}
	}
	c := check{"Alerts to owners", "ok", fmt.Sprintf("%d waiting, %d not delivered in the last 24 hours.", waiting, failed)}
	if t, err := time.Parse(time.RFC3339, oldest); err == nil && now.Sub(t) > 10*time.Minute {
		c.State, c.Text = "warn", c.Text+fmt.Sprintf(" The oldest has waited %d minutes.", int(now.Sub(t).Minutes()))
	} else if failed > 0 {
		c.State = "warn"
	}
	return c
}

// missed is how many of a hotel's alerts couldn't be delivered in the last
// week to the chat it uses now, and how many still wait.
func (a *alerter) missed(ctx context.Context, t Tenant) (missed, waiting int) {
	a.db.QueryRowContext(ctx, `SELECT count(CASE WHEN status IN ('failed','expired') THEN 1 END), count(CASE WHEN status = 'waiting' THEN 1 END)
		FROM alert_outbox WHERE tenant_id = ? AND chat = ?`, t.ID, t.TelegramChatID).Scan(&missed, &waiting)
	return missed, waiting
}
