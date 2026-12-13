package staffapi

// Housekeeping tasks, inspection and supplies (BACKLOG T18).
//
// Supervisors (admin and front desk) assign rooms, inspect them, set the
// standard supplies and read the supply report. Housekeepers see and work
// only their own rooms. Until T15 adds a head-housekeeper permission, the
// front desk is the supervisor.

import (
	"net/http"
	"strconv"
	"strings"

	"hms/internal/hotel"
)

func (a *API) housekeepingRoutes(m *routeMux) {
	m.HandleFunc("GET /api/v1/hk/tasks", a.with(hotel.PermHKWork, a.hkTasks))
	m.HandleFunc("POST /api/v1/hk/assign", a.with(hotel.PermHKAssign, a.hkAssign))
	m.HandleFunc("POST /api/v1/hk/tasks/{id}/start", a.with(hotel.PermHKWork, a.hkStart))
	m.HandleFunc("POST /api/v1/hk/tasks/{id}/done", a.with(hotel.PermHKWork, a.hkDone))
	m.HandleFunc("POST /api/v1/hk/tasks/{id}/inspect", a.with(hotel.PermHKAssign, a.hkInspect))
	m.HandleFunc("GET /api/v1/hk/staff", a.with(hotel.PermHKAssign, a.hkStaff))
	m.HandleFunc("GET /api/v1/hk/amenities", a.with(hotel.PermHKWork, a.hkAmenities))
	m.HandleFunc("POST /api/v1/hk/amenities", a.with(hotel.PermHKStandards, a.hkSetAmenities))
	m.HandleFunc("GET /api/v1/hk/supplies", a.with(hotel.PermHKWork, a.hkSupplyItems))
	m.HandleFunc("GET /api/v1/reports/supplies", a.with(hotel.PermReportOps, a.supplyReport))
}

// supervisor: who may assign, inspect, and work on anyone's room.
func supervisor(st hotel.Staff) bool { return st.Can(hotel.PermHKAssign) }

func (a *API) hkTasks(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var staffID int64
	if !supervisor(st) {
		staffID = st.ID // my rooms
	} else if s := r.URL.Query().Get("staff_id"); s != "" {
		staffID, _ = strconv.ParseInt(s, 10, 64)
	}
	list, err := a.o.Hotel.ListHKTasks(r.Context(), r.URL.Query().Get("date"), staffID)
	a.ok(w, list, err)
}

func (a *API) hkAssign(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Date    string  `json:"date"`
		RoomIDs []int64 `json:"room_ids"`
		StaffID int64   `json:"staff_id"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	list, err := a.o.Hotel.AssignRooms(r.Context(), req.Date, req.RoomIDs, req.StaffID, actor(st))
	if err == nil && len(list) > 0 {
		nums := make([]string, len(list))
		for i, t := range list {
			nums[i] = t.RoomNumber
		}
		who := list[0].StaffName
		if who == "" {
			who = "nobody"
		}
		a.record(r, st, "hk_assigned", "rooms "+strings.Join(nums, ", "), list[0].Date+" to "+who)
	}
	a.ok(w, list, err)
}

func (a *API) hkStart(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	t, err := a.o.Hotel.StartHKTask(r.Context(), pathID(r, "id"), actor(st), supervisor(st))
	a.ok(w, t, err)
}

func (a *API) hkDone(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Supplies []hotel.HKSupply `json:"supplies"`
		Note     string           `json:"note"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	t, err := a.o.Hotel.FinishHKTask(r.Context(), pathID(r, "id"), req.Supplies, req.Note, actor(st), supervisor(st))
	a.ok(w, t, err)
}

func (a *API) hkInspect(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Pass bool   `json:"pass"`
		Note string `json:"note"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	t, err := a.o.Hotel.InspectHKTask(r.Context(), pathID(r, "id"), req.Pass, req.Note, actor(st))
	if err == nil {
		result := "passed"
		if !req.Pass {
			result = "sent back: " + req.Note
		}
		a.record(r, st, "hk_inspected", "room "+t.RoomNumber, result+" (cleaned by "+t.StaffName+")")
	}
	a.ok(w, t, err)
}

// hkStaff lists who can be given rooms: active staff, housekeepers first.
func (a *API) hkStaff(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	all, err := a.o.Hotel.ListStaff(r.Context())
	if err != nil {
		a.fail(w, err)
		return
	}
	type person struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		Role string `json:"role"`
	}
	var hk, rest []person
	for _, s := range all {
		if !s.Active {
			continue
		}
		p := person{s.ID, s.Display(), s.Role}
		if s.BaseRole() == "housekeeping" {
			hk = append(hk, p)
		} else {
			rest = append(rest, p)
		}
	}
	writeJSON(w, http.StatusOK, append(append([]person{}, hk...), rest...))
}

func (a *API) hkAmenities(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.ListAmenities(r.Context())
	a.ok(w, list, err)
}

func (a *API) hkSetAmenities(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		RoomTypeID int64            `json:"room_type_id"`
		Items      []hotel.HKSupply `json:"items"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	if err := a.o.Hotel.SetAmenities(r.Context(), req.RoomTypeID, req.Items, actor(st)); err != nil {
		a.fail(w, err)
		return
	}
	a.hkAmenities(w, r, st)
}

// hkSupplyItems lists what a housekeeper can record using: active stock
// items, names and units only (no costs or counts).
func (a *API) hkSupplyItems(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	all, err := a.o.Hotel.ListStock(r.Context())
	if err != nil {
		a.fail(w, err)
		return
	}
	out := []hotel.HKSupply{}
	for _, it := range all {
		if it.Active {
			out = append(out, hotel.HKSupply{StockItemID: it.ID, Name: it.Name, Unit: it.Unit})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) supplyReport(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	from, to := monthRange(a.o.Hotel, r)
	by := r.URL.Query().Get("by")
	if by == "" {
		by = "room"
	}
	rep, err := a.o.Hotel.SupplyReport(r.Context(), from, to, by)
	a.ok(w, rep, err)
}
