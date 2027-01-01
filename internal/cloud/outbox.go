package cloud

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/textproto"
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
// sends the SMS again.
//
// A message is taken, in the database, before it is sent (T241), so two
// senders never send the same one, and one that can't be noted afterwards
// waits like any other instead of going out again at once. If a provider
// accepts a message and the VPS stops before noting it, that one message can
// still go out twice; the other choice was to lose it.
//
// "sent" means an SMS or email company took it, not that the guest read it. A
// message nobody took is never called sent.
//
// While a company is down, the messages for it wait without using up their
// tries, and it is asked about once a minute instead of for every message.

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
	Sent     bool   `json:"sent,omitempty"` // a company took the SMS or the email

	tenant           int64
	purpose, booking string
	dedupe           string
}

// retryAfter is the wait after each failed try: about ten hours in all, long
// enough for an outage or an empty SMS wallet to be noticed and fixed.
var retryAfter = []time.Duration{5 * time.Second, 15 * time.Second, time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 3 * time.Hour, 6 * time.Hour}

const (
	sendersAtOnce = 4
	outageAfter   = 5                // answers missed in a row before a company is called down
	outageRest    = time.Minute      // how long it is then left alone
	messageUseful = 24 * time.Hour   // after that, a message says nothing useful
	messageLease  = 2 * time.Minute  // longer than every try at one message together
	mailTime      = 25 * time.Second // for one email
	awaitingReply = "awaiting reply"
)

var smsTime = 20 * time.Second // for one SMS

// company is an SMS or email company, as we see it now.
type company struct {
	mu     sync.Mutex
	missed int // in a row
	since  time.Time
	rest   time.Time
}

// resting is how long to leave the company alone, 0 when it may be asked.
func (c *company) resting(now time.Time) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return max(0, c.rest.Sub(now))
}

// heard notes how a try went. Only the company's own trouble counts, not a
// wrong number.
func (c *company) heard(err error, now time.Time) {
	down, slowDown := companyDown(err)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !down {
		c.missed, c.since, c.rest = 0, time.Time{}, time.Time{}
		return
	}
	if c.missed++; c.missed == 1 {
		c.since = now
	}
	if c.missed >= outageAfter || slowDown {
		c.rest = now.Add(outageRest)
	}
}

// down is since when the company hasn't answered, or zero.
func (c *company) down() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.missed < outageAfter {
		return time.Time{}
	}
	return c.since
}

// companyDown says whether a failed try is the company's trouble (or our
// account there), and whether it asks us to slow down.
func companyDown(err error) (down, slowDown bool) {
	if err == nil {
		return false, false
	}
	var te *termiiError
	if errors.As(err, &te) {
		return te.code == 0 || te.code == 401 || te.code == 402 || te.code == 403 || te.code == 429 || te.code >= 500, te.code == 429
	}
	var me *MailError
	if errors.As(err, &me) {
		return me.Stage == "connect" || me.Stage == "secure" || me.Stage == "login", false
	}
	return true, false
}

// neverTaken says that an email address will be refused tomorrow too.
func neverTaken(err error) bool {
	var me *MailError
	var reply *textproto.Error
	return errors.As(err, &me) && me.Stage == "recipient" && errors.As(err, &reply) && reply.Code >= 500
}

// whyNot is a failed try in a few words, without the guest's number or
// address: it is kept after the message itself is emptied.
func whyNot(err error) string {
	var te *termiiError
	var me *MailError
	switch {
	case errors.As(err, &te) && te.code == 0:
		return "no answer"
	case errors.As(err, &te):
		return fmt.Sprintf("refused (%d)", te.code)
	case errors.As(err, &me):
		return me.Stage
	}
	return "not sent"
}

// later adds up to a fifth to a wait, so that messages that failed together
// don't all come back together.
func later(d time.Duration) time.Duration { return d + rand.N(d/5+1) }

