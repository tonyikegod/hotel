package cloud

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"hms/internal/guide"
	"hms/internal/hotel"
)

// The hotel guide's public pages (T77): hotels we know of that haven't signed
// up. They have no booking, no prices and no rooms, because nobody at the
// hotel has told us any. Off until HMS_DIRECTORY=1; claiming and inviting
// have switches of their own.

func guideOn() bool   { return os.Getenv("HMS_DIRECTORY") == "1" }
func claimsOn() bool  { return guideOn() && os.Getenv("HMS_DIRECTORY_CLAIMS") == "1" }
func invitesOn() bool { return claimsOn() && os.Getenv("HMS_DIRECTORY_INVITES") == "1" }

func init() {
	for _, c := range cities {
		guide.Places = append(guide.Places, guide.Place{State: c.State, City: c.City, Lat: c.Lat, Lng: c.Lng})
	}
}

// answers keeps ready answers for the guide's public lists until anything in
// the guide changes.
type answers struct {
	sync.Mutex
	rev  int64
	kept map[string][]byte
}

const statesPerPage = 12

func (s *Server) guideRoutes(m *http.ServeMux) {
	on := func(flag func() bool, h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !flag() {
				http.NotFound(w, r)
				return
			}
			if !s.pageAllowed(r.Context(), s.clientIP(r), r.UserAgent()) {
				w.Header().Set("Retry-After", "60")
				http.Error(w, "Too many requests. Please wait a minute.", http.StatusTooManyRequests)
				return
			}
			h(w, r)
		}
	}
	m.HandleFunc("GET /directory", on(guideOn, s.guideStates))
	m.HandleFunc("GET /directory/{state}", on(guideOn, s.guideList))
	m.HandleFunc("GET /directory/{state}/{town}", on(guideOn, s.guideList))
	m.HandleFunc("GET /directory/hotel/{id}/{name}", on(guideOn, s.guideHotel))
	m.HandleFunc("GET /api/directory/covers", s.guideCovers)
	m.HandleFunc("GET /directory/photo/{file}", s.guidePhoto) // asks guideOn itself; a page has many
	m.HandleFunc("GET /api/directory/hotels", on(guideOn, s.guideAPI(func(r *http.Request) (any, error) {
		q := r.URL.Query()
		n, _ := strconv.Atoi(q.Get("limit"))
		state := guide.State(q.Get("state"))
		if state == "" && q.Get("state") != "" {
			return nil, bad("unknown state")
		}
		return s.guide.List(r.Context(), guide.Find{State: state, City: q.Get("city"), Q: clip(q.Get("q"), 100), After: q.Get("after"), Before: q.Get("before"), Limit: n})
	})))
	m.HandleFunc("GET /api/directory/states", on(guideOn, s.guideAPI(func(r *http.Request) (any, error) { return s.guide.Count(r.Context()) })))
	view := func(r *http.Request) (v [4]float64, zoom int, err error) {
		for i, k := range []string{"w", "s", "e", "n"} {
			f, err := strconv.ParseFloat(r.URL.Query().Get(k), 64)
			if err != nil || !(f >= -180 && f <= 180) {
				return v, 0, bad("that isn't a map view")
			}
			v[i] = f
		}
		zoom, _ = strconv.Atoi(r.URL.Query().Get("z"))
		return v, zoom, nil
	}
	m.HandleFunc("GET /api/directory/pins", on(guideOn, s.guideAPI(func(r *http.Request) (any, error) {
		v, z, err := view(r)
		if err != nil {
			return nil, err
		}
		return s.guide.Pins(r.Context(), v[0], v[1], v[2], v[3], z)
	})))
	// Pins and areas of a view in one answer, so a phone waits once (T232).
	m.HandleFunc("GET /api/directory/view", on(guideOn, s.guideAPI(func(r *http.Request) (any, error) {
		v, z, err := view(r)
		if err != nil {
			return nil, err
		}
		x, _ := s.locateMap()
		a, err := s.guide.Areas(r.Context(), x, guide.State(r.URL.Query().Get("state")), v[0], v[1], v[2], v[3], z)
		if err != nil {
			return nil, err
		}
		out := struct {
			guide.AreaView
			Pins []guide.Pin `json:"pins"`
		}{a, []guide.Pin{}}
		if z > guide.StatesTo { // further out every hotel is in its state's number
			out.Pins, err = s.guide.Pins(r.Context(), v[0], v[1], v[2], v[3], z)
		}
		return out, err
	})))
	// A landmark or part of town by its name, and the hotels closest to one.
	// Only places of our map have a number here: a guest's own position is
	// never asked for in an address.
	m.HandleFunc("GET /api/directory/places", on(guideOn, s.guideAPI(func(r *http.Request) (any, error) {
		return s.guide.FindPlace(r.Context(), clip(r.URL.Query().Get("q"), 60), r.URL.Query().Get("state"))
	})))
	m.HandleFunc("GET /api/directory/places/{id}", on(guideOn, s.guideAPI(func(r *http.Request) (any, error) {
		name, lat, lng, err := s.guide.PlaceAt(r.Context(), pathID(r))
		if err != nil {
			return nil, err
		}
		out := nearReply{Hotels: []nearHotel{}, Page: 1}
		if err := s.hotelsNear(r.Context(), lat, lng, &out); err != nil {
			return nil, err
		}
		if out.Within > nearMost { // the closest is hours away: that is no hotel near it
			out.Hotels, out.Total, out.Within = out.Hotels[:0], 0, nearMost
		}
		// Few hotels have a checked place yet: those that say they are there too.
		return map[string]any{"name": name, "lat": lat, "lng": lng, "hotels": out.Hotels, "within": out.Within, "total": out.Total, "around": s.hotelsAround(r.Context(), lat, lng)}, nil
	})))
	m.HandleFunc("GET /api/directory/areas", on(guideOn, s.guideAPI(func(r *http.Request) (any, error) {
		v, z, err := view(r)
		if err != nil {
			return nil, err
		}
		x, _ := s.locateMap() // without it only the towns we know are placed
		return s.guide.Areas(r.Context(), x, guide.State(r.URL.Query().Get("state")), v[0], v[1], v[2], v[3], z)
	})))
	m.HandleFunc("POST /directory/report/{id}", on(guideOn, s.reportHotel))
	m.HandleFunc("GET /sitemap-directory/{part}", on(guideOn, s.guideSitemap))

	m.HandleFunc("GET /claim/{id}", on(claimsOn, s.claimPage))
	m.HandleFunc("POST /claim/{id}", on(claimsOn, s.claimStart))
	m.HandleFunc("GET /claim/mine", on(claimsOn, s.claimMine))
	m.HandleFunc("POST /claim/code", on(claimsOn, s.claimCode))
	m.HandleFunc("POST /claim/document", on(claimsOn, s.claimDocument))
	m.HandleFunc("GET /place/{token}", on(guideOn, s.placePage))
	m.HandleFunc("POST /place/{token}", on(guideOn, s.placeSent))
	// Works whatever the switches say: a wish not to be messaged always counts.
	m.HandleFunc("GET /stop/{code}", func(w http.ResponseWriter, r *http.Request) { s.stopPage(w, r, false) })
	m.HandleFunc("POST /stop/{code}", func(w http.ResponseWriter, r *http.Request) { s.stopPage(w, r, true) })
}

