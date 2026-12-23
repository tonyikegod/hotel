package cloud

// The public booking page's own content (BACKLOG T26): a description,
// amenities, policies, a map link, a WhatsApp number, a cover photo and up to
// six photos for each room type. The owner edits it in the owner dashboard;
// it lives on the VPS (control.db and data/media/<tenant>/), so it works the
// same for hotels with and without their own PC.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"hms/internal/hotel"
	"hms/internal/imageutil"
)

// Photo limits. Each photo is kept in three sizes: 1600 px for the full
// view and link previews, 800 px for the cover on the page and 400 px for
// room thumbnails. A typical phone photo comes to about 400 KB for all
// three, so a hotel at the limits stays under 20 MB.
var photoBoxes = []int{1600, 800, 400}

const (
	MaxPhotoUpload       = 10 << 20
	MaxPhotosPerRoomType = 6
	MaxPhotosPerHotel    = 40
	MaxHotelPhotos       = 12 // of the hotel itself: building, lobby, pool (T121)
	MaxMediaPerHotel     = 20 << 20
)

// PublicPage is the text the owner writes for the booking page.
type PublicPage struct {
	Description string `json:"description"`
	Amenities   string `json:"amenities"` // one per line
	Policies    string `json:"policies"`
	// Rules: house rules answered "allowed" or "not_allowed" (T63).
	Rules     map[string]string `json:"rules"`
	MapURL    string            `json:"map_url"`
	WhatsApp  string            `json:"whatsapp"`
	UpdatedAt string            `json:"updated_at"`
}

