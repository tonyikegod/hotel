package staffapi

import (
	"net/http"

	"hms/internal/hotel"
)

// manage runs one staff, role or permission change through Hotel.Manage
// (T94): checked against the changer's permissions as they are now, with no
// other staff change in between. A refusal is written to the activity log,
// so the owner can see who tried to give out more than they hold.
func (a *API) manage(w http.ResponseWriter, r *http.Request, st hotel.Staff, what string, check func(by hotel.Staff) error, do func() error) bool {
	err := a.o.Hotel.Manage(r.Context(), st, check, do)
	if err == nil {
		return true
	}
	if hotel.CodeOf(err) == "not_allowed" {
		a.record(r, st, "staff_change_refused", what, err.Error())
	}
	a.fail(w, err)
	return false
}
