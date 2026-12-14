package cloud

// Announcements (T66): news, offers and notices a hotel's owner posts on the
// hotel's own booking page ("Christmas: 20% off weekends", "Pool closed for
// repairs until Friday"). They show only on that hotel's page, between
// optional dates, newest first.

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"hms/internal/hotel"
)

// Announcement is one notice on a hotel's page.
type Announcement struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	ShowFrom  string `json:"show_from"`  // YYYY-MM-DD or ""
	ShowUntil string `json:"show_until"` // YYYY-MM-DD or ""
	CreatedAt string `json:"created_at"`
}

// Limits on announcements.
const (
	MaxAnnouncements     = 10 // kept per hotel
	ShownAnnouncements   = 3  // on the page at once
	announcementTitleMax = 80
	announcementBodyMax  = 500
)

// Showing says whether the announcement is on the page on day (YYYY-MM-DD).
func (a Announcement) Showing(day string) bool {
	return (a.ShowFrom == "" || a.ShowFrom <= day) && (a.ShowUntil == "" || a.ShowUntil >= day)
}

func (c *Control) Announcements(ctx context.Context, tenantID int64) ([]Announcement, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT id, title, body, show_from, show_until, created_at FROM announcements
		WHERE tenant_id = ? ORDER BY id DESC LIMIT ?`, tenantID, MaxAnnouncements)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Announcement{}
	for rows.Next() {
		var a Announcement
		if err := rows.Scan(&a.ID, &a.Title, &a.Body, &a.ShowFrom, &a.ShowUntil, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func cleanAnnouncement(a Announcement) (Announcement, error) {
	a.Title, a.Body = strings.TrimSpace(a.Title), strings.TrimSpace(a.Body)
	a.ShowFrom, a.ShowUntil = strings.TrimSpace(a.ShowFrom), strings.TrimSpace(a.ShowUntil)
	switch {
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
		res, err := c.db.ExecContext(ctx, `INSERT INTO announcements (tenant_id, title, body, show_from, show_until, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, tenantID, a.Title, a.Body, a.ShowFrom, a.ShowUntil, now, now)
		if err != nil {
			return a, err
		}
		a.ID, _ = res.LastInsertId()
		a.CreatedAt = now
		return a, nil
	}
	res, err := c.db.ExecContext(ctx, `UPDATE announcements SET title = ?, body = ?, show_from = ?, show_until = ?, updated_at = ?
		WHERE id = ? AND tenant_id = ?`, a.Title, a.Body, a.ShowFrom, a.ShowUntil, now, a.ID, tenantID)
	if err != nil {
		return a, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return a, hotel.ErrNotFound
	}
	return a, nil
}

func (c *Control) DeleteAnnouncement(ctx context.Context, tenantID, id int64) error {
	res, err := c.db.ExecContext(ctx, `DELETE FROM announcements WHERE id = ? AND tenant_id = ?`, id, tenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return hotel.ErrNotFound
	}
	return nil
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
	if err := s.control.DeleteAnnouncement(r.Context(), t.ID, id); err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}
