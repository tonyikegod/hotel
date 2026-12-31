package cloud

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"hms/internal/auth"
)

// The guest message queue (T73). Messages wait in control.db, not in memory,
// so a restart or an SMS provider that is down for hours loses nothing.
//
// Each message has a name (dedupe) made from what it is about, such as one
// booking's confirmation, so a payment reported twice texts the guest once
// (rule 9). SMS and email are ticked off separately: a failed email never
// sends the SMS again. If a provider accepts a message and the VPS stops
// before noting it, that one message can go out twice; the other choice was
// to lose it.

// guestJob is one message to a guest, by SMS (or WhatsApp) and email.
type guestJob struct {
	Template string `json:"template,omitempty"` // try WhatsApp first
	Phone    string `json:"phone,omitempty"`
	Email    string `json:"email,omitempty"`
	Hotel    string `json:"hotel"`
	Subject  string `json:"subject,omitempty"`
	SMS      string `json:"sms,omitempty"`  // emptied once sent
	Mail     string `json:"mail,omitempty"` // emptied once sent
	Code     string `json:"code,omitempty"` // booking reference for the QR code

	tenant           int64
	purpose, booking string
	dedupe           string
}

// retryAfter is the wait after each failed try: about ten hours in all, long
// enough for an outage or an empty SMS wallet to be noticed and fixed.
var retryAfter = []time.Duration{5 * time.Second, 15 * time.Second, time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 3 * time.Hour, 6 * time.Hour}

const sendersAtOnce = 4

type guestSender struct {
	server *Server
	wake   chan struct{}
	done   chan struct{}
	stop   func()
}

func newGuestSender(s *Server) *guestSender {
	ctx, cancel := context.WithCancel(context.Background())
	g := &guestSender{server: s, wake: make(chan struct{}, 1), done: make(chan struct{}), stop: cancel}
	go g.run(ctx)
	return g
}

// execer is a database or a transaction.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// add queues a message. The same dedupe name is only ever queued once.
func (g *guestSender) add(j guestJob) error {
	if err := g.put(context.Background(), g.server.control.db, j); err != nil {
		return err
	}
	g.nudge()
	return nil
}

// put writes a message to the queue, in the caller's transaction when the
// message must exist exactly when something else does (T188): then a crash
// can't keep one and lose the other. Call nudge after the commit.
func (g *guestSender) put(ctx context.Context, db execer, j guestJob) error {
	if j.dedupe == "" {
		j.dedupe = auth.RandomToken(12)
	}
	body, err := json.Marshal(j)
	if err != nil {
		return err
	}
	now := stamp(time.Now())
	_, err = db.ExecContext(ctx, `INSERT INTO guest_outbox(tenant_id,dedupe,purpose,booking_ref,payload,next_at,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(dedupe) DO NOTHING`, j.tenant, j.dedupe, j.purpose, j.booking, string(body), now, now, now)
	if err != nil {
		g.server.log.Error("guest message not queued", "purpose", j.purpose, "err", err)
	}
	return err
}

// nudge has the queue looked at now instead of at the next tick.
func (g *guestSender) nudge() {
	select {
	case g.wake <- struct{}{}:
	default:
	}
}