// Photo is one uploaded photo.
type Photo struct {
	ID         int64  `json:"id"`
	Kind       string `json:"kind"` // cover | room | hotel
	RoomTypeID int64  `json:"room_type_id,omitempty"`
	File       string `json:"file"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	Bytes      int64  `json:"bytes"`
	Print      uint64 `json:"-"`     // fingerprint (imageutil.Seen), 0 if not yet known (T123)
	Label      string `json:"label"` // what it shows (T127), a key of photoLabels or ""
}

// photoLabels are what a photo of the hotel can be labelled as (T127), in
// the order the page shows them: the outside first.
var photoLabels = []struct{ Key, Name string }{
	{"frontage", "Frontage"}, {"reception", "Reception"}, {"lobby", "Lobby"}, {"room", "Room"}, {"bathroom", "Bathroom"},
	{"pool", "Pool"}, {"restaurant", "Restaurant"}, {"bar", "Bar"}, {"gym", "Gym"}, {"hall", "Event hall"},
	{"garden", "Garden"}, {"parking", "Parking"}, {"view", "View"},
}

// LabelName is the photo's label as the page shows it, "" for none.
func (p Photo) LabelName() string {
	for _, l := range photoLabels {
		if l.Key == p.Label {
			return l.Name
		}
	}
	return ""
}

// labelRank orders photos by label: labelled ones in photoLabels' order,
// then the rest.
func labelRank(label string) int {
	for i, l := range photoLabels {
		if l.Key == label {
			return i
		}
	}
	return len(photoLabels)
}

// setPhotoLabel labels one of the hotel's photos ("" clears it).
func (c *Control) setPhotoLabel(ctx context.Context, tenantID, id int64, label string) error {
	if label != "" && labelRank(label) == len(photoLabels) {
		return bad("choose what the photo shows from the list")
	}
	res, err := c.db.ExecContext(ctx, `UPDATE photos SET label = ? WHERE id = ? AND tenant_id = ?`, label, id, tenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return hotel.ErrNotFound
	}
	return nil
}

// Small, Medium and Large are the photo's file names under media/.
func (p Photo) Small() string  { return p.File + "-400.jpg" }
func (p Photo) Medium() string { return p.File + "-800.jpg" }
func (p Photo) Large() string  { return p.File + "-1600.jpg" }

// Size is a photo's width and height at one of its sizes, for the page's
// width and height attributes (they stop the page jumping as photos load).
func (p Photo) Size(box int) [2]int {
	w, h := p.Width, p.Height
	if w > box || h > box {
		if w >= h {
			w, h = box, (h*box+w/2)/w
		} else {
			w, h = (w*box+h/2)/h, box
		}
	}
	return [2]int{w, h}
}

// ---- control.db ----

func (c *Control) PublicPage(ctx context.Context, tenantID int64) (PublicPage, error) {
	p := PublicPage{Rules: map[string]string{}}
	var rules string
	err := c.db.QueryRowContext(ctx, `SELECT description, amenities, policies, rules, map_url, whatsapp, updated_at
		FROM public_pages WHERE tenant_id = ?`, tenantID).Scan(&p.Description, &p.Amenities, &p.Policies, &rules, &p.MapURL, &p.WhatsApp, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	if err == nil && rules != "" {
		err = json.Unmarshal([]byte(rules), &p.Rules)
	}
	return p, err
}

func (c *Control) SavePublicPage(ctx context.Context, tenantID int64, p PublicPage) error {
	rules, err := json.Marshal(p.Rules)
	if err != nil {
		return err
	}
	if p.Rules == nil {
		rules = []byte("{}")
	}
	_, err = c.db.ExecContext(ctx, `INSERT INTO public_pages (tenant_id, description, amenities, policies, rules, map_url, whatsapp, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(tenant_id) DO UPDATE SET description = excluded.description,
		amenities = excluded.amenities, policies = excluded.policies, rules = excluded.rules, map_url = excluded.map_url,
		whatsapp = excluded.whatsapp, updated_at = excluded.updated_at`,
		tenantID, p.Description, p.Amenities, p.Policies, string(rules), p.MapURL, p.WhatsApp, c.ts())
	return err
}

func (c *Control) Photos(ctx context.Context, tenantID int64) ([]Photo, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT id, kind, room_type_id, file, width, height, bytes, label FROM photos
		WHERE tenant_id = ? ORDER BY kind, room_type_id, id`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Photo{}
	for rows.Next() {
		var p Photo
		if err := rows.Scan(&p.ID, &p.Kind, &p.RoomTypeID, &p.File, &p.Width, &p.Height, &p.Bytes, &p.Label); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// addPhoto records a photo if the hotel's limits allow it. A new cover
// replaces the old one, whose file names are returned for deleting.
func (c *Control) addPhoto(ctx context.Context, tenantID int64, p Photo) (Photo, []string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return p, nil, err
	}
	defer tx.Rollback()
	var count, bytes, sameType, hotelPics int64
	var oldCover sql.NullString
	if err := tx.QueryRow(`SELECT COUNT(*), COALESCE(SUM(bytes), 0),
			COALESCE(SUM(kind = 'room' AND room_type_id = ?), 0), COALESCE(SUM(kind = 'hotel'), 0),
			(SELECT file FROM photos WHERE tenant_id = ? AND kind = 'cover')
		FROM photos WHERE tenant_id = ?`, p.RoomTypeID, tenantID, tenantID).Scan(&count, &bytes, &sameType, &hotelPics, &oldCover); err != nil {
		return p, nil, err
	}
	var oldBytes int64
	if p.Kind == "cover" && oldCover.Valid {
		tx.QueryRow(`SELECT bytes FROM photos WHERE file = ?`, oldCover.String).Scan(&oldBytes)
		count--
	}
	switch {
	case p.Kind == "room" && sameType >= MaxPhotosPerRoomType:
		return p, nil, bad("a room type can have up to %d photos; delete one first", MaxPhotosPerRoomType)
	case p.Kind == "hotel" && hotelPics >= MaxHotelPhotos:
		return p, nil, bad("the hotel can have up to %d photos of itself; delete one first", MaxHotelPhotos)
	case count >= MaxPhotosPerHotel:
		return p, nil, bad("this hotel already has %d photos, the most allowed; delete some first", MaxPhotosPerHotel)
	case bytes-oldBytes+p.Bytes > MaxMediaPerHotel:
		return p, nil, bad("this hotel's photos would use more than %d MB; delete some first", MaxMediaPerHotel>>20)
	}
	if err := sameInTx(tx, tenantID, p.Print); err != nil {
		return p, nil, err
	}
	var gone []string
	if p.Kind == "cover" && oldCover.Valid {
		if _, err := tx.Exec(`DELETE FROM photos WHERE file = ?`, oldCover.String); err != nil {
			return p, nil, err
		}
		gone = append(gone, oldCover.String)
	}
	res, err := tx.Exec(`INSERT INTO photos (tenant_id, kind, room_type_id, file, width, height, bytes, created_at, print)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, tenantID, p.Kind, p.RoomTypeID, p.File, p.Width, p.Height, p.Bytes, c.ts(), int64(p.Print))
	if err != nil {
		return p, nil, err
	}
	p.ID, _ = res.LastInsertId()
	return p, gone, tx.Commit()
}

// deletePhoto removes a photo's row and returns its file name. The hotel
// is part of the check, so one owner can't delete another hotel's photo.
func (c *Control) deletePhoto(ctx context.Context, tenantID, id int64) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var file string
	err := c.db.QueryRowContext(ctx, `SELECT file FROM photos WHERE id = ? AND tenant_id = ?`, id, tenantID).Scan(&file)
	if errors.Is(err, sql.ErrNoRows) {
		return "", hotel.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	_, err = c.db.ExecContext(ctx, `DELETE FROM photos WHERE id = ? AND tenant_id = ?`, id, tenantID)
	return file, err
}

// MediaUse is how many photos a hotel has and the disk they use.
type MediaUse struct {
	Photos int
	Bytes  int64
}

// MediaUsage is every hotel's photo use, for the admin console (rule 13).
func (c *Control) MediaUsage(ctx context.Context) (map[int64]MediaUse, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT tenant_id, COUNT(*), SUM(bytes) FROM photos GROUP BY tenant_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]MediaUse{}
	for rows.Next() {
		var id int64
		var u MediaUse
		if err := rows.Scan(&id, &u.Photos, &u.Bytes); err != nil {
			return nil, err
		}
		out[id] = u
	}
	return out, rows.Err()
}

// photoFiles is every photo file name kept for a hotel.
func (c *Control) photoFiles(ctx context.Context, tenantID int64) (map[string]bool, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT file FROM photos WHERE tenant_id = ?
		UNION SELECT photo FROM announcements WHERE tenant_id = ? AND photo != ''`, tenantID, tenantID) // T125: posts' photos too
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var f string
		if err := rows.Scan(&f); err != nil {
			return nil, err
		}
		out[f] = true
	}
	return out, rows.Err()
}

// ---- files ----

func (s *Server) mediaDir(tenantID int64) string {
	return filepath.Join(s.cfg.DataDir, "media", strconv.FormatInt(tenantID, 10))
}

var mediaName = regexp.MustCompile(`^([0-9a-f]{20})-(400|800|1600)\.jpg$`)

var photoSlot = make(chan struct{}, 1)

func newMediaName() string {
	b := make([]byte, 10)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// writeFile writes through a temporary file, so a crash never leaves half a
// photo behind under its real name.
func writeFile(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o640); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Server) removePhotoFiles(tenantID int64, files ...string) {
	for _, f := range files {
		for _, size := range []string{"-400.jpg", "-800.jpg", "-1600.jpg"} {
			os.Remove(filepath.Join(s.mediaDir(tenantID), f+size))
		}
	}
}

// savePhoto shrinks an upload into its two sizes, checks the hotel's limits
// and stores it. Nothing is left on disk if any step fails.
func (s *Server) savePhoto(ctx context.Context, t Tenant, kind string, roomTypeID int64, data []byte) (Photo, error) {
	// A very large photo (50 megapixels, the most Decode accepts) takes a
	// few hundred MB of memory while it is shrunk, so only one is processed
	// at a time on the small VPS.
	select {
	case photoSlot <- struct{}{}:
		defer func() { <-photoSlot }()
	case <-ctx.Done():
		return Photo{}, ctx.Err()
	}
	sizes, err := imageutil.Photo(data, photoBoxes...)
	if err != nil {
		return Photo{}, bad("%s", err.Error())
	}
	dir := s.mediaDir(t.ID)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return Photo{}, err
	}
	p := Photo{Kind: kind, RoomTypeID: roomTypeID, File: newMediaName(), Width: sizes[0].Width, Height: sizes[0].Height, Print: sizes[0].Print}
	// The same picture can't go on one hotel twice (T123). Older photos get
	// their fingerprint first; then the check is made again as the photo is
	// recorded, so two uploads at once can't both get in.
	if err := s.fillPrints(ctx, t.ID); err != nil {
		return Photo{}, err
	}
	if err := s.control.samePhoto(ctx, t.ID, p.Print); err != nil {
		return Photo{}, err
	}
	for i, name := range []string{p.Large(), p.Medium(), p.Small()} {
		p.Bytes += int64(len(sizes[i].JPEG))
		if err := writeFile(filepath.Join(dir, name), sizes[i].JPEG); err != nil {
			s.removePhotoFiles(t.ID, p.File)
			return Photo{}, err
		}
	}
	p, gone, err := s.control.addPhoto(ctx, t.ID, p)
	if err != nil {
		s.removePhotoFiles(t.ID, p.File)
		return Photo{}, err
	}
	s.removePhotoFiles(t.ID, gone...)
	return p, nil
}

