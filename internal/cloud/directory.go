package cloud

import (
	"context"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"hms/internal/guide"
)

type listing struct {
	Rating   float64 `json:"rating,omitempty"`
	ID       int64   `json:"-"`
	Name     string  `json:"name"`
	Slug     string  `json:"slug"`
	Area     string  `json:"area"`
	City     string  `json:"city"`
	State    string  `json:"state"`
	Phone    string  `json:"phone"`
	WhatsApp string  `json:"whatsapp"`
	Cover    string  `json:"cover"`
	// CoverBig is the same photo at 800 px, for bigger and sharper screens.
	CoverBig string `json:"cover_big"`
	URL      string `json:"url"`
	// Link is the hotel's own address, such as https://firsthotel.ghms.ng/
	// (T66): what cards open and share.
	Link string `json:"link"`
	// A room to show under "Rooms to book" (T66), when one has a photo.
	RoomName      string  `json:"room_name,omitempty"`
	RoomRate      int64   `json:"room_rate_kobo,omitempty"`
	RoomPhoto     string  `json:"room_photo,omitempty"`
	roomPic       Photo   // the same photo, for the main page's slideshow (T67)
	Lat           float64 `json:"lat"`
	Lng           float64 `json:"lng"`
	Distance      float64 `json:"distance_km"`
	Price         int64   `json:"from_price_kobo"`
	Open          bool    `json:"booking_open"`
	Verified      bool    `json:"verified"`
	Featured      bool    `json:"featured"`
	Label         string  `json:"label,omitempty"`
	edge, enabled bool
	windows       []window
}
type catalogue struct {
	sync.RWMutex
	list []listing
}