type guestSender struct {
	sms, mail company
	server    *Server
	wake      chan struct{}
	done      chan struct{}
	stop      func()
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

// rested lets every company be asked again now.
func (g *guestSender) rested() {
	for _, c := range []*company{&g.sms, &g.mail} {
		c.mu.Lock()
		c.rest = time.Time{}
		c.mu.Unlock()
	}
}

// outgoing is a message taken for one try.
type outgoing struct {
	id       int64
	attempts int // this try included
	created  string
	job      guestJob
}

// due takes what is to be sent now. Hotels take turns, so one with hundreds
// waiting can't hold up another's confirmation, and invitations to review go
// after everything else (T221).
func (g *guestSender) due(ctx context.Context) ([]outgoing, error) {
	db := g.server.control.db
	now := stamp(time.Now())
	rows, err := db.QueryContext(ctx, `SELECT id,tenant_id,purpose,booking_ref,payload,attempts,created_at FROM (
		SELECT *, row_number() OVER (PARTITION BY tenant_id ORDER BY purpose='review',next_at,id) AS turn
		FROM guest_outbox WHERE status='waiting' AND next_at<=?) ORDER BY turn,next_at,id LIMIT 20`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []outgoing
	for rows.Next() {
		var r outgoing
		var body string
		if err := rows.Scan(&r.id, &r.job.tenant, &r.job.purpose, &r.job.booking, &body, &r.attempts, &r.created); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(body), &r.job) // an unreadable one has nothing to send and is closed
		list = append(list, r)
	}
	if err := rows.Err(); err != nil || len(list) == 0 {
		return nil, err
	}
	rows.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	taken := list[:0]
	for _, r := range list {
		res, err := tx.ExecContext(ctx, `UPDATE guest_outbox SET attempts=attempts+1,next_at=?,last_error=?,updated_at=? WHERE id=? AND status='waiting' AND attempts=? AND next_at<=?`,
			stamp(time.Now().Add(messageLease)), awaitingReply, now, r.id, r.attempts, now)
		if err != nil {
			return nil, err
		}
		if n, err := res.RowsAffected(); err != nil {
			return nil, err
		} else if n == 1 {
			r.attempts++
			taken = append(taken, r)
		}
	}
	return taken, tx.Commit()
}

// sendDue sends what is due, a few at a time, and says how many it took.
func (g *guestSender) sendDue(ctx context.Context) (int, error) {
	list, err := g.due(ctx)
	if err != nil {
		return 0, err
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, sendersAtOnce)
	for _, r := range list {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wg.Done() }()
			if r.attempts > len(retryAfter)+1 || ctx.Err() != nil { // never noted, or stopping
				g.finish(r, tryResult{untried: ctx.Err() != nil, errs: []string{"not noted"}})
				return
			}
			res := g.send(ctx, &r.job)
			if ctx.Err() != nil && len(res.errs) > 0 {
				res = tryResult{untried: true} // shutting down: tried again after the restart
			}
			g.finish(r, res)
		}()
	}
	wg.Wait()
	return len(list), nil
}

// tryResult is how one try at a message went.
type tryResult struct {
	errs    []string      // what went wrong, in a few words
	wait    time.Duration // a company is resting: how long
	untried bool          // nothing was asked of anybody
	over    bool          // what is left can't be sent, today or tomorrow
}

// send tries what is left of a message, emptying each part that went out.
// Each company has a time of its own, so a slow one doesn't stop the other.
func (g *guestSender) send(ctx context.Context, j *guestJob) (res tryResult) {
	sms, mail := g.server.smsProvider(), g.server.emailProvider()
	track := func(channel string, e error) error { return g.server.track(j.tenant, channel, j.purpose, e) }
	try := func(limit time.Duration, f func(context.Context) error) error {
		c, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		return f(c)
	}
	tried, left := false, false
	rest := func(c *company) bool {
		wait := c.resting(time.Now())
		if wait > 0 {
			left = true
			res.wait = max(res.wait, wait)
		}
		return wait > 0
	}
	off := false
	if to := NigerianNumber(j.Phone); to == "" || j.SMS == "" {
		j.SMS = ""
	} else if !sms.enabled() {
		off = true
	} else if !rest(&g.sms) {
		tried = true
		if j.Template != "" {
			if track("whatsapp", try(8*time.Second, func(c context.Context) error { return sms.whatsapp(c, to, *j) })) == nil {
				j.SMS, j.Sent = "", true
			}
			j.Template = "" // later tries use only SMS
		}
		if j.SMS != "" {
			err := track("sms", try(smsTime, func(c context.Context) error { return sms.Send(c, to, j.SMS) }))
			if ctx.Err() == nil {
				g.sms.heard(err, time.Now())
			}
			if err != nil {
				left = true
				res.errs = append(res.errs, "sms: "+whyNot(err))
			} else {
				j.SMS, j.Sent = "", true
			}
		}
	}
	if !strings.Contains(j.Email, "@") || j.Mail == "" {
		j.Mail = ""
	} else if !mail.enabled() {
		off = true
	} else if !rest(&g.mail) {
		tried = true
		err := track("email", try(mailTime, func(c context.Context) error { return mail.sendGuest(c, *j) }))
		if ctx.Err() == nil {
			g.mail.heard(err, time.Now())
		}
		switch {
		case err == nil:
			j.Mail, j.Sent = "", true
		case neverTaken(err):
			j.Mail = ""
			res.errs = append(res.errs, "email: address refused")
		default:
			left = true
			res.errs = append(res.errs, "email: "+whyNot(err))
		}
	}
	switch {
	case left:
		res.untried = !tried
	case j.Sent: // all of it, or all that can be
		res.over = true
	case off: // may be switched on again
		res.errs = append(res.errs, "not set up")
	default:
		res.over = true
		if len(res.errs) == 0 {
			res.errs = append(res.errs, "no number or address")
		}
	}
	return res
}