// samePhoto says, as a plain error, if the hotel already has this picture.
func (c *Control) samePhoto(_ context.Context, tenantID int64, print uint64) error {
	return sameInTx(c.db, tenantID, print)
}

func sameInTx(tx interface {
	Query(string, ...any) (*sql.Rows, error)
}, tenantID int64, print uint64) error {
	if print == 0 {
		return nil
	}
	rows, err := tx.Query(`SELECT kind, print FROM photos WHERE tenant_id = ? AND print != 0`, tenantID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var p int64
		if err := rows.Scan(&kind, &p); err != nil {
			return err
		}
		if imageutil.SamePicture(print, uint64(p)) {
			return bad("%s", sameWhere[kind])
		}
	}
	return rows.Err()
}

var sameWhere = map[string]string{"cover": "This photo is already your cover photo.",
	"hotel": "This photo is already in Photos of the hotel.", "room": "This photo is already one of your room photos."}

// fillPrints works out the fingerprint of a hotel's photos saved before
// fingerprints were kept (T123), from their small files. A photo whose file
// can't be read keeps 0 and is simply not compared.
func (s *Server) fillPrints(ctx context.Context, tenantID int64) error {
	rows, err := s.control.db.QueryContext(ctx, `SELECT id, file FROM photos WHERE tenant_id = ? AND print = 0`, tenantID)
	if err != nil {
		return err
	}
	type todo struct {
		id   int64
		file string
	}
	var list []todo
	for rows.Next() {
		var x todo
		if err := rows.Scan(&x.id, &x.file); err != nil {
			rows.Close()
			return err
		}
		list = append(list, x)
	}
	rows.Close()
	for _, x := range list {
		b, err := os.ReadFile(filepath.Join(s.mediaDir(tenantID), Photo{File: x.file}.Small()))
		if err != nil {
			continue
		}
		img, err := imageutil.Decode(b)
		if err != nil {
			continue
		}
		if print, _ := imageutil.Seen(img); print != 0 {
			s.control.mu.Lock()
			_, err := s.control.db.ExecContext(ctx, `UPDATE photos SET print = ? WHERE id = ? AND print = 0`, int64(print), x.id)
			s.control.mu.Unlock()
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// CleanMedia removes files in a hotel's media folder that no photo uses:
// leftovers of uploads cut off by a crash or a full disk. Files younger than
// an hour are left alone, as they may belong to an upload in progress.
func (s *Server) CleanMedia(ctx context.Context, tenantID int64) (int, error) {
	keep, err := s.control.photoFiles(ctx, tenantID)
	if err != nil {
		return 0, err
	}
	entries, err := os.ReadDir(s.mediaDir(tenantID))
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || e.IsDir() || time.Since(info.ModTime()) < time.Hour {
			continue
		}
		if m := mediaName.FindStringSubmatch(e.Name()); m != nil && keep[m[1]] {
			continue
		}
		if os.Remove(filepath.Join(s.mediaDir(tenantID), e.Name())) == nil {
			removed++
		}
	}
	return removed, nil
}

// cleanAllMedia runs CleanMedia for every hotel with a media folder, once at
// start-up, from one goroutine (rule 13).
func (s *Server) cleanAllMedia(ctx context.Context) {
	entries, err := os.ReadDir(filepath.Join(s.cfg.DataDir, "media"))
	if err != nil {
		return
	}
	for _, e := range entries {
		id, err := strconv.ParseInt(e.Name(), 10, 64)
		if err != nil || !e.IsDir() {
			continue
		}
		if n, err := s.CleanMedia(ctx, id); err != nil {
			s.log.Error("clean media", "tenant", id, "err", err)
		} else if n > 0 {
			s.log.Info("removed unused photo files", "tenant", id, "files", n)
		}
	}
}

// serveMedia serves a hotel's photo. The names are random and never reused,
// so browsers may keep them for a year.
func (s *Server) serveMedia(w http.ResponseWriter, r *http.Request, t Tenant, name string) {
	if !mediaName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(filepath.Join(s.mediaDir(t.ID), name))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	io.Copy(w, f)
}

// ---- checking what the owner writes ----

func cleanPublicPage(p PublicPage) (PublicPage, error) {
	p.Description = strings.TrimSpace(p.Description)
	p.Policies = strings.TrimSpace(p.Policies)
	p.MapURL = strings.TrimSpace(p.MapURL)
	var lines []string
	for _, l := range strings.Split(p.Amenities, "\n") {
		if l = strings.TrimSpace(strings.TrimLeft(l, "-•* ")); l != "" {
			lines = append(lines, l)
		}
	}
	p.Amenities = strings.Join(lines, "\n")
	rules, err := hotel.CleanHouseRules(p.Rules)
	if err != nil {
		return p, bad("%s", err.Error())
	}
	p.Rules = rules
	switch {
	case utf8.RuneCountInString(p.Description) > 2000:
		return p, bad("keep the description under 2,000 characters")
	case len(lines) > 30:
		return p, bad("list up to 30 amenities")
	case utf8.RuneCountInString(p.Policies) > 3000:
		return p, bad("keep the policies under 3,000 characters")
	}
	for _, l := range lines {
		if utf8.RuneCountInString(l) > 60 {
			return p, bad("keep each amenity under 60 characters: %q", l)
		}
	}
	if p.MapURL != "" {
		u, err := url.Parse(p.MapURL)
		if err != nil || u.Scheme != "https" || u.Host == "" || len(p.MapURL) > 500 {
			return p, bad("the map link must be a web address starting with https://, for example from Google Maps' Share button")
		}
	}
	wa, err := whatsAppNumber(p.WhatsApp)
	if err != nil {
		return p, err
	}
	p.WhatsApp = wa
	return p, nil
}

// whatsAppNumber turns a Nigerian or international number into the digits
// wa.me needs: 0803 123 4567 and +234 803 123 4567 both become 2348031234567.
func whatsAppNumber(s string) (string, error) {
	var d strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			d.WriteRune(r)
		}
	}
	n := d.String()
	switch {
	case n == "":
		return "", nil
	case strings.HasPrefix(n, "0") && len(n) == 11:
		n = "234" + n[1:]
	}
	if len(n) < 10 || len(n) > 15 {
		return "", bad("the WhatsApp number doesn't look right; write it like 0803 123 4567")
	}
	return n, nil
}

