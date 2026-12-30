package cloud

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Subscription reminders to the hotel's owner, by email, SMS and Telegram
// (the owner's choice). Each message is sent at most once per channel,
// whatever happens to the billing loop (billing_notices). These go out even
// while a hotel is suspended for non-payment, and do not depend on the
// owner's alert switches: they are how the owner learns how to restore it.

type billMsg struct {
	subject, text, sms string
	sms2               bool // also by SMS
}

// billNotice sends one kind of reminder about a bill.
func (s *Server) billNotice(ctx context.Context, t Tenant, kind string, inv Invoice, sub Subscription) {
	s.billNoticeExtra(ctx, t, kind, inv, sub, "", "")
}

// billNoticeExtra is billNotice with the reason a card was declined and the
// day, for reminders that may be sent again on another day.
func (s *Server) billNoticeExtra(ctx context.Context, t Tenant, kind string, inv Invoice, sub Subscription, why, day string) {
	set, err := s.control.BillingSettings(ctx)
	if err != nil {
		return
	}
	m := s.billMessage(t, kind, inv, sub, set, why)
	key := fmt.Sprintf("%s:%d", kind, inv.ID)
	if day != "" {
		key += ":" + day
	}
	s.remindOwner(ctx, t, key, m)
}

// reminder is one message waiting for the end of a billing run.
type reminder struct {
	t   Tenant
	key string
	m   billMsg
}

const (
	reminderSenders = 4 // hotels written to at the same time
	reminderTries   = 5 // failures in a row before a channel is left alone until the next run
)

// channelTrouble counts failures in a row on each channel during one run.
type channelTrouble struct{ email, sms, telegram atomic.Int32 }

func (c *channelTrouble) of(channel string) *atomic.Int32 {
	switch channel {
	case "email":
		return &c.email
	case "sms":
		return &c.sms
	}
	return &c.telegram
}

// sendReminders sends what a billing run queued. A company that doesn't
// answer is tried for a few hotels, then left alone: what wasn't sent is
// queued again by the next run.
func (s *Server) sendReminders(ctx context.Context, run *billRun) {
	jobs := make(chan reminder)
	var trouble channelTrouble
	var sent, unsent atomic.Int64
	var senders sync.WaitGroup
	for range min(reminderSenders, len(run.queue)) {
		senders.Add(1)
		go func() {
			defer senders.Done()
			for r := range jobs {
				ok, failed := s.sendReminder(ctx, r, &trouble)
				sent.Add(int64(ok))
				unsent.Add(int64(failed))
			}
		}()
	}
	for _, r := range run.queue {
		if ctx.Err() != nil {
			break
		}
		jobs <- r
	}
	close(jobs)
	senders.Wait()
	run.queue, run.Messages, run.Unsent = nil, int(sent.Load()), int(unsent.Load())
}

// remindOwner sends one reminder by every channel the owner has, each once.
// During a billing run it waits until the bills are done.
func (s *Server) remindOwner(ctx context.Context, t Tenant, key string, m billMsg) {
	if run := runOf(ctx); run != nil {
		run.queue = append(run.queue, reminder{t, key, m})
		return
	}
	s.sendReminder(ctx, reminder{t, key, m}, &channelTrouble{})
}

