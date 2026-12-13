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
