package guide

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
)

// What guests may see. Every query here starts from this condition: reviewed
// and published, and not run by a registered hotel (that has its own page).
const live = `lifecycle='published' AND tenant_id IS NULL`

// Card is a hotel in a list: only what a list shows.
type Card struct {
	ID      int64    `json:"id"`
	Name    string   `json:"name"`
	City    string   `json:"city"`
	State   string   `json:"state"`
	Address string   `json:"address,omitempty"`
	Phone   string   `json:"phone,omitempty"`
	Photo   string   `json:"photo,omitempty"`
	Rooms   string   `json:"rooms,omitempty"` // kinds of room, from the source
	URL     string   `json:"url"`
	Has     []string `json:"has,omitempty"` // facilities, from the source
	Lat     float64  `json:"lat,omitempty"`
	Lng     float64  `json:"lng,omitempty"`
	Km      float64  `json:"km,omitempty"`
	Roughly bool     `json:"roughly,omitempty"` // the position is right to the street, not the building
	Why     []Reason `json:"why,omitempty"`     // why it answers a search
	key     string
	thin    int
}

// WhyLine is the reasons a guest sees on a result. The town and state asked
// for are left out: the address above it says them.
func (c Card) WhyLine() string {
	var say []string
	for _, r := range c.Why {
		if r.Code != WhyTown && r.Code != WhyState {
			say = append(say, r.Say)
		}
	}
	return strings.Join(say, " · ")
}

// Where is the address as people write it, without saying the town twice.
func (c Card) Where() string {
	out := strings.TrimSuffix(c.Address, ", Nigeria") // every hotel here is
	state := c.State
	if state == "FCT" { // nobody writes "Garki, FCT"
		state = "Abuja"
	}
	for _, part := range []string{c.City, state} {
		if part != "" && !strings.Contains(" "+Key(out)+" ", " "+Key(part)+" ") {
			if out != "" {
				out += ", "
			}
			out += part
		}
	}
	return out
}

// Page is one page of a list. Next and Prev are marks to ask with, not page
// numbers, so the 400th page costs the same as the first.
type Page struct {
	Hotels []Card `json:"hotels"`
	Next   string `json:"next,omitempty"`
	Prev   string `json:"prev,omitempty"`
}

// Find is what a guest asked for.
type Find struct {
	State, City, Q string
	Has            int // bits of Facilities, all of them wanted
	Known          int // how many the whole state or town has, if already counted
	After, Before  string
	Limit          int
}

// Twins says another published hotel has the same name in the same town,
// so the page's title needs more to tell them apart (T157).
func (g *Store) Twins(ctx context.Context, c Card) bool {
	if c.key == "" || c.City == "" {
		return false
	}
	var n int
	g.DB.QueryRowContext(ctx, `SELECT count(*) FROM hotels WHERE `+live+` AND name_key=? AND city=? COLLATE NOCASE AND state=? AND id!=?`, c.key, c.City, c.State, c.ID).Scan(&n)
	return n > 0
}

// A position whose address changed since is shown as roughly there: nobody
// has checked it for the address on the page.
const cardCols = `id,name,city,state,address,phone,cover,lat_e6,lng_e6,name_key,room_names,thin,facilities,CASE WHEN pin_stale THEN 'street' ELSE pin_precision END`

func scanCard(r interface{ Scan(...any) error }) (Card, error) {
	var c Card
	var lat, lng sql.NullInt64
	var bits int
	var exact string
	err := r.Scan(&c.ID, &c.Name, &c.City, &c.State, &c.Address, &c.Phone, &c.Photo, &lat, &lng, &c.key, &c.Rooms, &c.thin, &bits, &exact)
	c.Name, c.Address = guestName(c.Name), unbroken(c.Address)
	c.Has, c.Roughly = facilityNames(bits), exact == "street"
	if lat.Valid && lng.Valid {
		c.Lat, c.Lng = float64(lat.Int64)/1e6, float64(lng.Int64)/1e6
	}
	if c.Photo != "" {
		c.Photo = "/directory/photo/" + c.Photo + "-400.jpg"
	}
	c.URL = "/directory/hotel/" + strconv.FormatInt(c.ID, 10) + "/" + strings.ReplaceAll(c.key, " ", "-")
	return c, err
}