func (s *Server) sendReminder(ctx context.Context, r reminder, trouble *channelTrouble) (sent, unsent int) {
	t, key, m := r.t, r.key, r.m
	email, _ := s.control.OwnerEmail(ctx, t.ID)
	if cur, err := s.control.TenantByID(ctx, t.ID); err == nil {
		t = cur // the latest phone number and Telegram chat
	}
	send := func(channel string, ready bool, fn func(context.Context) error) {
		if !ready {
			return
		}
		bad := trouble.of(channel)
		if bad.Load() >= reminderTries {
			unsent++
			return
		}
		claimed, err := s.control.ClaimNotice(ctx, key, channel)
		if err != nil || !claimed {
			return
		}
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		err = fn(cctx)
		if channel == "email" || channel == "sms" {
			s.track(t.ID, channel, "billing", err)
		}
		if err == nil {
			sent++
			bad.Store(0)
		} else {
			unsent++
			bad.Add(1)
			// Try again on the next run, also when this one is being stopped.
			s.control.ReleaseNotice(context.WithoutCancel(ctx), key, channel)
			s.log.Error("billing reminder", "hotel", t.Slug, "notice", key, "channel", channel, "err", err)
		}
	}
	send("email", s.emailProvider().enabled() && strings.Contains(email, "@"), func(c context.Context) error {
		return s.emailProvider().Send(c, email, "HMS", t.Name+": "+m.subject, t.Name+"\n\n"+m.text)
	})
	send("sms", m.sms2 && s.smsProvider().enabled() && NigerianNumber(t.Phone) != "", func(c context.Context) error {
		return s.smsProvider().Send(c, NigerianNumber(t.Phone), m.sms)
	})
	bot := s.bot()
	send("telegram", bot.enabled() && t.TelegramChatID != "", func(c context.Context) error {
		return bot.Send(c, t.TelegramChatID, t.Name+"\n"+m.text)
	})
	return sent, unsent
}

const trialWordDays = 30 // the first word that a free time ends comes this early

// trialEnding is an early word to the owner, a month before a long free time
// ends, with what it will cost. A hotel is never charged without paying a
// bill or switching on automatic payment itself.
func (s *Server) trialEnding(ctx context.Context, t Tenant, sub Subscription, set BillingSettings, today string) {
	if !sub.Trial || today < addDays(sub.DueDate, -trialWordDays) || today >= addDays(sub.DueDate, -billDaysAhead) {
		return
	}
	if at, err := time.Parse(time.RFC3339, t.CreatedAt); err != nil || today < addDays(lagosDate(at), 14) {
		return // just joined: the sign-up page said it all
	}
	rooms, _, _, err := s.roomsToBill(ctx, t.ID, set, today)
	cost := planFor(set, sub, sub.DueDate).month(rooms)
	if err != nil || cost == 0 {
		return
	}
	day := shortDate(sub.DueDate)
	s.remindOwner(ctx, t, fmt.Sprintf("trial30:%d:%s", t.ID, sub.DueDate), billMsg{
		subject: "Your free time ends on " + day,
		text: fmt.Sprintf("Your free time on %s ends on %s. After that it is about %s a month for the rooms you have now. You don't need to do anything yet: your first bill comes a week before. Nothing is taken from you unless you pay a bill, or switch on automatic payment. See it here: %s",
			Brand(), day, Naira(cost), s.payURL()),
	})
}

// payURL is where the owner pays: the Subscription card of the dashboard.
func (s *Server) payURL() string { return s.cfg.PublicURL + "/owner/#billing" }

// shortPayURL is payURL without the scheme, for SMS.
func (s *Server) shortPayURL() string {
	if u, err := url.Parse(s.cfg.PublicURL); err == nil && u.Host != "" {
		return u.Host + "/owner"
	}
	return s.cfg.PublicURL + "/owner"
}