// ---- owner dashboard API ----

// pageView is what the owner's Booking page tab shows.
type pageView struct {
	Page      PublicPage       `json:"page"`
	Cover     *Photo           `json:"cover"`
	Hotel     []Photo          `json:"hotel_photos"` // T121
	RoomTypes []roomTypePhotos `json:"room_types"`
	Orphans   []Photo          `json:"orphans"` // photos of room types that no longer exist
	Usage     map[string]int64 `json:"usage"`
	Limits    map[string]int64 `json:"limits"`
	Preview   string           `json:"preview_url"`
	MediaBase string           `json:"media_base"` // same address as the dashboard, so its CSP allows the pictures
	// T63: the words for house rules, room features and beds, and whether
	// the owner can change room details here (no hotel PC) or on the hotel PC.
	HouseRules    []hotel.Choice `json:"house_rules"`
	RoomFeatures  []hotel.Choice `json:"room_features"`
	BedTypes      []hotel.Choice `json:"bed_types"`
	RoomsEditable bool           `json:"rooms_editable"`
}

// roomTypePhotos is a room type with its photos, and its details for the
// owner to see (and change, for a hotel with no hotel PC: T63).
type roomTypePhotos struct {
	hotel.RoomType
	Photos []Photo `json:"photos"`
}

func (s *Server) buildPageView(ctx context.Context, t Tenant) (pageView, error) {
	v := pageView{Preview: s.HotelURL(t.Slug), MediaBase: "/h/" + t.Slug + "/media/", RoomTypes: []roomTypePhotos{}, Orphans: []Photo{},
		HouseRules: hotel.HouseRules, RoomFeatures: hotel.RoomFeatures, BedTypes: hotel.BedTypes, RoomsEditable: t.Mode == "cloud",
		Limits: map[string]int64{"photos": MaxPhotosPerHotel, "bytes": MaxMediaPerHotel, "per_room_type": MaxPhotosPerRoomType,
			"upload_bytes": MaxPhotoUpload, "hotel_photos": MaxHotelPhotos}, Hotel: []Photo{}}
	var err error
	if v.Page, err = s.control.PublicPage(ctx, t.ID); err != nil {
		return v, err
	}
	photos, err := s.control.Photos(ctx, t.ID)
	if err != nil {
		return v, err
	}
	h, err := s.hotelDB(t)
	if err != nil {
		return v, err
	}
	types, err := h.ListRoomTypes(ctx, false)
	if err != nil {
		return v, err
	}
	index := map[int64]int{}
	for _, rt := range types {
		index[rt.ID] = len(v.RoomTypes)
		v.RoomTypes = append(v.RoomTypes, roomTypePhotos{RoomType: rt, Photos: []Photo{}})
	}
	var bytes int64
	for _, p := range photos {
		bytes += p.Bytes
		switch i, ok := index[p.RoomTypeID]; {
		case p.Kind == "cover":
			c := p
			v.Cover = &c
		case p.Kind == "hotel":
			v.Hotel = append(v.Hotel, p)
		case ok:
			v.RoomTypes[i].Photos = append(v.RoomTypes[i].Photos, p)
		default:
			v.Orphans = append(v.Orphans, p)
		}
	}
	v.Usage = map[string]int64{"photos": int64(len(photos)), "bytes": bytes}
	return v, nil
}

