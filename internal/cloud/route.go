package cloud

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// routeURL is an OSRM routing server for road directions on the map, from
// HMS_ROUTE_URL. Empty, the default, means none: the page then shows the
// straight-line distance and says so.
func routeURL() string {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("HMS_ROUTE_URL")), "/")
	if u, e := url.Parse(base); e != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	return base
}

// drivingRoute answers the road from a guest to a listed hotel. The guest's
// position is rounded to about 10 m, passed on to the routing server and
// never stored or logged here.
func (s *Server) drivingRoute(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	base := routeURL()
	if base == "" {
		http.NotFound(w, r)
		return
	}
	if !s.limiter.allow("route|" + s.clientIP(r)) {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	lat, lng, e := parsePin(r.PostFormValue("lat"), r.PostFormValue("lng"), "")
	if e != nil {
		s.writeErr(w, e)
		return
	}
	var to *listing
	for _, h := range s.current() {
		if h.Slug == r.PostFormValue("slug") {
			to = &h
			break
		}
	}
	if to == nil {
		http.NotFound(w, r)
		return
	}
	req, e := http.NewRequestWithContext(r.Context(), "GET", fmt.Sprintf("%s/route/v1/driving/%.4f,%.4f;%.6f,%.6f?overview=simplified&geometries=geojson",
		base, float64(lng)/1e6, float64(lat)/1e6, to.Lng, to.Lat), nil)
	if e != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	client := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(req)
	if e != nil { // not logged: the error holds the guest's position
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer res.Body.Close()
	var data struct {
		Code   string
		Routes []struct {
			Distance float64 // metres
			Duration float64 // seconds
			Geometry struct{ Coordinates [][2]float64 }
		}
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&data) != nil || data.Code != "Ok" || len(data.Routes) == 0 || len(data.Routes[0].Geometry.Coordinates) < 2 {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	x := data.Routes[0]
	writeJSON(w, 200, map[string]any{"meters": x.Distance, "seconds": x.Duration, "line": x.Geometry.Coordinates})
}
