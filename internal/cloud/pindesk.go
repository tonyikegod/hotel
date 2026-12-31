package cloud

import (
	"fmt"
	"net/http"
	"os"
	"strconv"

	"hms/internal/guide"
)

// The Pin desk in the console (T145). Its map is our own map of Nigeria. Only
// a search for a place may ask the address search outside, one for each press.

type adminDo = func(super bool, path string, fn func(*http.Request, Admin, map[string]any) (any, error))

func (s *Server) pinDeskRoutes(do adminDo) {
	// The next hotel, with the map to show it on.
	do(false, "/pin-desk/next", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		state := str(in, "state")
		h, err := s.guide.DeskNext(r.Context(), a.Email, state)
		if err != nil {
			return nil, err
		}
		n, err := s.guide.DeskCounts(r.Context(), a.Email, state)
		if err != nil {
			return nil, err
		}
		out := map[string]any{"hotel": h, "counts": n, "map": s.deskMap()}
		if h != nil {
			x, _ := s.locateMap()
			if lat, lng, ok := s.guide.TownSpot(r.Context(), x, h["state"].(string), h["city"].(string)); ok {
				out["town"], out["near"] = [2]float64{lat, lng}, 14
			} else {
				for _, c := range cities { // at least its state
					if c.State == h["state"] {
						out["town"], out["near"] = [2]float64{c.Lat, c.Lng}, 10
						break
					}
				}
			}
		}
		return out, nil
	})
	// The second check (Agent D): another person looks at a building pin.
	do(false, "/second-check/next", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		p, err := s.guide.NextCheck(r.Context(), a.Email, str(in, "state"))
		if err != nil {
			return nil, err
		}
		n, err := s.guide.SecondCheckCounts(r.Context(), a.Email)
		if err != nil {
			return nil, err
		}
		return map[string]any{"pin": p, "counts": n, "map": s.deskMap()}, nil
	})
	do(false, "/second-check/{id}", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		return nil, s.guide.CheckPinAgain(r.Context(), a.Email, pathID(r), str(in, "at"), str(in, "verdict"), str(in, "note"))
	})
	do(false, "/pin-desk/{id}/place", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		la, lo, err := parsePin(fmt.Sprint(in["lat"]), fmt.Sprint(in["lng"]), str(in, "link"))
		if err != nil {
			return nil, errDeskSpot
		}
		return nil, s.guide.DeskPlace(r.Context(), a.Email, pathID(r), float64(la)/1e6, float64(lo)/1e6, str(in, "exact"), str(in, "how"))
	})
	do(false, "/pin-desk/{id}/leave", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		return nil, s.guide.DeskLeave(r.Context(), a.Email, pathID(r), str(in, "why"))
	})
	// Finds a street or a place by its words, one search for each press.
	do(false, "/pin-desk/find", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		q := clip(str(in, "q"), 160)
		if len(q) < 3 {
			return nil, guide.Problem("type a street, an area or a landmark")
		}
		hits := s.findPlaces(r.Context(), draft{State: str(in, "state"), City: str(in, "city")}, q)
		if hits == nil {
			hits = []placeHit{}
		}
		return map[string]any{"places": hits}, nil
	})
}

// errDeskSpot: the words for guests and hotels name Google Maps, whose
// positions our own reviewers may not keep.
var errDeskSpot = bad("Tap the hotel on the map, or write the position as two numbers with four decimals or more, like 6.4598, 7.5380")

// deskMap is our own map for a console screen, or nil when this server has none.
func (s *Server) deskMap() any {
	m := s.ourMap()
	if m == nil {
		return nil
	}
	return map[string]any{"squares": "/map/" + m.Version + "/", "bounds": m.Bounds(), "zoom": m.MaxZoom, "files": []string{asset("leaflet.js"), asset("protomaps-leaflet.js")}, "style": asset("leaflet.css"), "credit": os.Getenv("HMS_MAP_ATTRIBUTION")}
}

func pathID(r *http.Request) int64 {
	n, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return n
}
