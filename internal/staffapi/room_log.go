package staffapi

import (
	"hms/internal/hotel"
	"net/http"
	"strconv"
)

func (a *API) roomLogRoutes(m *routeMux) {
	m.HandleFunc("GET /api/v1/rooms/{id}/notes", a.with(hotel.PermRoomsView, a.roomNotes))
	m.HandleFunc("POST /api/v1/rooms/{id}/notes", a.with(hotel.PermHKWork, a.roomNotes))
	m.HandleFunc("POST /api/v1/rooms/{id}/dnd", a.with(hotel.PermDND, a.roomDND))
	m.HandleFunc("GET /api/v1/parking", a.with(hotel.PermParking, a.parking))
	m.HandleFunc("POST /api/v1/parking", a.with(hotel.PermParking, a.parking))
	m.HandleFunc("POST /api/v1/parking/{id}/leave", a.with(hotel.PermParking, a.leaveParking))
}
func (a *API) roomNotes(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if r.Method == "POST" {
		var req struct{ Note string }
		if err := readJSON(w, r, &req); err != nil {
			a.fail(w, err)
			return
		}
		if err := a.o.Hotel.AddRoomNote(r.Context(), id, req.Note, actor(st)); err != nil {
			a.fail(w, err)
			return
		}
		a.record(r, st, "room_note", r.PathValue("id"), "")
	}
	v, err := a.o.Hotel.RoomNotes(r.Context(), id)
	a.ok(w, v, err)
}
func (a *API) roomDND(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var req struct{ DND *bool }
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	if req.DND == nil {
		a.fail(w, &hotel.Error{Code: "invalid", Msg: "choose do not disturb on or off"})
		return
	}
	err := a.o.Hotel.SetDND(r.Context(), id, *req.DND)
	if err == nil {
		a.record(r, st, "room_dnd", r.PathValue("id"), strconv.FormatBool(*req.DND))
	}
	a.ok(w, true, err)
}
func (a *API) parking(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	if r.Method == "POST" {
		var req struct{ Plate, Vehicle, Ref, Visitor string }
		if err := readJSON(w, r, &req); err != nil {
			a.fail(w, err)
			return
		}
		if err := a.o.Hotel.Park(r.Context(), req.Plate, req.Vehicle, req.Ref, req.Visitor, actor(st)); err != nil {
			a.fail(w, err)
			return
		}
		subject := req.Ref
		if subject == "" {
			subject = "visitor"
		}
		a.record(r, st, "parking_in", subject, "")
	}
	if page, size, ok := wantsPage(r); ok {
		pg, err := a.o.Hotel.ParkingPage(r.Context(), r.URL.Query().Get("q"), r.URL.Query().Get("all") == "1", page, size)
		a.ok(w, pg, err)
		return
	}
	v, err := a.o.Hotel.Parking(r.Context(), r.URL.Query().Get("q"))
	a.ok(w, v, err)
}
func (a *API) leaveParking(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	err := a.o.Hotel.LeaveParking(r.Context(), id, actor(st))
	if err == nil {
		a.record(r, st, "parking_out", r.PathValue("id"), "")
	}
	a.ok(w, true, err)
}
