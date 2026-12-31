package cloud

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"hms/internal/guide"
)

// People type, print and share addresses such as /hotels/lagos,
// /hotels/lagos/victoria-island and /hotels/port-harcourt. Ours have capitals
// and spaces, and those got "404 page not found" (T238). Each now leads, for
// good, to the one address the place has, so search engines see one page.

// townNamed is the state and name of a town written any way, in the state
// asked for or, with none, in the only state that has it. many says that
// several states do: then nobody may choose for the guest.
func (s *Server) townNamed(r *http.Request, state, town string) (st, name string, many bool) {
	key := guide.Key(town)
	if key == "" {
		return "", "", false
	}
	found := map[string]string{}
	for _, c := range cities {
		if (state == "" || c.State == state) && guide.Key(c.City) == key {
			found[c.State] = c.City
		}
	}
	if len(found) == 0 && guideOn() {
		facts, err := s.guide.Facts(r.Context())
		if err != nil {
			return "", "", false
		}
		for _, x := range guide.States {
			if state != "" && x != state {
				continue
			}
			if t, ok := facts[x].Town(town); ok && (state != "" || t.Own(x)) {
				found[x] = t.Name
			}
		}
	}
	for x, n := range found {
		st, name = x, n
	}
	return st, name, len(found) > 1
}

// placeAddress answers a /hotels/… address that isn't written as ours are.
// It says false when the address is right as it is.
func (s *Server) placeAddress(w http.ResponseWriter, r *http.Request) bool {
	asked, city := r.PathValue("state"), r.PathValue("city")
	if asked == "near" && city != "" { // /hotels/near/abuja-airport: a search, which knows places by name
		words := "hotels near " + clip(guide.Key(city), 80)
		http.Redirect(w, r, "/find?"+url.Values{"q": {words}}.Encode(), http.StatusFound)
		return true
	}
	state, town := guide.State(asked), city
	switch {
	case state != "" && city != "":
		if _, name, _ := s.townNamed(r, state, city); name != "" {
			town = name
		}
	case state == "" && city == "":
		st, name, many := s.townNamed(r, "", asked)
		if many {
			http.Redirect(w, r, "/find?"+url.Values{"q": {name}}.Encode(), http.StatusFound)
			return true
		}
		state, town = st, name
	}
	if state == "" {
		s.noPage(w, r)
		return true
	}
	if state == asked && town == city {
		return false
	}
	to := "/hotels/" + url.PathEscape(state)
	if town != "" {
		to += "/" + url.PathEscape(town)
	}
	if r.URL.RawQuery != "" {
		to += "?" + r.URL.RawQuery
	} else if twin := s.guideTwin(r.Context(), state, town); twin != "" {
		to = twin // the page this one names as the real one: no second step
	}
	http.Redirect(w, r, to, http.StatusMovedPermanently)
	return true
}

// noPage is "Page not found" with a search box: a way on, not a dead end.
func (s *Server) noPage(w http.ResponseWriter, r *http.Request) {
	s.guidePage(w, r, http.StatusNotFound, "Page not found", map[string]any{"View": "message", "NoIndex": true, "Seek": true, "Here": "/find", "Q": "",
		"Text": "This page doesn’t exist, or it has moved. Search for a hotel, or see every state."})
}

// lite says a guest wants pages that use less data: chosen on the Saved page,
// or else set in their browser, which then sends Save-Data (T238).
func lite(r *http.Request) bool {
	if c, err := r.Cookie("lite"); err == nil && (c.Value == "1" || c.Value == "0") {
		return c.Value == "1"
	}
	return strings.EqualFold(r.Header.Get("Save-Data"), "on")
}

// stayLine is the search bar's line for dates and guests, in the words
// trip.js uses, so the bar has its final shape before any script runs.
func stayLine(q url.Values, now time.Time) string {
	some := func(key string, least int, one, many string) string {
		n, _ := strconv.Atoi(q.Get(key))
		if n = max(n, least); n == 1 {
			return "1 " + one
		}
		return strconv.Itoa(n) + " " + many
	}
	when := "Any dates"
	from, e1 := time.Parse("2006-01-02", q.Get("check_in"))
	to, e2 := time.Parse("2006-01-02", q.Get("check_out"))
	if e1 == nil && e2 == nil {
		short := func(d time.Time) string {
			if d.Year() == now.In(lagos()).Year() {
				return d.Format("2 Jan")
			}
			return d.Format("2 Jan 2006")
		}
		when = short(from) + " – " + short(to)
	}
	out := when + " · " + some("adults", 1, "adult", "adults")
	if n, _ := strconv.Atoi(q.Get("children")); n > 0 {
		out += ", " + some("children", 1, "child", "children")
	}
	return out + ", " + some("rooms", 1, "room", "rooms")
}

// quickFacilities are the filters one tap away above the results.
var quickFacilities = func() (out []guide.Facility) {
	for _, key := range []string{"power", "wifi", "pool", "parking", "ac"} {
		for _, f := range guide.Facilities {
			if f.Key == key {
				out = append(out, f)
			}
		}
	}
	return out
}()
