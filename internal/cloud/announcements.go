package cloud

// Announcements (T66): news, offers and notices a hotel's owner posts on the
// hotel's own booking page ("Christmas: 20% off weekends", "Pool closed for
// repairs until Friday"). They show only on that hotel's page, between
// optional dates, newest first.
//
// T125 makes them posts: each has a kind (news, offer or notice), may have
// a photo, and an urgent one ("We are closed today") shows in a band at the
// top of the page as well as with the other news.

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"hms/internal/hotel"
	"hms/internal/imageutil"
)

// Announcement is one notice on a hotel's page.
type Announcement struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	ShowFrom  string `json:"show_from"`  // YYYY-MM-DD or ""
	ShowUntil string `json:"show_until"` // YYYY-MM-DD or ""
	CreatedAt string `json:"created_at"`
	Kind      string `json:"kind"`   // news | offer | notice (T125)
	Urgent    bool   `json:"urgent"` // also in the band at the top of the page
	Photo     string `json:"photo"`  // media file name stem, "" for none
}

// postKinds are the kinds of post and what the page calls them.
var postKinds = map[string]string{"news": "News", "offer": "Offer", "notice": "Notice"}

// KindName is the post's label on the page.
func (a Announcement) KindName() string { return postKinds[a.Kind] }

// Posted is the day it was posted, YYYY-MM-DD.
func (a Announcement) Posted() string {
	if len(a.CreatedAt) >= 10 {
		return a.CreatedAt[:10]
	}
	return ""
}

// Pic is the post's photo for the page's templates, nil for none.
func (a Announcement) Pic() *Photo {
	if a.Photo == "" {
		return nil
	}
	return &Photo{File: a.Photo, Width: 1600, Height: 1000}
}

// Limits on announcements.
const (
	MaxAnnouncements     = 10 // kept per hotel
	ShownAnnouncements   = 6  // on the page at once (T125: was 3)
	announcementTitleMax = 80
	announcementBodyMax  = 500
)

// Showing says whether the announcement is on the page on day (YYYY-MM-DD).
func (a Announcement) Showing(day string) bool {
	return (a.ShowFrom == "" || a.ShowFrom <= day) && (a.ShowUntil == "" || a.ShowUntil >= day)
}

