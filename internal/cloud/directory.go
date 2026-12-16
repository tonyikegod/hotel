package cloud

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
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
	URL      string  `json:"url"`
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
 WHERE l.ready=1 AND l.hidden_reason='' AND t.suspended=0 AND t.billing_state!='suspended' ORDER BY t.name`)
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
func (s *Server) search(q url.Values) ([]listing, error) {
	a, b, e := parsePin(q.Get("lat"), q.Get("lng"), "")
	near := q.Has("lat") || q.Has("lng")
	if near && e != nil {
		return nil, e
	}
	km := 25.
	if q.Get("km") != "" {
		km, e = strconv.ParseFloat(q.Get("km"), 64)
		if e != nil || !(km > 0 && km <= 2000) {
			return nil, bad("Invalid radius")
		}
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit < 1 || limit > 100 {
		limit = 20
	}
	maxPrice, _ := strconv.ParseInt(q.Get("max"), 10, 48)
	term := strings.ToLower(strings.TrimSpace(q.Get("q")))
	s.directory.RLock()
	list := s.directory.list
	s.directory.RUnlock()
	now := stamp(s.now())
	out := make([]listing, 0, len(list))
	for _, h := range list {
		for _, w := range h.windows {
			if w.start <= now && now < w.end {
				h.Featured = true
				break
			}
		}
		h.Open = h.enabled && (!h.edge || s.hub.Online(h.ID))
		if q.Get("open") != "" && !h.Open || q.Get("verified") != "" && !h.Verified || maxPrice > 0 && h.Price > maxPrice*100 || q.Get("state") != "" && q.Get("state") != h.State || q.Get("city") != "" && !strings.EqualFold(q.Get("city"), h.City) || term != "" && !strings.Contains(strings.ToLower(h.Name+" "+h.Area+" "+h.City+" "+h.State), term) {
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
	promoted := []listing{}
	rest := out[:0]
	for _, h := range out {
		h.Distance = math.Round(h.Distance*10) / 10
		if h.Featured {
			h.Label = "Featured"
			if len(promoted) < 3 {
				promoted = append(promoted, h)
				continue
			}
		}
		rest = append(rest, h)
	}
	if len(promoted) > 0 {
		out = append(promoted, rest...)
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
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
	m.HandleFunc("GET /hotels/{state}/{city}", s.landing)
	m.HandleFunc("GET /hotels/{state}", s.landing)
	m.HandleFunc("GET /robots.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "User-agent: *\nAllow: /\nSitemap: "+s.cfg.PublicURL+"/sitemap.xml")
	})
	m.HandleFunc("GET /sitemap.xml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprint(w, `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`)
		seen := map[string]bool{}
		add := func(path string) {
			if !seen[path] {
				fmt.Fprintf(w, "<url><loc>%s</loc></url>", html.EscapeString(s.cfg.PublicURL+path))
				seen[path] = true
			}
		}
		add("/")
		add("/for-hotels")
		add("/contact")
		add("/privacy")
		add("/terms")
		for _, p := range cities {
			path := "/hotels/" + url.PathEscape(p.State)
			add(path)
			add(path + "/" + url.PathEscape(p.City))
		}
		s.directory.RLock()
		list := s.directory.list
		s.directory.RUnlock()
		for _, h := range list {
			add(h.URL)
			add("/hotels/" + url.PathEscape(h.State) + "/" + url.PathEscape(h.City))
		}
		fmt.Fprint(w, "</urlset>")
	})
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
func (s *Server) directoryPage(w http.ResponseWriter, r *http.Request, d map[string]any) bool {
	q := r.URL.Query()
	path := r.URL.Path
	d["Origin"] = s.cfg.PublicURL
	if state := r.PathValue("state"); state != "" {
		if !states[state] {
			http.NotFound(w, r)
			return false
		}
		city := r.PathValue("city")
		q.Set("state", state)
		q.Set("city", city)
		d["Title"] = "Hotels in " + strings.TrimSpace(city+" "+state)
		d["Place"] = d["Title"]
	}
	// When GPS is unavailable, a selected city still centres the map and orders the list.
	if !q.Has("lat") {
		for _, p := range cities {
			if (q.Get("state") == "" || q.Get("state") == p.State) && strings.EqualFold(p.City, q.Get("city")) {
				d["CenterLat"], d["CenterLng"] = p.Lat, p.Lng
				q.Set("lat", fmt.Sprintf("%.5f", p.Lat))
				q.Set("lng", fmt.Sprintf("%.5f", p.Lng))
				q.Set("km", "2000")
				break
			}
		}
	}
	if path == "/saved" || path == "/contact" || path == "/privacy" || path == "/terms" {
		return true
	}
	if path == "/" || path == "/for-hotels" {
		q.Set("limit", "6")
	}
	list, e := s.search(q)
	if e != nil {
		http.Error(w, "Check search location and radius", 400)
		return false
	}
	if path == "/for-hotels" {
		featured := []listing{}
		for _, h := range list {
			if h.Featured {
				featured = append(featured, h)
			}
		}
		list = featured
	}
	dates := url.Values{}
	for _, k := range []string{"check_in", "check_out"} {
		if q.Get(k) != "" {
			dates.Set(k, q.Get(k))
		}
	}
	items := []any{}
	for i, h := range list {
		s.countTap(h.ID, "view")
		items = append(items, map[string]any{"@type": "ListItem", "position": i + 1, "url": s.cfg.PublicURL + h.URL})
	}
	schema, _ := json.Marshal(map[string]any{"@context": "https://schema.org", "@type": "ItemList", "itemListElement": items})
	d["Schema"] = template.JS(schema)
	d["Image"] = s.cfg.PublicURL + "/platform_web/512.png"
	if len(list) > 0 {
		d["Image"] = s.cfg.PublicURL + list[0].Cover
	}
	d["Results"], d["States"], d["Cities"], d["Q"], d["Dates"], d["Near"] = list, states, cities, q, dates.Encode(), q.Has("lat")
	if path == "/" { // T66: rooms with a photo, featured hotels first
		var rooms []listing
		for _, h := range list {
			if h.RoomPhoto != "" {
				rooms = append(rooms, h)
			}
		}
		sort.SliceStable(rooms, func(i, j int) bool { return rooms[i].Featured && !rooms[j].Featured })
		d["Rooms"] = mainGallery(rooms, dates.Encode()) // T67: sliding; nil with no rooms
	}
	if d["CenterLat"] != nil {
		d["CityCenter"] = true
	}
	d["Find"] = path != "/" && path != "/for-hotels"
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
