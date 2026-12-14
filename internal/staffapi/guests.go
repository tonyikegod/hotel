package staffapi

import (
	"net/http"
	"strconv"

	"hms/internal/hotel"
)

// Guest profiles hold ID numbers, so these routes are for the front desk and
// admins only (see the route table).

func (a *API) searchGuests(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	p, ask := pageQuery(r)
	list, err := a.o.Hotel.SearchGuests(r.Context(), r.URL.Query().Get("q"), limit, ask...)
	a.ok(w, pageDone(w, p, list), err)
}

func (a *API) guestProfile(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	p, err := a.o.Hotel.GuestProfile(r.Context(), id)
	a.ok(w, p, err)
}

func (a *API) updateGuest(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var req struct {
		hotel.Guest
		Details hotel.GuestDetails `json:"details"`
		Notes   string             `json:"notes"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	if err := a.o.Hotel.UpdateGuest(r.Context(), id, req.Guest, req.Details, req.Notes); err != nil {
		a.fail(w, err)
		return
	}
	// The activity log is copied to the VPS: name only, never the ID number.
	a.record(r, st, "guest_updated", "guest "+r.PathValue("id"), req.Name)
	p, err := a.o.Hotel.GuestProfile(r.Context(), id)
	a.ok(w, p, err)
}

func (a *API) mergeGuests(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var req struct {
		FromID int64 `json:"from_id"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	moved, err := a.o.Hotel.MergeGuests(r.Context(), id, req.FromID)
	if err != nil {
		a.fail(w, err)
		return
	}
	a.record(r, st, "guests_merged", "guest "+r.PathValue("id"),
		"guest "+strconv.FormatInt(req.FromID, 10)+" merged in, "+strconv.Itoa(moved)+" booking(s) moved")
	p, err := a.o.Hotel.GuestProfile(r.Context(), id)
	a.ok(w, p, err)
}