func clip(s string, n int) string {
	if len(s) > n {
		return strings.ToValidUTF8(s[:n], "")
	}
	return s
}

// guideErr answers with a guide problem's own words, or "something went wrong".
func (s *Server) guideErr(w http.ResponseWriter, err error) {
	var p guide.Problem
	switch {
	case errors.As(err, &p):
		err = bad("%s", string(p))
	case errors.Is(err, guide.ErrNotFound):
		err = hotel.ErrNotFound
	}
	s.writeErr(w, err)
}

// guideAPI answers a public list from memory while nothing has changed, and
// lets browsers and caches keep it for a minute.
func (s *Server) guideAPI(find func(*http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rev, key := s.guide.Rev(r.Context()), r.URL.Path+"?"+r.URL.Query().Encode()
		s.guideKept.Lock()
		if s.guideKept.rev != rev || len(s.guideKept.kept) > 500 {
			s.guideKept.rev, s.guideKept.kept = rev, map[string][]byte{}
		}
		body := s.guideKept.kept[key]
		s.guideKept.Unlock()
		if body == nil {
			v, err := find(r)
			if err != nil {
				w.Header().Set("Cache-Control", "no-store")
				s.guideErr(w, err)
				return
			}
			if body, err = json.Marshal(v); err != nil {
				s.writeErr(w, err)
				return
			}
			if len(body) < 64<<10 && len(key) < 600 {
				s.guideKept.Lock()
				if s.guideKept.rev == rev {
					s.guideKept.kept[key] = body
				}
				s.guideKept.Unlock()
			}
		}
		tag := fmt.Sprintf(`W/"%x"`, sha256.Sum256(body))[:21] + `"`
		w.Header().Set("Cache-Control", "public, max-age=60")
		w.Header().Set("ETag", tag)
		if strings.Contains(r.Header.Get("If-None-Match"), strings.Trim(tag, `W/"`)) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(body)
	}
}

