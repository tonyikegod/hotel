package cloud

import (
	"context"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"hms/internal/guide"
	"hms/internal/hotel"
)

type listing struct {
	Reviews  int     `json:"reviews,omitempty"`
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
	// Fit is what it has for the dates searched for (T162).
	Fit hotel.StayFit `json:"fit,omitzero"`
	// Until is when free cancellation ends for those dates, if still to come.
	Until         string `json:"free_until,omitempty"`
	has           int    // guide.Facilities the hotel says it has, as bits
	recoveryFacts uint64 // affirmative detailed answers, for stay recovery
	payOnline     bool   // guests can pay it on Paystack
	named         int    // how many of the words searched for are in its name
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
	last, swept := time.Time{}, time.Time{}
	for {
		if time.Since(swept) > time.Hour { // T137: old job posts, applications and codes
			s.sweepJobs(ctx)
			swept = time.Now()
		}
		if time.Since(last) > time.Minute {
			s.flushMetrics(ctx)
			s.saveVisits(ctx)
			go s.tellSearch(ctx)
			go s.tellJobs(ctx) // T154: each job to Google and IndexNow at once
			last = time.Now()
		}
		if e := s.refreshDirectory(ctx, first); e != nil {
			if ctx.Err() == nil {
				s.log.Error("directory", "err", e)
			}
			first = true
		} else {
			first = false
			s.refreshFreeRooms(ctx) // T162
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
 (SELECT count(rating) FROM stay_reviews WHERE tenant_id=t.id AND removed=0),l.room_name,l.room_rate_kobo,l.room_photo,coalesce((SELECT width FROM photos WHERE file=l.room_photo),0),coalesce((SELECT height FROM photos WHERE file=l.room_photo),0),coalesce(p.amenities,''),t.pay_online AND t.paystack_subaccount!='',coalesce((SELECT group_concat(code||' '||answer) FROM hotel_facts WHERE tenant_id=t.id),'')
 FROM tenants t JOIN listings l ON l.tenant_id=t.id LEFT JOIN public_pages p ON p.tenant_id=t.id
 WHERE l.ready=1 AND l.hidden_reason='' AND t.suspended=0 AND t.ownership_hold='' AND t.billing_state!='suspended' ORDER BY t.name`)
	if e != nil {
		return e
	}
	defer rows.Close()
	var list []listing
	for rows.Next() {
		var h listing
		var amenities, facts string
		if e = rows.Scan(&h.ID, &h.Name, &h.Slug, &h.Area, &h.City, &h.State, &h.Phone, &h.WhatsApp, &h.Cover, &h.Lat, &h.Lng, &h.Price, &h.enabled, &h.edge, &h.Verified, &h.Rating, &h.Reviews, &h.RoomName, &h.RoomRate, &h.RoomPhoto, &h.roomPic.Width, &h.roomPic.Height, &amenities, &h.payOnline, &facts); e != nil {
			return e
		}
		h.has = factBits(guide.Bits(strings.Split(amenities, "\n")), facts)
		h.recoveryFacts = recoveryFactBits(facts)
		h.payOnline = h.payOnline && s.cfg.Paystack.enabled()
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

// Use the same place abbreviations as autocomplete and the directory.
// Preserve every significant word, even on queries longer than six words.
func searchWords(q string) []string {
	if q == "" {
		return nil
	}
	words := strings.Fields(guide.ExpandPlaces(q))
	out := words[:0]
	for _, word := range words {
		switch word {
		case "hotel", "hotels", "in", "at", "near", "around", "me", "the":
		default:
			out = append(out, word)
		}
	}
	return out
}

func hasWords(h listing, words []string) bool {
	if len(words) == 0 {
		return true
	}
	text := guide.ExpandPlaces(joinedText(h))
	for _, w := range words {
		if !strings.Contains(text, " "+w) { // "aba" is not in the middle of a word
			return false
		}
	}
	return true
}

// Rates are whole naira in a search URL and kobo in the catalogue.
func priceBound(value string) (int64, error) {
	if value == "" {
		return 0, nil
	}
	v, e := strconv.ParseUint(value, 10, 48)
	if e != nil {
		return 0, bad("Enter a whole naira amount")
	}
	return int64(v) * 100, nil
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

// joinedFacts is what a search needs to know about all hotels that take
// bookings, worked out once for each list.
type joinedFacts struct {
	first           *listing
	n               int
	names           map[string]bool
	prices, ratings bool
}

func (s *Server) joinedNow() *joinedFacts {
	s.directory.RLock()
	list := s.directory.list
	s.directory.RUnlock()
	var first *listing
	if len(list) > 0 {
		first = &list[0]
	}
	if f := s.joined.Load(); f != nil && f.first == first && f.n == len(list) { // a new list is always a new slice
		return f
	}
	f := &joinedFacts{first: first, n: len(list), names: make(map[string]bool, len(list))}
	for i := range list {
		f.names[strings.TrimSpace(guide.ExpandPlaces(list[i].Name))] = true
		f.prices, f.ratings = f.prices || list[i].Price > 0, f.ratings || list[i].Rating > 0
	}
	s.joined.Store(f)
	return f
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
	plan, read := s.reading(q.Get("q"))
	km := nearKm
	if len(words) > 0 || q.Get("state") != "" || q.Get("city") != "" {
		km = 2000 // a named place or hotel can be far from here
	}
	if q.Get("km") != "" {
		if !near {
			return nil, bad("Choose a location to use a distance filter")
		}
		km, e = strconv.ParseFloat(q.Get("km"), 64)
		if e != nil || !(km > 0 && km <= 2000) {
			return nil, bad("Invalid radius")
		}
	}
	minPrice, e := priceBound(q.Get("min"))
	if e != nil {
		return nil, e
	}
	maxPrice, e := priceBound(q.Get("max"))
	if e != nil {
		return nil, e
	}
	if q.Get("max") != "" && maxPrice == 0 {
		return nil, bad("Maximum price must be positive")
	}
	if maxPrice > 0 && minPrice > maxPrice {
		return nil, bad("Minimum price exceeds maximum")
	}
	var rating float64
	if v := q.Get("rating"); v != "" {
		rating, e = strconv.ParseFloat(v, 64)
		if e != nil || (v != "3" && v != "4" && v != "4.5") {
			return nil, bad("Invalid guest rating")
		}
	}
	state, city := q.Get("state"), q.Get("city")
	open, verified := q.Get("open") != "", q.Get("verified") != ""
	stay, dated := s.stayWanted(q)
	free := dated && q.Get("free") != ""     // only hotels with a room
	cancel := dated && q.Get("cancel") != "" // that can still be cancelled for nothing
	has, _ := guide.Wanted(q["has"])
	has |= plan.Has // "with a pool"
	online := q.Get("pay") == "online"
	// current returns a private snapshot. Compact it in place instead of
	// copying each listing into several growing slices on every search.
	list := s.current()
	out := list[:0]
	for _, h := range list {
		if h.has&has != has || online && !h.payOnline {
			continue
		}
		if open && !h.Open || verified && !h.Verified || state != "" && state != h.State || city != "" && !strings.EqualFold(city, h.City) {
			continue
		}
		if dated { // T162
			h.Fit = s.fitOf(h, stay)
			if cancel {
				if _, ok := s.freeUntil(h.ID, stay.CheckIn); !ok || h.Fit.State != hotel.StayFree {
					continue
				}
			}
			if h.Fit.State == hotel.StaySmall || free && h.Fit.State != hotel.StayFree {
				continue
			}
			if h.Fit.State == hotel.StayFree { // the price of a room they can have
				h.Price = h.Fit.RateKobo
			}
		}
		if (maxPrice > 0 && (h.Price <= 0 || h.Price > maxPrice)) || h.Price < minPrice || h.Rating < rating || !read && !hasWords(h, words) {
			continue
		}
		if read {
			var ok bool
			if h.named, ok = joinedFits(h, plan); !ok {
				continue
			}
		}
		if near {
			h.Distance = haversine(float64(a)/1e6, float64(b)/1e6, h.Lat, h.Lng)
			if h.Distance > km {
				continue
			}
		}
		out = append(out, h)
	}
	order := q.Get("sort")
	explicit := order == "price" || order == "price_desc" || order == "rating" || order == "reviews" || order == "name" || (order == "distance" && near)
	sort.SliceStable(out, func(i, j int) bool {
		x, y := &out[i], &out[j]
		switch order {
		case "price", "price_desc":
			if (x.Price > 0) != (y.Price > 0) {
				return x.Price > 0
			}
			if x.Price != y.Price {
				if order == "price" {
					return x.Price < y.Price
				}
				return x.Price > y.Price
			}
		case "rating":
			if x.Rating != y.Rating {
				return x.Rating > y.Rating
			}
			if x.Rating > 0 && x.Reviews != y.Reviews {
				return x.Reviews > y.Reviews
			}
		case "reviews":
			if x.Reviews != y.Reviews {
				return x.Reviews > y.Reviews
			}
		case "name":
			return strings.ToLower(x.Name) < strings.ToLower(y.Name)
		}
		return x.Distance < y.Distance
	})
	for i := range out {
		out[i].Distance = math.Round(out[i].Distance*10) / 10
	}
	// Featured placement only affects the default order. A guest choice wins.
	// Featured hotels keep their label whichever order the guest selects.
	if explicit || near && !q.Has("centre") {
		if dated {
			out = freeFirst(out)
		}
		return out, nil
	}
	// Someone who typed a hotel's name wants that hotel, whoever is featured.
	first := byName(out)
	promoted, rest := []listing{}, make([]listing, 0, len(out))
	for i, h := range out {
		if h.Featured && len(promoted) < 3 && i < first {
			promoted = append(promoted, h)
		} else {
			rest = append(rest, h)
		}
	}
	out = append(promoted, rest...)
	if dated {
		out = freeFirst(out)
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
	m.HandleFunc("POST /api/nearest", s.nearestHotel)
	m.HandleFunc("POST /api/route", s.drivingRoute)
	m.HandleFunc("GET /hotels/{state}/{city}", s.landing)
	m.HandleFunc("GET /hotels/{state}", s.landing)
	m.HandleFunc("GET /hotels", func(w http.ResponseWriter, r *http.Request) { // T238
		to := "/find"
		if guideOn() {
			to = "/directory"
		}
		http.Redirect(w, r, to, http.StatusFound)
	})
	m.HandleFunc("GET /robots.txt", func(w http.ResponseWriter, r *http.Request) {
		// Claim and stop pages carry noindex, so search engines may read them
		// and see it; blocking them here would hide the noindex and leave them
		// listed as "Blocked by robots.txt" (T136).
		fmt.Fprintln(w, "User-agent: *\nAllow: /\nDisallow: /owner/\nDisallow: /admin/\nSitemap: "+s.cfg.PublicURL+"/sitemap.xml")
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
var listKeys = []string{"q", "has", "state", "city", "town", "role", "min", "rating", "max", "adults", "children", "rooms", "free", "cancel", "pay", "check_in", "check_out", "sort", "open", "verified", "lat", "lng", "km"}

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
	var trip guide.Trip
	if words := r.URL.Query().Get("q"); r.URL.Path == "/find" && words != "" {
		trip = s.readTrip(words)
		if dest := tripLink(r.URL.Query(), trip); dest != "" && dest != r.URL.RequestURI() {
			http.Redirect(w, r, dest, http.StatusFound)
			return false
		}
		sayTrip(d, r.URL.Query(), trip)
	}
	asked := r.URL.Query()
	q := r.URL.Query()
	q.Del("centre")   // ours alone
	if trip.Changed { // "3 nights" isn't part of a hotel's name
		q.Set("q", trip.Rest)
	}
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
		if s.placeAddress(w, r) {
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
				if q.Get("km") == "" {
					q.Set("km", "2000")
				}
				q.Set("centre", "city")
				break
			}
		}
	}
	if path == "/demo" || path == "/questions" || path == "/saved" || path == "/contact" || path == "/privacy" || path == "/terms" {
		return true
	}
	if find := path != "/" && path != "/for-hotels"; find && len(q["has"]) > 0 { // several ticks, one address
		_, keys := guide.Wanted(q["has"])
		q.Set("has", keys)
		asked.Set("has", keys)
	}
	var list []listing
	var e error
	adults, _ := strconv.Atoi(q.Get("adults"))
	rooms, _ := strconv.Atoi(q.Get("rooms"))
	if path == "/find" && rooms > max(1, adults) {
		d["GuestError"] = true
		e = fmt.Errorf("Each room needs at least one adult. Add an adult or choose fewer rooms.")
	} else {
		list, e = s.matches(q)
	}
	if e != nil {
		// Keep the original search visible instead of silently dropping bad bounds.
		d["SearchError"] = e.Error()
		list = nil
	}
	if e == nil && q.Has("lat") && q.Get("centre") == "" && q.Get("km") == "" && len(list) == 0 {
		// Nothing close by: show the closest there are, and say so.
		q.Set("km", "2000")
		if list, e = s.matches(q); e != nil {
			return false
		}
		d["Widened"] = len(list) > 0
	}
	if e == nil && len(list) == 0 && path != "/" && strings.TrimSpace(q.Get("q")) != "" { // a slip of the finger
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
	every := list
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
	if stay, dated := s.stayWanted(q); find && dated && len(list) > 0 {
		s.staySays(d, stay, every, list)
		d["Days"] = s.nearbyDays(r.URL.EscapedPath(), asked, stay, every)
	}
	dates := url.Values{}
	for _, k := range []string{"check_in", "check_out", "adults", "children", "rooms"} {
		if q.Get(k) != "" {
			dates.Set(k, q.Get(k))
		}
	}
	_, facilityKeys := guide.Wanted(q["has"])
	if facilityKeys != "" {
		dates.Set("has", facilityKeys)
	}
	d["StayFacilities"] = facilityKeys
	var links []string
	for _, h := range list {
		s.countTap(h.ID, "view")
		links = append(links, h.Link)
	}
	if find && len(list) > 0 { // a place's own hotel; every other page has our picture
		d["Image"] = s.cfg.PublicURL + list[0].CoverBig
	}
	filters := 0
	for _, k := range []string{"state", "city", "min", "max", "rating", "open", "verified", "free", "cancel", "pay", "has"} {
		if asked.Get(k) != "" {
			filters++
		}
	}
	d["Filters"] = filters
	d["Radius"] = asked.Get("km")
	if asked.Get("km") != "" {
		d["Filters"] = filters + 1
	}
	// Already encoded, so template.URL: as plain text its "=" and "&" would be
	// encoded again and the hotel page would not see the dates.
	d["CompareKeys"] = []string{"check_in", "check_out", "adults", "children", "rooms"} // T191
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
		// The big picture is a drawing until near.js knows where the visitor
		// is: a hotel in another state is no help to them (T112).
	}
	if d["CenterLat"] != nil {
		d["CityCenter"] = true
	}
	d["Find"], d["Typed"] = find, asked.Get("q")
	known := s.joinedNow() // a filter nobody can meet is no help
	d["HasPrices"], d["HasRatings"] = known.prices, known.ratings
	if find && e == nil && len(every) == 0 {
		s.noBookingsHere(d, path, asked)
	}
	if find {
		d["On"] = filtersOn(r.URL.EscapedPath(), asked)
		d["Facilities"], d["Has"] = guide.Facilities, ","+q.Get("has")+","
		_, dated := s.stayWanted(q)
		d["Dated"] = dated
		d["StayLine"], d["Quick"] = stayLine(q, s.now()), quickFacilities
	}
	if guideOn() && e == nil {
		s.addGuide(r, asked, q, find, d)
		if stay, dated := s.stayWanted(q); dated { // the dates go along to a listed hotel too (T244)
			for _, k := range []string{"GuideList", "SpotNear"} {
				cards, _ := d[k].([]guide.Card)
				cards = slices.Clone(cards) // the guide may keep its own
				for i := range cards {
					cards[i].Go = stayQuery(stay, true)
				}
				if len(cards) > 0 {
					d[k] = cards
				}
			}
		}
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

// bookingKeys are the filters only a hotel that takes bookings here can meet.
var bookingKeys = []string{"open", "free", "cancel", "pay"}

// noBookingsHere says so plainly when nothing was found only because no
// hotel here takes bookings, or has a room on the dates, right now: the
// guest's spelling was fine, and hotels they can call may still be listed
// (T166). It offers the same search without those filters.
func (s *Server) noBookingsHere(d map[string]any, path string, asked url.Values) {
	used, dates := false, false
	for _, k := range bookingKeys {
		if asked.Get(k) != "" {
			used = true
			dates = dates || k == "free" || k == "cancel"
		}
	}
	if !used {
		return
	}
	plain := url.Values{}
	for k, v := range asked {
		plain[k] = v
	}
	for _, k := range bookingKeys {
		plain.Del(k)
	}
	plain.Del("page")
	d["NoBooking"], d["NoBookingDates"], d["Instead"] = true, dates, pageURL(path, plain, 1)
}