// unbroken shows an address without the marks a wrong conversion left in some
// sources: "Â 230 Azikiwe Road". The record itself is not changed.
var broken = strings.NewReplacer("Â\u00a0", " ", "Â ", " ", "â€™", "’", "â€“", "–", "\u00a0", " ")

func unbroken(s string) string {
	if !strings.ContainsAny(s, "Ââ\u00a0") {
		return s
	}
	return strings.Join(strings.Fields(broken.Replace(s)), " ")
}

func mark(c Card) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(c.thin) + " " + strconv.FormatInt(c.ID, 10) + " " + c.key))
}

func unmark(s string) ([]any, bool) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	p := strings.SplitN(string(b), " ", 3)
	if err != nil || len(p) != 3 || len(p[2]) > 400 {
		return nil, false
	}
	thin, e1 := strconv.Atoi(p[0])
	id, e2 := strconv.ParseInt(p[1], 10, 64)
	return []any{thin, p[2], id}, e1 == nil && e2 == nil
}

func clampLimit(n int) int {
	if n < 1 || n > 24 {
		return 20
	}
	return n
}

func (f Find) words() []string { return Words(f.Q) }

// place is the condition for where and with what facilities.
func (f Find) place() (string, []any) {
	w, a := live, []any{}
	if f.State != "" {
		w += ` AND state=?`
		a = append(a, f.State)
	}
	if f.City != "" {
		w += ` AND city=? COLLATE NOCASE`
		a = append(a, f.City)
	}
	if f.Has != 0 {
		w += ` AND facilities&?=?`
		a = append(a, f.Has, f.Has)
	}
	return w, a
}

// where is the condition for what was asked. Words are found through the
// full-text index; loosely also finds letters inside a word.
func (f Find) where(loosely bool) (string, []any) {
	w, a := f.place()
	words := f.words()
	if loosely {
		for _, x := range words {
			w += ` AND instr(find_key,?)>0`
			a = append(a, x)
		}
	} else if len(words) > 0 { // Key leaves only letters and digits, so the quotes are safe
		w += ` AND id IN (SELECT rowid FROM hotels_words WHERE hotels_words MATCH ?)`
		a = append(a, `"`+strings.Join(words, `"* "`)+`"*`)
	}
	return w, a
}

// List is a page of published hotels: those we can show most of come first,
// then A to Z.
func (g *Store) List(ctx context.Context, f Find) (Page, error) {
	p, err := g.list(ctx, f, false)
	if err == nil && len(p.Hotels) == 0 && f.After == "" && f.Before == "" && len(f.words()) > 0 {
		return g.list(ctx, f, true) // "court" in "Palmcourt": rare, so it may take longer
	}
	return p, err
}

func (g *Store) list(ctx context.Context, f Find, loosely bool) (Page, error) {
	f.Limit = clampLimit(f.Limit)
	w, a := f.where(loosely)
	order, back := ` ORDER BY thin,name_key,id LIMIT ?`, false
	if at, ok := unmark(f.Before); f.Before != "" && ok {
		w += ` AND (thin,name_key,id)<(?,?,?)`
		a = append(a, at...)
		order, back = ` ORDER BY thin DESC,name_key DESC,id DESC LIMIT ?`, true
	} else if at, ok := unmark(f.After); f.After != "" && ok {
		w += ` AND (thin,name_key,id)>(?,?,?)`
		a = append(a, at...)
	} else if f.After != "" || f.Before != "" {
		return Page{}, problem("that page link is broken. Start again from the first page")
	}
	rows, err := g.DB.QueryContext(ctx, `SELECT `+cardCols+` FROM hotels WHERE `+w+order, append(a, f.Limit+1)...)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()
	p := Page{Hotels: []Card{}}
	for rows.Next() {
		c, err := scanCard(rows)
		if err != nil {
			return Page{}, err
		}
		p.Hotels = append(p.Hotels, c)
	}
	more := len(p.Hotels) > f.Limit
	if more {
		p.Hotels = p.Hotels[:f.Limit]
	}
	if back {
		for i, j := 0, len(p.Hotels)-1; i < j; i, j = i+1, j-1 {
			p.Hotels[i], p.Hotels[j] = p.Hotels[j], p.Hotels[i]
		}
	}
	if n := len(p.Hotels); n > 0 {
		if more || back {
			p.Next = mark(p.Hotels[n-1])
		}
		if back && more || !back && f.After != "" {
			p.Prev = mark(p.Hotels[0])
		}
	}
	return p, rows.Err()
}

