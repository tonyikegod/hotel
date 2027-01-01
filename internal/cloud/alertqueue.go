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

var errAlertFull = errors.New("owner alert queue at capacity")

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
		if err := a.db.QueryRow(`SELECT count(*) FROM alert_outbox WHERE dedupe = ? AND tenant_id=?`, n.dedupe, n.tenant).Scan(&have); err != nil {
			return err
		}
		if have == 0 {
			a.log.Error("too many alerts wait for one chat; this one was not queued", "hotel", n.tenant)
			return errAlertFull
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
	sent := make(chan alertResult, alertSenders)
	busy := map[string]bool{} // chats being written to now
	var rest, cleaned, swept time.Time
	// Keep a provider pause across a worker restart, including new chats.
	var resume string
	if err := a.db.QueryRowContext(ctx, `SELECT coalesce(max(next_at),'') FROM alert_outbox WHERE status='waiting' AND last_error='asked to wait'`).Scan(&resume); err == nil {
		rest, _ = time.Parse(time.RFC3339, resume)
	}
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
		bot := a.bot()
		ready := bot.enabled() && len(busy) < alertSenders && time.Now().After(rest)
		// Erase expired content even during pauses or slow requests.
		if !ready && time.Since(swept) >= 5*time.Second {
			if err := a.expire(ctx, stamp(time.Now())); err != nil && ctx.Err() == nil {
				a.log.Error("could not expire owner alerts")
			}
			swept = time.Now()
		}
		if ready {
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
			// Drain completed sends before looking up more heads.
			for {
				delete(busy, r.chat)
				if ctx.Err() != nil && r.err != nil {
					return // stopping: tried again after the restart
				}
				var te *telegramError
				switch {
				case r.err == nil:
					silences = 0
				case errors.As(r.err, &te) && te.code == 429:
					if until := time.Now().Add(max(te.wait, time.Second)); until.After(rest) {
						rest = until
					}
				case errors.As(r.err, &te) && (te.code == 0 || te.code == 401 || te.code == 404 || te.code >= 500):
					if silences++; silences >= 5 {
						if until := time.Now().Add(alertRest); until.After(rest) {
							rest = until
						}
					}
				}
				a.finish(r)
				if len(sent) == 0 {
					break
				}
				r = <-sent
			}
		}
	}
}

func (a *alerter) expire(ctx context.Context, now string) error {
	var old bool
	if err := a.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM alert_outbox WHERE status='waiting' AND expires_at<=?)`, now).Scan(&old); err != nil || !old {
		return err
	}
	_, err := a.db.ExecContext(ctx, `UPDATE alert_outbox SET status='expired',text='',updated_at=?1 WHERE id IN
 (SELECT id FROM alert_outbox WHERE status='waiting' AND expires_at<=?1 LIMIT 512)`, now)
	return err
}

// Claim one head per chat with a lease longer than the request timeout.
// A later attempt fences stale replies. Never hold a lock across HTTP.
func (a *alerter) due(ctx context.Context, busy map[string]bool) ([]dueAlert, error) {
	now := stamp(time.Now())
	if err := a.expire(ctx, now); err != nil {
		return nil, err
	}
	rows, err := a.db.QueryContext(ctx, `SELECT o.id, o.tenant_id, o.chat, o.text, o.silent, o.attempts, o.expires_at FROM alert_outbox o
		JOIN (SELECT min(id) AS id FROM alert_outbox WHERE status = 'waiting' GROUP BY chat) f ON f.id = o.id
		WHERE o.next_at <= ?1 AND o.expires_at > ?1 ORDER BY o.next_at, o.id LIMIT ?2`, now, alertSenders+len(busy))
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
	if err := rows.Err(); err != nil || len(out) == 0 {
		return nil, err
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	claimed := out[:0]
	for _, d := range out {
		t := time.Now()
		res, err := tx.ExecContext(ctx, `UPDATE alert_outbox SET attempts=attempts+1,next_at=?1,last_error='awaiting reply',updated_at=?2
 WHERE id=?3 AND status='waiting' AND attempts=?4 AND next_at<=?2 AND expires_at>?2`,
			stamp(t.Add(45*time.Second)), stamp(t), d.id, d.attempts)
		if err != nil {
			return nil, err
		}
		if n, err := res.RowsAffected(); err != nil {
			return nil, err
		} else if n == 1 {
			claimed = append(claimed, d)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return claimed, nil
}

func (a *alerter) finish(r alertResult) {
	now := time.Now()
	set := func(status, why string) {
		if _, err := a.db.Exec(`UPDATE alert_outbox SET status = ?, text = '', last_error = ?, updated_at = ? WHERE id = ? AND status='waiting' AND attempts=? AND last_error='awaiting reply'`,
			status, why, stamp(now), r.id, r.attempts+1); err != nil {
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
	why, wait := "no answer", later(max(te.wait, alertRetry[min(r.attempts, len(alertRetry)-1)]))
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
	if _, err := a.db.Exec(`UPDATE alert_outbox SET last_error=?, next_at=?, updated_at=? WHERE id=? AND status='waiting' AND attempts=? AND last_error='awaiting reply'`,
		why, stamp(now.Add(wait)), stamp(now), r.id, r.attempts+1); err != nil {
		a.log.Error("owner alert retry not recorded", "hotel", r.tenant)
	}
}

// check is the line about owner alerts in System health.
func (a *alerter) check(ctx context.Context, now time.Time) check {
	var waiting, failed, unknown, full int
	var oldest string
	if err := a.db.QueryRowContext(ctx, `SELECT count(CASE WHEN status = 'waiting' THEN 1 END),
		coalesce(min(CASE WHEN status = 'waiting' THEN created_at END), ''),
		count(CASE WHEN status IN ('failed','expired') AND updated_at >= ? THEN 1 END),
 count(CASE WHEN status='waiting' AND last_error IN ('no answer','awaiting reply') AND next_at<=? THEN 1 END),
 (SELECT count(*) FROM (SELECT 1 FROM alert_outbox WHERE status='waiting' GROUP BY chat HAVING count(*)>=?))
 FROM alert_outbox`, stamp(now.Add(-24*time.Hour)), stamp(now), alertsWait).
		Scan(&waiting, &oldest, &failed, &unknown, &full); err != nil {
		return check{"Alerts to owners", "warn", "Could not be checked."}
	}
	c := check{"Alerts to owners", "ok", fmt.Sprintf("%d waiting, %d not delivered in the last 24 hours.", waiting, failed)}
	if t, err := time.Parse(time.RFC3339, oldest); err == nil && now.Sub(t) > 10*time.Minute {
		c.State, c.Text = "warn", c.Text+fmt.Sprintf(" The oldest has waited %d minutes.", int(now.Sub(t).Minutes()))
	} else if failed > 0 {
		c.State = "warn"
	}
	if full > 0 || unknown > 0 {
		c.State = "warn"
		c.Text += fmt.Sprintf(" %d full chats, %d overdue without a confirmed reply. Check the bot and connection before retrying.", full, unknown)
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
