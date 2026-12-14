package cloud

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
)

func privatePath(path string) bool {
	for _, prefix := range []string{"/admin", "/owner", "/staff", "/signup", "/saved", "/find", "/api", "/pay", "/calendar", "/review"} {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}
func robots(w http.ResponseWriter, base string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprint(w, "User-agent: *\nAllow: /\nSitemap: "+base+"sitemap.xml\n")
}
func (s *Server) indexable(ctx context.Context, t Tenant) bool {
	var ready bool
	return !t.Suspended && !billingSuspended(t) && s.control.db.QueryRowContext(ctx, "SELECT ready AND hidden_reason='' FROM listings WHERE tenant_id=?", t.ID).Scan(&ready) == nil && ready
}

// Orphaned photos and private room types are never advertised to search engines.
func (s *Server) publicPhotos(ctx context.Context, t Tenant) ([]Photo, error) {
	photos, e := s.control.Photos(ctx, t.ID)
	if e != nil {
		return nil, e
	}
	h, e := s.hotelDB(t)
	if e != nil {
		return nil, e
	}
	types, e := h.ListRoomTypes(ctx, true)
	if e != nil {
		return nil, e
	}
	online := map[int64]bool{}
	for _, rt := range types {
		online[rt.ID] = true
	}
	public := photos[:0]
	for _, ph := range photos {
		if ph.Kind == "cover" || online[ph.RoomTypeID] {
			public = append(public, ph)
		}
	}
	return public, nil
}

type siteURLs struct{ strings.Builder }

func (x *siteURLs) add(loc string, images ...string) {
	x.WriteString("<url><loc>" + html.EscapeString(loc) + "</loc>")
	for _, img := range images {
		if img != "" {
			x.WriteString("<image:image><image:loc>" + html.EscapeString(img) + "</image:loc></image:image>")
		}
	}
	x.WriteString("</url>\n")
}
func (x *siteURLs) send(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" xmlns:image="http://www.google.com/schemas/sitemap-image/1.1">`, x.String(), "</urlset>")
}

func (s *Server) addHotel(ctx context.Context, x *siteURLs, t Tenant) error {
	photos, e := s.publicPhotos(ctx, t)
	if e != nil {
		return e
	}
	base := s.HotelURL(t.Slug)
	var images []string
	for _, p := range photos {
		images = append(images, base+"media/"+p.Large())
	}
	x.add(base, images...)
	posts, e := s.publicPosts(ctx, t, photos)
	if e != nil {
		return e
	}
	for _, p := range posts {
		x.add(p.URL, p.Image)
	}
	return nil
}

func (s *Server) siteMap(w http.ResponseWriter, r *http.Request) {
	var x siteURLs
	base := s.cfg.PublicURL
	x.add(base + "/")
	x.add(base + "/for-hotels")
	rows, e := s.control.db.QueryContext(r.Context(), `SELECT t.id,t.slug,t.state,t.city FROM tenants t JOIN listings l ON t.id=l.tenant_id
 WHERE l.ready=1 AND l.hidden_reason='' AND t.suspended=0 AND t.billing_state!='suspended' ORDER BY t.slug`)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	var hotels []Tenant
	seen := map[string]bool{}
	for rows.Next() {
		var t Tenant
		var state string
		if e = rows.Scan(&t.ID, &t.Slug, &state, &t.City); e != nil {
			rows.Close()
			s.writeErr(w, e)
			return
		}
		hotels = append(hotels, t)
		if states[state] && t.City != "" {
			path := base + "/hotels/" + url.PathEscape(state)
			for _, u := range []string{path, path + "/" + url.PathEscape(t.City)} {
				if !seen[u] {
					x.add(u)
					seen[u] = true
				}
			}
		}
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		s.writeErr(w, e)
		return
	}
	for _, t := range hotels {
		if strings.HasPrefix(s.HotelURL(t.Slug), base+"/h/") {
			if e = s.addHotel(r.Context(), &x, t); e != nil {
				s.writeErr(w, e)
				return
			}
		} else {
			x.add(s.HotelURL(t.Slug))
		}
	}
	x.send(w)
}
