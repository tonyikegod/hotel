package cloud

// T63 Part B: the hotel's own staff (the hotel admin, or anyone given the
// "content.manage" permission) look after the booking page's photos and
// house rules from the staff app, not only the owner from the dashboard.
//
// Photos and house rules live here on the VPS, in control.db and
// data/media/<tenant>/, because that is where the public page is served.
// So:
//   - a hotel with no hotel PC: the staff app runs here and calls these
//     functions directly (staffContent);
//   - a hotel with a hotel PC: the staff app runs at the hotel, and its
//     server forwards each change here over /edge/v1/content/… with its
//     own token (edgeContent… below). With no internet the screen says so;
//     nothing is queued or promised, and the rest of the app keeps working.
//
// Both use the same checks as the owner dashboard (savePhoto: decode,
// size, count and duplicate limits; CleanHouseRules), and staff can change
// only photos, their labels and the house rules: never prices, rooms,
// descriptions, contact details or anything about money.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"hms/internal/hotel"
	"hms/internal/staffapi"
)

// contentView is what the staff app's "Booking page" screen shows.
type contentView struct {
	Cover       *Photo            `json:"cover"`
	Hotel       []Photo           `json:"hotel_photos"`
	RoomTypes   []contentRoom     `json:"room_types"`
	Rules       map[string]string `json:"rules"`
	RuleChoices []hotel.Choice    `json:"rule_choices"`
	Labels      []contentLabel    `json:"labels"`
	Usage       map[string]int64  `json:"usage"`
	Limits      map[string]int64  `json:"limits"`
	Preview     string            `json:"preview_url"`
	UpdatedAt   string            `json:"updated_at"`
}

type contentRoom struct {
	ID     int64   `json:"id"`
	Name   string  `json:"name"`
	Photos []Photo `json:"photos"`
}

type contentLabel struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

func (s *Server) contentView(ctx context.Context, t Tenant) (contentView, error) {
	pv, err := s.buildPageView(ctx, t)
	if err != nil {
		return contentView{}, err
	}
	v := contentView{Cover: pv.Cover, Hotel: pv.Hotel, RoomTypes: []contentRoom{}, Rules: pv.Page.Rules,
		RuleChoices: hotel.HouseRules, Usage: pv.Usage, Limits: pv.Limits, Preview: pv.Preview, UpdatedAt: pv.Page.UpdatedAt}
	if v.Rules == nil {
		v.Rules = map[string]string{}
	}
	for _, rt := range pv.RoomTypes {
		v.RoomTypes = append(v.RoomTypes, contentRoom{ID: rt.ID, Name: rt.Name, Photos: rt.Photos})
	}
	for _, l := range photoLabels {
		v.Labels = append(v.Labels, contentLabel{l.Key, l.Name})
	}
	return v, nil
}

// photoTarget checks where a new photo goes: the cover, the hotel's own
// photos, or one of this hotel's room types.
func (s *Server) photoTarget(ctx context.Context, t Tenant, kind string, roomTypeID int64) (int64, error) {
	switch {
	case kind == "cover" || kind == "hotel":
		return 0, nil
	case kind == "room" && roomTypeID > 0:
		h, err := s.hotelDB(t)
		if err != nil {
			return 0, err
		}
		types, err := h.ListRoomTypes(ctx, false)
		if err != nil {
			return 0, err
		}
		for _, rt := range types {
			if rt.ID == roomTypeID {
				return roomTypeID, nil
			}
		}
		return 0, bad("that room type doesn't exist")
	}
	return 0, bad("say whether this is the cover photo, a photo of the hotel or a room type's photo")
}

func (s *Server) contentUpload(ctx context.Context, t Tenant, kind string, roomTypeID int64, data []byte) (Photo, error) {
	if len(data) == 0 {
		return Photo{}, bad("choose a photo")
	}
	id, err := s.photoTarget(ctx, t, kind, roomTypeID)
	if err != nil {
		return Photo{}, err
	}
	return s.savePhoto(ctx, t, kind, id, data)
}

func (s *Server) contentRules(ctx context.Context, t Tenant, rules map[string]string) error {
	clean, err := hotel.CleanHouseRules(rules)
	if err != nil {
		return bad("%s", err.Error())
	}
	return s.control.SavePageRules(ctx, t.ID, clean)
}

func (s *Server) contentDelete(ctx context.Context, t Tenant, id int64) error {
	file, err := s.control.deletePhoto(ctx, t.ID, id)
	if err != nil {
		return err
	}
	s.removePhotoFiles(t.ID, file)
	return nil
}

// thumbName is the only kind of file the staff app may ask for: a small
// copy of one of the hotel's own photos (no paths, no other sizes).
var thumbName = regexp.MustCompile(`^[0-9a-f]{20}-400\.jpg$`)

