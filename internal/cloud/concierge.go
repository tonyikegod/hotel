package cloud

import (
	"bytes"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"hms/internal/guide"
	"hms/internal/hotel"
)

// The concierge uses bounded, deterministic language matching. No private
// message is sent to an external AI or stored as a lead by this search.
type conciergeIntent struct {
	Role, Facility    string
	NeedsConfirmation bool
}

type conciergePhrase struct {
	facility string
	words    string // pipe-separated whole words or phrases
}

// Local hotel vocabulary, including Nigerian usage and common misspellings.
// Only the nine existing, evidence-backed facility filters are applied.
var conciergePhrases = []conciergePhrase{
	{"pool", "pool|swimming pool|swiming pool|swimming|swim|poolside|pool party|swimming lessons|swimming fee|swimming ticket|swimming access|swim pool"},
	{"events", "hall|hal|event hall|event centre|event center|banquet|conference|meeting room|function room|wedding|reception|seminar|birthday party|birthday celebration|bridal shower|baby shower|party venue|event space|training venue|conference hall|ceremony|venue|hall rental|hall hire"},
	{"restaurant", "restaurant|resturant|eatery|dining|food|meals|lunch|dinner|breakfast|buffet|catering|chop|room service|food delivery|menu|brunch|suya"},
	{"bar", "bar|lounge|pub|cocktails|cocktail|drinks|nightclub|night club|sports bar|beer|wine|club house"},
	{"gym", "gym|fitness|fitness centre|fitness center|workout|exercise|gym membership|gym access"},
	{"wifi", "wifi|wi fi|wi-fi|wifii|internet|wireless internet|free wifi|work remotely|remote work"},
	{"parking", "parking|car park|carpark|park my car|parking space|secure parking|parking lot"},
	{"ac", "ac|a c|air conditioning|air conditioner|air condition|aircon|air conditioned|cool room"},
	{"power", "generator|gen set|power backup|constant light|steady electricity|light no dey go|light dey|24 hours light|24hrs light|electricity|inverter|steady light|24 hour power|solar power"},
	{"", "room|rooms|hotel|hotels|accommodation|accomodation|accommodations|lodging|lodge|inn|guest house|guesthouse|resort|apartment|suite|suites|standard room|deluxe room|executive room|single room|double room|twin room|family room|presidential suite|book a room|booking|book hotel|reservation|reserve|vacancy|vacant room|available room|availability|nightly rate|room rate|room price|room cost|price per night|per night|night stay|overnight|sleep|sleepover|stay|short stay|day use|weekend getaway|holiday|honeymoon|check in|check out|checkin|checkout|early check in|late checkout|cheapest hotel|cheap hotel|affordable hotel|hotel wey|where i fit sleep|where person fit sleep|place to sleep|budget hotel|luxury hotel|hotel near me|nearby hotel|motel|mottel|guest room|beds|bedroom|shortlet|short let|spa|massage|sauna|laundry|dry cleaning|airport shuttle|airport pickup|security|security guard|hot water|jacuzzi|bathtub|balcony|pet friendly|wheelchair accessible|accessibility|family hotel|pool table|snooker|tennis|garden|terrace|live music|karaoke|beach|gymnasium|recreation|resort day pass|day pass|photo shoot|photoshoot|business centre|business center|printing|sightseeing|transport|airport transfer"},
}

func conciergeWords(s string) string {
	return " " + strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return ' '
	}, s)), " ") + " "
}

func conciergeHas(text, phrases string) bool {
	for _, p := range strings.Split(phrases, "|") {
		if strings.Contains(text, conciergeWords(p)) {
			return true
		}
	}
	return false
}

// Build the immutable matching tables once rather than normalizing hundreds
// of phrases on every enquiry. All matches remain complete words.
type conciergeMatcher struct {
	facility        string
	words, negative []string
}

