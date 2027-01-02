package cloud

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"hms/internal/guide"
)

// "Use my location" (T109): every hotel we list, whether or not it takes
// bookings, in one list in true order of distance. The position comes in the
// body of a POST, so it never appears in an address, a log or the browser's
// history; nothing here stores it, and no answer may be kept by a cache.

const (
	nearPage  = 10
	roughest  = 5000 // metres: a rougher reading measures no hotel
	nearPages = 30   // past 300 hotels, a search helps more than a longer list
	nearMost  = 50   // km: nobody calls a hotel further than this near
)

// nearHotel is one hotel near a guest. Metres are in a straight line.
type nearHotel struct {
	ID       int64    `json:"id,omitempty"`   // the directory record, when it only has a listing
	Slug     string   `json:"slug,omitempty"` // the hotel's address, when it has joined
	Name     string   `json:"name"`
	Where    string   `json:"where"`
	Phone    string   `json:"phone,omitempty"`
	URL      string   `json:"url"`
	Photo    string   `json:"photo,omitempty"`
	PhotoBig string   `json:"photo_big,omitempty"`
	Rooms    string   `json:"rooms,omitempty"`
	Has      []string `json:"has,omitempty"`
	Book     bool     `json:"book,omitempty"` // registered and approved: the only kind with a booking button
	Open     bool     `json:"open,omitempty"` // takes bookings right now
	Featured bool     `json:"featured,omitempty"`
	Price    int64    `json:"from_price_kobo,omitempty"`
	Lat      float64  `json:"lat,omitempty"`
	Lng      float64  `json:"lng,omitempty"`
	Metres   int      `json:"m,omitempty"`
	Roughly  bool     `json:"roughly,omitempty"` // the position is right to the street, not the building
	km       float64
	tenant   int64
}

type nearReply struct {
	Hotels []nearHotel `json:"hotels"`
	Within float64     `json:"within"` // km: every hotel on this page and before it is inside
	Total  int         `json:"total"`  // hotels within that distance
	Page   int         `json:"page"`
	More   bool        `json:"more"`
	Around *nearAround `json:"around,omitempty"`
	Area   *area       `json:"in,omitempty"` // the state they are in, for its whole list
	Abroad bool        `json:"abroad,omitempty"`
	// True for clients that supplied a measured accuracy, even if unknown.
	AreaAware         bool `json:"area_aware,omitempty"`
	LocationUncertain bool `json:"location_uncertain,omitempty"`
	// What was asked for besides being near, kept exactly (#278).
	want     nearWant
	Location *mappedLocation `json:"location,omitempty"`
}

// nearWant is what a hotel near somebody must have. A hotel that never said
// whether it has a pool is left out; one that never gave a price isn't, and the
// page says that it doesn't know.
type nearWant struct {
	has int
	max int64 // kobo a night
}

func (n nearWant) fits(h listing) bool {
	return h.has&n.has == n.has && (n.max == 0 || h.Price > 0 && h.Price <= n.max)
}

// nearAround is hotels found by their address, because nobody has checked
// where they are on the map. They carry no distance.
type nearAround struct {
	Name        string      `json:"name"`
	Total       int         `json:"total"`
	URL         string      `json:"url"`
	Hotels      []nearHotel `json:"hotels"`
	BrowseLabel string      `json:"browse_label,omitempty"`
	Evidence    bool        `json:"evidence,omitempty"`
}

func listedNear(c guide.Card) nearHotel {
	return nearHotel{ID: c.ID, Name: c.Name, Where: c.Where(), Phone: c.Phone, URL: c.URL, Photo: c.Photo, Rooms: c.Rooms, Has: c.Has, Lat: c.Lat, Lng: c.Lng, Roughly: c.Roughly, km: c.Km}
}

