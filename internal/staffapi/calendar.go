package staffapi

import (
	"net/http"
	"strconv"

	"hms/internal/hotel"
)

// calendar returns rooms and stays for ?from=YYYY-MM-DD&days=N (default:
// from today, 14 days).
func (a *API) calendar(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	q := r.URL.Query()
	from := q.Get("from")
	if from == "" {
		from = a.o.Hotel.Today()
	}
	days := 14
	if d := q.Get("days"); d != "" {
		days, _ = strconv.Atoi(d)
	}
	cal, err := a.o.Hotel.Calendar(r.Context(), from, days)
	a.ok(w, cal, err)
}