func (s *Server) markListing(id int64) {
	_, e := s.control.db.Exec(`UPDATE listings SET dirty=dirty+1 WHERE tenant_id=?`, id)
	if e != nil {
		s.log.Error("directory change", "err", e)
	}
}
func (s *Server) directoryLoop(ctx context.Context) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	first := true
	last := time.Time{}
	for {
		if time.Since(last) > time.Minute {
			s.flushMetrics(ctx)
			s.saveVisits(ctx)
			go s.tellSearch(ctx)
			last = time.Now()
		}
		if e := s.refreshDirectory(ctx, first); e != nil {
			if ctx.Err() == nil {
				s.log.Error("directory", "err", e)
			}
			first = true
		} else {
			first = false
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
func (s *Server) refreshDirectory(ctx context.Context, first bool) error {
	db := s.control.db
	rows, e := db.QueryContext(ctx, `SELECT tenant_id,dirty FROM listings WHERE dirty>0 LIMIT 20`)
	if e != nil {
		return e
	}
	pending := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if e = rows.Scan(&id, &n); e != nil {
			rows.Close()
			return e
		}
		pending[id] = n
	}
	rows.Close()
	if len(pending) == 0 && !first {
		return nil
	}
	for id, n := range pending {
		if e = s.refreshListing(ctx, id, n); e != nil {
			s.log.Error("listing refresh", "id", id, "err", e)
		}
	}
	rows, e = db.QueryContext(ctx, `SELECT t.id,t.name,t.slug,t.area,t.city,t.state,t.phone,coalesce(nullif(p.whatsapp,''),''),l.cover,t.lat_e6,t.lng_e6,l.from_price_kobo,t.booking_enabled,t.mode='edge',l.verified,coalesce((SELECT round(avg(rating),1) FROM stay_reviews WHERE tenant_id=t.id AND removed=0 HAVING count(rating)>=3),0),
 l.room_name,l.room_rate_kobo,l.room_photo,coalesce((SELECT width FROM photos WHERE file=l.room_photo),0),coalesce((SELECT height FROM photos WHERE file=l.room_photo),0)
 FROM tenants t JOIN listings l ON l.tenant_id=t.id LEFT JOIN public_pages p ON p.tenant_id=t.id
 WHERE l.ready=1 AND l.hidden_reason='' AND t.suspended=0 AND t.ownership_hold='' AND t.billing_state!='suspended' ORDER BY t.name`)
	if e != nil {
		return e
	}
	defer rows.Close()
	var list []listing
	for rows.Next() {
		var h listing
		if e = rows.Scan(&h.ID, &h.Name, &h.Slug, &h.Area, &h.City, &h.State, &h.Phone, &h.WhatsApp, &h.Cover, &h.Lat, &h.Lng, &h.Price, &h.enabled, &h.edge, &h.Verified, &h.Rating, &h.RoomName, &h.RoomRate, &h.RoomPhoto, &h.roomPic.Width, &h.roomPic.Height); e != nil {
			return e
		}
		h.Lat /= 1e6
		h.Lng /= 1e6
		h.URL = "/h/" + h.Slug + "/"
		h.CoverBig = h.URL + "media/" + h.Cover + "-800.jpg"
		h.Cover = h.URL + "media/" + h.Cover + "-400.jpg"
		h.Link = s.HotelURL(h.Slug)
		if h.RoomPhoto != "" {
			h.roomPic.File = h.RoomPhoto
			h.RoomPhoto = h.URL + "media/" + h.RoomPhoto + "-400.jpg"
		}
		if h.WhatsApp == "" {
			h.WhatsApp = NigerianNumber(h.Phone)
		}
		list = append(list, h)
	}
	if e = rows.Err(); e != nil {
		return e
	}
	slots, e := db.QueryContext(ctx, `SELECT tenant_id,starts_at,ends_at FROM featured JOIN tenants ON tenants.id=featured.tenant_id WHERE status='active' AND featured.state=tenants.state AND ends_at>?`, stamp(s.now()))
	if e != nil {
		return e
	}
	defer slots.Close()
	byID := map[int64][]window{}
	for slots.Next() {
		var w window
		if e = slots.Scan(&w.id, &w.start, &w.end); e != nil {
			return e
		}
		byID[w.id] = append(byID[w.id], w)
	}
	if e = slots.Err(); e != nil {
		return e
	}
	for i := range list {
		list[i].windows = byID[list[i].ID]
	}
	s.directory.Lock()
	s.directory.list = list
	s.directory.Unlock()
	return nil
}
func (s *Server) refreshListing(ctx context.Context, id int64, n int) error {
	t, e := s.control.TenantByID(ctx, id)
	if e != nil {
		return e
	}
	var hidden string
	var pin bool
	var cover string
	e = s.control.db.QueryRowContext(ctx, `SELECT (SELECT hidden_reason FROM listings WHERE tenant_id=tenants.id),lat_e6 IS NOT NULL AND lng_e6 IS NOT NULL,coalesce((SELECT file FROM photos WHERE tenant_id=tenants.id ORDER BY kind,id LIMIT 1),'') FROM tenants WHERE id=?`, id).Scan(&hidden, &pin, &cover)
	if e != nil {
		return e
	}
	var price int64
	count := 0
	var roomName, roomPhoto string // T66: the room for "Rooms to book"
	var roomRate int64
	if pin {
		h, e := s.hotelDB(t)
		if e != nil {
			return e
		}
		types, e := h.ListRoomTypes(ctx, true)
		if e != nil {
			return e
		}
		rooms, e := h.ListRooms(ctx)
		if e != nil {
			return e
		}
		rates := map[int64]int64{}
		for _, rt := range types {
			rates[rt.ID] = rt.RateKobo
		}
		withRooms := map[int64]bool{}
		for _, r := range rooms {
			if rate := rates[r.RoomTypeID]; r.Active && rate > 0 {
				count++
				withRooms[r.RoomTypeID] = true
				if price == 0 || rate < price {
					price = rate
				}
			}
		}
		photos := map[int64]string{} // each room type's first photo
		prows, e := s.control.db.QueryContext(ctx, `SELECT room_type_id, file FROM photos WHERE tenant_id = ? AND kind = 'room' ORDER BY id`, id)
		if e != nil {
			return e
		}
		for prows.Next() {
			var tid int64
			var file string
			if e := prows.Scan(&tid, &file); e != nil {
				prows.Close()
				return e
			}
			if photos[tid] == "" {
				photos[tid] = file
			}
		}
		prows.Close()
		for _, rt := range types { // the cheapest room type sold online, with a photo
			if withRooms[rt.ID] && photos[rt.ID] != "" && rt.RateKobo > 0 && (roomRate == 0 || rt.RateKobo < roomRate) {
				roomName, roomRate, roomPhoto = rt.Name, rt.RateKobo, photos[rt.ID]
			}
		}
	}
	why := ""
	switch {
	case hidden != "":
		why = "Hidden: " + hidden
	case t.Suspended || billingSuspended(t):
		why = "Suspended"
	case t.OwnershipHold != "":
		why = t.OwnershipHold
	case !pin:
		why = "Pin your location"
	case count == 0:
		why = "Add an active room with a positive online rate"
	case cover == "":
		why = "Add a booking photo"
	}
	_, e = s.control.db.ExecContext(ctx, `UPDATE listings SET ready=?,why_not=?,rooms=?,from_price_kobo=?,cover=?,room_name=?,room_rate_kobo=?,room_photo=?,refreshed_at=?,dirty=0 WHERE tenant_id=? AND dirty=?`,
		why == "", why, count, price, cover, roomName, roomRate, roomPhoto, stamp(s.now()), id, n)
	return e
}
func haversine(a, b, c, d float64) float64 {
	const k = math.Pi / 180
	x, y := math.Sin((c-a)*k/2), math.Sin((d-b)*k/2)
	return 12742 * math.Asin(math.Sqrt(math.Min(1, x*x+math.Cos(a*k)*math.Cos(c*k)*y*y)))
}

// searchNoise are words people type around what they are looking for, as in
// "hotels in Lekki".
var searchNoise = map[string]bool{"hotel": true, "hotels": true, "in": true, "at": true, "near": true, "around": true, "me": true, "the": true}

// searchWords splits what a guest typed into the words a hotel must match.
func searchWords(q string) []string {
	all := strings.FieldsFunc(strings.ToLower(q), func(r rune) bool { return r == ' ' || r == ',' || r == '\t' })
	words := []string{}
	for _, w := range all {
		if !searchNoise[w] {
			words = append(words, w)
		}
	}
	return words
}

func hasWords(h listing, words []string) bool {
	text := strings.ToLower(h.Name + " " + h.Area + " " + h.City + " " + h.State)
	for _, w := range words {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}

// nearKm is how far "near me" looks before widening to the closest hotels.
const nearKm = 25.

// search is the first page of matching hotels.
func (s *Server) search(q url.Values) ([]listing, error) {
	out, e := s.matches(q)
	if e != nil {
		return nil, e
	}
	if limit := pageSize(q); len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func pageSize(q url.Values) int {
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit < 1 || limit > 100 {
		return pageHotels
	}
	return limit
}

// current is the hotels guests may see, with who is open and featured now.
func (s *Server) current() []listing {
	s.directory.RLock()
	list := s.directory.list
	s.directory.RUnlock()
	now := stamp(s.now())
	out := make([]listing, len(list))
	for i, h := range list {
		for _, w := range h.windows {
			if w.start <= now && now < w.end {
				h.Featured, h.Label = true, "Featured"
				break
			}
		}
		h.Open = h.enabled && (!h.edge || s.hub.Online(h.ID))
		out[i] = h
	}
	return out
}

// matches is every hotel that fits a search, in order.
func (s *Server) matches(q url.Values) ([]listing, error) {
	a, b, e := parsePin(q.Get("lat"), q.Get("lng"), "")
	near := q.Has("lat") || q.Has("lng")
	if near && e != nil {
		return nil, e
	}
	words := searchWords(q.Get("q"))
	km := nearKm
	if len(words) > 0 || q.Get("state") != "" || q.Get("city") != "" {
		km = 2000 // a named place or hotel can be far from here
	}
	if q.Get("km") != "" {
		km, e = strconv.ParseFloat(q.Get("km"), 64)
		if e != nil || !(km > 0 && km <= 2000) {
			return nil, bad("Invalid radius")
		}
	}
	maxPrice, _ := strconv.ParseInt(q.Get("max"), 10, 48)
	out := []listing{}
	for _, h := range s.current() {
		if q.Get("open") != "" && !h.Open || q.Get("verified") != "" && !h.Verified || maxPrice > 0 && h.Price > maxPrice*100 || q.Get("state") != "" && q.Get("state") != h.State || q.Get("city") != "" && !strings.EqualFold(q.Get("city"), h.City) || !hasWords(h, words) {
			continue
		}
		if near {
			h.Distance = haversine(float64(a)/1e6, float64(b)/1e6, h.Lat, h.Lng)
			if h.Distance > km {
				continue
			}
		}
		out = append(out, h)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if q.Get("sort") == "price" {
			return out[i].Price < out[j].Price
		}
		return out[i].Distance < out[j].Distance
	})
	for i := range out {
		out[i].Distance = math.Round(out[i].Distance*10) / 10
	}
	// Featured hotels come first, except around the guest's own position:
	// "near me" is always closest first, with featured hotels labelled.
	if near && !q.Has("centre") {
		return out, nil
	}
	promoted, rest := []listing{}, make([]listing, 0, len(out))
	for _, h := range out {
		if h.Featured && len(promoted) < 3 {
			promoted = append(promoted, h)
		} else {
			rest = append(rest, h)
		}
	}
	return append(promoted, rest...), nil
}

// nearest is the hotel closest to a point, and how far in a straight line.
func (s *Server) nearest(lat, lng float64) (best listing, found bool) {
	for _, h := range s.current() {
		h.Distance = haversine(lat, lng, h.Lat, h.Lng)
		if !found || h.Distance < best.Distance {
			best, found = h, true
		}
	}
	return best, found
}

// nearestHotel answers "Use my location". The position comes in the body of
// a POST, so it never appears in an address, a log or the browser's history,
// and nothing here stores it.
func (s *Server) nearestHotel(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	a, b, e := parsePin(r.PostFormValue("lat"), r.PostFormValue("lng"), "")
	if e != nil {
		s.writeErr(w, e)
		return
	}
	s.did(r, "Used my location", "", 0)
	h, found := s.nearest(float64(a)/1e6, float64(b)/1e6)
	if guideOn() { // T77: the closest of all hotels, whether or not they take bookings
		s.nearestOfAll(w, r, float64(a)/1e6, float64(b)/1e6, h, found)
		return
	}
	if !found {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.countTap(h.ID, "view")
	h.Distance = math.Round(h.Distance*100) / 100
	writeJSON(w, 200, h)
}

func (s *Server) directoryRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/nearby", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		q := r.URL.Query()
		if !q.Has("lat") {
			http.Error(w, "Coordinates required", 400)
			return
		}
		list, e := s.search(q)
		if e != nil {
			s.writeErr(w, e)
			return
		}
		writeJSON(w, 200, list)
	})
	m.HandleFunc("POST /api/nearest", s.nearestHotel)
	m.HandleFunc("POST /api/route", s.drivingRoute)
	m.HandleFunc("GET /hotels/{state}/{city}", s.landing)
	m.HandleFunc("GET /hotels/{state}", s.landing)
	m.HandleFunc("GET /robots.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "User-agent: *\nAllow: /\nDisallow: /claim/\nDisallow: /stop/\nDisallow: /owner/\nDisallow: /admin/\nSitemap: "+s.cfg.PublicURL+"/sitemap.xml")
	})
	m.HandleFunc("GET /sitemap.xml", s.sitemapMain)
	m.HandleFunc("GET /sitemap-pages.xml", s.sitemapPages)
	m.HandleFunc("GET /indexnow-"+s.indexNowKey()+".txt", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, s.indexNowKey()) })
	m.HandleFunc("GET /owner/api/location", s.ownerAuth(s.ownerLocation))
	m.HandleFunc("POST /owner/api/location", s.ownerAuth(s.ownerLocation))
}
func (s *Server) ownerLocation(w http.ResponseWriter, r *http.Request, t Tenant) {
	if r.Method == "POST" {
		var v map[string]string
		if e := readJSON(w, r, &v, 8192); e != nil {
			s.writeErr(w, e)
			return
		}
		q := url.Values{}
		for k, x := range v {
			q.Set(k, x)
		}
		var d draft
		if e := d.location(q); e != nil {
			s.writeErr(w, e)
			return
		}
		_, e := s.control.db.ExecContext(r.Context(), `UPDATE tenants SET address=?,area=?,city=?,state=?,lat_e6=?,lng_e6=? WHERE id=?`, d.Address, d.Area, d.City, d.State, d.Lat, d.Lng, t.ID)
		if e != nil {
			s.writeErr(w, e)
			return
		}
	}
	var address, area, state, city, why, cover string
	var a, b float64
	var count int
	var pin, ready, paired bool
	e := s.control.db.QueryRowContext(r.Context(), `SELECT address,area,city,state,coalesce(lat_e6,0),coalesce(lng_e6,0),lat_e6 IS NOT NULL,why_not,rooms,cover,ready,exists(select 1 from edge_devices where tenant_id=t.id) FROM tenants t JOIN listings l ON l.tenant_id=t.id WHERE t.id=?`, t.ID).Scan(&address, &area, &city, &state, &a, &b, &pin, &why, &count, &cover, &ready, &paired)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	writeJSON(w, 200, map[string]any{"test": s.hasTestBooking(r.Context(), t.ID), "form": map[string]string{"address": address, "area": area, "state": state, "city": city, "lat": fmt.Sprint(a / 1e6), "lng": fmt.Sprint(b / 1e6)}, "states": states, "ready": ready, "why": why, "pin": pin, "rooms": count, "photo": cover != "", "paired": paired})
}

