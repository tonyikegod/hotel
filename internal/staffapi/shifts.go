package staffapi

import (
	"net/http"
	"time"

	"hms/internal/hotel"
)

// Cash shifts and the cashier close-out (T16). Opening and closing are
// written to the activity log by the hotel core.
func (a *API) shiftRoutes(m *routeMux) {
	m.HandleFunc("GET /api/v1/shifts/current", a.with(hotel.PermShiftOwn, a.currentShift))
	m.HandleFunc("GET /api/v1/shifts", a.with(hotel.PermShiftOwn, a.listShifts))
	m.HandleFunc("GET /api/v1/shifts/outside", a.with(hotel.PermShiftAll, a.outsideShifts)) // T198
	m.HandleFunc("POST /api/v1/shifts", a.with(hotel.PermShiftOwn, a.openShift))
	m.HandleFunc("GET /api/v1/shifts/{id}", a.with(hotel.PermShiftOwn, a.getShift))
	m.HandleFunc("POST /api/v1/shifts/{id}/close", a.with(hotel.PermShiftOwn, a.closeShift))
}

func (a *API) currentShift(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	s, err := a.o.Hotel.CurrentShift(r.Context(), st.ID)
	a.ok(w, map[string]any{"shift": s}, err)
}

// listShifts: everyone's for people allowed to see them, otherwise one's own.
func (a *API) listShifts(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	staffID := st.ID
	if st.Can(hotel.PermShiftAll) {
		staffID = 0
	}
	if page, size, ok := wantsPage(r); ok { // every shift there has been (T105)
		pg, err := a.o.Hotel.ShiftsPage(r.Context(), staffID, page, size)
		a.ok(w, pg, err)
		return
	}
	from, to := r.URL.Query().Get("from"), r.URL.Query().Get("to")
	if from == "" || to == "" {
		today, _ := time.Parse("2006-01-02", a.o.Hotel.Today())
		from, to = today.AddDate(0, 0, -6).Format("2006-01-02"), today.AddDate(0, 0, 1).Format("2006-01-02")
	}
	list, err := a.o.Hotel.ListShifts(r.Context(), from, to, staffID)
	a.ok(w, list, err)
}

// outsideShifts lists money taken with no shift open, for the manager.
func (a *API) outsideShifts(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	page, size, _ := wantsPage(r)
	pg, err := a.o.Hotel.OutsideShifts(r.Context(), page, size)
	a.ok(w, pg, err)
}

func (a *API) openShift(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		FloatKobo int64 `json:"float_kobo"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	s, err := a.o.Hotel.OpenShift(r.Context(), req.FloatKobo, actor(st))
	a.ok(w, s, err)
}

// shiftFor loads a shift the caller may see: their own, or anyone's with
// "shift.all". Someone else's answers 404, so ids give nothing away.
func (a *API) shiftFor(r *http.Request, st hotel.Staff, payments bool) (hotel.Shift, error) {
	s, err := a.o.Hotel.GetShift(r.Context(), pathID(r, "id"), payments)
	if err == nil && s.StaffID != st.ID && !st.Can(hotel.PermShiftAll) {
		return hotel.Shift{}, hotel.ErrNotFound
	}
	return s, err
}

func (a *API) getShift(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	s, err := a.shiftFor(r, st, true)
	a.ok(w, s, err)
}

func (a *API) closeShift(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req hotel.ShiftClose
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	if _, err := a.shiftFor(r, st, false); err != nil {
		a.fail(w, err)
		return
	}
	s, err := a.o.Hotel.CloseShift(r.Context(), pathID(r, "id"), req, actor(st))
	a.ok(w, s, err)
}
