package cloud

// What the public hotel page shows beyond rooms and prices (T26): the
// owner's text and photos, search-engine tags and the link preview used
// when someone shares the page on WhatsApp or Facebook.

import (
	"context"
	"net/url"
	"sort"
	"strings"
	"unicode/utf8"

	"hms/internal/hotel"
)

// pageMeta fills the page's <head>. Pages other than a hotel's only set
// Title (see the "meta" template function).
type pageMeta struct {
	Title       string
	Description string
	Canonical   string // the page's own address, without dates
	Image       string // link preview picture, full address
	ImageW      int
	ImageH      int
	LD          map[string]any // schema.org Hotel data for search engines
	NoIndex     bool           // booking confirmations: keep out of search engines
}

// pageContent is the owner's text, ready for the template.
type pageContent struct {
	Description []string // paragraphs
	Amenities   []string
	Policies    []string // paragraphs: the note under the house rules
	Rules       []houseRule
	MapURL      string
	WhatsApp    string // wa.me link with a ready-made first message
	Cover       *Photo
	RoomPhotos  map[int64][]Photo
	HotelPhotos []Photo      // of the hotel itself (T121)
	Social      []socialLink // its pages on Facebook and the rest (T239)
}

// houseRule is one line of the booking page's house rules (T63).
type houseRule struct {
	Label   string
	Allowed bool
}

func paragraphs(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// summary shortens text for the search-result snippet, cutting at a space.
func summary(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)[:max]
	if i := strings.LastIndexByte(string(r), ' '); i > max/2 {
		return strings.TrimRight(string(r)[:i], ",.;:-") + "…"
	}
	return string(r) + "…"
}

// publicContent gathers the owner's text and photos for a hotel's page.
// Problems reading them never stop the page: it shows without them.
func (s *Server) publicContent(ctx context.Context, t Tenant, c hotelContact) (pageContent, pageMeta) {
	base := s.HotelURL(t.Slug)
	pc := pageContent{RoomPhotos: map[int64][]Photo{}}
	meta := pageMeta{Title: t.Name, Canonical: base}
	p, err := s.control.PublicPage(ctx, t.ID)
	if err != nil {
		s.log.Error("public page", "tenant", t.ID, "err", err)
	}
	photos, err := s.control.Photos(ctx, t.ID)
	if err != nil {
		s.log.Error("public page photos", "tenant", t.ID, "err", err)
	}
	pc.Description, pc.Amenities, pc.Policies = paragraphs(p.Description), paragraphs(p.Amenities), paragraphs(p.Policies)
	for _, r := range hotel.HouseRules { // in the usual order; unanswered rules aren't shown
		if v := p.Rules[r.Code]; v != "" {
			pc.Rules = append(pc.Rules, houseRule{Label: r.Label, Allowed: v == hotel.RuleAllowed})
		}
	}
	pc.MapURL = p.MapURL
	if pc.MapURL == "" && c.Address != "" {
		pc.MapURL = "https://www.google.com/maps/search/?api=1&query=" + url.QueryEscape(t.Name+", "+c.Address)
	}
	if p.WhatsApp != "" {
		pc.WhatsApp = "https://wa.me/" + p.WhatsApp + "?text=" + url.QueryEscape("Hello, I'd like to ask about a room at "+t.Name+".")
	}
	pc.Social = socialLinks(p.Social)
	var images []string
	for _, ph := range photos {
		if ph.Kind == "cover" {
			cp := ph
			pc.Cover = &cp
		} else if ph.Kind == "hotel" {
			pc.HotelPhotos = append(pc.HotelPhotos, ph)
		} else {
			pc.RoomPhotos[ph.RoomTypeID] = append(pc.RoomPhotos[ph.RoomTypeID], ph)
		}
	}
	// T127: the frontage first, then the reception and so on; unlabelled
	// photos keep the order they were added in, after those.
	sort.SliceStable(pc.HotelPhotos, func(i, j int) bool {
		return labelRank(pc.HotelPhotos[i].Label) < labelRank(pc.HotelPhotos[j].Label)
	})
	if pc.Cover != nil {
		meta.Image = base + "media/" + pc.Cover.Large()
		meta.ImageW, meta.ImageH = pc.Cover.Width, pc.Cover.Height
		images = append(images, meta.Image)
	} else if c.HasLogo {
		meta.Image = base + "logo"
	}

	if p.Description != "" {
		meta.Description = summary(p.Description, 155)
	} else {
		where := ""
		if c.Address != "" {
			where = ", " + c.Address
		}
		meta.Description = summary("Book a room at "+t.Name+where+". See prices and free rooms for your dates, and book online.", 155)
	}
	if t.City != "" && !strings.Contains(strings.ToLower(t.Name), strings.ToLower(t.City)) {
		meta.Title = t.Name + ", " + t.City
	}

	meta.Title += ": rooms, prices and booking"

	ld := map[string]any{"@context": "https://schema.org", "@type": "Hotel", "name": t.Name, "url": base,
		"description": meta.Description}
	if c.Address != "" {
		ld["address"] = c.Address
	}
	for _, l := range s.current() { // only while it shows in search: its place and price are known then
		if l.ID != t.ID {
			continue
		}
		at := map[string]any{"@type": "PostalAddress", "addressCountry": "NG", "addressRegion": l.State, "addressLocality": l.City}
		if c.Address != "" {
			at["streetAddress"] = c.Address
		}
		ld["address"], ld["priceRange"] = at, "From "+Naira(l.Price)+" a night"
		ld["geo"] = map[string]any{"@type": "GeoCoordinates", "latitude": l.Lat, "longitude": l.Lng}
	}
	if c.Phone != "" {
		ld["telephone"] = c.Phone
	}
	if c.Email != "" {
		ld["email"] = c.Email
	}
	if c.CheckInTime != "" {
		ld["checkinTime"], ld["checkoutTime"] = c.CheckInTime, c.CheckoutTime
	}
	if len(images) > 0 {
		ld["image"] = images
	}
	if c.HasLogo {
		ld["logo"] = base + "logo"
	}
	if len(pc.Amenities) > 0 {
		var feats []map[string]any
		for _, a := range pc.Amenities {
			feats = append(feats, map[string]any{"@type": "LocationFeatureSpecification", "name": a, "value": true})
		}
		ld["amenityFeature"] = feats
	}
	if strings.HasPrefix(p.MapURL, "https://") {
		ld["hasMap"] = p.MapURL
	}
	var pages []string
	for _, l := range pc.Social {
		pages = append(pages, l.URL)
	}
	if len(pages) > 0 {
		ld["sameAs"] = pages
	}
	meta.LD = ld
	return pc, meta
}