// Count is how many hotels guests can see, by state. The answer is kept until
// something public changes, and shared: callers only read it.
func (g *Store) Count(ctx context.Context) (map[string]int, error) {
	rev := g.Rev(ctx)
	g.countMu.Lock()
	defer g.countMu.Unlock()
	if g.counts != nil && g.countRev == rev {
		return g.counts, nil
	}
	rows, err := g.DB.QueryContext(ctx, `SELECT state,count(*) FROM hotels INDEXED BY hotels_state WHERE `+live+` GROUP BY state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var s string
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			return nil, err
		}
		out[s] = n
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	g.countRev, g.counts = rev, out
	return out, nil
}

// Detail is a hotel's own guide page.
type Detail struct {
	Card
	LGA, Type, Email string
	Reported         int // rooms, as a source says: not checked
	Amenities        []string
	Photos           []Shot
	RoomNames        []string   // as the source listed them: not checked, no prices
	Claim            string     // unclaimed or pending
	CanClaim         bool       // an approved mobile number is on file
	Landmarks        []Landmark // near an approved position, from our own map
}

// Shot is an approved photo. Room is empty when the source didn't say.
type Shot struct{ File, Room, Alt, Kind, Group string }

// Groups are the headings of a hotel's photos, when there are at least two.
func (d Detail) Groups() []string {
	n := map[string]int{}
	for _, p := range d.Photos {
		n[p.Group]++
	}
	var out []string
	for _, g := range []string{"Outside", "Rooms", "Facilities"} {
		if n[g] > 0 {
			out = append(out, g)
		}
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

// Get is one published hotel.
func (g *Store) Get(ctx context.Context, id int64) (Detail, error) {
	c, err := scanCard(g.DB.QueryRowContext(ctx, `SELECT `+cardCols+` FROM hotels WHERE id=? AND `+live, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Detail{}, ErrNotFound
	}
	if err != nil {
		return Detail{}, err
	}
	d := Detail{Card: c}
	var amen, reuse string
	if err := g.DB.QueryRowContext(ctx, `SELECT lga,property_type,reported_rooms,email,amenities,claim_state,reuse FROM hotels WHERE id=?`, id).Scan(&d.LGA, &d.Type, &d.Reported, &d.Email, &amen, &d.Claim, &reuse); err != nil {
		return d, err
	}
	json.Unmarshal([]byte(amen), &d.Amenities)
	d.Amenities = once(d.Amenities)
	if rows, err := g.DB.QueryContext(ctx, `SELECT name FROM observed_rooms WHERE hotel_id=? ORDER BY id LIMIT 12`, id); err == nil {
		for rows.Next() {
			var n string
			if rows.Scan(&n) == nil {
				d.RoomNames = append(d.RoomNames, n)
			}
		}
		rows.Close()
	}
	d.CanClaim = d.Claim == "unclaimed" && Mobile(d.Phone)
	if d.Lat != 0 {
		if d.Landmarks, err = g.LandmarksNear(ctx, d.Lat, d.Lng); err != nil {
			return d, err
		}
	}
	rows, err := g.DB.QueryContext(ctx, `SELECT sha256,room,category,look FROM images WHERE hotel_id=? AND status='approved' ORDER BY `+photoOrder+` LIMIT 60`, id)
	if err != nil {
		return d, err
	}
	defer rows.Close()
	had := map[string]bool{}
	for rows.Next() {
		var s Shot
		var kind, look string
		if err := rows.Scan(&s.File, &s.Room, &kind, &look); err != nil {
			return d, err
		}
		if look != "" && had[look] || len(d.Photos) == 40 {
			continue // the same picture twice
		}
		had[look] = true
		s.Kind, s.Group = KindWords[kind], kindGroup(kind)
		s.Alt = PhotoWords(s.Room, kind, d.Name, d.City, d.State)
		d.Photos = append(d.Photos, s)
	}
	return d, rows.Err()
}

// PhotoShown says whether a photo file may be sent to guests.
func (g *Store) PhotoShown(ctx context.Context, sha string) bool {
	var n int
	g.DB.QueryRowContext(ctx, `SELECT 1 FROM images i JOIN hotels h ON h.id=i.hotel_id WHERE i.sha256=? AND i.status='approved' AND h.lifecycle='published' LIMIT 1`, sha).Scan(&n)
	return n == 1
}

// Pin is a hotel on the map, or a group of them when N is more than 1.
type Pin struct {
	N       int     `json:"n"`
	Lat     float64 `json:"lat"`
	Lng     float64 `json:"lng"`
	ID      int64   `json:"id,omitempty"`
	Name    string  `json:"name,omitempty"`
	Address string  `json:"address,omitempty"`
	Phone   string  `json:"phone,omitempty"`
	URL     string  `json:"url,omitempty"`
}

// Pins is what a map view shows: at most about 200 marks whatever the zoom.
func (g *Store) Pins(ctx context.Context, west, south, east, north float64, zoom int) ([]Pin, error) {
	if !(west < east && south < north) || zoom < 1 || zoom > 20 {
		return nil, problem("that isn't a map view")
	}
	cell := int64(45e6 / math.Pow(2, float64(zoom))) // about a thumb's width on screen
	if zoom >= 16 {
		cell = 1
	}
	if wide := int64(math.Max(east-west, north-south) * 1e6 / 14); cell > 1 && cell < wide {
		cell = wide
	}
	rows, err := g.DB.QueryContext(ctx, `SELECT count(*),avg(lat_e6),avg(lng_e6),min(id) FROM hotels WHERE `+live+` AND lat_e6 IS NOT NULL AND lat_e6 BETWEEN ? AND ? AND lng_e6 BETWEEN ? AND ?
		GROUP BY lat_e6/?,lng_e6/? ORDER BY 1 DESC LIMIT 250`, int64(south*1e6), int64(north*1e6), int64(west*1e6), int64(east*1e6), cell, cell)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Pin{}
	for rows.Next() {
		var p Pin
		if err := rows.Scan(&p.N, &p.Lat, &p.Lng, &p.ID); err != nil {
			return nil, err
		}
		p.Lat, p.Lng = math.Round(p.Lat)/1e6, math.Round(p.Lng)/1e6
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	stmt, err := g.DB.PrepareContext(ctx, `SELECT `+cardCols+` FROM hotels WHERE id=?`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	for i := range out {
		if out[i].N > 1 {
			out[i].ID = 0
			continue
		}
		c, err := scanCard(stmt.QueryRowContext(ctx, out[i].ID))
		if err != nil {
			return nil, err
		}
		out[i].Name, out[i].Address, out[i].Phone, out[i].URL = c.Name, c.Address, c.Phone, c.URL
	}
	return out, nil
}

// Best is a few hotels we can show well, with a photo or rooms, for the home
// page. The choice moves on each day among the fullest few of every state, so
// it isn't always the same hotels. Like Count, it is kept until something public changes.
func (g *Store) Best(ctx context.Context) []Card {
	rev, day := g.Rev(ctx), int(g.Now().Unix()/86400)
	g.countMu.Lock()
	defer g.countMu.Unlock()
	if g.bestRev != rev || g.bestDay != day {
		var p Page
		for _, s := range States { // an A to Z list alone would be 60 hotels called "A…"
			q, err := g.list(ctx, Find{State: s, Limit: 12}, false)
			if err != nil {
				return nil
			}
			p.Hotels = append(p.Hotels, q.Hotels...)
		}
		g.best, g.bestRev, g.bestDay = nil, rev, day
		var full []Card // with a photo if any has one, else with rooms
		for _, c := range p.Hotels {
			if c.Photo != "" || c.Rooms != "" && (len(full) < 6 || full[0].Photo == "") {
				full = append(full, c)
			}
		}
		// Six from six places with six different names where there are enough:
		// first to last as strict, then looser.
		picked, names, states := map[int64]bool{}, map[string]bool{}, map[string]bool{}
		for strict := 2; strict >= 0; strict-- {
			for i := range full {
				c := full[(day*6+i)%len(full)]
				first, _, _ := strings.Cut(c.key, " ")
				if len(g.best) == 6 || picked[c.ID] || strict > 0 && names[first] || strict > 1 && states[c.State] {
					continue
				}
				picked[c.ID], names[first], states[c.State] = true, true, true
				g.best = append(g.best, c)
			}
		}
	}
	return g.best
}
