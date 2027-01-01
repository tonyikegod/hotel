package staffapi

import (
	"net/http"
	"strconv"

	"hms/internal/hotel"
)

// Room all-off, switching several devices, schedules and check-out
// settings (T32).

func (a *API) powerBulkRoutes(m *routeMux) {
	m.HandleFunc("POST /api/v1/power/rooms/{id}/off", a.with(hotel.PermPowerOverride, a.roomPowerOff))
	m.HandleFunc("POST /api/v1/power/bulk", a.with(hotel.PermPowerOverride, a.bulkPower))
	m.HandleFunc("GET /api/v1/power/schedules", a.with(hotel.PermPowerView, a.listPowerSchedules))
	m.HandleFunc("POST /api/v1/power/schedules", a.with(hotel.PermPowerManage, a.savePowerSchedule))
	m.HandleFunc("DELETE /api/v1/power/schedules/{id}", a.with(hotel.PermPowerManage, a.deletePowerSchedule))
	m.HandleFunc("GET /api/v1/settings/power", a.with(hotel.PermPowerView, a.powerSettings))
	m.HandleFunc("POST /api/v1/settings/power", a.with(hotel.PermPowerManage, a.setPowerSettings))
}

func (a *API) roomPowerOff(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	if a.o.Power == nil {
		a.fail(w, errNoPower)
		return
	}
	var req struct {
		Reason  string `json:"reason"`
		Minutes int    `json:"minutes"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	length, err := byHand(req.Reason, req.Minutes)
	if err != nil {
		a.fail(w, err)
		return
	}
	res, err := a.o.Power.RoomOff(r.Context(), pathID(r, "id"), actor(st), req.Reason, length)
	if err == nil {
		a.record(r, st, "power_room_off", "room "+strconv.FormatInt(pathID(r, "id"), 10), summary(res))
	}
	a.ok(w, res, err)
}

func (a *API) bulkPower(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	if a.o.Power == nil {
		a.fail(w, errNoPower)
		return
	}
	var req struct {
		IDs     []int64 `json:"ids"`
		On      bool    `json:"on"`
		Reason  string  `json:"reason"`
		Minutes int     `json:"minutes"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	length, err := byHand(req.Reason, req.Minutes)
	if err != nil {
		a.fail(w, err)
		return
	}
	res, err := a.o.Power.Bulk(r.Context(), req.IDs, req.On, actor(st), req.Reason, length)
	a.ok(w, res, err)
}

// summary is how many devices switched, for the activity log.
func summary(res []hotel.PowerResult) string {
	ok, kept := 0, 0
	for _, r := range res {
		if r.OK {
			ok++
		}
		if r.Kept {
			kept++
		}
	}
	out := strconv.Itoa(ok) + " of " + strconv.Itoa(len(res)-kept) + " devices switched off"
	if kept > 0 {
		out += ", " + strconv.Itoa(kept) + " must stay on"
	}
	return out
}

func (a *API) listPowerSchedules(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.ListPowerSchedules(r.Context())
	a.ok(w, list, err)
}

func (a *API) savePowerSchedule(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var s hotel.PowerSchedule
	if err := readJSON(w, r, &s); err != nil {
		a.fail(w, err)
		return
	}
	s, err := a.o.Hotel.SavePowerSchedule(r.Context(), s, actor(st))
	a.ok(w, s, err)
}

func (a *API) deletePowerSchedule(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	a.ok(w, map[string]bool{"ok": true}, a.o.Hotel.DeletePowerSchedule(r.Context(), pathID(r, "id"), actor(st)))
}

func (a *API) powerSettings(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	s, err := a.o.Hotel.PowerSettings(r.Context())
	a.ok(w, map[string]any{"checkout_off": s.CheckoutOff, "auto_correct": s.AutoCorrect, "off_after_min": s.OffAfterMin,
		"cleaning_min": s.CleaningMin, "price_kobo": s.PriceKobo, "kinds": hotel.PowerKinds}, err)
}

func (a *API) setPowerSettings(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var s hotel.PowerSettings
	if err := readJSON(w, r, &s); err != nil {
		a.fail(w, err)
		return
	}
	s, err := a.o.Hotel.SetPowerSettings(r.Context(), s, actor(st))
	a.ok(w, s, err)
}