// finish notes how a try went, if the message is still this try's.
func (g *guestSender) finish(r outgoing, res tryResult) {
	now, j := time.Now(), r.job
	note := func(query string, args ...any) bool {
		out, err := g.server.control.db.Exec(`UPDATE guest_outbox SET `+query+`,updated_at=? WHERE id=? AND status='waiting' AND attempts=? AND last_error=?`,
			append(args, stamp(now), r.id, r.attempts, awaitingReply)...)
		if err != nil { // it waits out its lease, and then this is known to be a later try
			g.server.log.Error("guest message not noted", "purpose", j.purpose, "err", err)
			return false
		}
		n, _ := out.RowsAffected()
		return n == 1
	}
	why := strings.Join(res.errs, "; ")
	made, err := time.Parse(time.RFC3339, r.created)
	old := err == nil && now.Sub(made) > messageUseful
	switch {
	case res.over && j.Sent:
		note(`status='sent',payload='{}',last_error=?`, why)
	case !res.over && !old && (res.untried || r.attempts <= len(retryAfter)):
		body, _ := json.Marshal(j)
		wait, attempts := res.wait, r.attempts
		if res.untried {
			attempts-- // nobody was asked
		} else {
			g.server.log.Warn("guest message failed", "purpose", j.purpose, "attempt", r.attempts, "why", why)
			wait = max(wait, retryAfter[r.attempts-1])
		}
		if wait > 0 {
			wait = later(wait)
		}
		note(`payload=?,last_error=?,next_at=?,attempts=?`, string(body), why, stamp(now.Add(wait)), attempts)
	case j.Sent: // the guest was reached one way; the other way never worked
		note(`status='sent',payload='{}',last_error=?`, why)
	default:
		g.server.log.Warn("guest message given up", "purpose", j.purpose, "attempt", r.attempts, "why", why)
		if note(`status='failed',payload='{}',last_error=?`, why) && j.booking != "" {
			g.giveUp(j)
		}
	}
}

// giveUp asks the hotel to reach the guest itself.
func (g *guestSender) giveUp(j guestJob) {
	t, err := g.server.control.TenantByID(context.Background(), j.tenant)
	if err != nil {
		return
	}
	text := "We couldn't reach the guest of booking " + j.booking + " by SMS or email. "
	if j.Phone != "" {
		text += "Please call them on " + j.Phone + "."
	} else {
		text += "Please check the phone number and email on the booking."
	}
	g.server.alertKind(t, "message_failed", text)
}

// check is the line about guest messages in System health.
func (g *guestSender) check(ctx context.Context, now time.Time) check {
	var waiting, failed int
	var oldest string
	if err := g.server.control.db.QueryRowContext(ctx, `SELECT count(CASE WHEN status='waiting' THEN 1 END),coalesce(min(CASE WHEN status='waiting' THEN created_at END),''),
		count(CASE WHEN status='failed' AND updated_at>=? THEN 1 END) FROM guest_outbox`, stamp(now.Add(-24*time.Hour))).Scan(&waiting, &oldest, &failed); err != nil {
		g.server.log.Error("health check", "err", err)
		return check{"Messages to guests", "warn", "Could not be checked."}
	}
	c := check{"Messages to guests", "ok", fmt.Sprintf("%d waiting, %d given up on in the last 24 hours. Each is tried for about 10 hours.", waiting, failed)}
	if t, err := time.Parse(time.RFC3339, oldest); failed > 0 || err == nil && now.Sub(t) > time.Hour {
		c.State = "warn"
	}
	if failed >= 10 {
		c.State = "bad"
	}
	for _, p := range []struct {
		name string
		c    *company
	}{{"SMS company", &g.sms}, {"email server", &g.mail}} {
		if since := p.c.down(); !since.IsZero() {
			c.Text += " The " + p.name + " has not accepted anything since " + lagosTime(stamp(since)) + ". Check its account and balance."
			if c.State = "warn"; now.Sub(since) > 30*time.Minute || failed >= 10 {
				c.State = "bad"
			}
		}
	}
	return c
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

// unreached lists the bookings whose guest no message could reach in the last
// three days, for the owner's dashboard.
func (s *Server) unreached(ctx context.Context, tenant int64) []string {
	refs := []string{}
	rows, err := s.control.db.QueryContext(ctx, `SELECT DISTINCT booking_ref FROM guest_outbox o WHERE tenant_id=? AND booking_ref!='' AND status='failed' AND purpose!='review' AND updated_at>=?
		AND NOT EXISTS(SELECT 1 FROM guest_outbox n WHERE n.tenant_id=o.tenant_id AND n.booking_ref=o.booking_ref AND n.id>o.id AND n.status='sent') ORDER BY booking_ref LIMIT 20`,
		tenant, stamp(s.now().AddDate(0, 0, -3)))
	if err != nil {
		s.log.Error("guests not reached", "err", err)
		return refs
	}
	defer rows.Close()
	for rows.Next() {
		var ref string
		if rows.Scan(&ref) == nil {
			refs = append(refs, ref)
		}
	}
	return refs
}
