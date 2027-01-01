package cloud

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"hms/internal/hotel"
)

// Hotel events (T28). Events are recorded at the hotel (hotel/events.go) and
// reach the VPS copy with the rest of the change log. The VPS sends the
// alerts, because the hotel PC never calls outside services (rule 1).
//
// - One goroutine sends for all hotels (rule 13). It runs when a hotel PC's
//   push brings new changes, or when a cloud-only hotel records an event;
//   an idle hotel costs nothing and its database is not opened.
// - Each hotel's copy remembers the last event sent (meta events_sent_id).
//   Save progress only after the named alerts reach the durable queue.
//   A retry may repeat the enqueue, never the underlying hotel event.
// - Events older than EventDelayedAfter are marked as delayed (the hotel was
//   offline); events older than EventMaxAge are dropped, so a hotel that
//   reconnects after a long outage does not flood its owner.

const metaEventsSent = "events_sent_id"

type eventQueue struct {
	mu      sync.Mutex
	pending map[int64]bool
	wake    chan struct{}
}

// kickEvents asks the sender to look at a hotel's new events. It never
// blocks, so it is safe to call from a write's commit hook.
func (s *Server) kickEvents(tenantID int64) {
	q := &s.events
	q.mu.Lock()
	if q.pending == nil {
		q.pending = map[int64]bool{}
	}
	q.pending[tenantID] = true
	q.mu.Unlock()
	select {
	case s.eventsWake() <- struct{}{}:
	default:
	}
}

func (s *Server) eventsWake() chan struct{} {
	q := &s.events
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.wake == nil {
		q.wake = make(chan struct{}, 1)
	}
	return q.wake
}

func (s *Server) eventLoop(ctx context.Context) {
	wake := s.eventsWake()
	// One shared timer for quiet hotels with an unsuccessful enqueue.
	retry := map[int64]bool{}
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-tick.C:
			for id := range retry {
				s.kickEvents(id)
			}
			continue
		}
		q := &s.events
		q.mu.Lock()
		ids := make([]int64, 0, len(q.pending))
		for id := range q.pending {
			ids = append(ids, id)
		}
		q.pending = map[int64]bool{}
		q.mu.Unlock()
		for _, id := range ids {
			if ctx.Err() != nil {
				return
			}
			delete(retry, id)
			if err := s.readEvents(ctx, id, true); err != nil && ctx.Err() == nil {
				retry[id] = true
				s.log.Error("hotel events", "tenant", id, "err", err)
			}
		}
	}
}

// SendEvents sends any new events of one hotel now (tests and tools).
func (s *Server) SendEvents(ctx context.Context, tenantID int64) error {
	return s.sendEvents(ctx, tenantID)
}

func (s *Server) sendEvents(ctx context.Context, tenantID int64) error {
	return s.readEvents(ctx, tenantID, false)
}