func (s *Server) ownerPageGet(w http.ResponseWriter, r *http.Request, t Tenant) {
	v, err := s.buildPageView(r.Context(), t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) ownerPageSave(w http.ResponseWriter, r *http.Request, t Tenant) {
	var p PublicPage
	if err := readJSON(w, r, &p, 32<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	if p.Rules == nil { // an older dashboard that doesn't know house rules: keep them
		old, err := s.control.PublicPage(r.Context(), t.ID)
		if err != nil {
			s.writeErr(w, err)
			return
		}
		p.Rules = old.Rules
	}
	p, err := cleanPublicPage(p)
	if err == nil {
		err = s.control.SavePublicPage(r.Context(), t.ID, p)
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	s.ownerPageGet(w, r, t)
}

// ownerPhotoUpload takes the photo itself as the body:
// POST /owner/api/photos?kind=cover or ?kind=room&room_type_id=N.
func (s *Server) ownerPhotoUpload(w http.ResponseWriter, r *http.Request, t Tenant) {
	kind := r.URL.Query().Get("kind")
	roomTypeID, _ := strconv.ParseInt(r.URL.Query().Get("room_type_id"), 10, 64)
	switch {
	case kind == "cover" || kind == "hotel":
		roomTypeID = 0
	case kind == "room" && roomTypeID > 0:
		h, err := s.hotelDB(t)
		if err != nil {
			s.writeErr(w, err)
			return
		}
		types, err := h.ListRoomTypes(r.Context(), false)
		if err != nil {
			s.writeErr(w, err)
			return
		}
		found := false
		for _, rt := range types {
			found = found || rt.ID == roomTypeID
		}
		if !found {
			s.writeErr(w, bad("that room type doesn't exist"))
			return
		}
	default:
		s.writeErr(w, bad("say whether this is the cover photo, a photo of the hotel or a room type's photo"))
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxPhotoUpload))
	if err != nil {
		s.writeErr(w, bad("the photo is too large; choose one under %d MB", MaxPhotoUpload>>20))
		return
	}
	if len(data) == 0 {
		s.writeErr(w, bad("choose a photo"))
		return
	}
	if _, err := s.savePhoto(r.Context(), t, kind, roomTypeID, data); err != nil {
		s.writeErr(w, err)
		return
	}
	s.ownerPageGet(w, r, t)
}

// ownerPhotoLabel sets what a photo shows (T127).
func (s *Server) ownerPhotoLabel(w http.ResponseWriter, r *http.Request, t Tenant) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in struct {
		Label string `json:"label"`
	}
	if err := readJSON(w, r, &in, 1<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	if err := s.control.setPhotoLabel(r.Context(), t.ID, id, strings.TrimSpace(in.Label)); err != nil {
		s.writeErr(w, err)
		return
	}
	s.ownerPageGet(w, r, t)
}

func (s *Server) ownerPhotoDelete(w http.ResponseWriter, r *http.Request, t Tenant) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	file, err := s.control.deletePhoto(r.Context(), t.ID, id)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	s.removePhotoFiles(t.ID, file)
	s.ownerPageGet(w, r, t)
}
