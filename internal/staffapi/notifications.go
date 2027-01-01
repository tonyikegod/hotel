package staffapi

// In-app notifications for staff (BACKLOG T27): the bell. The staff app
// asks every 15 seconds; each person sees only what is for their role or
// for them, and marks or removes only their own.

import (
	"net/http"
	"sync"
	"time"

	"hms/internal/hotel"
)

func (a *API) notificationRoutes(m *routeMux) {
	m.HandleFunc("GET /api/v1/notifications", a.with(hotel.PermAny, a.notifications))
	m.HandleFunc("POST /api/v1/notifications/read", a.with(hotel.PermAny, a.readNotifications))
	m.HandleFunc("DELETE /api/v1/notifications/{id}", a.with(hotel.PermAny, a.removeNotification))
}

// overdueThrottle admits only one check per hotel per minute even when
// several staff poll together. Expire old hotel references on demand so
// evicted hotel instances do not accumulate for the lifetime of the VPS.
type overdueThrottle struct {
	mu    sync.Mutex
	last  map[*hotel.Hotel]time.Time
	swept time.Time
}

var overdueChecked overdueThrottle

func (t *overdueThrottle) allow(h *hotel.Hotel, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.last == nil {
		t.last = make(map[*hotel.Hotel]time.Time)
	}
	if now.Sub(t.swept) >= time.Minute {
		for hotel, last := range t.last {
			if now.Sub(last) >= time.Minute {
				delete(t.last, hotel)
			}
		}
		t.swept = now
	}
	if last, ok := t.last[h]; ok && now.Sub(last) < time.Minute {
		return false
	}
	t.last[h] = now
	return true
}

func (a *API) checkOverdue(r *http.Request) {
	h := a.o.Hotel
	if !overdueChecked.allow(h, time.Now()) {
		return
	}
	if err := h.CheckOverdueCheckouts(r.Context()); err != nil {
		a.o.Log.Error("overdue check-outs", "err", err)
	}
}

func (a *API) notifications(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	a.checkOverdue(r)
	list, err := a.o.Hotel.StaffNotifications(r.Context(), st, 30)
	a.ok(w, list, err)
}

func (a *API) readNotifications(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		IDs  []int64 `json:"ids"`   // empty: all of them
		UpTo int64   `json:"up_to"` // with no ids: only up to this one, the newest on the screen
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	if err := a.o.Hotel.MarkNotificationsRead(r.Context(), st, req.IDs, req.UpTo); err != nil {
		a.fail(w, err)
		return
	}
	a.notifications(w, r, st)
}

func (a *API) removeNotification(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	if err := a.o.Hotel.RemoveNotification(r.Context(), st, pathID(r, "id")); err != nil {
		a.fail(w, err)
		return
	}
	a.notifications(w, r, st)
}
