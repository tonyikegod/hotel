package staffapi

import (
	"io"
	"net/http"
	"strconv"

	"hms/internal/hotel"
)

// MaxLogoUpload is the largest picture accepted for the logo. It is shrunk
// to a small logo before it is saved.
const MaxLogoUpload = 3 << 20

func (a *API) getProfile(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	p, err := a.o.Hotel.GetProfile(r.Context())
	a.ok(w, p, err)
}

func (a *API) saveContact(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var c hotel.Contact
	if err := readJSON(w, r, &c); err != nil {
		a.fail(w, err)
		return
	}
	p, err := a.o.Hotel.SaveContact(r.Context(), c)
	if err == nil {
		a.record(r, st, "profile_changed", "hotel profile", "contact details")
	}
	a.ok(w, p, err)
}

// setLogo takes the picture itself as the request body (image/png, jpeg or
// gif), not JSON.
func (a *API) setLogo(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxLogoUpload))
	if err != nil {
		a.fail(w, &hotel.Error{Code: "invalid", Msg: "the picture is too large; choose one under 3 MB"})
		return
	}
	if len(data) == 0 {
		a.fail(w, &hotel.Error{Code: "invalid", Msg: "choose a picture"})
		return
	}
	p, err := a.o.Hotel.SetLogo(r.Context(), data)
	if err == nil {
		a.record(r, st, "profile_changed", "hotel profile", "new logo ("+strconv.Itoa(len(data)/1024)+" KB upload)")
	}
	a.ok(w, p, err)
}

func (a *API) removeLogo(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	p, err := a.o.Hotel.SetLogo(r.Context(), nil)
	if err == nil {
		a.record(r, st, "profile_changed", "hotel profile", "logo removed")
	}
	a.ok(w, p, err)
}
