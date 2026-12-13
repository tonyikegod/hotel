package staffapi

import (
	"hms/internal/hotel"
	"net/http"
)

func (a *API) computer(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	if a.o.Computer == nil {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, a.o.Computer(r.Context()))
}

func (a *API) updateNow(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	if a.o.Update == nil {
		http.NotFound(w, r)
		return
	}
	msg, err := a.o.Update(r.Context())
	a.record(r, st, "update", "hotel PC", msg)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": msg})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": msg})
	if a.o.Restart != nil && a.o.NeedsRestart() {
		a.o.Restart()
	}
}
