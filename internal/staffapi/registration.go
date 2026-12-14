package staffapi

import (
	"net/http"
	"strings"

	"hms/internal/hotel"
)

// registrationSetup tells the app which fields exist, which ID types can be
// chosen and which fields this hotel requires before check-in.
func (a *API) registrationSetup(r *http.Request) (map[string]any, error) {
	required, err := a.o.Hotel.RequiredRegistration(r.Context())
	if required == nil {
		required = []string{}
	}
	return map[string]any{"fields": hotel.RegistrationFields, "id_types": hotel.IDTypes, "required": required}, err
}

func (a *API) getRegistrationSettings(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	out, err := a.registrationSetup(r)
	a.ok(w, out, err)
}

func (a *API) setRegistrationSettings(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Required []string `json:"required"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	required, err := a.o.Hotel.SetRequiredRegistration(r.Context(), req.Required)
	if err != nil {
		a.fail(w, err)
		return
	}
	details := "nothing required"
	if len(required) > 0 {
		details = "required: " + strings.Join(required, ", ")
	}
	a.record(r, st, "registration_settings", "check-in", details)
	out, err := a.registrationSetup(r)
	a.ok(w, out, err)
}

// getRegistration returns a booking's registration. ID numbers are personal
// data, so only front desk and admin staff can read them (see routes).
func (a *API) getRegistration(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	reg, err := a.o.Hotel.GetRegistration(r.Context(), r.PathValue("ref"))
	a.ok(w, reg, err)
}

func (a *API) saveRegistration(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var reg hotel.Registration
	if err := readJSON(w, r, &reg); err != nil {
		a.fail(w, err)
		return
	}
	ref := r.PathValue("ref")
	reg, err := a.o.Hotel.SaveRegistration(r.Context(), ref, reg)
	if err == nil {
		// The audit log is copied to the VPS: never put the ID number in it.
		a.record(r, st, "registration_saved", ref, "")
	}
	a.ok(w, reg, err)
}

func (a *API) register(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	from, to := r.URL.Query().Get("from"), r.URL.Query().Get("to")
	p, ask := pageQuery(r)
	list, err := a.o.Hotel.Register(r.Context(), from, to, ask...)
	list = pageDone(w, p, list)
	if err == nil && r.URL.Query().Get("print") == "1" {
		a.record(r, st, "register_printed", from+"→"+to, "")
	}
	a.ok(w, list, err)
}