var conciergeMatchers = func() []conciergeMatcher {
	out := make([]conciergeMatcher, 0, len(conciergePhrases))
	for _, group := range conciergePhrases {
		m := conciergeMatcher{facility: group.facility}
		for _, phrase := range strings.Split(group.words, "|") {
			m.words = append(m.words, conciergeWords(phrase))
			if group.facility != "" {
				for _, prefix := range []string{"no ", "without ", "without a ", "without any ", "not ", "no need for ", "don't need ", "do not need "} {
					m.negative = append(m.negative, conciergeWords(prefix+phrase))
				}
			}
		}
		out = append(out, m)
	}
	return out
}()

func conciergeAny(text string, words []string) bool {
	for _, word := range words {
		if strings.Contains(text, word) {
			return true
		}
	}
	return false
}

func classifyConcierge(question string) conciergeIntent {
	q := conciergeWords(question)
	// A pool table is recreation, not evidence of a swimming pool.
	facilityText := strings.ReplaceAll(q, " pool table ", " snooker ")
	// Existing bookings, account and payment problems must not be mistaken
	// for a new stay. Owner language also takes priority over room terms.
	if conciergeHas(q, "refund|refund my money|debit alert|debited twice|money don comot|money comot|no confirmation|payment pending|cancel my booking|cancel booking|cancel reservation|my hotel reservation|my hotel booking|hotel i booked|payment failed|paid but|money deducted|booking reference|booking code|my booking|existing booking|forgot password|reset password|cannot login|can't login|sign in problem|report a problem|complaint|wrong charge|double charge|receipt missing|booking confirmation|help with booking") {
		return conciergeIntent{Role: "support"}
	}
	if conciergeHas(q, "my hotel business|our hotel business|my hotel staff|our hotel staff|own a hotel|hotel owner|i get hotel|na my hotel|hotel manager|manage a hotel|manage my hotel|list my hotel|list a hotel|register my hotel|register hotel|add my hotel|claim my hotel|hotel software|hotel management software|property management|front desk software|staff permissions|owner dashboard|subscription|software pricing|hotel system|hotel business|pos system|hotel pos|hms|pms|software demo") {
		return conciergeIntent{Role: "owner"}
	}
	if conciergeHas(q, "looking for work|i dey find work|i need work|any job|looking for a job|job vacancy|job vacancies|hotel job|hotel jobs|hotel vacancy job|employment|apply for a job|recruitment|hiring|vacancy for receptionist|job application|housekeeping job|security job|staff recruitment") {
		return conciergeIntent{Role: "jobs"}
	}
	var facilities []string
	guest := false
	needsConfirmation := conciergeHas(q, "spa|massage|sauna|laundry|dry cleaning|airport shuttle|airport pickup|airport transfer|security|hot water|jacuzzi|bathtub|balcony|pet friendly|wheelchair accessible|accessibility|pool table|snooker|tennis|garden|terrace|live music|karaoke|beach|day pass|photo shoot|photoshoot|printing|room service|breakfast|buffet|catering|swimming lessons|gym membership|nightclub|security guard|presidential suite|executive room|deluxe room|standard room|family room|single room|double room|twin room|early check in|late checkout")

	for _, group := range conciergeMatchers {
		if conciergeAny(q, group.words) {
			guest = true
			if group.facility != "" && conciergeAny(facilityText, group.words) {
				if conciergeAny(q, group.negative) {
					needsConfirmation = true
				} else {
					facilities = append(facilities, group.facility)
				}
			}
		}
	}
	if guest {
		_, keys := guide.Wanted(facilities)
		return conciergeIntent{Role: "guest", Facility: keys, NeedsConfirmation: needsConfirmation}
	}
	return conciergeIntent{Role: "unknown"}
}

type conciergeCard struct {
	Name, Where, Link, Photo, Status, Price string
	Distance                                string
}

