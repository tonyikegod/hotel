package cloud

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"hms/internal/guide"
)

// The page a hotel opens at its gate to say where it is (T144). The link is
// made in the console and sent by a person; nothing here sends a message.

func (s *Server) placeShow(w http.ResponseWriter, r *http.Request, p guide.Placing, msg string) {
	d := map[string]any{"View": "place", "P": p, "Error": msg, "NoIndex": true, "Private": true}
	for k, f := range map[string]string{"Name": "name", "Role": "role", "Addr": "address", "Lat": "lat", "Lng": "lng"} {
		d[k] = clip(r.PostForm.Get(f), 200)
	}
	if len(p.City)+len(p.State) > 0 { // open the map at its town
		x, _ := s.locateMap()
		if lat, lng, ok := s.guide.TownSpot(r.Context(), x, p.State, p.City); ok {
			d["CenterLat"], d["CenterLng"], d["MapZoom"] = lat, lng, 13
		}
	}
	status := http.StatusOK
	if msg != "" {
		status = http.StatusBadRequest
	}
	s.guidePage(w, r, status, "Where is "+p.Name+"?", d)
}

// placeGone answers a link that was used, replaced, too old or never made: all
// the same, so nobody can learn which hotels were asked.
func (s *Server) placeGone(w http.ResponseWriter, r *http.Request, err error) {
	if !errors.Is(err, guide.ErrNotFound) {
		s.guideErr(w, err)
		return
	}
	s.guidePage(w, r, http.StatusNotFound, "This link no longer works", map[string]any{"View": "message", "Text": "It was used already, or it is too old. Ask whoever sent it for a new one.", "NoIndex": true, "Private": true})
}

func (s *Server) placePage(w http.ResponseWriter, r *http.Request) {
	if !s.limiter.allow("place|" + s.clientIP(r)) {
		http.Error(w, "Please wait a minute and try again.", http.StatusTooManyRequests)
		return
	}
	p, err := s.guide.OpenPlaceLink(r.Context(), r.PathValue("token"))
	if err != nil {
		s.placeGone(w, r, err)
		return
	}
	s.placeShow(w, r, p, "")
}

func (s *Server) placeSent(w http.ResponseWriter, r *http.Request) {
	if !s.sameSite(w, r) {
		return
	}
	if !s.limiter.allow("place|" + s.clientIP(r)) {
		http.Error(w, "Please wait a minute and try again.", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	r.ParseForm()
	token, f := r.PathValue("token"), r.PostForm
	p, err := s.guide.OpenPlaceLink(r.Context(), token)
	if err != nil {
		s.placeGone(w, r, err)
		return
	}
	la, lo, err := parsePin(f.Get("lat"), f.Get("lng"), f.Get("link"))
	if err != nil {
		s.placeShow(w, r, p, err.Error())
		return
	}
	how := guide.How{Way: f.Get("how")}
	if acc, err := strconv.ParseFloat(f.Get("acc"), 64); err == nil && acc > 0 && acc < 1e5 {
		how.Accuracy = acc
	}
	if f.Get("link") != "" {
		how.Way = "typed"
	}
	if p, err = s.guide.SendPlace(r.Context(), token, f.Get("name"), f.Get("role"), f.Get("address"), how, float64(la)/1e6, float64(lo)/1e6); err != nil {
		var why guide.Problem
		if errors.As(err, &why) {
			s.placeShow(w, r, p, string(why))
			return
		}
		s.placeGone(w, r, err)
		return
	}
	h, err := s.guide.Get(r.Context(), p.Hotel)
	s.guidePage(w, r, http.StatusOK, "Thank you", map[string]any{"View": "placed", "P": p, "CanClaim": err == nil && claimsOn() && guide.Mobile(h.Phone), "NoIndex": true, "Private": true})
}

// placeLink makes a link for a hotel, and the message to send with it.
func (s *Server) placeLink(r *http.Request, a Admin, hotel int64) (any, error) {
	l, err := s.guide.MakePlaceLink(r.Context(), a.Email, hotel)
	if err != nil {
		return nil, err
	}
	link := s.cfg.PublicURL + "/place/" + l.Token
	text := "Hello. This is " + Brand() + ", where guests look for hotels. We want them to find " + l.Name + " on the map. Please open this link on a phone at your gate and tap \"Use my current location\": " + link + "\nIt is free and works for 14 days. If you don't want messages from us, just say so."
	return map[string]string{"link": link, "text": text, "expires": l.Expires, "whatsapp": "https://wa.me/" + trimPlus(l.Phone) + "?text=" + url.QueryEscape(text)}, nil
}

func trimPlus(p string) string {
	if p != "" && p[0] == '+' {
		return p[1:]
	}
	return p
}
