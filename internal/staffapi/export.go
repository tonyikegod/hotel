package staffapi

import (
	"hms/internal/hotel"
	"net/http"
)

func (a *API) exportData(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	if err := a.o.Hotel.Audit(r.Context(), actor(st), "data_export", "hotel", "Guest and operational records requested"); err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="hotel.zip"`)
	w.Header().Set("Cache-Control", "private, no-store")
	if err := a.o.Hotel.ExportData(r.Context(), w, nil); err != nil {
		panic(http.ErrAbortHandler)
	}
}