type conciergeView struct {
	Question, Role, Facility, State, Location, CheckIn, CheckOut string
	Adults, Rooms, MaxPrice                                      string
	Message, SearchURL, SearchPlace                              string
	Lat, Lng, Radius, Note                                       string
	OnlyBookable, NeedsConfirmation                              bool
	Cards, Alternatives                                          []conciergeCard
	Searched, AutoRole                                           bool
}

// Match the whole named area or town, not fragments, hotel names or other
// states. The shared place normalizer understands known Nigerian aliases.
func conciergePlaceMatches(location, candidate string) bool {
	return location == "" || strings.Contains(conciergeWords(guide.ExpandPlaces(candidate)), conciergeWords(guide.ExpandPlaces(location)))
}

// Directory address text may contain a road named after a different town.
// Accept the recorded city or a complete comma-delimited address area, never
// a town mentioned only as part of a street name.
func conciergeDirectoryPlace(location string, h guide.Card) bool {
	if location == "" || conciergePlaceMatches(location, h.City) {
		return true
	}
	want := guide.ExpandPlaces(location)
	for _, area := range strings.Split(h.Address, ",") {
		if guide.ExpandPlaces(area) == want {
			return true
		}
	}
	return false
}

var conciergeBudget = regexp.MustCompile(`(?i)\b(?:under|below|less than|up to|not more than|no more than|budget(?: of| is)?|maximum|max)\s*(?:₦\s*|ngn\s*|n\s*)?\s*([0-9][0-9,]*)(?:\.([0-9]{1,3}))?(?:\s*(k|thousand))?(?:\s|$|[.!?,])`)

var conciergeQuantityTail = regexp.MustCompile(`(?i)^(?:adults?|children|child|guests?|rooms?|people|nights?|days?|km|kilometres?)\b`)

func budgetInQuestion(q string) string {
	if m := conciergeBudget.FindStringSubmatchIndex(q); m != nil {
		// Don't turn a request for "up to 3 adults" into a ₦3 budget.
		tail := strings.TrimSpace(q[m[1]:])
		if conciergeQuantityTail.MatchString(tail) && m[6] == -1 && !conciergeHas(conciergeWords(q[m[0]:m[1]]), "budget|max|maximum|ngn") && !strings.Contains(q[m[0]:m[1]], "₦") {
			return ""
		}
		n, err := strconv.ParseUint(strings.ReplaceAll(q[m[2]:m[3]], ",", ""), 10, 38)
		if err != nil {
			return ""
		}
		if m[6] != -1 {
			n *= 1000
			if m[4] != -1 {
				fraction := q[m[4]:m[5]]
				extra, _ := strconv.ParseUint(fraction+strings.Repeat("0", 3-len(fraction)), 10, 10)
				n += extra
			}
		} else if m[4] != -1 {
			return "" // a fractional naira ceiling needs explicit confirmation
		}
		if n > 0 {
			return strconv.FormatUint(n, 10)
		}
	}
	return ""
}

// Infer only an unambiguous place from the directory or a known town. Ask
// the guest to confirm inferred or corrected destinations before searching.
func (s *Server) conciergeInfer(r *http.Request, c *conciergeView) {
	if c.State != "" || c.Lat != "" {
		return
	}
	text := c.Question
	if c.Location != "" {
		text = "hotels in " + c.Location
	}
	if guideOn() && s.guide != nil {
		if p, err := s.guide.Read(r.Context(), clip(text, 100)); err == nil && p.Sure && p.State != "" && p.Clash == "" && p.Wrong == "" && p.Old == "" {
			c.State, c.Location = p.State, p.Town
			c.Message = "Is this your intended destination? Confirm or change the location below."
			return
		}
	}
	// Include the managed catalogue even when the public directory is off.
	type town struct{ state, name string }
	var candidates []town
	for _, p := range guide.Places {
		candidates = append(candidates, town{p.State, p.City})
	}
	for _, h := range s.current() {
		candidates = append(candidates, town{h.State, h.Area}, town{h.State, h.City})
	}
	typed := conciergeWords(text)
	matches := map[string]town{}
	for _, t := range candidates {
		k := guide.Key(t.name)
		if k == "" || !states[t.state] {
			continue
		}
		if c.Location != "" && guide.Key(c.Location) == k ||
			c.Location == "" && conciergeHas(typed, "in "+t.name+"|near "+t.name+"|around "+t.name+"|at "+t.name) {
			matches[t.state+"|"+k] = t
		}
	}
	// Avoid guessing when a phrase contains multiple distinct towns/states.
	if len(matches) == 1 {
		for _, t := range matches {
			c.State, c.Location = t.state, t.name
		}
		c.Message = "Is this your intended destination? Confirm or change the location below."
	}
}