func (s *Server) billMessage(t Tenant, kind string, inv Invoice, sub Subscription, set BillingSettings, why string) billMsg {
	amount := Naira(inv.AmountKobo)
	smsAmount := strings.Replace(amount, "₦", "N", 1)
	due := shortDate(inv.PeriodStart)
	suspendOn := shortDate(addDays(inv.PeriodStart, set.GraceDays))
	how := inv.How()
	if inv.RoomsDay != "" {
		how += ", the most you had switched on in the last month, on " + shortDate(inv.RoomsDay)
	}
	card := ""
	if sub.AutoCharge && sub.CardLabel != "" {
		card = " Your " + sub.CardLabel + " will be charged automatically on that day."
		if sub.Yearly && inv.YearKobo > 0 {
			card = " Your " + sub.CardLabel + " will be charged " + Naira(inv.YearKobo) + " for a year automatically on that day."
		}
	}
	if free := inv.freeMonths(); free > 0 && !(sub.AutoCharge && sub.Yearly) {
		card += fmt.Sprintf(" Or pay %s for the whole year: %s free.", Naira(inv.YearKobo), plural(int(free), "month"))
	}
	pay := " Pay here: " + s.payURL()
	short := s.shortPayURL()
	var m billMsg
	switch kind {
	case "due_soon":
		m.sms2 = true
		if sub.Trial {
			m.subject = "Your free trial ends on " + due
			m.text = fmt.Sprintf("Your free HMS trial ends on %s. The subscription is %s a month (%s).%s%s", due, amount, how, card, pay)
			m.sms = fitSMS("HMS: {hotel} free trial ends "+due+". Pay "+smsAmount+" at "+short, t.Name)
		} else {
			m.subject = "Your HMS subscription is due on " + due
			m.text = fmt.Sprintf("Your HMS subscription of %s (%s) is due on %s.%s%s", amount, how, due, card, pay)
			m.sms = fitSMS("HMS: {hotel} subscription "+smsAmount+" due "+due+". Pay at "+short, t.Name)
		}
	case "overdue":
		m.sms2 = true
		m.subject = "Your HMS subscription is overdue"
		m.text = fmt.Sprintf("Your HMS subscription of %s is overdue: it was due on %s. Online booking will stop on %s unless it is paid. Your hotel PC and staff app keep working.%s",
			amount, due, suspendOn, pay)
		m.sms = fitSMS("HMS: {hotel} subscription "+smsAmount+" is overdue. Online booking stops "+suspendOn+". Pay at "+short, t.Name)
	case "suspended":
		m.sms2 = true
		m.subject = "Online booking suspended: subscription unpaid"
		m.text = fmt.Sprintf("Online booking suspended: your HMS subscription of %s (due %s) is unpaid. Guest messages and alerts are paused too. Your hotel PC, staff app and all your data keep working. Everything comes back as soon as you pay.%s",
			amount, due, pay)
		m.sms = fitSMS("HMS: {hotel} online booking suspended, subscription unpaid. Hotel PC still works. Pay "+smsAmount+" at "+short, t.Name)
	case "paid":
		m.subject = "Payment received: thank you"
		forWhat := "your HMS subscription"
		if inv.Months > 1 {
			forWhat = "a year of your HMS subscription"
		}
		m.text = fmt.Sprintf("We received %s for %s. Thank you. Your next bill is due on %s.", amount, forWhat, shortDate(sub.DueDate))
	case "card_failed":
		m.sms2 = true
		m.subject = "We could not charge your card"
		m.text = fmt.Sprintf("We could not charge your %s for your HMS subscription of %s (%s). We will try again tomorrow, or you can pay another way now.%s",
			sub.CardLabel, amount, why, pay)
		m.sms = fitSMS("HMS: {hotel} card payment of "+smsAmount+" failed. Pay at "+short, t.Name)
	}
	return m
}

// fitSMS puts the hotel name into tmpl at {hotel}, shortening the name so
// the message stays in one 160-character SMS part.
func fitSMS(tmpl, hotel string) string {
	hotel = strings.Map(func(r rune) rune {
		if r > 127 {
			return -1 // keep to plain characters (GSM alphabet)
		}
		return r
	}, hotel)
	room := 160 - (len(tmpl) - len("{hotel}"))
	if room < 0 {
		room = 0
	}
	if len(hotel) > room {
		hotel = strings.TrimSpace(hotel[:room])
	}
	out := strings.Replace(tmpl, "{hotel}", hotel, 1)
	if len(out) > 160 {
		out = out[:160]
	}
	return out
}
