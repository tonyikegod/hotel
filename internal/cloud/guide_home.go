package cloud

import (
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"

	"hms/internal/guide"
)

// The home page and search when the guide is on (T77). Most hotels we list
// don't use the system, so both show the guide too, with hotels that take
// bookings always marked and first in a list.

func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

const homeStates = 8

// addGuide gives a page the guide's part of what was asked for. If the guide
// can't answer, the page still shows the hotels that take bookings.
func (s *Server) addGuide(r *http.Request, asked, q url.Values, find bool, d map[string]any) {
	ctx := r.Context()
	if !find {
		count, err := s.guide.Count(ctx)
		if err != nil {
			s.log.Error("guide on the home page", "err", err)
			return
		}
		total := 0
		rows := []stateRow{}
		for _, n := range guide.States {
			if count[n] > 0 {
				total += count[n]
				rows = append(rows, stateRow{n, "/directory/" + url.PathEscape(n), count[n]})
			}
		}
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].N > rows[j].N })
		d["GuideTotal"], d["TopStates"], d["GuideStates"] = total, rows[:min(homeStates, len(rows))], len(rows)
		d["StateRows"] = rows // T79: the "find your state" box
		d["Claims"] = claimsOn()
		d["GuideList"] = s.guide.Best(ctx)
		if total > 0 && r.URL.Path == "/" {
			d["Desc"] = "Find a hotel near you in Nigeria: " + hotelsN(total) + " in " + strconv.Itoa(len(rows)) + " states. See addresses and photos, call, get directions or book directly."
		}
		return
	}
	// Prices, "open now" and "verified" are only known for hotels that joined.
	if asked.Get("max") != "" || asked.Get("open") != "" || asked.Get("verified") != "" || asked.Get("page") != "" {
		return
	}
	if q.Has("lat") && q.Get("centre") == "" {
		lat, _ := strconv.ParseFloat(q.Get("lat"), 64)
		lng, _ := strconv.ParseFloat(q.Get("lng"), 64)
		list, err := s.guide.Near(ctx, lat, lng, 20)
		if err != nil {
			s.log.Error("guide near", "err", err)
			return
		}
		d["GuideList"], d["GuideMore"] = list, "/directory"
		return
	}
	f := guide.Find{State: guide.State(q.Get("state")), City: clip(q.Get("city"), 80), Q: clip(q.Get("q"), 100), Limit: 20}
	if st := guide.State(f.Q); st != "" && f.State == "" { // "Lagos", "Abuja"
		f.State, f.Q = st, ""
	}
	p, err := s.guide.List(ctx, f)
	if err == nil && len(p.Hotels) == 0 && f.City != "" && f.Q == "" && f.State != "" {
		f.City = "" // the sources often name an area, not the city: show the state
		p, err = s.guide.List(ctx, f)
	}
	if err != nil {
		s.log.Error("guide search", "err", err)
		return
	}
	more := "/directory"
	if f.State != "" {
		more += "/" + url.PathEscape(f.State)
	}
	v := url.Values{}
	if f.Q != "" {
		v.Set("q", f.Q)
	}
	if p.Next != "" {
		v.Set("after", p.Next)
	}
	if f.City != "" && f.State != "" {
		more = townURL(f.State, f.City)
	}
	if len(v) > 0 {
		more += "?" + v.Encode()
	}
	d["GuideList"], d["GuideMore"], d["GuideNext"] = p.Hotels, more, p.Next != ""
}

// nearAnswer is the closest hotel and a few more. Guide says the closest one
// is in the directory only.
type nearAnswer struct {
	listing
	Guide bool       `json:"guide,omitempty"`
	ID    int64      `json:"id,omitempty"` // the guide record
	Where string     `json:"where,omitempty"`
	More  []nearMore `json:"more"`
}

type nearMore struct {
	guide.Card
	Where string `json:"where"`
	Book  bool   `json:"book,omitempty"`
}

func (s *Server) nearestOfAll(w http.ResponseWriter, r *http.Request, lat, lng float64, joined listing, found bool) {
	if !s.guideLimit.allow(s.clientIP(r)) {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "Too many requests. Please wait a minute.", http.StatusTooManyRequests)
		return
	}
	list, err := s.guide.Near(r.Context(), lat, lng, 6)
	if err != nil {
		s.log.Error("guide near", "err", err)
		list = nil
	}
	if !found && len(list) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	out := nearAnswer{More: []nearMore{}}
	if len(list) > 0 && (!found || guide.Km(lat, lng, list[0].Lat, list[0].Lng) < joined.Distance) {
		c := list[0]
		list = list[1:]
		out.Guide, out.ID, out.Where = true, c.ID, c.Where()
		out.Name, out.City, out.State, out.Phone, out.Link, out.Cover = c.Name, c.City, c.State, c.Phone, c.URL, c.Photo
		out.Lat, out.Lng, out.Distance = c.Lat, c.Lng, guide.Km(lat, lng, c.Lat, c.Lng)
		if found { // the closest that can be booked comes first in the list
			out.More = append(out.More, nearMore{Card: guide.Card{Name: joined.Name, Phone: joined.Phone, URL: joined.Link + "?from=directory", Km: math.Round(joined.Distance*10) / 10}, Where: joined.Area + ", " + joined.City, Book: true})
			s.countTap(joined.ID, "view")
		}
	} else {
		out.listing = joined
		s.countTap(joined.ID, "view")
	}
	out.Distance = math.Round(out.Distance*100) / 100
	for _, c := range list {
		if len(out.More) == 5 {
			break
		}
		out.More = append(out.More, nearMore{Card: c, Where: c.Where()})
	}
	writeJSON(w, http.StatusOK, out)
}
