package staffapi

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"hms/internal/hotel"
)

var errNoPower = &hotel.Error{Code: "invalid", Msg: "power control runs on the hotel's own server, on the hotel network"}

func (a *API) listPower(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	list, err := a.o.Hotel.ListPowerDevices(r.Context())
	if !st.Can(hotel.PermPowerManage) { // where a switch is on the network is for those who set it up
		for i := range list {
			list[i].IP, list[i].DeviceID = "", ""
		}
	}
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
		On      bool   `json:"on"`
		Reason  string `json:"reason"`
		Minutes int    `json:"minutes"` // how long it lasts; 0: 30
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	length, err := byHand(req.Reason, req.Minutes)
	if err != nil {
		a.fail(w, err)
		return
	}
	if err := a.o.Power.Switch(r.Context(), pathID(r, "id"), req.On, actor(st), req.Reason, length); err != nil {
		a.fail(w, powerError(err))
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
	if q := r.URL.Query(); q.Has("from") { // several days (#272)
		rep, err := a.o.Hotel.EnergyReport(r.Context(), q.Get("from"), q.Get("to"))
		a.ok(w, rep, err)
		return
	}
	list, err := a.o.Hotel.Energy(r.Context(), r.URL.Query().Get("day"))
	a.ok(w, list, err)
}

// byHand checks what a request to switch by hand must say: why, and for how
// long (15 minutes to 4 hours; not said means 30 minutes).
func byHand(reason string, minutes int) (time.Duration, error) {
	if strings.TrimSpace(reason) == "" || len(reason) > 300 {
		return 0, &hotel.Error{Code: "invalid", Msg: "Say why you are switching it (up to 300 characters)"}
	}
	length := time.Duration(minutes) * time.Minute
	if length == 0 {
		length = hotel.ManualPowerDuration
	}
	if length < time.Minute || length > hotel.ManualPowerMost {
		return 0, &hotel.Error{Code: "invalid", Msg: "Choose between 1 minute and 4 hours"}
	}
	return length, nil
}

// powerError keeps an answer of ours as it is; anything else is the switch
// not doing what was asked.
func powerError(err error) error {
	var he *hotel.Error
	if errors.As(err, &he) {
		return he
	}
	return &hotel.Error{Code: "no_answer", Msg: "The switch did not confirm. It may not have changed. Check that it has power and is on the hotel Wi-Fi, then try again."}
}

func (a *API) automaticPower(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	if a.o.Power == nil {
		a.fail(w, errNoPower)
		return
	}
	if err := a.o.Power.Automatic(r.Context(), pathID(r, "id"), actor(st)); err != nil {
		a.fail(w, powerError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// powerRooms is the Room power screen: for those who see the power and for
// those who only switch it on to clean.
func (a *API) powerRooms(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	if !st.Can(hotel.PermPowerView) && !st.Can(hotel.PermPowerCleaning) {
		a.noPermission(w, hotel.PermPowerView)
		return
	}
	list, err := a.o.Hotel.PowerRooms(r.Context())
	a.ok(w, list, err)
}
