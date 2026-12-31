package staffapi

// Guests' requests for help (T188) answered at the front desk (T190). The
// requests live on the VPS with the guest's booking page, so like the
// booking page's photos (content.go) they are reached through Options.Help:
// directly when the app runs there, through the hotel PC's link when it runs
// at the hotel. With no internet the screen says so and the rest of the app
// keeps working.

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"hms/internal/hotel"
)

// HelpAnswer is one step taken on a request. By is the person signed in,
// filled in here and never taken from the request.
type HelpAnswer struct {
	Rev   int64  `json:"rev"`
	Do    string `json:"do"`
	Words string `json:"words"`
	Once  string `json:"once"`
	By    string `json:"by"`
}

// GuestHelp is the hotel's side of its guests' requests, as JSON.
type GuestHelp interface {
	List(ctx context.Context, show string, page int) (json.RawMessage, error)
	// Open gives one request; before is a line to read back from, or 0.
	Open(ctx context.Context, id, before int64) (json.RawMessage, error)
	Answer(ctx context.Context, id int64, a HelpAnswer) (json.RawMessage, error)
	// NewLink ends a booking's private link and sends the guest another.
	NewLink(ctx context.Context, ref, by string) (json.RawMessage, error)
}

func (a *API) helpRoutes(m *routeMux) {
	m.HandleFunc("GET /api/v1/help", a.with(hotel.PermGuestHelp, a.helpList))
	m.HandleFunc("GET /api/v1/help/{id}", a.with(hotel.PermGuestHelp, a.helpOpen))
	m.HandleFunc("POST /api/v1/help/{id}", a.with(hotel.PermGuestHelp, a.helpAnswer))
	m.HandleFunc("POST /api/v1/help/new-link", a.with(hotel.PermGuestHelp, a.helpNewLink))
}

func (a *API) help(w http.ResponseWriter) (GuestHelp, bool) {
	if a.o.Help == nil {
		a.fail(w, &hotel.Error{Code: "invalid", Msg: "Guests can ask for help once this computer is paired with ghms.ng."})
		return nil, false
	}
	return a.o.Help, true
}

func (a *API) raw(w http.ResponseWriter, v json.RawMessage, err error) {
	if err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(v)
}

func (a *API) helpList(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	h, ok := a.help(w)
	if !ok {
		return
	}
	show := "open"
	if s := r.URL.Query().Get("show"); s == "done" || s == "free" {
		show = s
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	v, err := h.List(r.Context(), show, min(max(page, 1), 1000))
	a.raw(w, v, err)
}

func (a *API) helpOpen(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	h, ok := a.help(w)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	v, err := h.Open(r.Context(), id, max(before, 0))
	a.raw(w, v, err)
}

func (a *API) helpAnswer(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	h, ok := a.help(w)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in HelpAnswer
	if err := readJSON(w, r, &in); err != nil {
		a.fail(w, err)
		return
	}
	in.By = staffName(st)
	v, err := h.Answer(r.Context(), id, in)
	if err == nil {
		// Which request and what was done; the words stay with the request.
		var x struct{ Request struct{ Code, Ref string } }
		json.Unmarshal(v, &x)
		a.record(r, st, "guest_help_"+in.Do, x.Request.Code, "booking "+x.Request.Ref)
	}
	a.raw(w, v, err)
}

func (a *API) helpNewLink(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	h, ok := a.help(w)
	if !ok {
		return
	}
	var in struct {
		Ref string `json:"ref"`
	}
	if err := readJSON(w, r, &in); err != nil {
		a.fail(w, err)
		return
	}
	v, err := h.NewLink(r.Context(), in.Ref, staffName(st))
	if err == nil {
		a.record(r, st, "guest_link_replaced", strings.ToUpper(strings.TrimSpace(in.Ref)), "the old link stopped working")
	}
	a.raw(w, v, err)
}

func staffName(st hotel.Staff) string {
	if n := strings.TrimSpace(st.FullName); n != "" {
		return n
	}
	return st.Username
}