// listPage is where a page of results sits in the whole list.
type listPage struct {
	From, To, Total, Num, Pages int
	Prev, Next                  string
	Links                       []pageLink
}

// pageLink is a numbered page; Num 0 is a gap ("…").
type pageLink struct {
	Num  int
	URL  string
	Here bool
}

// listKeys are the search settings kept from page to page, so a link to any
// page shows the same list to whoever opens it.
var listKeys = []string{"q", "has", "state", "city", "max", "check_in", "check_out", "sort", "open", "verified", "lat", "lng", "km"}

// pageURL is the address of one page of a list. Page 1 has no page number,
// so it has a single address.
func pageURL(path string, asked url.Values, n int) string {
	v := url.Values{}
	for _, k := range listKeys {
		if x := strings.TrimSpace(asked.Get(k)); x != "" {
			v.Set(k, x)
		}
	}
	if n > 1 {
		v.Set("page", strconv.Itoa(n))
	}
	if len(v) == 0 {
		return path
	}
	return path + "?" + v.Encode()
}

// paginate works out page n of a list of total, or false when there is no
// such page.
func paginate(path string, asked url.Values, n, size, total int) (listPage, bool) {
	pages := max(1, (total+size-1)/size)
	if n < 1 || n > pages {
		return listPage{Pages: pages}, false
	}
	p := listPage{From: (n-1)*size + 1, To: min(n*size, total), Total: total, Num: n, Pages: pages}
	if total == 0 {
		p.From = 0
	}
	if n > 1 {
		p.Prev = pageURL(path, asked, n-1)
	}
	if n < pages {
		p.Next = pageURL(path, asked, n+1)
	}
	last := 0
	for i := 1; i <= pages; i++ {
		if i == 1 || i == pages || (i >= n-1 && i <= n+1) {
			if last != 0 && i > last+1 {
				p.Links = append(p.Links, pageLink{})
			}
			p.Links = append(p.Links, pageLink{i, pageURL(path, asked, i), i == n})
			last = i
		}
	}
	return p, true
}