func conciergeDistance(km float64, rough bool) string {
	label := fmt.Sprintf("%.1f km straight-line", km)
	if rough {
		return "Approx. " + label
	}
	return label
}

func (s *Server) conciergeResults(r *http.Request, c *conciergeView) {
	q := url.Values{}
	gps := c.Lat != "" || c.Lng != ""
	var lat, lng, radius float64
	if gps {
		a, b, err := parsePin(c.Lat, c.Lng, "")
		lat, lng = float64(a)/1e6, float64(b)/1e6
		radius, _ = strconv.ParseFloat(c.Radius, 64)
		if err != nil || !guide.InNigeria(lat, lng) || (radius != 5 && radius != 10 && radius != 25) {
			c.Message = "Choose a valid location in Nigeria and a radius of 5, 10 or 25 km, or use the town search."
			return
		}
		// The visitor explicitly asked to use this location. Coordinates are
		// approximate, kept in this form only, never stored as a lead.
		q.Set("lat", strconv.FormatFloat(lat, 'f', 3, 64))
		q.Set("lng", strconv.FormatFloat(lng, 'f', 3, 64))
		lat, _ = strconv.ParseFloat(q.Get("lat"), 64)
		lng, _ = strconv.ParseFloat(q.Get("lng"), 64)
		q.Set("km", c.Radius)
		q.Set("sort", "distance")
		c.SearchPlace = fmt.Sprintf("within %g km of your location", radius)
	} else {
		if !states[c.State] {
			c.Message = "Which state is the hotel or service in? Add a town or area for more relevant options."
			return
		}
		q.Set("state", c.State)
		if c.Location != "" {
			q.Set("q", c.Location)
		}
		c.SearchPlace = strings.Trim(strings.Join([]string{c.Location, place(c.State)}, ", "), ", ")
	}
	if c.Facility != "" {
		q.Set("has", c.Facility)
	}
	if c.MaxPrice != "" {
		if max, err := priceBound(c.MaxPrice); err != nil || max <= 0 {
			c.Message = "Enter a positive maximum nightly rate in naira."
			return
		}
		q.Set("max", c.MaxPrice)
	}
	dates := url.Values{}
	if c.CheckIn != "" || c.CheckOut != "" {
		dates.Set("check_in", c.CheckIn)
		dates.Set("check_out", c.CheckOut)
		dates.Set("adults", c.Adults)
		dates.Set("rooms", c.Rooms)
		if stay, ok := s.stayWanted(dates); !ok || stay.Rooms > stay.Adults {
			c.Message = "Choose valid check-in and check-out dates, or leave both blank."
			return
		}
		for key, values := range dates {
			q[key] = values
		}
	}
	if c.OnlyBookable {
		q.Set("open", "1")
		if len(dates) > 0 {
			q.Set("free", "1")
		}
	}
	c.SearchURL = "/find?" + q.Encode()
	list, err := s.matches(q)
	if err != nil {
		c.Message = "We couldn't check hotels just now. Please try the full hotel search."
		c.Searched = true
		return
	}
	c.Searched = true
	// The normal search may feature promoted hotels. For the concierge only,
	// rank by actual availability, then distance or known price.
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if (a.Fit.State == hotel.StayFree) != (b.Fit.State == hotel.StayFree) {
			return a.Fit.State == hotel.StayFree
		}
		if a.Open != b.Open {
			return a.Open
		}
		if gps && a.Distance != b.Distance {
			return a.Distance < b.Distance
		}
		if c.MaxPrice != "" && a.Price != b.Price {
			return a.Price < b.Price
		}
		if a.Verified != b.Verified {
			return a.Verified
		}
		return a.Name < b.Name
	})
	for _, h := range list {
		if len(c.Cards) >= 8 && len(c.Alternatives) >= 8 {
			break
		}
		if !gps && !conciergePlaceMatches(c.Location, h.Area+" | "+h.City) || h.Fit.State == hotel.StayFull {
			continue
		}
		if gps && (!h.Verified || !guide.InNigeria(h.Lat, h.Lng) || guide.Km(lat, lng, h.Lat, h.Lng) > radius) {
			continue
		}
		status, price := "Booking paused or availability unknown — call to confirm", ""
		known := h.Open && (len(dates) == 0 || h.Fit.State == hotel.StayFree)
		if h.Open {
			status = "Check availability / book online"
			if h.Fit.State == hotel.StayFree {
				status = "Rooms shown available on your dates"
				price = Naira(h.Fit.TotalKobo) + " total (taxes included)"
			} else if len(dates) > 0 {
				status = "Availability not yet confirmed — contact hotel"
			}
		}
		if c.NeedsConfirmation {
			status += " · requested extra service or room type needs confirmation"
		}
		if price == "" && h.Price > 0 {
			price = "Room rate from " + Naira(h.Price) + " per night; confirm current rate"
		}
		link := h.URL
		if link == "" {
			link = "/h/" + h.Slug + "/"
		}
		if len(dates) > 0 {
			link += "?" + dates.Encode() + "#rooms"
		}
		card := conciergeCard{Name: h.Name, Where: strings.Trim(h.Area+", "+h.City, ", "), Link: link, Photo: h.Cover, Status: status, Price: price}
		if gps {
			card.Distance = conciergeDistance(guide.Km(lat, lng, h.Lat, h.Lng), true)
		}
		if known && len(c.Cards) < 8 {
			c.Cards = append(c.Cards, card)
		} else if !known && !c.OnlyBookable && len(c.Alternatives) < 8 {
			c.Alternatives = append(c.Alternatives, card)
		}
	}
	if guideOn() && s.guide != nil && !c.OnlyBookable && len(c.Alternatives) < 8 {
		bits, _ := guide.Wanted(q["has"])
		var cards []guide.Card
		var err error
		if gps {
			cards, err = s.guide.NearWithin(r.Context(), lat, lng, radius, bits, 8)
		} else {
			var p guide.Listing
			// Search only the exact requested area. The directory's fuzzy
			// alternatives are intentionally not returned as exact matches.
			p, err = s.guide.Numbered(r.Context(), guide.Find{State: c.State, Q: c.Location, Has: bits}, 1, 24)
			if !p.Close && p.Clash == "" && len(p.Choices) == 0 {
				cards = p.Hotels
			}
		}
		if err != nil {
			c.Note += " The directory couldn't be checked just now."
		}
		for _, h := range cards {
			if len(c.Alternatives) >= 8 {
				break
			}
			if !gps && (h.State != c.State || !conciergeDirectoryPlace(c.Location, h)) {
				continue
			}
			price := "Ask the hotel for room or service prices"
			if c.MaxPrice != "" {
				price = "Price unknown; budget match not confirmed"
			}
			card := conciergeCard{Name: h.Name, Where: h.Where(), Link: h.URL, Photo: h.Photo, Status: "Directory • call to confirm", Price: price}
			if gps {
				card.Distance = conciergeDistance(h.Km, h.Roughly)
			}
			c.Alternatives = append(c.Alternatives, card)
		}
	}
	if len(c.Cards) == 0 {
		if len(c.Alternatives) > 0 {
			c.Message = "No online-bookable matches confirmed for your request. These local alternatives need confirmation."
		} else {
			c.Message = "No matching hotels are shown for this area and service yet. Try a nearby town or a wider radius, change the dates, or open the full search."
		}
	}
}

