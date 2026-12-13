package staffapi

import (
	"net/http"
	"strconv"

	"hms/internal/hotel"
)

func (a *API) quote(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	q := r.URL.Query()
	quote, err := a.o.Hotel.QuoteStay(r.Context(), queryID(r, "room_type_id"), q.Get("check_in"), q.Get("check_out"))
	a.ok(w, quote, err)
}

func (a *API) listSeasons(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.ListSeasons(r.Context())
	a.ok(w, list, err)
}

func (a *API) saveSeason(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var s hotel.Season
	if err := readJSON(w, r, &s); err != nil {
		a.fail(w, err)
		return
	}
	s, err := a.o.Hotel.SaveSeason(r.Context(), s)
	if err == nil {
		a.record(r, st, "season_saved", s.Name, s.StartDate+"→"+s.EndDate+" "+strconv.Itoa(s.AdjustPct)+"% "+strconv.FormatInt(s.RateKobo/100, 10))
	}
	a.ok(w, s, err)
}

func (a *API) listTaxes(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.ListTaxes(r.Context())
	a.ok(w, list, err)
}

func (a *API) saveTax(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var t hotel.Tax
	if err := readJSON(w, r, &t); err != nil {
		a.fail(w, err)
		return
	}
	t, err := a.o.Hotel.SaveTax(r.Context(), t)
	if err == nil {
		a.record(r, st, "tax_saved", t.Name, strconv.Itoa(t.RateBP)+"bp "+t.AppliesTo+" in_bar_prices="+strconv.FormatBool(t.InBarPrices)+
			" from="+t.EffectiveFrom+" active="+strconv.FormatBool(t.Active))
	}
	a.ok(w, t, err)
}
