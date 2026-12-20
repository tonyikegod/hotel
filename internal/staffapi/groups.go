package staffapi

// Group and multi-room bookings (BACKLOG T11): the front desk books several
// rooms for one party, keeps one bill and checks everyone in or out at once.

import (
	"net/http"
	"strconv"
	"strings"

	"hms/internal/hotel"
)

func (a *API) groupRoutes(m *routeMux) {
	m.HandleFunc("GET /api/v1/groups", a.with(hotel.PermBookingView, a.listGroups))
	m.HandleFunc("POST /api/v1/groups", a.with(hotel.PermBookingManage, a.createGroup))
	m.HandleFunc("GET /api/v1/groups/{id}", a.with(hotel.PermBookingView, a.groupBill))
	m.HandleFunc("POST /api/v1/groups/{id}", a.with(hotel.PermBookingManage, a.updateGroup))
	m.HandleFunc("POST /api/v1/groups/{id}/payments", a.with(hotel.PermFolioPost, a.payGroup))
	m.HandleFunc("POST /api/v1/groups/{id}/check-in", a.with(hotel.PermBookingManage, a.checkInGroup))
	m.HandleFunc("POST /api/v1/groups/{id}/check-out", a.with(hotel.PermBookingManage, a.checkOutGroup))
}

func groupID(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id
}

func (a *API) listGroups(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	current := r.URL.Query().Get("all") != "1"
	if page, size, ok := wantsPage(r); ok {
		pg, err := a.o.Hotel.GroupsPage(r.Context(), current, page, size)
		a.ok(w, pg, err)
		return
	}
	list, err := a.o.Hotel.ListGroups(r.Context(), current)
	a.ok(w, list, err)
}

func (a *API) groupBill(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	bill, err := a.o.Hotel.GroupBill(r.Context(), groupID(r))
	a.ok(w, bill, err)
}

func (a *API) createGroup(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var g hotel.GroupBooking
	if err := readJSON(w, r, &g); err != nil {
		a.fail(w, err)
		return
	}
	g.By = actor(st)
	bill, err := a.o.Hotel.CreateGroupBooking(r.Context(), g)
	if err == nil {
		var rooms []string
		for _, rm := range bill.Rooms {
			rooms = append(rooms, rm.Booking.RoomNumber)
		}
		a.record(r, st, "group_booking", bill.Group.Ref, bill.Group.Name+": rooms "+strings.Join(rooms, ", ")+" "+g.CheckIn+"→"+g.CheckOut)
	}
	a.ok(w, bill, err)
}

func (a *API) updateGroup(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var g hotel.Group
	if err := readJSON(w, r, &g); err != nil {
		a.fail(w, err)
		return
	}
	bill, err := a.o.Hotel.UpdateGroup(r.Context(), groupID(r), g)
	if err == nil {
		a.record(r, st, "group_updated", bill.Group.Ref, bill.Group.Name)
	}
	a.ok(w, bill, err)
}

func (a *API) payGroup(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		AmountKobo int64  `json:"amount_kobo"`
		Method     string `json:"method"`
		Reference  string `json:"reference"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	bill, err := a.o.Hotel.PayGroup(r.Context(), groupID(r), req.AmountKobo, req.Method, req.Reference, actor(st))
	if err == nil {
		a.record(r, st, "group_payment", bill.Group.Ref, req.Method+" "+strconv.FormatInt(req.AmountKobo/100, 10))
	}
	a.ok(w, bill, err)
}

func (a *API) checkInGroup(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		ReadyOnly bool `json:"ready_only"`
		overrideRequest
	}
	how := hotel.GroupCheckIn{}
	err := readJSON(w, r, &req)
	if err == nil {
		how.ReadyOnly = req.ReadyOnly
		how.Override, err = a.override(r, st, req.overrideRequest)
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	bill, err := a.o.Hotel.CheckInGroup(r.Context(), groupID(r), how)
	if err == nil {
		details := bill.Group.Name
		if n := bill.Statuses["confirmed"]; n > 0 {
			details += ", rooms not checked in yet: " + strconv.Itoa(n)
		}
		a.record(r, st, "group_check_in", bill.Group.Ref, details)
	}
	a.ok(w, bill, err)
}

// checkOutGroup lets a group leave owing money only on an admin's say, as
// for one room.
func (a *API) checkOutGroup(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Force bool `json:"force"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	if req.Force && !st.Can(hotel.PermCheckoutOwing) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "only an admin can check out a group that still owes money. Take the payment first, or ask an admin"})
		return
	}
	bill, err := a.o.Hotel.CheckOutGroup(r.Context(), groupID(r), req.Force)
	if err == nil {
		details := bill.Group.Name
		if req.Force && bill.BalanceKobo > 0 {
			details += ": forced with " + strconv.FormatInt(bill.BalanceKobo/100, 10) + " owing"
		}
		a.record(r, st, "group_check_out", bill.Group.Ref, details)
	}
	a.ok(w, bill, err)
}
