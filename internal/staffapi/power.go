package staffapi

import (
	"io"
	"net/http"
	"strconv"
	"strings"

	"hms/internal/hotel"
)

var errNoPower = &hotel.Error{Code: "invalid", Msg: "power control runs on the hotel's own server, on the hotel network"}

func (a *API) listPower(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.ListPowerDevices(r.Context())
	a.ok(w, list, err)
}

func (a *API) savePower(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	if a.o.Power == nil {
		a.fail(w, errNoPower)
		return
	}
	var d hotel.PowerDevice
	if err := readJSON(w, r, &d); err != nil {
		a.fail(w, err)
		return
	}
	d, err := a.o.Hotel.SavePowerDevice(r.Context(), d)
	if err == nil {
		a.record(r, st, "power_device_saved", d.Name, "")
	}
	a.ok(w, d, err)
}

// importPower takes the devices.json produced by "python -m tinytuya wizard".
func (a *API) importPower(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	if a.o.Power == nil {
		a.fail(w, errNoPower)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if err != nil {
		a.fail(w, &hotel.Error{Code: "invalid", Msg: "file too large"})
		return
	}
	added, updated, err := a.o.Hotel.ImportTuyaDevices(r.Context(), raw)
	if err == nil {
		a.record(r, st, "power_devices_imported", "devices.json", strconv.Itoa(added)+" added, "+strconv.Itoa(updated)+" updated")
	}
	a.ok(w, map[string]int{"added": added, "updated": updated}, err)
}

func (a *API) switchPower(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	if a.o.Power == nil {
		a.fail(w, errNoPower)
		return
	}
	var req struct {
		On     bool   `json:"on"`
		Reason string `json:"reason"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	if err := validatePowerReason(req.Reason); err != nil {
		a.fail(w, err)
		return
	}
	if err := a.o.Power.Switch(r.Context(), pathID(r, "id"), req.On, actor(st), req.Reason); err != nil {
		a.fail(w, &hotel.Error{Code: "conflict", Msg: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"on": req.On})
}

func (a *API) checkPower(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	if a.o.Power == nil {
		a.fail(w, errNoPower)
		return
	}
	state, err := a.o.Power.Check(r.Context(), pathID(r, "id"))
	if err != nil {
		a.fail(w, &hotel.Error{Code: "conflict", Msg: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"state": state})
}

func (a *API) discoveredPower(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	if a.o.Power == nil {
		a.fail(w, errNoPower)
		return
	}
	list, err := a.o.Power.Discovered(r.Context())
	a.ok(w, list, err)
}

func (a *API) powerEnergy(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.Energy(r.Context(), r.URL.Query().Get("day"))
	a.ok(w, list, err)
}

func validatePowerReason(reason string) error {
	if strings.TrimSpace(reason) == "" || len(reason) > 300 {
		return &hotel.Error{Code: "invalid", Msg: "Give a reason for manual power (1–300 characters)"}
	}
	return nil
}
