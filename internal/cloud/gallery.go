package cloud

import "strconv"

// Sliding room pictures (T67) on a hotel's own page and on the main page.
//
// Public pages run no script (rule 12), so the slideshow is pure CSS: a
// strip of thumbnails that moves on its own, written out twice so it loops
// without a jump, and stops while a finger or mouse rests on it. Tapping a
// picture opens it bigger in a viewer made with the :target selector: each
// picture has its own hidden viewer, shown when the address ends in its
// #name. The phone's back button closes it. Big pictures load only when
// their viewer opens (loading="lazy" inside a hidden element), so the strip
// costs only its 400 px thumbnails.

// A slide is one picture in a gallery.
type slide struct {
	Key     string // the viewer's #name, unique on the page
	Base    string // where the photo's files are: ".../media/"
	Photo   Photo
	Caption string // room name
	Sub     string // second line in the viewer, e.g. "Hotel Palmview · Ikeja"
	Strip   string // second line on the moving thumbnail: the hotel's name on the main page
	Price   int64  // kobo per night; 0 shows none
	Link    string // "Book" button in the viewer: a room card or a hotel's page
	LinkTo  string // its words
	Num     int    // 1-based, for "2 of 7"
	Prev    string // neighbouring viewers' names, wrapping round
	Next    string
}

// galleryItem is a thumbnail in the moving strip. Copies made to fill the
// loop are hidden from screen readers and the Tab key.
type galleryItem struct {
	slide
	Copy bool
}

type gallery struct {
	ID     string // the strip's #name; closing a viewer returns here
	Slides []slide
	Track  []galleryItem
	Secs   int // one full loop, so each picture moves past at the same pace
	Total  int
}

// Limits keeping the page small and quick: the hotel page's 50 KB budget
// (rule 13) holds 20 slides with their viewers, with room to spare.
const (
	maxSlides   = 20
	minInLoop   = 8 // fewer would leave a gap on wide screens, so repeat
	secsPerItem = 4
)

// makeGallery links slides into a gallery. With no pictures it returns
// nil; a single picture stands still (Secs 0) but still opens bigger.
func makeGallery(id string, slides []slide) *gallery {
	if len(slides) > maxSlides {
		slides = slides[:maxSlides]
	}
	if len(slides) == 0 {
		return nil
	}
	if len(slides) == 1 {
		slides[0].Num, slides[0].Prev, slides[0].Next = 1, slides[0].Key, slides[0].Key
		return &gallery{ID: id, Slides: slides, Track: []galleryItem{{slide: slides[0]}}, Total: 1}
	}
	n := len(slides)
	for i := range slides {
		slides[i].Num = i + 1
		slides[i].Prev = slides[(i+n-1)%n].Key
		slides[i].Next = slides[(i+1)%n].Key
	}
	g := &gallery{ID: id, Slides: slides, Total: n}
	// One pass of the loop: the slides, repeated until wide enough.
	var pass []galleryItem
	for len(pass) < minInLoop || len(pass)%n != 0 {
		pass = append(pass, galleryItem{slide: slides[len(pass)%n], Copy: len(pass) >= n})
	}
	g.Track = append(pass, pass...)
	for i := len(pass); i < len(g.Track); i++ {
		g.Track[i].Copy = true
	}
	g.Secs = len(pass) * secsPerItem
	return g
}

// Has reports whether a photo is in the gallery, so a room card's
// thumbnail can open it in the viewer. A nil gallery has none.
func (g *gallery) Has(p Photo) bool {
	if g == nil {
		return false
	}
	for _, s := range g.Slides {
		if s.Photo.File == p.File {
			return true
		}
	}
	return false
}

// slideKey names a picture's viewer from its file name, which is unique.
func slideKey(prefix string, p Photo) string {
	f := p.File
	if len(f) > 10 {
		f = f[:10]
	}
	return prefix + f
}

// hotelGallery lists the photos of the rooms shown on a hotel's page, taking
// one from each room type in turn (first photos first), so every kind of
// room shows early and the 20 places are shared. Room types not sold online
// have none.
//
// Photos of the hotel itself (T121) come first, then the rooms'.
func hotelGallery(base, name string, own []Photo, rooms []galleryRoom, photos map[int64][]Photo) *gallery {
	var slides []slide
	for _, p := range own {
		cap, sub := name, ""
		if l := p.LabelName(); l != "" { // T127: "Reception", under it the hotel's name
			cap, sub = l, name
		}
		slides = append(slides, slide{Key: slideKey("h", p), Base: base + "media/", Photo: p, Caption: cap, Sub: sub})
	}
	for round, more := 0, true; more; round++ {
		more = false
		for _, r := range rooms {
			if ps := photos[r.ID]; round < len(ps) {
				more = true
				p := ps[round]
				slides = append(slides, slide{Key: slideKey("p", p), Base: base + "media/", Photo: p, Caption: r.Name, Price: r.Rate,
					Link: "#room-" + strconv.FormatInt(r.ID, 10), LinkTo: "See this room"})
			}
		}
	}
	return makeGallery("photos", slides)
}

type galleryRoom struct {
	ID   int64
	Name string
	Rate int64
}

// mainGallery is the main page's "Rooms to book": one room from each hotel,
// featured hotels first. Its button opens the hotel's own page.
func mainGallery(rooms []listing, dates string) *gallery {
	var slides []slide
	for _, h := range rooms {
		sub := h.Name
		if h.City != "" {
			sub += " · " + h.City
		}
		if h.Featured {
			sub = "Featured · " + sub
		}
		link := h.Link + "?from=directory"
		if dates != "" {
			link += "&" + dates
		}
		slides = append(slides, slide{Key: slideKey("r", h.roomPic), Base: h.URL + "media/", Photo: h.roomPic, Caption: h.RoomName, Sub: sub, Strip: h.Name,
			Price: h.RoomRate, Link: link, LinkTo: "See " + h.Name})
	}
	return makeGallery("rooms", slides)
}