// nearestHotel answers "Use my location", a page at a time.
func (s *Server) nearestHotel(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	a, b, e := parsePin(r.PostFormValue("lat"), r.PostFormValue("lng"), "")
	if e != nil {
		s.writeErr(w, e)
		return
	}
	if !s.guideLimit.allow(s.network(r)) {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "Too many requests. Please wait a minute.", http.StatusTooManyRequests)
		return
	}
	page, _ := strconv.Atoi(r.PostFormValue("page"))
	page = min(max(page, 1), nearPages)
	if page == 1 {
		s.did(r, "Used my location", "", 0)
	}
	lat, lng := float64(a)/1e6, float64(b)/1e6
	accuracyText := r.PostFormValue("accuracy")
	accuracy, accuracyErr := strconv.ParseFloat(accuracyText, 64)
	age, ageErr := strconv.ParseInt(r.PostFormValue("age_ms"), 10, 64)
	known := accuracyErr == nil && !math.IsNaN(accuracy) && !math.IsInf(accuracy, 0) && accuracy > 0 && ageErr == nil && age >= 0 && age <= 120000
	out := nearReply{Hotels: []nearHotel{}, Page: page, Abroad: !guide.InNigeria(lat, lng), AreaAware: accuracyText != ""}
	out.want.has, _ = guide.Wanted(r.PostForm["has"])
	if v := r.PostFormValue("max"); v != "" {
		n, e := priceBound(v)
		if e != nil {
			s.writeErr(w, e)
			return
		}
		out.want.max = n
	}
	// A measured reading that is too old or too imprecise must not rank hotels
	// or expose distances as though the visitor were at this point. Phones
	// indoors and most computers are right only to a kilometre or two: they get
	// the hotels, and the page says how rough it is. Preserve
	// old clients that do not send accuracy for API compatibility.
	if out.AreaAware && (!known || accuracy > roughest) {
		out.LocationUncertain = true
		out.Abroad = false
		if known && accuracy <= 50_000 && guideOn() { // too rough for a street, not always for a state
			if x := indexedGeographyAt(); x != nil {
				out.Area = s.areaForState(r.Context(), x.stateAround(r.Context(), lat, lng, accuracy))
			}
		}
		if known && guideOn() && page == 1 { // only when one town is the closest wherever they are in the circle
			out.Around = s.hotelsAroundTown(r.Context(), lat, lng, accuracy, out.want.has)
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	if out.Abroad {
		writeJSON(w, http.StatusOK, out)
		return
	}
	if e := s.hotelsNear(r.Context(), lat, lng, &out); e != nil {
		s.log.Error("hotels near", "err", e) // never the position
		http.Error(w, "The hotels can't be read right now. Please try again.", http.StatusInternalServerError)
		return
	}
	if guideOn() && page == 1 {
		if !out.AreaAware { // older clients: preserve the existing API contract
			out.Area = s.areaOf(r.Context(), lat, lng)
			out.Around = s.hotelsAround(r.Context(), lat, lng)
		} else if known && accuracy <= 500 {
			// Never infer a neighbourhood from hotel stock. Use named polygons
			// when available, or a clearly approximate town suggestion.
			if indexed := indexedGeographyAt(); indexed != nil {
				var err error
				out.Location, err = indexed.locate(r.Context(), lat, lng, accuracy)
				if err != nil {
					// A temporary index read failure must not discard the
					// independent, smaller OSM boundary file.
					out.Location = offlineBoundaries().locate(lat, lng, accuracy)
				}
			} else {
				ix := offlineBoundaries()
				out.Location = ix.locate(lat, lng, accuracy)
			}
			if out.Location != nil {
				out.Around = s.hotelsAroundMapped(r.Context(), out.Location, out.want.has)
				out.Area = s.areaForState(r.Context(), mappedState(out.Location.State))
			}
			if out.Around == nil { // the map knows the area and no address names it: the closest town, under its own name
				out.Around = s.hotelsAroundTown(r.Context(), lat, lng, accuracy, out.want.has)
			}
		} else if known {
			if x := indexedGeographyAt(); x != nil {
				out.Area = s.areaForState(r.Context(), x.stateAround(r.Context(), lat, lng, accuracy))
			}
			out.Around = s.hotelsAroundTown(r.Context(), lat, lng, accuracy, out.want.has)
		}
	}
	for _, h := range out.Hotels {
		if h.Book {
			s.countTap(h.tenant, "view")
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// hotelsAround is the hotels whose address names the place around a point,
// or nil. Nobody has checked where they are, so they have no distance.
func (s *Server) hotelsAround(ctx context.Context, lat, lng float64) *nearAround {
	x, err := s.guide.Around(ctx, lat, lng, s.stateAt(lat, lng), 6)
	if err != nil {
		s.log.Error("hotels around", "err", err) // never the position
	}
	if err != nil || x == nil {
		return nil
	}
	out := &nearAround{Name: x.Name, Total: x.Total, URL: stateURL(x.State) + "?" + url.Values{"q": {x.Words}}.Encode()}
	for _, c := range x.Hotels {
		out.Hotels = append(out.Hotels, listedNear(c))
	}
	return out
}

// wordsWith is a search with the facilities asked for.
func wordsWith(words string, has int) string {
	v := url.Values{"q": {words}}
	var keys []string
	for i, f := range guide.Facilities {
		if has&(1<<i) != 0 {
			keys = append(keys, f.Key)
		}
	}
	if len(keys) > 0 {
		v.Set("has", strings.Join(keys, ","))
	}
	return v.Encode()
}

// hotelsAroundTown never tries a different neighbourhood just because it has
// more hotels. The town is an estimate until verified polygons are installed.
func (s *Server) hotelsAroundTown(ctx context.Context, lat, lng, accuracy float64, has int) *nearAround {
	x, err := s.guide.AroundTown(ctx, lat, lng, s.stateAt(lat, lng), accuracy, has, 6)
	if err != nil {
		s.log.Error("hotels around town", "err", err)
	}
	if err != nil || x == nil {
		return nil
	}
	out := &nearAround{Name: x.Name, Total: x.Total, URL: stateURL(x.State) + "?" + wordsWith(x.Words, has)}
	for _, c := range x.Hotels {
		out.Hotels = append(out.Hotels, listedNear(c))
	}
	return out
}

// Match the source's state name against the directory's canonical state names.
func mappedState(name string) string {
	name = strings.TrimSpace(name)
	switch guide.Key(name) {
	case "fct", "abuja", "fct abuja", "abuja fct", "federal capital territory", "abuja federal capital territory", "federal capital territory abuja":
		return "FCT"
	case "nassarawa", "nassarawa state": // as several maps still write it
		return "Nasarawa"
	}
	if strings.HasSuffix(strings.ToLower(name), " state") {
		name = strings.TrimSpace(name[:len(name)-6])
	}
	for _, p := range guide.Places {
		if strings.EqualFold(p.State, name) {
			return p.State
		}
	}
	return ""
}

func (s *Server) hotelsAroundMapped(ctx context.Context, loc *mappedLocation, has int) *nearAround {
	state := mappedState(loc.State)
	if state == "" {
		return nil
	}
	// Every fallback name is independently resolved by geography. Hotel stock
	// never determines a visitor's neighbourhood. A wider region is labelled
	// with its own name, not the visitor's more specific locality.
	seen := map[string]bool{}
	for _, name := range []string{loc.Neighbourhood, loc.LocalAdmin, loc.Town} {
		key := guide.Key(name)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		x, err := s.guide.AroundMapped(ctx, name, loc.Town, state, has, 6)
		if err != nil {
			s.log.Error("hotels around mapped area", "err", err)
		}
		if err == nil && x != nil {
			out := &nearAround{Name: x.Name, Total: x.Total, URL: stateURL(x.State) + "?" + wordsWith(x.Words, has)}
			for _, c := range x.Hotels {
				out.Hotels = append(out.Hotels, listedNear(c))
			}
			return out
		}
		if loc.LGA != "" {
			if out := s.hotelsAroundEvidence(ctx, state, loc.LGA, name, has); out != nil {
				return out
			}
		}
	}
	if loc.LGA != "" {
		return s.hotelsAroundEvidence(ctx, state, loc.LGA, "", has)
	}
	return nil
}

func (s *Server) hotelsAroundEvidence(ctx context.Context, state, lga, name string, has int) *nearAround {
	x, err := s.guide.AroundEvidence(ctx, state, lga, name, has, 6)
	if err != nil {
		s.log.Error("hotel discovery evidence", "err", err)
	}
	if err != nil || x == nil {
		return nil
	}
	if name == "" {
		name = lga
	}
	out := &nearAround{Name: name, Total: x.Total, URL: stateURL(state), BrowseLabel: "Browse all hotels in " + place(state), Evidence: true}
	for _, c := range x.Hotels {
		out.Hotels = append(out.Hotels, listedNear(c))
	}
	return out
}

// hotelsNear fills one page with the closest hotels of both kinds, in order.
// It looks within 1 km, then 3, 5, 10, 25 and 50, until the page is full. With
// none so close it gives only the closest there is, so the page can say so.
func (s *Server) hotelsNear(ctx context.Context, lat, lng float64, out *nearReply) error {
	var joined []nearHotel
	for _, h := range s.current() {
		if !out.want.fits(h) {
			continue
		}
		joined = append(joined, nearHotel{Slug: h.Slug, Name: h.Name, Where: h.Area + ", " + h.City, Phone: h.Phone, URL: h.Link + "?from=directory", Photo: h.Cover, PhotoBig: h.CoverBig,
			Book: true, Open: h.Open, Featured: h.Featured, Price: h.Price, Lat: h.Lat, Lng: h.Lng, km: guide.Km(lat, lng, h.Lat, h.Lng), tenant: h.ID})
	}
	sort.SliceStable(joined, func(i, j int) bool { return joined[i].km < joined[j].km })
	first, last := (out.Page-1)*nearPage, out.Page*nearPage
	for _, km := range guide.Rings {
		inside := 0
		for inside < len(joined) && joined[inside].km <= km {
			inside++
		}
		var spots []guide.Measured
		if guideOn() {
			var e error
			if spots, e = s.guide.SpotsWith(ctx, lat, lng, km, out.want.has); e != nil {
				return e
			}
		}
		out.Within, out.Total = km, inside+len(spots)
		if out.Total < last && km < nearMost || out.Total == 0 && km < guide.Rings[len(guide.Rings)-1] {
			continue
		}
		if km > nearMost {
			if out.Page > 1 {
				break
			}
			last = 1
		}
		// Both lists are in order: take the closer of the two each time.
		var listed []guide.Measured
		place := map[int64]int{}
		for j, g, n := 0, 0, 0; n < last && n < out.Total; n++ {
			own := g == len(spots) || j < inside && joined[j].km <= spots[g].Km
			if n >= first {
				if own {
					out.Hotels = append(out.Hotels, joined[j])
				} else {
					place[spots[g].ID] = len(out.Hotels)
					out.Hotels = append(out.Hotels, nearHotel{})
					listed = append(listed, spots[g])
				}
			}
			if own {
				j++
			} else {
				g++
			}
		}
		cards, e := s.guide.CardsAt(ctx, listed)
		if e != nil {
			return e
		}
		for _, c := range cards {
			out.Hotels[place[c.ID]] = listedNear(c)
		}
		break
	}
	some := out.Hotels[:0]
	for _, h := range out.Hotels {
		if h.Name != "" { // taken off the list while we looked
			h.Metres = max(1, int(math.Round(h.km*1000)))
			some = append(some, h)
		}
	}
	out.Hotels = some
	// A wider ring may hold more than this one does.
	out.More = out.Page < nearPages && out.Within <= nearMost && (out.Total > last || out.Total == last && out.Within < nearMost)
	if n := len(some); n > 0 && !out.More { // all of them are closer than we looked
		for _, km := range guide.Rings {
			if some[n-1].km <= km {
				out.Within = km
				break
			}
		}
	}
	return nil
}

// area is the state around a point, judged by the closest big town.
type area struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	N    int    `json:"n"`
}

func (s *Server) stateAt(lat, lng float64) string {
	best, state := 150.0, ""
	for _, c := range cities {
		if km := guide.Km(lat, lng, c.Lat, c.Lng); km < best {
			best, state = km, c.State
		}
	}
	return state
}

func (s *Server) areaOf(ctx context.Context, lat, lng float64) *area {
	return s.areaForState(ctx, s.stateAt(lat, lng))
}

func (s *Server) areaForState(ctx context.Context, state string) *area {
	if state == "" {
		return nil
	}
	count, err := s.guide.Count(ctx)
	if err != nil || count[state] == 0 {
		return nil
	}
	return &area{place(state), stateURL(state), count[state]}
}
