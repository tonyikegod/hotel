package staffapi

import (
	"net/http"

	"hms/internal/hotel"
)

// dayCloseView is everything the Close the day page needs in one call.
type dayCloseView struct {
	hotel.DayClosePreview
	Settings hotel.DayCloseSettings `json:"settings"`
	Recent   []hotel.DayClose       `json:"recent"`
}

func (a *API) dayClosePage(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	h := a.o.Hotel
	if page, size, ok := wantsPage(r); ok { // the days closed so far (T105)
		pg, err := h.DayClosesPage(r.Context(), page, size)
		a.ok(w, pg, err)
		return
	}
	var v dayCloseView
	var err error
	if v.DayClosePreview, err = h.DayClosePreview(r.Context()); err != nil {
		a.fail(w, err)
		return
	}
	if v.Settings, err = h.DayCloseSettings(r.Context()); err != nil {
		a.fail(w, err)
		return
	}
	v.Recent, err = h.DayCloses(r.Context(), 31)
	a.ok(w, v, err)
}

func (a *API) closeDay(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req hotel.CloseDayRequest
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	req.By = actor(st)
	c, err := a.o.Hotel.CloseDay(r.Context(), req)
	if err == nil {
		a.record(r, st, "day_closed", c.Date, c.AuditText())
	}
	a.ok(w, c, err)
}

func (a *API) dayCloseFor(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	c, err := a.o.Hotel.DayCloseFor(r.Context(), r.PathValue("date"))
	a.ok(w, c, err)
}

func (a *API) getDayCloseSettings(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	s, err := a.o.Hotel.DayCloseSettings(r.Context())
	a.ok(w, s, err)
}

func (a *API) setDayCloseSettings(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var s hotel.DayCloseSettings
	if err := readJSON(w, r, &s); err != nil {
		a.fail(w, err)
		return
	}
	s, err := a.o.Hotel.SetDayCloseSettings(r.Context(), s)
	if err == nil {
		what := "automatic close off"
		if s.Auto {
			what = "automatic close at " + s.Time
			if s.NoShowUnpaid {
				what += ", unpaid guests who didn't arrive become no-shows"
			}
		}
		a.record(r, st, "day_close_settings", "close the day", what)
	}
	a.ok(w, s, err)
}