func (s *Server) guidePage(w http.ResponseWriter, r *http.Request, status int, title string, d map[string]any) {
	d["Tile"], d["Credit"], d["Own"] = platformPolicy(w), os.Getenv("HMS_MAP_ATTRIBUTION"), s.ourMap()
	d["Title"], d["Path"] = title, r.URL.Path
	d["Claims"] = claimsOn()
	if d["Desc"] == nil {
		d["Desc"] = "Find hotels in every state of Nigeria: addresses, phone numbers and the closest ones to you."
	}
	if name := map[any]string{"states": "Directory: states", "list": "Directory: hotel list", "hotel": "Directory: hotel page", "claim": "Claim a hotel"}[d["View"]]; status == http.StatusOK && name != "" {
		s.visited(r, name)
	}
	for _, k := range []string{"CenterLat", "CenterLng"} {
		if d[k] == nil {
			d[k] = ""
		}
	}
	if status != http.StatusOK {
		d["Private"] = true
	}
	s.dress(w, r, d)
	page := pageBuffers.Get().(*bytes.Buffer)
	defer releasePage(page)
	if err := platformPages.ExecuteTemplate(page, "guide.html", d); err != nil {
		s.writeErr(w, err)
		return
	}
	if status != http.StatusOK || d["Private"] != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		w.Write(page.Bytes())
		return
	}
	sendPage(w, r, page.Bytes())
}

type stateRow struct {
	Name, URL string
	N         int
}

// guideStates is the list of states, 12 to a page, with a search box.
func (s *Server) guideStates(w http.ResponseWriter, r *http.Request) {
	q := clip(strings.TrimSpace(r.URL.Query().Get("q")), 100)
	if st := guide.State(q); st != "" && q != "" {
		http.Redirect(w, r, "/directory/"+url.PathEscape(st), http.StatusFound)
		return
	}
	count, err := s.guide.Count(r.Context())
	if err != nil {
		s.writeErr(w, err)
		return
	}
	var rows []stateRow
	total := 0
	for _, n := range guide.States {
		total += count[n]
		rows = append(rows, stateRow{place(n), "/directory/" + url.PathEscape(n), count[n]})
	}
	d := map[string]any{"View": "states", "Total": total, "Q": q, "Map": total > 0, "MapZoom": 6}
	if q != "" { // a hotel's or town's name: look in every state
		list, ok := s.guideLines(w, r, d, "/directory", guide.Find{Q: q})
		if !ok {
			return
		}
		d["View"], d["NoIndex"], d["Map"] = "list", true, false
		d["Place"] = "Hotels matching “" + q + "”"
		if r.URL.Query().Get("page") == "" {
			s.searched(r, q, "", hits(d, list), len(hits(d, list)))
		}
		s.guidePage(w, r, http.StatusOK, "Search the hotel directory", d)
		return
	}
	n, _ := strconv.Atoi(r.URL.Query().Get("page"))
	p, ok := paginate("/directory", url.Values{}, max(n, 1), statesPerPage, len(rows))
	if !ok {
		http.Redirect(w, r, "/directory", http.StatusFound)
		return
	}
	d["States"], d["Pager"] = rows[p.From-1:p.To], p
	d["Canonical"] = s.cfg.PublicURL + pageURL("/directory", url.Values{}, p.Num)
	d["Place"] = "Hotel directory of Nigeria"
	d["Schema"] = graph(s.trail(crumb{"Home", "/"}, crumb{"Hotels by state", "/directory"}))
	if total > 0 {
		d["Desc"] = hotelsN(total) + " across Nigeria. Choose a state to see hotels, with addresses, facilities, phone numbers and photos where we have them."
	}
	title := "Hotels in Nigeria by state"
	if p.Num > 1 {
		title += fmt.Sprintf(", page %d", p.Num)
	}
	s.guidePage(w, r, http.StatusOK, title, d)
}

// pageHotels is how many listed hotels a page holds: enough to choose from,
// few enough for a small phone, and even in rows of two, three or four.
const pageHotels = 24

