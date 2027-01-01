package staffapi

import (
	"net/http"

	"hms/internal/hotel"
)

// Power incidents and the cleaning allowance (T31).

func (a *API) powerIncidentRoutes(m *routeMux) {
	// Housekeeping can start cleaning power and see what is going on.
	m.HandleFunc("GET /api/v1/power/incidents", a.with(hotel.PermPowerCleaning, a.listPowerIncidents))
	m.HandleFunc("POST /api/v1/power/rooms/{id}/cleaning", a.with(hotel.PermPowerCleaning, a.startCleaning))
	m.HandleFunc("POST /api/v1/power/rooms/{id}/cleaning/more", a.with(hotel.PermPowerCleaning, a.moreCleaning))
	m.HandleFunc("POST /api/v1/power/rooms/{id}/cleaning/done", a.with(hotel.PermPowerCleaning, a.cleaningDone))
	// Each screen shows its own people what they may see (the handler checks).
	m.HandleFunc("GET /api/v1/power/rooms", a.with(hotel.PermAny, a.powerRooms))
	// Resolving an incident is a front-desk or admin decision.
	m.HandleFunc("POST /api/v1/power/incidents/{id}/resolve", a.with(hotel.PermPowerSwitch, a.resolvePowerIncident))
}

func (a *API) listPowerIncidents(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	if page, size, ok := wantsPage(r); ok { // those resolved, every one (T105)
		pg, err := a.o.Hotel.PastIncidentsPage(r.Context(), page, size)
		a.ok(w, pg, err)
		return
	}
	list, err := a.o.Hotel.ListPowerIncidents(r.Context(), 100)
	if err != nil {
		a.fail(w, err)
		return
	}
	cleaning, err := a.o.Hotel.RunningAllowances(r.Context())
	a.ok(w, map[string]any{"incidents": list, "cleaning": cleaning}, err)
}

func (a *API) startCleaning(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	if a.o.Power == nil {
		a.fail(w, errNoPower)
		return
	}
	al, err := a.o.Power.Clean(r.Context(), pathID(r, "id"), actor(st))
	a.ok(w, al, err)
}

func (a *API) moreCleaning(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	if a.o.Power == nil {
		a.fail(w, errNoPower)
		return
	}
	al, err := a.o.Power.MoreCleaning(r.Context(), pathID(r, "id"), actor(st))
	a.ok(w, al, err)
}

func (a *API) cleaningDone(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	if a.o.Power == nil {
		a.fail(w, errNoPower)
		return
	}
	a.ok(w, map[string]bool{"ok": true}, a.o.Power.CleaningDone(r.Context(), pathID(r, "id"), actor(st)))
}

func (a *API) resolvePowerIncident(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Note string `json:"note"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	a.ok(w, map[string]bool{"ok": true}, a.o.Hotel.ResolvePowerIncident(r.Context(), pathID(r, "id"), actor(st), req.Note))
}