func (c *Control) Announcements(ctx context.Context, tenantID int64) ([]Announcement, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT id, title, body, show_from, show_until, created_at, kind, urgent, photo FROM announcements
		WHERE tenant_id = ? ORDER BY id DESC LIMIT ?`, tenantID, MaxAnnouncements)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Announcement{}
	for rows.Next() {
		var a Announcement
		if err := rows.Scan(&a.ID, &a.Title, &a.Body, &a.ShowFrom, &a.ShowUntil, &a.CreatedAt, &a.Kind, &a.Urgent, &a.Photo); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func cleanAnnouncement(a Announcement) (Announcement, error) {
	a.Title, a.Body = strings.TrimSpace(a.Title), strings.TrimSpace(a.Body)
	a.ShowFrom, a.ShowUntil = strings.TrimSpace(a.ShowFrom), strings.TrimSpace(a.ShowUntil)
	if a.Kind == "" {
		a.Kind = "news"
	}
	switch {
	case postKinds[a.Kind] == "":
		return a, bad("choose news, an offer or a notice")
	case a.Title == "":
		return a, bad("give the announcement a title")
	case utf8.RuneCountInString(a.Title) > announcementTitleMax:
		return a, bad("keep the title under %d characters", announcementTitleMax)
	case utf8.RuneCountInString(a.Body) > announcementBodyMax:
		return a, bad("keep the text under %d characters", announcementBodyMax)
	}
	for _, d := range []string{a.ShowFrom, a.ShowUntil} {
		if _, err := time.Parse("2006-01-02", d); d != "" && err != nil {
			return a, bad("dates look like 2026-12-24")
		}
	}
	if a.ShowFrom != "" && a.ShowUntil != "" && a.ShowUntil < a.ShowFrom {
		return a, bad("the last day is before the first day")
	}
	return a, nil
}

// SaveAnnouncement adds an announcement (ID 0) or changes one of the hotel's.
func (c *Control) SaveAnnouncement(ctx context.Context, tenantID int64, a Announcement) (Announcement, error) {
	a, err := cleanAnnouncement(a)
	if err != nil {
		return a, err
	}
	now := c.ts()
	if a.ID == 0 {
		var n int
		if err := c.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM announcements WHERE tenant_id = ?`, tenantID).Scan(&n); err != nil {
			return a, err
		}
		if n >= MaxAnnouncements {
			return a, bad("you have %d announcements: delete an old one first", n)
		}
		res, err := c.db.ExecContext(ctx, `INSERT INTO announcements (tenant_id, title, body, show_from, show_until, created_at, updated_at, kind, urgent)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, tenantID, a.Title, a.Body, a.ShowFrom, a.ShowUntil, now, now, a.Kind, a.Urgent)
		if err != nil {
			return a, err
		}
		a.ID, _ = res.LastInsertId()
		a.CreatedAt = now
		return a, nil
	}
	res, err := c.db.ExecContext(ctx, `UPDATE announcements SET title = ?, body = ?, show_from = ?, show_until = ?, updated_at = ?, kind = ?, urgent = ?
		WHERE id = ? AND tenant_id = ?`, a.Title, a.Body, a.ShowFrom, a.ShowUntil, now, a.Kind, a.Urgent, a.ID, tenantID)
	if err != nil {
		return a, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return a, hotel.ErrNotFound
	}
	return a, nil
}

// DeleteAnnouncement removes a post and gives back its photo's file stem.
func (c *Control) DeleteAnnouncement(ctx context.Context, tenantID, id int64) (string, error) {
	var photo string
	if err := c.db.QueryRowContext(ctx, `DELETE FROM announcements WHERE id = ? AND tenant_id = ? RETURNING photo`, id, tenantID).Scan(&photo); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", hotel.ErrNotFound
		}
		return "", err
	}
	return photo, nil
}

// setPostPhoto gives a post a photo ("" takes it away) and returns the old one.
func (c *Control) setPostPhoto(ctx context.Context, tenantID, id int64, photo string) (string, error) {
	var old string
	if err := c.db.QueryRowContext(ctx, `SELECT photo FROM announcements WHERE id = ? AND tenant_id = ?`, id, tenantID).Scan(&old); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", hotel.ErrNotFound
		}
		return "", err
	}
	_, err := c.db.ExecContext(ctx, `UPDATE announcements SET photo = ?, updated_at = ? WHERE id = ? AND tenant_id = ?`, photo, c.ts(), id, tenantID)
	return old, err
}

// showingAnnouncements are those on the hotel's page today, newest first.
func (s *Server) showingAnnouncements(ctx context.Context, tenantID int64) []Announcement {
	all, err := s.control.Announcements(ctx, tenantID)
	if err != nil {
		s.log.Error("announcements", "tenant", tenantID, "err", err)
		return nil
	}
	today := s.now().In(lagos()).Format("2006-01-02")
	var out []Announcement
	for _, a := range all {
		if a.Showing(today) && len(out) < ShownAnnouncements {
			out = append(out, a)
		}
	}
	return out
}

// ---- owner dashboard ----

func (s *Server) ownerAnnouncements(w http.ResponseWriter, r *http.Request, t Tenant) {
	list, err := s.control.Announcements(r.Context(), t.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"announcements": list, "max": MaxAnnouncements, "shown": ShownAnnouncements,
		"today": s.now().In(lagos()).Format("2006-01-02")})
}

func (s *Server) ownerSaveAnnouncement(w http.ResponseWriter, r *http.Request, t Tenant) {
	var a Announcement
	if err := readJSON(w, r, &a, 8<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	a, err := s.control.SaveAnnouncement(r.Context(), t.ID, a)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) ownerDeleteAnnouncement(w http.ResponseWriter, r *http.Request, t Tenant) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	photo, err := s.control.DeleteAnnouncement(r.Context(), t.ID, id)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if photo != "" {
		s.removePhotoFiles(t.ID, photo)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

// ownerPostPhoto puts a photo on a post (the body is the image), or with
// DELETE takes it off. The photo is made upright and saved in the usual
// three sizes, like the page's other photos.
func (s *Server) ownerPostPhoto(w http.ResponseWriter, r *http.Request, t Tenant) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	name := ""
	if r.Method == http.MethodPost {
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxPhotoUpload))
		if err != nil {
			s.writeErr(w, bad("choose a photo under %d MB", MaxPhotoUpload>>20))
			return
		}
		select {
		case photoSlot <- struct{}{}:
		case <-r.Context().Done():
			return
		}
		sizes, err := imageutil.Photo(data, photoBoxes...)
		<-photoSlot
		if err != nil {
			s.writeErr(w, bad("%s", err.Error()))
			return
		}
		dir := s.mediaDir(t.ID)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			s.writeErr(w, err)
			return
		}
		name = newMediaName()
		p := Photo{File: name}
		for i, f := range []string{p.Large(), p.Medium(), p.Small()} {
			if err := writeFile(filepath.Join(dir, f), sizes[i].JPEG); err != nil {
				s.removePhotoFiles(t.ID, name)
				s.writeErr(w, err)
				return
			}
		}
	}
	old, err := s.control.setPostPhoto(r.Context(), t.ID, id, name)
	if err != nil {
		if name != "" {
			s.removePhotoFiles(t.ID, name)
		}
		s.writeErr(w, err)
		return
	}
	if old != "" {
		s.removePhotoFiles(t.ID, old)
	}
	writeJSON(w, http.StatusOK, map[string]string{"photo": name})
}
