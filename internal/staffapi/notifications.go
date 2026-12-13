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

func (a *API) notificationRoutes(m *routeMux, everyone []string) {
	m.HandleFunc("GET /api/v1/notifications", a.with(everyone, a.notifications))
	m.HandleFunc("POST /api/v1/notifications/read", a.with(everyone, a.readNotifications))
	m.HandleFunc("DELETE /api/v1/notifications/{id}", a.with(everyone, a.removeNotification))
}

// overdueChecked throttles the look for guests overdue at check-out to once
// a minute per hotel, however many staff have the app open.
var overdueChecked sync.Map // *hotel.Hotel -> time.Time

func (a *API) checkOverdue(r *http.Request) {
	h := a.o.Hotel
	now := time.Now()
	if last, ok := overdueChecked.Load(h); ok && now.Sub(last.(time.Time)) < time.Minute {
		return
	}
	overdueChecked.Store(h, now)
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
		IDs []int64 `json:"ids"` // empty: all of them
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	if err := a.o.Hotel.MarkNotificationsRead(r.Context(), st, req.IDs); err != nil {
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
