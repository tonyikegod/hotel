package cloud

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"sync"
	"time"

	"hms/internal/auth"
	"hms/internal/hotel"
	"hms/internal/link"
)

var (
	ErrOffline = &hotel.Error{Code: "offline", Msg: "the hotel's system is offline, so online booking is paused"}
	ErrTimeout = &hotel.Error{Code: "timeout", Msg: "the hotel's system did not answer in time"}
)

// Hub tracks which hotel servers are online and relays calls to them.
//
// "Online" means a poll from that hotel is open right now, or one ended less
// than the lease ago. When a hotel loses internet its polls stop, the lease
// runs out, and the VPS stops taking bookings for it on its own.
type Hub struct {
	mu    sync.Mutex
	links map[int64]*hotelLink
	lease time.Duration
	now   func() time.Time
}

type hotelLink struct {
	lastSeen time.Time
	// told is the last change in the hotel's own records, as its last poll
	// said; notTold until it says so, each time it comes back (T187).
	told    int64
	tells   bool // it is a PC that says so
	polling int
	queue   []link.Request
	wake    chan struct{}
	waiting map[string]chan link.Response
}

func newHub(lease time.Duration) *Hub {
	return &Hub{links: map[int64]*hotelLink{}, lease: lease, now: time.Now}
}

// get must be called with h.mu held.
func (h *Hub) get(tenantID int64) *hotelLink {
	l := h.links[tenantID]
	if l == nil {
		l = &hotelLink{wake: make(chan struct{}, 1), waiting: map[string]chan link.Response{}}
		h.links[tenantID] = l
	}
	return l
}

// Online reports whether bookings can be sent to this hotel now.
func (h *Hub) Online(tenantID int64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	l := h.links[tenantID]
	return l != nil && (l.polling > 0 || h.now().Sub(l.lastSeen) < h.lease)
}

const notTold = math.MaxInt64

// mostWaiting is how many questions one hotel PC may have open. A PC that
// stopped answering must not pile up work on the VPS (T221).
const mostWaiting = 64

// Told keeps what a poll says about the hotel's records. "" is a PC from
// before T187, which can't say.
func (h *Hub) Told(tenantID int64, seq string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	l := h.get(tenantID)
	if l.tells = seq != ""; !l.tells {
		l.told = 0
		return
	}
	n, err := strconv.ParseInt(seq, 10, 64)
	if err != nil || n < 0 {
		n = notTold // "stuck": nothing we have can be trusted
	}
	l.told = n
}

// Behind says whether our copy, which goes to change seq, misses changes the
// hotel already has. A hotel that was away says first how far it is.
func (h *Hub) Behind(tenantID, seq int64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	l := h.links[tenantID]
	return l != nil && l.tells && l.told > seq
}

// back notes that a hotel that was away is here again. Called with h.mu held,
// before lastSeen changes.
func (h *Hub) back(l *hotelLink) {
	if l.tells && l.polling == 0 && h.now().Sub(l.lastSeen) >= h.lease {
		l.told = notTold
	}
}

// Seen lists the hotels whose server is connected now, and when each hotel
// was last heard from since the program started.
func (h *Hub) Seen() (online []int64, last map[int64]time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	online, last = []int64{}, map[int64]time.Time{}
	for id, l := range h.links {
		last[id] = l.lastSeen
		if l.polling > 0 || h.now().Sub(l.lastSeen) < h.lease {
			online = append(online, id)
		}
	}
	return online, last
}

// LastSeen is when the hotel server last contacted the VPS.
func (h *Hub) LastSeen(tenantID int64) time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	if l := h.links[tenantID]; l != nil {
		return l.lastSeen
	}
	return time.Time{}
}

// Touch records contact (any authenticated call from the hotel server).
func (h *Hub) Touch(tenantID int64) {
	h.mu.Lock()
	l := h.get(tenantID)
	h.back(l)
	l.lastSeen = h.now()
	h.mu.Unlock()
}

// Poll waits up to wait for work for this hotel.
func (h *Hub) Poll(ctx context.Context, tenantID int64, wait time.Duration) []link.Request {
	if ctx.Err() != nil {
		return nil
	}
	h.mu.Lock()
	l := h.get(tenantID)
	l.polling++
	l.lastSeen = h.now()
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		l.polling--
		l.lastSeen = h.now()
		h.mu.Unlock()
	}()

	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		h.mu.Lock()
		if ctx.Err() != nil {
			h.mu.Unlock()
			return nil
		}
		if len(l.queue) > 0 {
			reqs := l.queue
			l.queue = nil
			h.mu.Unlock()
			return reqs
		}
		h.mu.Unlock()
		select {
		case <-l.wake:
		case <-timer.C:
			return nil
		case <-ctx.Done():
			return nil
		}
	}
}

// Call sends a request to the hotel server and waits for the answer.
// Business errors from the hotel come back as *hotel.Error.
func (h *Hub) Call(ctx context.Context, tenantID int64, method string, params, result any, timeout time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !h.Online(tenantID) {
		return ErrOffline
	}
	body, err := json.Marshal(params)
	if err != nil {
		return err
	}
	req := link.Request{ID: auth.RandomToken(12), Method: method, Params: body}
	ch := make(chan link.Response, 1)

	h.mu.Lock()
	l := h.get(tenantID)
	if err := ctx.Err(); err != nil {
		h.mu.Unlock()
		return err
	}
	if l.polling == 0 && h.now().Sub(l.lastSeen) >= h.lease || len(l.waiting) >= mostWaiting {
		h.mu.Unlock()
		return ErrOffline // never sent, so nothing can have happened there
	}
	l.waiting[req.ID] = ch
	l.queue = append(l.queue, req)
	h.mu.Unlock()
	select {
	case l.wake <- struct{}{}:
	default:
	}

	forget := func() {
		h.mu.Lock()
		delete(l.waiting, req.ID)
		for i, q := range l.queue {
			if q.ID == req.ID {
				l.queue = append(l.queue[:i], l.queue[i+1:]...)
				break
			}
		}
		h.mu.Unlock()
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case resp := <-ch:
		if resp.Code != "" {
			return hotel.FromCode(resp.Code, resp.Error)
		}
		if result != nil {
			return json.Unmarshal(resp.Result, result)
		}
		return nil
	case <-timer.C:
		forget()
		return ErrTimeout
	case <-ctx.Done():
		forget()
		return ctx.Err()
	}
}

// Deliver hands a hotel server's answer to the waiting caller. The tenant ID
// comes from the hotel's token, so one hotel can never answer for another.
func (h *Hub) Deliver(tenantID int64, resp link.Response) {
	h.mu.Lock()
	l := h.get(tenantID)
	ch := l.waiting[resp.ID]
	delete(l.waiting, resp.ID)
	h.mu.Unlock()
	if ch != nil {
		ch <- resp
	}
}