func (s *Server) concierge(w http.ResponseWriter, r *http.Request) {
	if !httpSize(w, r) {
		http.Error(w, "Please enter a short question.", http.StatusBadRequest)
		return
	}
	v := r.PostForm.Get
	// Tapping a topic looks nothing up, so it doesn't count: many phones in
	// Nigeria share one address (T246).
	looksUp := false
	for _, k := range []string{"question", "quick", "state", "location", "lat", "lng", "search"} {
		looksUp = looksUp || strings.TrimSpace(v(k)) != ""
	}
	if looksUp && !s.limiter.allow("concierge|"+s.network(r)) {
		http.Error(w, "Too many searches. Please wait a minute and try again.", http.StatusTooManyRequests)
		return
	}
	c := conciergeView{Question: strings.TrimSpace(v("question")), Role: v("role"), State: v("state"),
		Location: strings.TrimSpace(v("location")), CheckIn: v("check_in"), CheckOut: v("check_out"), Adults: v("adults"), Rooms: v("rooms"), MaxPrice: v("max"), Lat: v("lat"), Lng: v("lng"), Radius: v("radius"), OnlyBookable: v("bookable") == "1"}
	if c.Radius == "" {
		c.Radius = "10"
	}
	if c.Adults == "" {
		c.Adults = "1"
	}
	if c.Rooms == "" {
		c.Rooms = "1"
	}
	if len(c.Question) > 500 || len(c.Location) > 80 || len(c.State) > 30 || len(c.CheckIn) > 10 || len(c.CheckOut) > 10 || len(c.MaxPrice) > 15 || len(c.Adults) > 2 || len(c.Rooms) > 2 || len(c.Lat) > 20 || len(c.Lng) > 20 || len(c.Radius) > 2 {
		http.Error(w, "Please shorten your question or location.", http.StatusBadRequest)
		return
	}
	if quick := v("quick"); quick != "" {
		switch quick {
		case "room", "swimming pool", "event hall", "restaurant", "bar", "gym":
		default:
			http.Error(w, "Choose a hotel service.", http.StatusBadRequest)
			return
		}
		c.Question, c.Role = quick, "guest"
	}
	intent := classifyConcierge(c.Question)
	c.AutoRole = c.Role == "" || c.Role == "auto" || c.Role == "unknown" || v("quick") != ""
	switch c.Role {
	case "", "auto", "unknown":
		c.Role = intent.Role
	case "guest", "owner", "support", "jobs":
	default:
		http.Error(w, "Choose a type of enquiry.", http.StatusBadRequest)
		return
	}
	if c.Role == "guest" {
		c.Facility = intent.Facility
		c.NeedsConfirmation = intent.NeedsConfirmation
		if c.NeedsConfirmation {
			c.Note = "GHMS cannot verify every requested service, room type or excluded amenity. Ask the hotel directly about those details; online booking status only describes rooms in general."
		}
		if c.MaxPrice == "" && v("search") != "1" {
			c.MaxPrice = budgetInQuestion(c.Question)
		}
		s.conciergeInfer(r, &c)
		if c.Message == "" {
			s.conciergeResults(r, &c)
		}
	}
	s.renderConcierge(w, r, c)
}

func (s *Server) renderConcierge(w http.ResponseWriter, r *http.Request, c conciergeView) {
	platformPolicy(w)
	d := map[string]any{"Path": "/contact", "Title": "Contact us", "NoIndex": true, "Private": true,
		"Contact": contactDetails(), "Concierge": c, "ConciergeStates": guide.States}
	var b bytes.Buffer
	if err := platformPages.ExecuteTemplate(&b, "index.html", d); err != nil {
		s.writeErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(b.Bytes())
}