func (s *Server) readEvents(ctx context.Context, tenantID int64, onePage bool) error {
	s.eventsMu.Lock() // one sender at a time, so a position is never read twice
	defer s.eventsMu.Unlock()
	t, err := s.control.TenantByID(ctx, tenantID)
	if err != nil {
		return err
	}
	h, err := s.hotelDB(t)
	if err != nil {
		return err
	}
	v, err := h.Meta(ctx, metaEventsSent)
	if err != nil {
		return err
	}
	after, _ := strconv.ParseInt(v, 10, 64)
	maxAge, delayedAfter := s.cfg.EventMaxAge, s.cfg.EventDelayedAfter
	if maxAge == 0 {
		maxAge = 6 * time.Hour
	}
	if delayedAfter == 0 {
		delayedAfter = 2 * time.Minute
	}
	for {
		list, err := h.EventsAfter(ctx, after, 100)
		if err != nil || len(list) == 0 {
			return err
		}
		// Invitations to review come before the place in the list is saved:
		// asking twice is harmless (one per stay), so stopping here can't lose
		// one. A hotel back after a day without internet still asks its guests,
		// although its old alerts are dropped (T189).
		for _, e := range list {
			if invitesReview(e, time.Now()) {
				s.inviteReview(ctx, t, h, e.Subject)
			}
		}
		// Alerts too: each event is queued once (T221), so they come first and
		// a restart in between neither loses one nor sends it again.
		dropped := 0
		var receipts []hotel.Event
		for _, e := range list {
			at, err := time.Parse(time.RFC3339, e.CreatedAt)
			if err != nil {
				continue
			}
			age := time.Since(at)
			if age > maxAge {
				dropped++
				continue
			}
			if e.Kind == hotel.EventPayment {
				receipts = append(receipts, e)
			}
			if err := s.eventAlert(t, e, at, age > delayedAfter); err != nil {
				return err // looked at again; those already queued stay queued once
			}
		}
		after = list[len(list)-1].ID
		if err := h.SetMeta(ctx, metaEventsSent, strconv.FormatInt(after, 10)); err != nil {
			return err
		}
		for _, e := range receipts {
			s.tellReceipt(ctx, t, h, e)
		}
		if dropped > 0 {
			s.log.Info("dropped old hotel events", "hotel", t.Slug, "count", dropped)
		}
		if onePage {
			if len(list) == 100 {
				s.kickEvents(tenantID)
			}
			return nil
		}
	}
}

// eventAlert sends one event to the owner, if they have that kind of alert
// switched on (T29).
func (s *Server) eventAlert(t Tenant, e hotel.Event, at time.Time, delayed bool) error {
	kind, ok := eventAlertKind[e.Kind]
	text := eventText(e)
	if !ok || text == "" {
		return nil
	}
	if delayed {
		text += fmt.Sprintf("\n(Delayed: this happened at %s while the hotel was offline.)", at.In(lagos()).Format("15:04 on 2 Jan"))
	}
	return s.alertOnce(t, kind, fmt.Sprintf("event|%d|%d|%s", t.ID, e.ID, e.CreatedAt), text)
}

// eventText is the alert for an event ("" for kinds that send nothing).
// Booking events carry the booking reference as their subject.
func eventText(e hotel.Event) string {
	switch e.Kind {
	case hotel.EventCheckIn:
		return "Check-in (" + e.Subject + "). " + e.Details
	case hotel.EventCheckOut:
		return "Check-out (" + e.Subject + "). " + e.Details
	case hotel.EventLateCheckout:
		return "Late check-out charged (" + e.Subject + "). " + e.Details
	case hotel.EventDeskBooking:
		return "New booking at the desk (" + e.Subject + "). " + e.Details
	case hotel.EventPayment:
		return "Payment received (" + e.Subject + "). " + e.Details
	case hotel.EventOverstay:
		return "Still in after their check-out date (day closed " + e.Subject + "): " + e.Details
	case hotel.EventLowStock:
		return "Low stock: " + e.Subject + ", " + e.Details
	case hotel.EventOutOfOrder:
		text := e.Subject + " is out of order"
		if e.Details != "" {
			text += ": " + e.Details
		}
		return text
	case hotel.EventStaffLogin:
		return "Staff login: " + e.Subject + " (" + e.Details + ")"
	case hotel.EventPowerOverride:
		return "MANUAL POWER REQUEST. " + e.Subject + ": " + e.Details
	case hotel.EventPowerTamper:
		return "POWER ON IN AN EMPTY ROOM. " + e.Subject + ": " + e.Details
	case hotel.EventDeviceUnreachable:
		return "Power device not answering: " + e.Subject + ". " + e.Details
	}
	return ""
}

// inviteWithin is how long after a check-out the guest is still asked for a
// review, for a hotel that was without internet.
const inviteWithin = 7 * 24 * time.Hour

func invitesReview(e hotel.Event, now time.Time) bool {
	at, err := time.Parse(time.RFC3339, e.CreatedAt)
	return err == nil && e.Kind == hotel.EventCheckOut && now.Sub(at) < inviteWithin
}