// coarse rounds a position to two decimals (about 1 km), the most an address
// may say about where a guest is. It reports whether it had to.
func coarse(v string) (string, bool) {
	dot := strings.IndexByte(v, '.')
	f, e := strconv.ParseFloat(v, 64)
	if e != nil || dot < 0 || len(v)-dot-1 <= 2 {
		return v, false
	}
	return strconv.FormatFloat(f, 'f', 2, 64), true
}

func (s *Server) directoryPage(w http.ResponseWriter, r *http.Request, d map[string]any) bool {
	asked := r.URL.Query()
	q := r.URL.Query()
	q.Del("centre") // ours alone
	path := r.URL.Path
	d["Origin"] = s.cfg.PublicURL
	// A shared link never says exactly where someone is, whoever made it.
	la, cutLat := coarse(asked.Get("lat"))
	ln, cutLng := coarse(asked.Get("lng"))
	if cutLat || cutLng {
		asked.Set("lat", la)
		asked.Set("lng", ln)
		http.Redirect(w, r, r.URL.EscapedPath()+"?"+asked.Encode(), http.StatusFound)
		return false
	}
	if state := r.PathValue("state"); state != "" {
		if !states[state] {
			http.NotFound(w, r)
			return false
		}
		city := r.PathValue("city")
		q.Set("state", state)
		q.Set("city", city)
		asked.Del("state")
		asked.Del("city")
		place := state
		if city != "" && city != state {
			place = city + ", " + state
		}
		if state == "FCT" {
			place = "Abuja"
		}
		d["Title"] = "Hotels in " + place + ": photos, prices and booking"
		d["Place"] = "Hotels in " + place
		d["Crumbs"] = []crumb{{"Home", "/"}, {d["Place"].(string), r.URL.EscapedPath()}}
	}
	// When GPS is unavailable, a selected city still centres the map and orders the list.
	if !q.Has("lat") {
		for _, p := range cities {
			if (q.Get("state") == "" || q.Get("state") == p.State) && strings.EqualFold(p.City, q.Get("city")) {
				d["CenterLat"], d["CenterLng"] = p.Lat, p.Lng
				q.Set("lat", fmt.Sprintf("%.5f", p.Lat))
				q.Set("lng", fmt.Sprintf("%.5f", p.Lng))
				q.Set("km", "2000")
				q.Set("centre", "city")
				break
			}
		}
	}
	if path == "/demo" || path == "/questions" || path == "/saved" || path == "/contact" || path == "/privacy" || path == "/terms" {
		return true
	}
	list, e := s.matches(q)
	if e != nil {
		http.Redirect(w, r, "/find", http.StatusFound) // a mangled link: start a new search
		return false
	}
	if q.Has("lat") && q.Get("centre") == "" && q.Get("km") == "" && len(list) == 0 {
		// Nothing close by: show the closest there are, and say so.
		q.Set("km", "2000")
		if list, e = s.matches(q); e != nil {
			return false
		}
		d["Widened"] = len(list) > 0
	}
	if len(list) == 0 && path != "/" && strings.TrimSpace(q.Get("q")) != "" { // a slip of the finger
		if right, ok := s.rightFor(q.Get("q")); ok {
			again := url.Values{}
			for k, v := range q {
				again[k] = v
			}
			again.Set("q", right)
			if found, e := s.matches(again); e == nil && len(found) > 0 {
				list, d["Meant"] = found, right
			}
		}
	}
	find := path != "/" && path != "/for-hotels"
	d["Total"] = len(list)
	switch {
	case find:
		n := 1
		if v := asked.Get("page"); v != "" {
			n, _ = strconv.Atoi(v)
		}
		here := r.URL.EscapedPath()
		p, ok := paginate(here, asked, n, pageSize(url.Values{}), len(list))
		if !ok { // past the end, as when hotels leave the list
			http.Redirect(w, r, pageURL(here, asked, min(max(n, 1), p.Pages)), http.StatusFound)
			return false
		}
		d["Pager"] = p
		if p.Total > 0 {
			list = list[p.From-1 : p.To]
		}
		if n > 1 {
			if pageURL(here, asked, 1) == here { // each page of a full list is its own page to a search engine
				d["Canonical"] = s.cfg.PublicURL + pageURL(here, url.Values{}, n)
			}
			d["Title"] = fmt.Sprintf("%s, page %d", d["Title"], n)
		}
	case path == "/for-hotels":
		featured := []listing{}
		for _, h := range list {
			if h.Featured && len(featured) < 6 {
				featured = append(featured, h)
			}
		}
		list = featured
	case len(list) > 6:
		list = list[:6]
	}
	dates := url.Values{}
	for _, k := range []string{"check_in", "check_out"} {
		if q.Get(k) != "" {
			dates.Set(k, q.Get(k))
		}
	}
	var links []string
	for _, h := range list {
		s.countTap(h.ID, "view")
		links = append(links, h.Link)
	}
	if find && len(list) > 0 { // a place's own hotel; every other page has our picture
		d["Image"] = s.cfg.PublicURL + list[0].CoverBig
	}
	filters := 0
	for _, k := range []string{"state", "city", "max", "check_in", "check_out", "open", "verified"} {
		if asked.Get(k) != "" {
			filters++
		}
	}
	d["Filters"] = filters
	// Already encoded, so template.URL: as plain text its "=" and "&" would be
	// encoded again and the hotel page would not see the dates.
	d["Results"], d["States"], d["Cities"], d["Q"], d["Dates"], d["Near"] = list, states, cities, q, template.URL(dates.Encode()), q.Has("lat")
	if path == "/" { // T66: rooms with a photo, featured hotels first
		var rooms []listing
		for _, h := range list {
			if h.RoomPhoto != "" {
				rooms = append(rooms, h)
			}
		}
		sort.SliceStable(rooms, func(i, j int) bool { return rooms[i].Featured && !rooms[j].Featured })
		d["Rooms"] = mainGallery(rooms, dates.Encode()) // T67: sliding; nil with no rooms
		for i := range list {                           // the big picture on computers: a hotel we have checked
			if list[i].Verified {
				d["Hero"] = &list[i]
				break
			}
		}
	}
	if d["CenterLat"] != nil {
		d["CityCenter"] = true
	}
	d["Find"] = find
	if guideOn() {
		s.addGuide(r, asked, q, find, d)
	}
	if find {
		plain := pageURL(path, asked, 1) == path // no search words or filters
		state := r.PathValue("state")
		switch {
		case !plain: // every search would be another page with the same hotels
			d["NoIndex"] = true
		case state != "" && asked.Get("page") == "":
			if twin := s.guideTwin(r.Context(), state, r.PathValue("city")); twin != "" {
				d["Canonical"] = s.cfg.PublicURL + twin
			} else if d["Total"] == 0 { // nothing to find here yet
				d["NoIndex"] = true
			}
		}
	}
	var parts []map[string]any
	if path == "/" {
		parts = s.whoWeAre()
	}
	if c, ok := d["Crumbs"].([]crumb); ok {
		parts = append(parts, s.trail(c...))
	}
	if len(links) > 0 {
		parts = append(parts, itemList(links))
	}
	d["SchemaParts"] = parts // landing adds the page's own (T107)
	if find && asked.Get("page") == "" && (asked.Get("q") != "" || asked.Get("state") != "" || asked.Get("city") != "") {
		shown, _ := d["GuideList"].([]guide.Card)
		shown = hits(d, shown)
		s.searched(r, asked.Get("q"), guide.State(asked.Get("state")), shown, d["Total"].(int)+len(shown))
	}
	return true
}
func (s *Server) hasTestBooking(ctx context.Context, id int64) bool {
	var hit bool
	s.control.db.QueryRowContext(ctx, `SELECT test_booking OR EXISTS(SELECT 1 FROM payments WHERE tenant_id=? AND status IN ('paid','confirmed')) FROM listings WHERE tenant_id=?`, id, id).Scan(&hit)
	return hit
}

func (s *Server) recordTestBooking(id int64) {
	s.control.db.Exec("UPDATE listings SET test_booking=1 WHERE tenant_id=? AND test_booking=0", id)
}