// guideLines puts one numbered page of hotels on d, with the facilities asked
// for. It answers by itself, and says false, when there is no such page.
func (s *Server) guideLines(w http.ResponseWriter, r *http.Request, d map[string]any, path string, f guide.Find) ([]guide.Card, bool) {
	q := r.URL.Query()
	bits, keys := guide.Wanted(q["has"])
	f.Has = bits
	asked := url.Values{"q": {f.Q}, "has": {keys}}
	if f.Q != "" && s.readTrip(f.Q).Changed { // dates, people or a price: the search page has those fields
		find := url.Values{"q": {f.Q}, "has": {keys}, "state": {f.State}, "city": {f.City}}
		http.Redirect(w, r, pageURL("/find", find, 1), http.StatusFound)
		return nil, false
	}
	n := 1
	if q.Get("page") != "" {
		n, _ = strconv.Atoi(q.Get("page"))
	}
	l, err := s.guide.Numbered(r.Context(), f, n, pageHotels)
	if err != nil {
		s.writeErr(w, err)
		return nil, false
	}
	p, ok := paginate(path, asked, n, pageHotels, l.Total)
	if tidy := pageURL(path, asked, n); !ok || len(q["has"]) > 0 && (len(q["has"]) > 1 || q.Get("has") != keys) {
		if !ok { // past the end, as when hotels leave the list
			tidy = pageURL(path, asked, min(max(n, 1), p.Pages))
		}
		http.Redirect(w, r, tidy, http.StatusFound)
		return nil, false
	}
	type choice struct {
		guide.Facility
		On bool
	}
	var all []choice
	on := 0
	for i, x := range guide.Facilities {
		all = append(all, choice{x, bits&(1<<i) != 0})
		if bits&(1<<i) != 0 {
			on++
		}
	}
	d["Hotels"], d["Pager"], d["Has"], d["Facilities"], d["HasOn"], d["Calls"] = l.Hotels, p, keys, all, on, anyPhone(l.Hotels)
	d["Meant"], d["Close"] = l.Meant, l.Close
	if f.Q != "" {
		s.sayPlan(d, path, asked, l)
	}
	return l.Hotels, true
}

func (s *Server) guideList(w http.ResponseWriter, r *http.Request) {
	state := guide.State(r.PathValue("state"))
	if state == "" && r.PathValue("town") == "" { // /directory/port-harcourt (T238)
		if st, name, many := s.townNamed(r, "", r.PathValue("state")); many {
			http.Redirect(w, r, "/find?"+url.Values{"q": {name}}.Encode(), http.StatusFound)
			return
		} else if st != "" {
			if twin := s.guideTwin(r.Context(), st, name); twin != "" {
				http.Redirect(w, r, twin, http.StatusMovedPermanently)
				return
			}
		}
	}
	if state == "" {
		s.guidePage(w, r, http.StatusNotFound, "State not found", map[string]any{"View": "message", "Text": "There is no state with that name.", "NoIndex": true})
		return
	}
	facts, err := s.guide.Facts(r.Context())
	if err != nil {
		s.writeErr(w, err)
		return
	}
	q, here := r.URL.Query(), facts[state]
	path, where, town := stateURL(state), place(state), r.PathValue("town")
	asked := town
	if town == "" {
		town = clip(q.Get("city"), 80) // an address from before towns had their own
	}
	at := here
	if town != "" {
		t, ok := here.Town(town)
		if !ok {
			s.guidePage(w, r, http.StatusNotFound, "Town not found", map[string]any{"View": "message", "Text": "We have no hotels under that town yet.", "NoIndex": true})
			return
		}
		at, town = t, t.Name
		path, where = townURL(state, town), town+", "+where
	}
	if r.PathValue("state") != state || asked != town { // one address for each place
		q.Del("city")
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
		http.Redirect(w, r, path, http.StatusMovedPermanently)
		return
	}
	d := map[string]any{"View": "list", "State": state, "City": town, "Here": path, "Q": q.Get("q"), "Towns": here.Towns[:min(40, len(here.Towns))], "Place": "Hotels in " + where, "Canonical": s.cfg.PublicURL + path, "Map": at.N > 0, "MapState": state}
	list, ok := s.guideLines(w, r, d, path, guide.Find{State: state, City: town, Q: clip(q.Get("q"), 100), Known: at.N})
	if !ok {
		return
	}
	page := d["Pager"].(listPage)
	plain := q.Get("q") == "" && d["Has"] == ""
	first := plain && page.Num == 1
	switch {
	case page.Num > 1:
	case q.Get("q") != "":
		s.searched(r, q.Get("q"), state, hits(d, list), len(hits(d, list)))
	default:
		s.lookedAtState(r, state)
	}
	for _, c := range cities {
		if c.State == state {
			if d["CenterLat"] == nil || strings.EqualFold(c.City, town) {
				d["CenterLat"], d["CenterLng"] = c.Lat, c.Lng
			}
		}
	}
	if town != "" {
		x, _ := s.locateMap()
		if lat, lng, ok := s.guide.TownSpot(r.Context(), x, state, town); ok {
			d["CenterLat"], d["CenterLng"], d["MapZoom"] = lat, lng, 13
		}
	}
	// Search engines get the plain list and its pages, the lists with one
	// facility that enough hotels have (T153), not every search, and not a town
	// with one or two hotels, which its state's page shows.
	title, only := "Hotels in "+where, -1
	if q.Get("q") == "" && (town == "" || at.Own(state)) {
		for i, x := range guide.Facilities {
			if d["Has"] == x.Key && at.Lists(i) {
				only = i
			}
		}
	}
	switch {
	case only >= 0:
		x := guide.Facilities[only]
		title = "Hotels with " + x.With() + " in " + where
		d["Place"] = title
		d["Canonical"] = s.cfg.PublicURL + pageURL(path, url.Values{"has": {x.Key}}, page.Num)
		if page.Num > 1 {
			title += fmt.Sprintf(", page %d", page.Num)
		} else {
			d["Intro"] = fmt.Sprintf("%s of the %s hotels we list in %s are said to have %s. Please confirm with the hotel before you go.", thousands(at.Has[only]), thousands(at.N), where, x.With())
		}
	case !plain:
		d["NoIndex"] = true
	case page.Num > 1: // an address and a title of its own for each page
		d["Canonical"] = s.cfg.PublicURL + pageURL(path, url.Values{}, page.Num)
		title += fmt.Sprintf(", page %d", page.Num)
	default:
		var has []string
		if at.Phones > 0 {
			has = append(has, "phone numbers")
		}
		if at.Photos > 0 {
			has = append(has, "photos")
		}
		if at.N >= guide.TownPage {
			title += " (" + thousands(at.N) + "): " + listed(append([]string{"addresses"}, has...))
		}
	}
	if town != "" && !at.Own(state) {
		d["NoIndex"] = true
	}
	if first { // hotels that take bookings come first, whoever else is listed
		joined := s.joinedIn(state, town)
		if len(joined) > 6 {
			joined, d["MoreJoined"] = joined[:6], "/hotels/"+url.PathEscape(state)
		}
		for _, h := range joined {
			s.countTap(h.ID, "view")
		}
		d["Results"], d["Intro"] = joined, intro(at, where)
		if town == "" || at.Own(state) {
			d["Lists"] = facilityLinks(at, path)
		}
		d["In"], d["Answers"] = where, placeAnswers(at, where, len(joined) > 0)
	}
	book, _ := d["Results"].([]listing)
	if len(list)+len(book) == 0 {
		d["NoIndex"] = true
	}
	trail := []crumb{{"Home", "/"}, {"Hotels by state", "/directory"}, {place(state), stateURL(state)}}
	if town != "" {
		trail = append(trail, crumb{town, path})
	}
	var links []string
	for _, h := range book {
		links = append(links, h.Link)
	}
	for _, c := range list {
		links = append(links, s.cfg.PublicURL+c.URL)
		if d["Image"] == nil && c.Photo != "" {
			d["Image"] = s.cfg.PublicURL + strings.Replace(c.Photo, "-400.jpg", "-800.jpg", 1)
		}
	}
	d["Schema"] = graph(s.trail(trail...), itemList(links))
	if at.N > 0 {
		d["Desc"] = intro(at, where) + " See addresses and facilities, get directions and contact the hotel directly."
		if only >= 0 {
			d["Desc"] = d["Intro"]
		}
	}
	s.guidePage(w, r, http.StatusOK, title, d)
}

