package staffapi

// Maintenance requests (BACKLOG T19). Anyone can report a fault and work on
// a job given to them. Managers (admin and front desk) give jobs out, close
// or cancel any of them, and read the report. Taking a room out of order is
// for staff who look after rooms; repair costs are shown to managers only.

import (
	"net/http"
	"strconv"

	"hms/internal/hotel"
)

func (a *API) maintenanceRoutes(m *routeMux) {
	m.HandleFunc("GET /api/v1/maintenance", a.with(hotel.PermMaintReport, a.listFaults))
	m.HandleFunc("GET /api/v1/maintenance/places", a.with(hotel.PermMaintReport, a.faultPlaces))
	m.HandleFunc("POST /api/v1/maintenance", a.with(hotel.PermMaintReport, a.reportFault))
	m.HandleFunc("POST /api/v1/maintenance/{id}/assign", a.with(hotel.PermMaintManage, a.assignFault))
	m.HandleFunc("POST /api/v1/maintenance/{id}/start", a.with(hotel.PermMaintReport, a.startFault))
	m.HandleFunc("POST /api/v1/maintenance/{id}/done", a.with(hotel.PermMaintReport, a.finishFault))
	m.HandleFunc("POST /api/v1/maintenance/{id}/cancel", a.with(hotel.PermMaintManage, a.cancelFault))
	m.HandleFunc("POST /api/v1/maintenance/{id}/out-of-order", a.with(hotel.PermOutOfOrder, a.faultOutOfOrder))
	m.HandleFunc("GET /api/v1/reports/maintenance", a.with(hotel.PermReportOps, a.maintenanceReport))
}

// manager: who may give out, close and cancel any request (see supervisor).
func manager(st hotel.Staff) bool { return st.Can(hotel.PermMaintManage) }

func roomsRole(st hotel.Staff) bool { return st.Can(hotel.PermOutOfOrder) }

// forStaff hides repair costs from staff who aren't managers.
func forStaff(st hotel.Staff, list ...hotel.Maintenance) []hotel.Maintenance {
	if !manager(st) {
		for i := range list {
			list[i].CostKobo = 0
		}
	}
	return list
}

func (a *API) listFaults(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	roomID, _ := strconv.ParseInt(r.URL.Query().Get("room_id"), 10, 64)
	if page, size, ok := wantsPage(r); ok {
		pg, err := a.o.Hotel.FaultsPage(r.Context(), r.URL.Query().Get("show"), roomID, page, size)
		pg.Items = forStaff(st, pg.Items...)
		a.ok(w, pg, err)
		return
	}
	list, err := a.o.Hotel.ListFaults(r.Context(), r.URL.Query().Get("show"), roomID)
	a.ok(w, forStaff(st, list...), err)
}

// faultPlaces lists the rooms (for staff who can't read the room list) and
// the areas used before, for the report form.
func (a *API) faultPlaces(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	rooms, err := a.o.Hotel.ListRooms(r.Context())
	if err != nil {
		a.fail(w, err)
		return
	}
	type room struct {
		ID     int64  `json:"id"`
		Number string `json:"number"`
	}
	out := []room{}
	for _, rm := range rooms {
		if rm.Active {
			out = append(out, room{rm.ID, rm.Number})
		}
	}
	areas, err := a.o.Hotel.FaultAreas(r.Context())
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rooms": out, "areas": areas})
}

func (a *API) reportFault(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var f hotel.FaultReport
	if err := readJSON(w, r, &f); err != nil {
		a.fail(w, err)
		return
	}
	if f.OutOfOrder && !roomsRole(st) {
		a.fail(w, &hotel.Error{Code: "not_yours", Msg: "ask the front desk to take a room out of order"})
		return
	}
	m, err := a.o.Hotel.ReportFault(r.Context(), f, actor(st))
	if err == nil {
		details := m.Priority + ": " + m.Title
		if m.OutOfOrder {
			details += " (room out of order)"
		}
		a.record(r, st, "fault_reported", m.Place(), details)
	}
	a.okFault(w, st, m, err)
}

func (a *API) okFault(w http.ResponseWriter, st hotel.Staff, m hotel.Maintenance, err error) {
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, forStaff(st, m)[0])
}

func (a *API) assignFault(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		StaffID int64  `json:"staff_id"`
		Name    string `json:"name"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	m, err := a.o.Hotel.AssignFault(r.Context(), pathID(r, "id"), req.StaffID, req.Name, actor(st))
	if err == nil {
		a.record(r, st, "fault_assigned", m.Place(), m.Title+" to "+m.AssignedTo)
	}
	a.okFault(w, st, m, err)
}

func (a *API) startFault(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	m, err := a.o.Hotel.StartFault(r.Context(), pathID(r, "id"), actor(st), manager(st))
	a.okFault(w, st, m, err)
}

func (a *API) finishFault(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Resolution string `json:"resolution"`
		CostKobo   int64  `json:"cost_kobo"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	m, err := a.o.Hotel.FinishFault(r.Context(), pathID(r, "id"), req.Resolution, req.CostKobo, actor(st), manager(st))
	if err == nil {
		a.record(r, st, "fault_done", m.Place(), m.Title+": "+m.Resolution+", cost "+strconv.FormatInt(m.CostKobo/100, 10))
	}
	a.okFault(w, st, m, err)
}

func (a *API) cancelFault(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Reason string `json:"reason"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	m, err := a.o.Hotel.CancelFault(r.Context(), pathID(r, "id"), req.Reason, actor(st))
	if err == nil {
		a.record(r, st, "fault_cancelled", m.Place(), m.Title+": "+m.Resolution)
	}
	a.okFault(w, st, m, err)
}

func (a *API) faultOutOfOrder(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		On bool `json:"on"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	m, err := a.o.Hotel.SetFaultOutOfOrder(r.Context(), pathID(r, "id"), req.On)
	if err == nil {
		state := "room back in use"
		if m.OutOfOrder {
			state = "room out of order"
		}
		a.record(r, st, "fault_out_of_order", m.Place(), m.Title+": "+state)
	}
	a.okFault(w, st, m, err)
}

func (a *API) maintenanceReport(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	from, to := monthRange(a.o.Hotel, r)
	rep, err := a.o.Hotel.MaintenanceReport(r.Context(), from, to)
	a.ok(w, rep, err)
}