// contentThumb reads the small copy of one of this hotel's photos, for the
// staff screen. The file must be a photo the hotel has now.
func (s *Server) contentThumb(ctx context.Context, t Tenant, name string) ([]byte, error) {
	if !thumbName.MatchString(name) {
		return nil, hotel.ErrNotFound
	}
	files, err := s.control.photoFiles(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	if !files[strings.TrimSuffix(name, "-400.jpg")] {
		return nil, hotel.ErrNotFound
	}
	return readSmall(s.mediaDir(t.ID), name)
}

// staffContent is the staff app's way to the booking page content for a
// hotel with no hotel PC (the staff app runs here).
type staffContent struct {
	s  *Server
	id int64
}

var _ staffapi.PropertyContent = staffContent{}

func (c staffContent) tenant(ctx context.Context) (Tenant, error) {
	return c.s.control.TenantByID(ctx, c.id)
}

func (c staffContent) View(ctx context.Context) (json.RawMessage, error) {
	t, err := c.tenant(ctx)
	if err != nil {
		return nil, err
	}
	v, err := c.s.contentView(ctx, t)
	if err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

func (c staffContent) SaveRules(ctx context.Context, rules map[string]string) error {
	t, err := c.tenant(ctx)
	if err != nil {
		return err
	}
	return c.s.contentRules(ctx, t, rules)
}

func (c staffContent) Upload(ctx context.Context, kind string, roomTypeID int64, data []byte) error {
	t, err := c.tenant(ctx)
	if err != nil {
		return err
	}
	_, err = c.s.contentUpload(ctx, t, kind, roomTypeID, data)
	return err
}

func (c staffContent) Label(ctx context.Context, id int64, label string) error {
	return c.s.control.setPhotoLabel(ctx, c.id, id, strings.TrimSpace(label))
}

func (c staffContent) Delete(ctx context.Context, id int64) error {
	t, err := c.tenant(ctx)
	if err != nil {
		return err
	}
	return c.s.contentDelete(ctx, t, id)
}

func (c staffContent) Thumb(ctx context.Context, name string) ([]byte, error) {
	t, err := c.tenant(ctx)
	if err != nil {
		return nil, err
	}
	return c.s.contentThumb(ctx, t, name)
}

// ---- the same for a hotel PC, over /edge/v1/content (edgeAuth: the hotel
// comes from the PC's token, never from the request) ----

func (s *Server) edgeContentRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /edge/v1/content", s.edgeAuth(func(w http.ResponseWriter, r *http.Request, t Tenant) {
		v, err := s.contentView(r.Context(), t)
		s.reply(w, v, err)
	}))
	m.HandleFunc("POST /edge/v1/content/rules", s.edgeAuth(func(w http.ResponseWriter, r *http.Request, t Tenant) {
		var in struct {
			Rules map[string]string `json:"rules"`
		}
		if err := readJSON(w, r, &in, 8<<10); err != nil {
			s.writeErr(w, err)
			return
		}
		s.reply(w, map[string]bool{"ok": true}, s.contentRules(r.Context(), t, in.Rules))
	}))
	m.HandleFunc("POST /edge/v1/content/photos", s.edgeAuth(func(w http.ResponseWriter, r *http.Request, t Tenant) {
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxPhotoUpload))
		if err != nil {
			s.writeErr(w, bad("the photo is too large; choose one under %d MB", MaxPhotoUpload>>20))
			return
		}
		roomTypeID, _ := strconv.ParseInt(r.URL.Query().Get("room_type_id"), 10, 64)
		_, err = s.contentUpload(r.Context(), t, r.URL.Query().Get("kind"), roomTypeID, data)
		s.reply(w, map[string]bool{"ok": true}, err)
	}))
	m.HandleFunc("POST /edge/v1/content/photos/{id}/label", s.edgeAuth(func(w http.ResponseWriter, r *http.Request, t Tenant) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		var in struct {
			Label string `json:"label"`
		}
		if err := readJSON(w, r, &in, 1<<10); err != nil {
			s.writeErr(w, err)
			return
		}
		s.reply(w, map[string]bool{"ok": true}, s.control.setPhotoLabel(r.Context(), t.ID, id, strings.TrimSpace(in.Label)))
	}))
	m.HandleFunc("DELETE /edge/v1/content/photos/{id}", s.edgeAuth(func(w http.ResponseWriter, r *http.Request, t Tenant) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		s.reply(w, map[string]bool{"ok": true}, s.contentDelete(r.Context(), t, id))
	}))
	m.HandleFunc("GET /edge/v1/content/thumb/{name}", s.edgeAuth(func(w http.ResponseWriter, r *http.Request, t Tenant) {
		b, err := s.contentThumb(r.Context(), t, r.PathValue("name"))
		if err != nil {
			s.writeErr(w, err)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "private, max-age=3600")
		w.Write(b)
	}))
}

func (s *Server) reply(w http.ResponseWriter, v any, err error) {
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// readSmall reads a small photo file (a few tens of KB), refusing anything
// unexpectedly large.
func readSmall(dir, name string) ([]byte, error) {
	f, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return nil, hotel.ErrNotFound
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 2<<20))
	if err != nil {
		return nil, err
	}
	return b, nil
}

// SavePageRules changes only the house rules on a hotel's booking page, so
// a staff change can't undo something the owner saved at the same moment
// (and the reverse: the owner's save keeps rules it was sent).
func (c *Control) SavePageRules(ctx context.Context, tenantID int64, rules map[string]string) error {
	b, err := json.Marshal(rules)
	if err != nil {
		return err
	}
	_, err = c.db.ExecContext(ctx, `INSERT INTO public_pages (tenant_id, description, amenities, policies, rules, map_url, whatsapp, updated_at)
		VALUES (?, '', '', '', ?, '', '', ?) ON CONFLICT(tenant_id) DO UPDATE SET rules = excluded.rules, updated_at = excluded.updated_at`,
		tenantID, string(b), c.ts())
	return err
}
