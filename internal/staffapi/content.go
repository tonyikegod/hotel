package staffapi

// T63 Part B: the booking page's photos and house rules from the staff app.
// The content itself lives on the VPS (Options.Content says how to reach
// it): directly when the app runs there, through the hotel PC's link when
// it runs at the hotel. Every route needs PermContent, and the hotel is
// always this app's own (on the VPS a staff token only works for its
// hotel; a hotel PC's link token belongs to one hotel), never one named in
// the request.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"hms/internal/hotel"
)

// PropertyContent is the booking page content the staff app may change:
// photos, their labels and the house rules. Nothing else.
type PropertyContent interface {
	// View is the screen's data (photos, room types, rules, limits) as JSON.
	View(ctx context.Context) (json.RawMessage, error)
	SaveRules(ctx context.Context, rules map[string]string) error
	// Upload adds a photo: kind is cover, hotel or room (with roomTypeID).
	Upload(ctx context.Context, kind string, roomTypeID int64, data []byte) error
	Label(ctx context.Context, id int64, label string) error
	Delete(ctx context.Context, id int64) error
	// Thumb is the small copy of one of the hotel's photos (name like
	// 0123456789abcdef0123-400.jpg).
	Thumb(ctx context.Context, name string) ([]byte, error)
}

// MaxPhotoBody caps one photo from the staff app. The app makes photos
// smaller before sending (1600 px, a few hundred KB), so this is plenty.
const MaxPhotoBody = MaxBody

// ErrOffline is what a hotel PC answers when it can't reach the VPS: the
// change was not made, and the person can try again when the internet is
// back.
var ErrOffline = &hotel.Error{Code: "offline", Msg: "Photos and house rules are kept on ghms.ng, and this computer can't reach it right now. Nothing was changed. Everything else keeps working; try again when the internet is back."}

func (a *API) contentRoutes(m *routeMux) {
	m.HandleFunc("GET /api/v1/content", a.with(hotel.PermContent, a.contentGet))
	m.HandleFunc("POST /api/v1/content/rules", a.with(hotel.PermContent, a.contentRules))
	m.HandleFunc("POST /api/v1/content/photos", a.with(hotel.PermContent, a.contentUpload))
	m.HandleFunc("POST /api/v1/content/photos/{id}/label", a.with(hotel.PermContent, a.contentLabel))
	m.HandleFunc("DELETE /api/v1/content/photos/{id}", a.with(hotel.PermContent, a.contentDelete))
	m.HandleFunc("GET /api/v1/content/thumb/{name}", a.with(hotel.PermContent, a.contentThumb))
}

func (a *API) content(w http.ResponseWriter) (PropertyContent, bool) {
	if a.o.Content == nil {
		a.fail(w, &hotel.Error{Code: "invalid", Msg: "Photos and house rules can be changed once this computer is paired with ghms.ng."})
		return nil, false
	}
	return a.o.Content, true
}

func (a *API) contentGet(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	c, ok := a.content(w)
	if !ok {
		return
	}
	v, err := c.View(r.Context())
	if err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(v)
}

func (a *API) contentRules(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	c, ok := a.content(w)
	if !ok {
		return
	}
	var in struct {
		Rules map[string]string `json:"rules"`
	}
	if err := readJSON(w, r, &in); err != nil {
		a.fail(w, err)
		return
	}
	clean, err := hotel.CleanHouseRules(in.Rules)
	if err == nil {
		err = c.SaveRules(r.Context(), clean)
	}
	if err == nil {
		a.record(r, st, "page_rules_changed", "Booking page", rulesSummary(clean))
	}
	a.ok(w, map[string]bool{"ok": true}, err)
}

// rulesSummary is "Pets: not allowed, Smoking in rooms: allowed" for the
// activity log.
func rulesSummary(rules map[string]string) string {
	var parts []string
	for _, c := range hotel.HouseRules {
		switch rules[c.Code] {
		case hotel.RuleAllowed:
			parts = append(parts, c.Label+": allowed")
		case hotel.RuleNotAllowed:
			parts = append(parts, c.Label+": not allowed")
		}
	}
	if len(parts) == 0 {
		return "no rules shown"
	}
	return strings.Join(parts, ", ")
}

func (a *API) contentUpload(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	c, ok := a.content(w)
	if !ok {
		return
	}
	kind := r.URL.Query().Get("kind")
	roomTypeID, _ := strconv.ParseInt(r.URL.Query().Get("room_type_id"), 10, 64)
	if kind != "cover" && kind != "hotel" && !(kind == "room" && roomTypeID > 0) {
		a.fail(w, &hotel.Error{Code: "invalid", Msg: "say whether this is the cover photo, a photo of the hotel or a room type's photo"})
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxPhotoBody))
	if err != nil {
		a.fail(w, &hotel.Error{Code: "invalid", Msg: "the photo is too large; choose a smaller one"})
		return
	}
	if len(data) == 0 {
		a.fail(w, &hotel.Error{Code: "invalid", Msg: "choose a photo"})
		return
	}
	err = c.Upload(r.Context(), kind, roomTypeID, data)
	if err == nil {
		what := map[string]string{"cover": "cover photo", "hotel": "photo of the hotel", "room": "room photo"}[kind]
		a.record(r, st, "page_photo_added", "Booking page", what)
	}
	a.ok(w, map[string]bool{"ok": true}, err)
}

func (a *API) contentLabel(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	c, ok := a.content(w)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in struct {
		Label string `json:"label"`
	}
	if err := readJSON(w, r, &in); err != nil {
		a.fail(w, err)
		return
	}
	err := c.Label(r.Context(), id, in.Label)
	if err == nil {
		a.record(r, st, "page_photo_labelled", "Booking page", "photo "+strconv.FormatInt(id, 10)+": "+orNone(in.Label))
	}
	a.ok(w, map[string]bool{"ok": true}, err)
}

func (a *API) contentDelete(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	c, ok := a.content(w)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	err := c.Delete(r.Context(), id)
	if err == nil {
		a.record(r, st, "page_photo_removed", "Booking page", "photo "+strconv.FormatInt(id, 10))
	}
	a.ok(w, map[string]bool{"ok": true}, err)
}

func (a *API) contentThumb(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	c, ok := a.content(w)
	if !ok {
		return
	}
	b, err := c.Thumb(r.Context(), r.PathValue("name"))
	if err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(b)
}

func orNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return "no label"
	}
	return s
}