func (s *Server) guideHotel(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	h, err := s.guide.Get(r.Context(), id)
	if errors.Is(err, guide.ErrNotFound) {
		// The hotel may have joined: send guests to its own page.
		var tenant int64
		if s.guide.DB.QueryRowContext(r.Context(), `SELECT tenant_id FROM hotels WHERE id=? AND tenant_id IS NOT NULL AND lifecycle='published'`, id).Scan(&tenant) == nil {
			if t, err := s.control.TenantByID(r.Context(), tenant); err == nil && !t.Suspended {
				http.Redirect(w, r, s.HotelURL(t.Slug), http.StatusFound)
				return
			}
		}
		// Two records of one hotel: on to the one that stayed (T196). Not for
		// good, as the decision can be taken back.
		if kept := s.guide.KeptFor(r.Context(), id); kept != 0 {
			http.Redirect(w, r, fmt.Sprintf("/directory/hotel/%d/-", kept), http.StatusFound)
			return
		}
		s.guidePage(w, r, http.StatusNotFound, "Hotel not found", map[string]any{"View": "message", "Text": "This hotel isn't in the directory.", "NoIndex": true})
		return
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if r.URL.Path != h.URL {
		http.Redirect(w, r, h.URL, http.StatusMovedPermanently)
		return
	}
	s.did(r, "Opened a hotel", "opened", id)
	address := map[string]any{"@type": "PostalAddress", "addressCountry": "NG", "addressRegion": h.State, "addressLocality": h.City}
	if h.Address != "" {
		address["streetAddress"] = h.Address
	}
	// Only what was checked: no price, rating, rooms or booking.
	ld := map[string]any{"@type": "Hotel", "name": h.Name, "address": address, "url": s.cfg.PublicURL + h.URL}
	if h.Phone != "" {
		ld["telephone"] = h.Phone
	}
	if h.Lat != 0 && !h.Roughly { // a street is not where the hotel is
		ld["geo"] = map[string]any{"@type": "GeoCoordinates", "latitude": h.Lat, "longitude": h.Lng}
		ld["hasMap"] = fmt.Sprintf("https://www.google.com/maps/search/?api=1&query=%v,%v", h.Lat, h.Lng)
	}
	d := map[string]any{"View": "hotel", "H": h, "Canonical": s.cfg.PublicURL + h.URL, "Place": h.Name, "NoIndex": h.Bare() && !s.offerAll(), "Reasons": guide.Reasons}
	if len(h.Photos) > 0 {
		var all []string
		for _, p := range h.Photos {
			all = append(all, s.cfg.PublicURL+"/directory/photo/"+p.File+"-800.jpg")
		}
		ld["image"], d["Image"] = all, all[0]
	}
	around := h.Card
	trail := []crumb{{"Home", "/"}, {"Hotels by state", "/directory"}, {place(h.State), stateURL(h.State)}}
	if facts, err := s.guide.Facts(r.Context()); err == nil {
		t, ok := facts[h.State].Town(h.City)
		if h.City == "" {
			if t, ok = facts[h.State].TownIn(h.Address); ok {
				around.City = t.Name // its neighbours, not a far part of the state
			}
		}
		if ok && t.Own(h.State) {
			d["Town"] = t
			trail = append(trail, crumb{t.Name, townURL(h.State, t.Name)})
		}
	}
	d["Schema"] = graph(ld, s.trail(append(trail, crumb{h.Name, h.URL})...))
	if more, near, err := s.guide.Others(r.Context(), around); err == nil {
		d["Others"], d["OthersNear"] = more, near
	}
	if h.Lat != 0 {
		d["CenterLat"], d["CenterLng"] = h.Lat, h.Lng
	}
	q := r.URL.Query()
	ask, stay, dated := s.askRoom(q, h)
	d["Ask"], d["Q"], d["Dates"] = ask, q, template.URL(stayQuery(stay, dated))
	if list, near := s.bookInstead(h, around.City, stay, dated); len(list) > 0 {
		if dated {
			s.staySays(d, stay, list, list)
		}
		d["Results"], d["Near"], d["CityCenter"] = list, near, false
	}
	all := url.Values{"state": {h.State}}
	if around.City != "" {
		all.Set("city", around.City)
	}
	if dated {
		for k, v := range mustQuery(stayQuery(stay, true)) {
			all[k] = v
		}
	}
	d["AllURL"] = "/find?" + all.Encode()
	if dated || ask.Bad { // one address for each hotel in search engines
		d["NoIndex"] = true
	}
	title, desc := hotelWords(h, s.guide.Twins(r.Context(), h.Card))
	d["Desc"], d["About"] = desc, hotelAbout(h)
	s.guidePage(w, r, http.StatusOK, title, d)
}

func (s *Server) guidePhoto(w http.ResponseWriter, r *http.Request) {
	sha, size, ok := strings.Cut(strings.TrimSuffix(r.PathValue("file"), ".jpg"), "-")
	if !guideOn() || !ok || len(sha) != 64 || strings.Trim(sha, "0123456789abcdef") != "" || size != "400" && size != "800" || !s.guide.PhotoShown(r.Context(), sha) {
		http.NotFound(w, r)
		return
	}
	// A day, not for ever: permission for a photo can be taken back.
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Set("Content-Type", "image/jpeg")
	http.ServeFile(w, r, filepath.Join(s.guide.Dir, "photos", sha+"-"+size+".jpg"))
}

// guideCovers gives the cover photos as they are now, for the hotels a phone
// keeps in "saved" and "viewed lately".
func (s *Server) guideCovers(w http.ResponseWriter, r *http.Request) {
	var ids []int64
	for _, x := range strings.Split(clip(r.URL.Query().Get("ids"), 600), ",") {
		if n, err := strconv.ParseInt(x, 10, 64); err == nil && n > 0 && len(ids) < 50 {
			ids = append(ids, n)
		}
	}
	if !guideOn() || len(ids) == 0 || !s.guideLimit.allow("covers|"+s.network(r)) {
		http.NotFound(w, r)
		return
	}
	list, err := s.guide.Covers(r.Context(), ids)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=60")
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) guideSitemap(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(strings.TrimSuffix(r.PathValue("part"), ".xml"))
	if err != nil || n < 0 || n >= max(1, s.guide.Parts(r.Context())) {
		http.NotFound(w, r)
		return
	}
	links, err := s.guide.Links(r.Context(), n)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	m := newSiteMap()
	if n == 0 {
		facts, err := s.guide.Facts(r.Context())
		if err != nil {
			s.writeErr(w, err)
			return
		}
		m.add(s.cfg.PublicURL+"/directory", "", "")
		for _, st := range guide.States {
			if f := facts[st]; f.N > 0 {
				m.add(s.cfg.PublicURL+stateURL(st), f.Updated, "")
				for _, l := range facilityLinks(f, stateURL(st)) {
					m.add(s.cfg.PublicURL+l.URL, f.Updated, "")
				}
				for _, t := range f.Towns {
					if t.Own(st) {
						m.add(s.cfg.PublicURL+townURL(st, t.Name), t.Updated, "")
						for _, l := range facilityLinks(t, townURL(st, t.Name)) {
							m.add(s.cfg.PublicURL+l.URL, t.Updated, "")
						}
					}
				}
			}
		}
	}
	for _, l := range links {
		for i, p := range l.Photos {
			l.Photos[i] = s.cfg.PublicURL + p
		}
		m.add(s.cfg.PublicURL+l.URL, l.Updated, l.Photos...)
	}
	m.send(w)
}

// ---- claiming a hotel ----

const claimCookie = "ah_claim"

func (s *Server) claimToken(r *http.Request) string {
	if c, err := r.Cookie(claimCookie); err == nil {
		return c.Value
	}
	return ""
}

// sameSite refuses a form that another website sent.
func (s *Server) sameSite(w http.ResponseWriter, r *http.Request) bool {
	if o := r.Header.Get("Origin"); o != "" && o != s.cfg.PublicURL {
		http.Error(w, "Open the page on "+Brand()+" and try again.", http.StatusForbidden)
		return false
	}
	return true
}

func (s *Server) claimShow(w http.ResponseWriter, r *http.Request, id int64, msg string) {
	h, err := s.guide.Get(r.Context(), id)
	if err != nil {
		s.guidePage(w, r, http.StatusNotFound, "Claim a hotel", map[string]any{"View": "message", "Text": "This hotel can't be claimed here. If it is yours, please contact us.", "NoIndex": true, "Private": true})
		return
	}
	status := http.StatusOK
	if msg != "" {
		status = http.StatusBadRequest
	}
	s.guidePage(w, r, status, "Claim "+h.Name, map[string]any{"View": "claim", "H": h, "Masked": guide.Masked(h.Phone), "CanStart": guide.Mobile(h.Phone) && s.otpVia() != nil, "Error": msg, "Name": r.PostForm.Get("name"), "Role": r.PostForm.Get("role"), "NoIndex": true, "Private": true})
}

func (s *Server) claimPage(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	s.claimShow(w, r, id, "")
}

// claimStart sends a code to the number already on file. Any number in the
// request is ignored: there is nowhere to give one.
func (s *Server) claimStart(w http.ResponseWriter, r *http.Request) {
	if !s.sameSite(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	r.ParseForm()
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	via := s.otpVia()
	if via == nil {
		s.claimShow(w, r, id, "SMS codes aren't available right now. Please contact us.")
		return
	}
	c, err := s.guide.StartClaim(r.Context(), s.cfg.Secret, id, r.PostForm.Get("name"), r.PostForm.Get("role"), s.network(r))
	if err != nil {
		var p guide.Problem
		msg := "This hotel can't be claimed online. Please contact us."
		if errors.As(err, &p) {
			msg = string(p)
		} else if !errors.Is(err, guide.ErrNotFound) {
			s.log.Error("claim", "err", err)
		}
		s.claimShow(w, r, id, msg)
		return
	}
	s.did(r, "Started a claim", "", 0)
	if s.track(0, "sms", "claim_otp", via.Send(r.Context(), c.Phone[1:], Brand()+" code: "+c.Code+" to claim your hotel. It expires in 10 min. If you didn't ask for it, ignore this.")) != nil {
		s.claimShow(w, r, id, "We couldn't send the SMS. Please try again in a minute.")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: claimCookie, Value: c.Token, Path: "/claim", HttpOnly: true, Secure: strings.HasPrefix(s.cfg.PublicURL, "https:"), SameSite: http.SameSiteLaxMode, MaxAge: 30 * 24 * 3600})
	http.Redirect(w, r, "/claim/mine", http.StatusSeeOther)
}

func (s *Server) claimMineWith(w http.ResponseWriter, r *http.Request, msg string) {
	m, err := s.guide.MyClaim(r.Context(), s.claimToken(r))
	if err != nil {
		http.Redirect(w, r, "/directory", http.StatusSeeOther)
		return
	}
	status := http.StatusOK
	if msg != "" {
		status = http.StatusBadRequest
	}
	s.guidePage(w, r, status, "Your claim", map[string]any{"View": "mine", "M": m, "Error": msg, "NoIndex": true, "Private": true})
}

func (s *Server) claimMine(w http.ResponseWriter, r *http.Request) { s.claimMineWith(w, r, "") }

func (s *Server) claimAnswer(w http.ResponseWriter, r *http.Request, err error) {
	var p guide.Problem
	switch {
	case err == nil:
		http.Redirect(w, r, "/claim/mine", http.StatusSeeOther)
	case errors.As(err, &p):
		s.claimMineWith(w, r, string(p))
	case errors.Is(err, guide.ErrNotFound):
		http.Redirect(w, r, "/directory", http.StatusSeeOther)
	default:
		s.log.Error("claim", "err", err)
		s.claimMineWith(w, r, "Something went wrong. Please try again.")
	}
}

func (s *Server) claimCode(w http.ResponseWriter, r *http.Request) {
	if !s.sameSite(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	err := s.guide.Verify(r.Context(), s.cfg.Secret, s.claimToken(r), strings.TrimSpace(r.PostFormValue("code")))
	if err == nil {
		s.notifyPlatform(r.Context(), Brand()+": a hotel ownership claim is waiting for your review.")
	}
	s.claimAnswer(w, r, err)
}

func (s *Server) claimDocument(w http.ResponseWriter, r *http.Request) {
	if !s.sameSite(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 5<<20+64<<10)
	f, head, err := r.FormFile("document")
	if err != nil {
		s.claimMineWith(w, r, "Choose a PDF, JPG or PNG of up to 5 MB.")
		return
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err == nil {
		err = s.guide.AddEvidence(r.Context(), s.claimToken(r), head.Filename, data)
	}
	s.claimAnswer(w, r, err)
}

func (s *Server) stopPage(w http.ResponseWriter, r *http.Request, do bool) {
	if !s.guideLimit.allow(s.network(r)) {
		http.Error(w, "Too many requests.", http.StatusTooManyRequests)
		return
	}
	d := map[string]any{"View": "stop", "NoIndex": true, "Private": true}
	if do { // a button, because phones open links by themselves to preview them
		if err := s.guide.Stop(r.Context(), r.PathValue("code")); err != nil && !errors.Is(err, guide.ErrNotFound) {
			s.writeErr(w, err)
			return
		}
		d["Done"] = true
	}
	s.guidePage(w, r, http.StatusOK, "Stop messages", d)
}

// ---- new registrations ----

// ownershipCheck runs as a hotel registers. A phone whose claim was approved
// gets its guide record. A hotel that looks like one in the guide without an
// approved claim waits for a person before it can take online bookings.
func (s *Server) ownershipCheck(ctx context.Context, t Tenant, phone, state string) Tenant {
	if !claimsOn() {
		return t
	}
	fail := func(err error) { s.log.Error("ownership check", "hotel", t.Slug, "err", err) }
	ids, err := s.guide.Waiting(ctx, phone)
	if err != nil {
		fail(err)
	}
	same, err := s.guide.Same(ctx, t.Name, state)
	if err != nil {
		fail(err)
	}
	for _, id := range ids {
		if id == same || len(ids) == 1 && same == 0 {
			if err := s.guide.Link(ctx, "sign-up", id, t.ID, phone); err != nil {
				fail(err)
				break
			}
			return t
		}
	}
	if same != 0 {
		t.OwnershipHold = "We're checking who runs this hotel."
		if err := s.control.SetOwnershipHold(ctx, t.ID, t.OwnershipHold); err != nil {
			fail(err)
		}
		s.notifyPlatform(ctx, fmt.Sprintf("%s: %s registered with a name that is in the directory (record %d). Online booking waits for your ownership check.", Brand(), t.Name, same))
	}
	return t
}

// reportHotel takes a guest's word that a listing is wrong. A person decides.
func (s *Server) reportHotel(w http.ResponseWriter, r *http.Request) {
	if !s.sameSite(w, r) {
		return
	}
	if !s.limiter.allow("lead|" + s.network(r)) {
		http.Error(w, "Too many requests. Please wait a minute.", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	d := map[string]any{"View": "message", "NoIndex": true, "Private": true, "Text": "We will check it. Nothing changes on the page until we have."}
	err := s.guide.ReportHotel(r.Context(), id, r.PostFormValue("why"), r.PostFormValue("note"))
	var p guide.Problem
	switch {
	case errors.As(err, &p):
		d["Text"] = "Please go back and " + string(p) + "."
		s.guidePage(w, r, http.StatusBadRequest, "Not sent yet", d)
	case errors.Is(err, guide.ErrNotFound):
		d["Text"] = "This hotel isn't in the directory."
		s.guidePage(w, r, http.StatusNotFound, "Hotel not found", d)
	case err != nil:
		s.writeErr(w, err)
	default:
		s.guidePage(w, r, http.StatusOK, "Thank you", d)
	}
}

// hits is what a search really found: hotels with only some of the words are
// shown, but the search still counts as one that found nothing.
func hits(d map[string]any, list []guide.Card) []guide.Card {
	if d["Close"] == true {
		return nil
	}
	return list
}
