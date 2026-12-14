package cloud

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

type hotelPost struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	PhotoID   int64  `json:"photo_id"`
	Alt       string `json:"alt"`
	Published string `json:"published"`
	URL       string `json:"url"`
	Image     string `json:"image"`
}

func (s *Server) posts(ctx context.Context, t Tenant) ([]hotelPost, error) {
	rows, e := s.control.db.QueryContext(ctx, `SELECT id,title,body,coalesce(photo_id,0),photo_alt,published_at FROM hotel_posts WHERE tenant_id=? ORDER BY id DESC`, t.ID)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	list := []hotelPost{}
	for rows.Next() {
		var p hotelPost
		if e = rows.Scan(&p.ID, &p.Title, &p.Body, &p.PhotoID, &p.Alt, &p.Published); e != nil {
			return nil, e
		}
		p.URL = s.HotelURL(t.Slug) + "posts/" + strconv.FormatInt(p.ID, 10)
		list = append(list, p)
	}
	return list, rows.Err()
}

func (s *Server) ownerPosts(w http.ResponseWriter, r *http.Request, t Tenant) {
	ctx := r.Context()
	switch r.Method {
	case "POST":
		var in struct {
			Title, Body, Alt string
			PhotoID          int64 `json:"photo_id"`
		}
		if e := readJSON(w, r, &in, 24<<10); e != nil {
			s.writeErr(w, e)
			return
		}
		in.Title = strings.TrimSpace(in.Title)
		in.Body = strings.TrimSpace(in.Body)
		in.Alt = strings.TrimSpace(in.Alt)
		if in.Title == "" || in.Body == "" || utf8.RuneCountInString(in.Title) > 100 || utf8.RuneCountInString(in.Body) > 3000 || utf8.RuneCountInString(in.Alt) > 160 || in.PhotoID != 0 && in.Alt == "" {
			s.writeErr(w, bad("Enter a title, a message and a description for any selected photo"))
			return
		}
		if in.PhotoID != 0 {
			photos, e := s.publicPhotos(ctx, t)
			if e != nil {
				s.writeErr(w, e)
				return
			}
			found := false
			for _, p := range photos {
				if p.ID == in.PhotoID {
					found = true
				}
			}
			if !found {
				s.writeErr(w, bad("Choose a public photo from this hotel"))
				return
			}
		}
		res, e := s.control.db.ExecContext(ctx, `INSERT INTO hotel_posts(tenant_id,title,body,photo_id,photo_alt,published_at)
 SELECT ?,?,?,nullif(?,0),?,? WHERE (SELECT count(*) FROM hotel_posts WHERE tenant_id=?)<50 AND (?=0 OR EXISTS(SELECT 1 FROM photos WHERE tenant_id=? AND id=?))`, t.ID, in.Title, in.Body, in.PhotoID, in.Alt, stamp(s.now()), t.ID, in.PhotoID, t.ID, in.PhotoID)
		if e != nil {
			s.writeErr(w, e)
			return
		}
		if n, _ := res.RowsAffected(); n != 1 {
			s.writeErr(w, bad("Check the photo or remove an older post. You can publish 50 updates."))
			return
		}
	case "DELETE":
		res, e := s.control.db.ExecContext(ctx, "DELETE FROM hotel_posts WHERE tenant_id=? AND id=?", t.ID, r.PathValue("id"))
		if e != nil {
			s.writeErr(w, e)
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			http.NotFound(w, r)
			return
		}
	}
	list, e := s.posts(ctx, t)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	writeJSON(w, 200, list)
}

func (s *Server) publicPosts(ctx context.Context, t Tenant, photos []Photo) ([]hotelPost, error) {
	list, e := s.posts(ctx, t)
	for i, p := range list {
		for _, ph := range photos {
			if ph.ID == p.PhotoID {
				list[i].Image = s.HotelURL(t.Slug) + "media/" + ph.Large()
				break
			}
		}
	}
	return list, e
}

func (s *Server) postPage(w http.ResponseWriter, r *http.Request, t Tenant, path string) {
	if !s.indexable(r.Context(), t) {
		http.NotFound(w, r)
		return
	}
	photos, e := s.publicPhotos(r.Context(), t)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	list, e := s.publicPosts(r.Context(), t, photos)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	for _, p := range list {
		if path != "/posts/"+strconv.FormatInt(p.ID, 10) {
			continue
		}
		meta := pageMeta{Title: p.Title + " · " + t.Name, Description: summary(p.Body, 155), Canonical: p.URL, Image: p.Image}
		meta.LD = map[string]any{"@context": "https://schema.org", "@type": "BlogPosting", "headline": p.Title, "description": meta.Description, "datePublished": p.Published, "url": p.URL, "author": map[string]string{"@type": "Organization", "name": t.Name, "url": s.HotelURL(t.Slug)}}
		if p.Image != "" {
			meta.LD["image"] = p.Image
		}
		s.page(w, 200, "post", map[string]any{"Meta": meta, "Hotel": t.Name, "Base": s.HotelURL(t.Slug), "Post": p, "Text": paragraphs(p.Body)})
		return
	}
	http.NotFound(w, r)
}