func (g *guestSender) run(ctx context.Context) {
	defer close(g.done)
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	cleaned := time.Time{}
	for {
		for ctx.Err() == nil {
			n, err := g.sendDue(ctx)
			if err != nil && ctx.Err() == nil {
				g.server.log.Error("guest messages", "err", err)
			}
			if n == 0 || err != nil {
				break
			}
		}
		if time.Since(cleaned) > 6*time.Hour { // keep the record a month
			cleaned = time.Now()
			g.server.control.db.ExecContext(ctx, `DELETE FROM guest_outbox WHERE status!='waiting' AND updated_at<?`, stamp(cleaned.AddDate(0, 0, -30)))
			if _, err := g.server.forgetHelp(ctx, g.server.cfg.HelpKeepDays); err != nil {
				g.server.log.Error("old help requests", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-g.wake:
		case <-tick.C:
		}
	}
}

// sendDue sends what is due, a few at a time, and says how many it tried.
// Hotels take turns, so one with hundreds waiting can't hold up another's
// confirmation, and invitations to review go after everything else (T221).
func (g *guestSender) sendDue(ctx context.Context) (int, error) {
	type row struct {
		id       int64
		attempts int
		job      guestJob
	}
	rows, err := g.server.control.db.QueryContext(ctx, `SELECT id,tenant_id,purpose,booking_ref,payload,attempts FROM (
		SELECT *, row_number() OVER (PARTITION BY tenant_id ORDER BY purpose='review',next_at,id) AS turn
		FROM guest_outbox WHERE status='waiting' AND next_at<=?) ORDER BY turn,next_at,id LIMIT 20`, stamp(time.Now()))
	if err != nil {
		return 0, err
	}
	var due []row
	for rows.Next() {
		var r row
		var body string
		if err := rows.Scan(&r.id, &r.job.tenant, &r.job.purpose, &r.job.booking, &body, &r.attempts); err != nil {
			rows.Close()
			return 0, err
		}
		json.Unmarshal([]byte(body), &r.job) // an unreadable one has nothing to send and is closed
		due = append(due, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, sendersAtOnce)
	for _, r := range due {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wg.Done() }()
			errText := g.send(ctx, &r.job)
			if ctx.Err() != nil && errText != "" {
				return // shutting down: tried again after the restart
			}
			g.finish(r.id, r.attempts+1, r.job, errText)
		}()
	}
	wg.Wait()
	return len(due), nil
}

// send tries what is left of a message, emptying each part that went out.
func (g *guestSender) send(parent context.Context, j *guestJob) string {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	sms, mail := g.server.smsProvider(), g.server.emailProvider()
	track := func(channel string, e error) error { return g.server.track(j.tenant, channel, j.purpose, e) }
	var errs []string
	if to := NigerianNumber(j.Phone); to == "" || j.SMS == "" {
		j.SMS = ""
	} else if sms.enabled() {
		if j.Template != "" {
			wa, cancelWA := context.WithTimeout(ctx, 8*time.Second)
			if track("whatsapp", sms.whatsapp(wa, to, *j)) == nil {
				j.SMS = ""
			}
			cancelWA()
			j.Template = "" // later tries use only SMS
		}
		if j.SMS != "" {
			if err := track("sms", sms.Send(ctx, to, j.SMS)); err != nil {
				errs = append(errs, "sms: "+err.Error())
			} else {
				j.SMS = ""
			}
		}
	}
	if !strings.Contains(j.Email, "@") {
		j.Mail = ""
	} else if mail.enabled() && j.Mail != "" {
		if err := track("email", mail.sendGuest(ctx, *j)); err != nil {
			errs = append(errs, "email: "+err.Error())
		} else {
			j.Mail = ""
		}
	}
	return strings.Join(errs, "; ")
}

func (g *guestSender) finish(id int64, attempts int, j guestJob, errText string) {
	db, now := g.server.control.db, time.Now()
	if errText == "" {
		db.Exec(`UPDATE guest_outbox SET status='sent',payload='{}',attempts=?,last_error='',updated_at=? WHERE id=?`, attempts, stamp(now), id)
		return
	}
	g.server.log.Warn("guest message failed", "purpose", j.purpose, "attempt", attempts)
	if attempts > len(retryAfter) {
		db.Exec(`UPDATE guest_outbox SET status='failed',payload='{}',attempts=?,last_error=?,updated_at=? WHERE id=?`, attempts, errText, stamp(now), id)
		if t, err := g.server.control.TenantByID(context.Background(), j.tenant); err == nil && j.booking != "" {
			g.server.alertKind(t, "message_failed", "We couldn't reach the guest of booking "+j.booking+" by SMS or email. Please call them on "+j.Phone+".")
		}
		return
	}
	body, _ := json.Marshal(j)
	db.Exec(`UPDATE guest_outbox SET payload=?,attempts=?,last_error=?,next_at=?,updated_at=? WHERE id=?`,
		string(body), attempts, errText, stamp(now.Add(retryAfter[attempts-1])), stamp(now), id)
}

// messageState is how a booking's latest message of a kind is doing:
// waiting, sent, failed, or "" when there is none.
func (s *Server) messageState(ctx context.Context, tenant int64, booking, purpose string) string {
	var state string
	err := s.control.db.QueryRowContext(ctx, `SELECT status FROM guest_outbox WHERE tenant_id=? AND booking_ref=? AND purpose=? ORDER BY id DESC LIMIT 1`, tenant, booking, purpose).Scan(&state)
	if err == sql.ErrNoRows {
		return ""
	}
	return state
}
