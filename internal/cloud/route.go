package cloud

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// A server-configured OSRM instance can draw driving directions. The destination
// is always a published hotel pin. Do not record or cache the guest's position.
func (s *Server) drivingRoute(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	base := strings.TrimRight(os.Getenv("HMS_ROUTE_URL"), "/")
	if base == "" {
		http.NotFound(w, r)
		return
	}
	lat, lng, err := parsePin(r.PostFormValue("lat"), r.PostFormValue("lng"), "")
	if err != nil {
		http.Error(w, "Invalid location", 400)
		return
	}
	slug := r.PostFormValue("slug")
	s.directory.RLock()
	list := s.directory.list
	s.directory.RUnlock()
	for _, h := range list {
		if h.Slug != slug {
			continue
		}
		url := fmt.Sprintf("%s/route/v1/driving/%.6f,%.6f;%.6f,%.6f?overview=simplified&geometries=geojson", base, float64(lng)/1e6, float64(lat)/1e6, h.Lng, h.Lat)
		req, e := http.NewRequestWithContext(r.Context(), "GET", url, nil)
		if e != nil {
			w.WriteHeader(503)
			return
		}
		client := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		res, e := client.Do(req)
		if e != nil {
			w.WriteHeader(503)
			return
		}
		defer res.Body.Close()
		var data struct {
			Code   string
			Routes []struct {
				Distance float64 `json:"distance"`
				Duration float64 `json:"duration"`
				Geometry struct {
					Coordinates [][2]float64 `json:"coordinates"`
				} `json:"geometry"`
			}
		}
		if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&data) != nil || data.Code != "Ok" || len(data.Routes) == 0 || len(data.Routes[0].Geometry.Coordinates) < 2 {
			w.WriteHeader(502)
			return
		}
		writeJSON(w, 200, data.Routes[0])
		return
	}
	http.NotFound(w, r)
}
