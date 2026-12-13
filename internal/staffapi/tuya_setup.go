package staffapi

import (
	"hms/internal/hotel"
	"hms/internal/tuya"
	"net/http"
)

func (a *API) tuyaSetup(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	if a.o.Power == nil {
		a.fail(w, errNoPower)
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodDelete {
		if err := a.o.Power.ForgetProject(ctx); err != nil {
			a.fail(w, &hotel.Error{Code: "invalid", Msg: "could not remove the login"})
			return
		}
		a.record(r, st, "tuya_login_removed", "Tuya", "")
		writeJSON(w, http.StatusOK, map[string]bool{"removed": true})
		return
	}
	var p tuya.Project
	if readJSON(w, r, &p) != nil {
		a.fail(w, &hotel.Error{Code: "invalid", Msg: "check your project details"})
		return
	}
	n, err := a.o.Power.ImportProject(ctx, p)
	if err == nil {
		a.record(r, st, "tuya_keys_imported", "Tuya", "")
	}
	a.ok(w, map[string]int{"devices": n}, err)
}
