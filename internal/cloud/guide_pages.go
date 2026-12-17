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
			if !s.guideLimit.allow(s.clientIP(r)) {
				w.Header().Set("Retry-After", "60")
				http.Error(w, "Too many requests. Please wait a minute.", http.StatusTooManyRequests)
				return
			}
			h(w, r)
		}
	}
	m.HandleFunc("GET /directory", on(guideOn, s.guideStates))
	m.HandleFunc("GET /directory/{state}", on(guideOn, s.guideList))
	m.HandleFunc("GET /directory/hotel/{id}/{name}", on(guideOn, s.guideHotel))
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
	m.HandleFunc("GET /api/directory/pins", on(guideOn, s.guideAPI(func(r *http.Request) (any, error) {
		var v [4]float64
		for i, k := range []string{"w", "s", "e", "n"} {
			f, err := strconv.ParseFloat(r.URL.Query().Get(k), 64)
			if err != nil || !(f >= -180 && f <= 180) {
				return nil, bad("that isn't a map view")
			}
			v[i] = f
		}
		z, _ := strconv.Atoi(r.URL.Query().Get("z"))
		return s.guide.Pins(r.Context(), v[0], v[1], v[2], v[3], z)
	})))
	// The position comes in the body, so it never reaches an address or a log.
	m.HandleFunc("POST /api/directory/near", on(guideOn, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		a, b, err := parsePin(r.PostFormValue("lat"), r.PostFormValue("lng"), "")
		if err != nil {
			s.writeErr(w, err)
			return
		}
		s.did(r, "Used my location", "", 0)
		list, err := s.guide.Near(r.Context(), float64(a)/1e6, float64(b)/1e6, 20)
		if err != nil {
			s.guideErr(w, err)
			return
		}
		rows := make([]nearMore, len(list))
		for i, c := range list {
			rows[i] = nearMore{Card: c, Where: c.Where()}
		}
		writeJSON(w, 200, map[string]any{"hotels": rows})
	}))
	m.HandleFunc("GET /sitemap-directory/{part}", on(guideOn, s.guideSitemap))

	m.HandleFunc("GET /claim/{id}", on(claimsOn, s.claimPage))
	m.HandleFunc("POST /claim/{id}", on(claimsOn, s.claimStart))
	m.HandleFunc("GET /claim/mine", on(claimsOn, s.claimMine))
	m.HandleFunc("POST /claim/code", on(claimsOn, s.claimCode))
	m.HandleFunc("POST /claim/document", on(claimsOn, s.claimDocument))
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
	if h, ok := d["H"].(guide.Detail); ok {
		d["Desc"] = h.Name + " in " + h.State + ", Nigeria: address and contact. Listed as a guide only; it can't be booked online here."
	} else {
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
	var page bytes.Buffer
	if err := platformPages.ExecuteTemplate(&page, "guide.html", d); err != nil {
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
	if st := guide.State(q); st != "" {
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
		rows = append(rows, stateRow{n, "/directory/" + url.PathEscape(n), count[n]})
	}
	d := map[string]any{"View": "states", "Total": total, "Q": q}
	if q != "" { // a hotel's or town's name: look in every state
		p, err := s.guide.List(r.Context(), guide.Find{Q: q, After: r.URL.Query().Get("after"), Before: r.URL.Query().Get("before"), Limit: pageOf(w, r)})
		if err != nil {
			s.guidePage(w, r, http.StatusBadRequest, "Hotel directory", map[string]any{"View": "message", "Text": err.Error(), "NoIndex": true})
			return
		}
		d["View"], d["List"], d["NoIndex"] = "list", p, true
		d["NextURL"], d["PrevURL"] = markURL("/directory", r, p)
		d["Place"] = "Hotels matching “" + q + "”"
		if r.URL.Query().Get("after")+r.URL.Query().Get("before") == "" {
			s.searched(r, q, "", p.Hotels, len(p.Hotels))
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
	s.guidePage(w, r, http.StatusOK, "Hotels in Nigeria by state", d)
}

// pageOf is 24 hotels on a computer and 20 on a phone, as the browser says.
func pageOf(w http.ResponseWriter, r *http.Request) int {
	w.Header().Add("Vary", "Sec-CH-UA-Mobile")
	if r.Header.Get("Sec-CH-UA-Mobile") == "?0" {
		return 24
	}
	return 20
}

func markURL(path string, r *http.Request, p guide.Page) (next, prev string) {
	make := func(k, v string) string {
		if v == "" {
			return ""
		}
		u := url.Values{k: {v}}
		for _, x := range []string{"q", "city"} {
			if y := r.URL.Query().Get(x); y != "" {
				u.Set(x, clip(y, 100))
			}
		}
		return path + "?" + u.Encode()
	}
	return make("after", p.Next), make("before", p.Prev)
}

func (s *Server) guideList(w http.ResponseWriter, r *http.Request) {
	state := guide.State(r.PathValue("state"))
	if state == "" {
		s.guidePage(w, r, http.StatusNotFound, "State not found", map[string]any{"View": "message", "Text": "There is no state with that name.", "NoIndex": true})
		return
	}
	path := "/directory/" + url.PathEscape(state)
	if r.PathValue("state") != state { // one address for each state
		http.Redirect(w, r, path, http.StatusMovedPermanently)
		return
	}
	q := r.URL.Query()
	p, err := s.guide.List(r.Context(), guide.Find{State: state, City: clip(q.Get("city"), 80), Q: clip(q.Get("q"), 100), After: q.Get("after"), Before: q.Get("before"), Limit: pageOf(w, r)})
	if err != nil {
		s.guidePage(w, r, http.StatusBadRequest, "Hotel directory", map[string]any{"View": "message", "Text": err.Error(), "NoIndex": true})
		return
	}
	switch {
	case q.Get("after")+q.Get("before") != "":
	case q.Get("q") != "":
		s.searched(r, q.Get("q"), state, p.Hotels, len(p.Hotels))
	default:
		s.lookedAtState(r, state)
	}
	towns, err := s.guide.Cities(r.Context(), state)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	count, _ := s.guide.Count(r.Context())
	d := map[string]any{"View": "list", "State": state, "City": q.Get("city"), "Q": q.Get("q"), "List": p, "Towns": towns, "StateTotal": count[state], "Place": "Hotels in " + state, "Canonical": s.cfg.PublicURL + path}
	d["NextURL"], d["PrevURL"] = markURL(path, r, p)
	for _, c := range cities {
		if c.State == state {
			d["CenterLat"], d["CenterLng"] = c.Lat, c.Lng
			break
		}
	}
	// Search engines index the plain list and its pages, not every search.
	switch {
	case q.Get("q") != "" || q.Get("city") != "" || q.Get("before") != "":
		d["NoIndex"] = true
	case q.Get("after") != "":
		d["Canonical"] = s.cfg.PublicURL + path + "?" + url.Values{"after": {q.Get("after")}}.Encode()
	}
	if len(p.Hotels) == 0 {
		d["NoIndex"] = true
	}
	s.guidePage(w, r, http.StatusOK, "Hotels in "+state+", Nigeria", d)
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
	ld := map[string]any{"@context": "https://schema.org", "@type": "Hotel", "name": h.Name, "address": address, "url": s.cfg.PublicURL + h.URL}
	if h.Phone != "" {
		ld["telephone"] = h.Phone
	}
	if h.Lat != 0 {
		ld["geo"] = map[string]any{"@type": "GeoCoordinates", "latitude": h.Lat, "longitude": h.Lng}
	}
	schema, _ := json.Marshal(ld)
	d := map[string]any{"View": "hotel", "H": h, "Canonical": s.cfg.PublicURL + h.URL, "Schema": template.JS(schema), "Place": h.Name}
	if h.Photo != "" {
		d["Image"] = s.cfg.PublicURL + h.Photo
	}
	if h.Lat != 0 {
		d["CenterLat"], d["CenterLng"] = h.Lat, h.Lng
	}
	title := h.Name + ", " + h.State
	if h.City != "" && h.City != h.State {
		title = h.Name + ", " + h.City + ", " + h.State
	}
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
	if n == 0 {
		links = append(links, "/directory")
		count, _ := s.guide.Count(r.Context())
		for _, st := range guide.States {
			if count[st] > 0 {
				links = append(links, "/directory/"+url.PathEscape(st))
			}
		}
	}
	w.Header().Set("Content-Type", "application/xml")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	fmt.Fprint(w, `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`)
	for _, l := range links {
		fmt.Fprintf(w, "<url><loc>%s</loc></url>", template.HTMLEscapeString(s.cfg.PublicURL+l))
	}
	fmt.Fprint(w, "</urlset>")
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
	c, err := s.guide.StartClaim(r.Context(), s.cfg.Secret, id, r.PostForm.Get("name"), r.PostForm.Get("role"), s.clientIP(r))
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
	if !s.guideLimit.allow(s.clientIP(r)) {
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
