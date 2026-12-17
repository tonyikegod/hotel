package guide

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
)

// What guests may see. Every query here starts from this condition: reviewed
// and published, and not run by a registered hotel (that has its own page).
const live = `lifecycle='published' AND tenant_id IS NULL`

// Card is a hotel in a list: only what a list shows.
type Card struct {
	ID      int64   `json:"id"`
	Name    string  `json:"name"`
	City    string  `json:"city"`
	State   string  `json:"state"`
	Address string  `json:"address,omitempty"`
	Phone   string  `json:"phone,omitempty"`
	Photo   string  `json:"photo,omitempty"`
	URL     string  `json:"url"`
	Lat     float64 `json:"lat,omitempty"`
	Lng     float64 `json:"lng,omitempty"`
	Km      float64 `json:"km,omitempty"`
	key     string
}

// Where is the address as people write it, without saying the town twice.
func (c Card) Where() string {
	out := c.Address
	for _, part := range []string{c.City, c.State} {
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
	After, Before  string
	Limit          int
}

const cardCols = `id,name,city,state,address,phone,cover,lat_e6,lng_e6,name_key`

func scanCard(r interface{ Scan(...any) error }) (Card, error) {
	var c Card
	var lat, lng sql.NullInt64
	err := r.Scan(&c.ID, &c.Name, &c.City, &c.State, &c.Address, &c.Phone, &c.Photo, &lat, &lng, &c.key)
	if lat.Valid && lng.Valid {
		c.Lat, c.Lng = float64(lat.Int64)/1e6, float64(lng.Int64)/1e6
	}
	if c.Photo != "" {
		c.Photo = "/directory/photo/" + c.Photo + "-400.jpg"
	}
	c.URL = "/directory/hotel/" + strconv.FormatInt(c.ID, 10) + "/" + strings.ReplaceAll(c.key, " ", "-")
	return c, err
}

func mark(c Card) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(c.ID, 10) + " " + c.key))
}

func unmark(s string) (string, int64, bool) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	id, key, ok := strings.Cut(string(b), " ")
	n, e := strconv.ParseInt(id, 10, 64)
	return key, n, err == nil && e == nil && ok && len(key) <= 400
}

func clampLimit(n int) int {
	if n < 1 || n > 24 {
		return 20
	}
	return n
}

func (f Find) where() (string, []any) {
	w, a := live, []any{}
	if f.State != "" {
		w += ` AND state=?`
		a = append(a, f.State)
	}
	if f.City != "" {
		w += ` AND city=? COLLATE NOCASE`
		a = append(a, f.City)
	}
	for i, word := range strings.Fields(Key(f.Q)) {
		if i == 6 {
			break
		}
		if word == "hotel" || word == "hotels" || word == "in" || word == "the" {
			continue
		}
		w += ` AND instr(find_key,?)>0`
		a = append(a, word)
	}
	return w, a
}

// List is a page of published hotels, A to Z.
func (g *Store) List(ctx context.Context, f Find) (Page, error) {
	f.Limit = clampLimit(f.Limit)
	w, a := f.where()
	order, back := ` ORDER BY name_key,id LIMIT ?`, false
	if key, id, ok := unmark(f.Before); f.Before != "" && ok {
		w += ` AND (name_key,id)<(?,?)`
		a = append(a, key, id)
		order, back = ` ORDER BY name_key DESC,id DESC LIMIT ?`, true
	} else if key, id, ok := unmark(f.After); f.After != "" && ok {
		w += ` AND (name_key,id)>(?,?)`
		a = append(a, key, id)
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

// Count is how many hotels guests can see, by state.
func (g *Store) Count(ctx context.Context) (map[string]int, error) {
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
	return out, rows.Err()
}

// Cities lists a state's towns with published hotels, busiest first.
func (g *Store) Cities(ctx context.Context, state string) ([]string, error) {
	rows, err := g.DB.QueryContext(ctx, `SELECT city FROM hotels WHERE `+live+` AND state=? AND city!='' GROUP BY city COLLATE NOCASE ORDER BY count(*) DESC,city LIMIT 40`, state)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Detail is a hotel's own guide page.
type Detail struct {
	Card
	LGA, Type, Email string
	Amenities        []string
	Photos           []Shot
	Claim            string // unclaimed or pending
	CanClaim         bool   // an approved mobile number is on file
}

// Shot is an approved photo. Room is empty when the source didn't say.
type Shot struct{ File, Room string }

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
	if err := g.DB.QueryRowContext(ctx, `SELECT lga,property_type,email,amenities,claim_state,reuse FROM hotels WHERE id=?`, id).Scan(&d.LGA, &d.Type, &d.Email, &amen, &d.Claim, &reuse); err != nil {
		return d, err
	}
	json.Unmarshal([]byte(amen), &d.Amenities)
	d.CanClaim = d.Claim == "unclaimed" && Mobile(d.Phone)
	rows, err := g.DB.QueryContext(ctx, `SELECT sha256,room FROM images WHERE hotel_id=? AND status='approved' ORDER BY id LIMIT 12`, id)
	if err != nil {
		return d, err
	}
	defer rows.Close()
	for rows.Next() {
		var s Shot
		if err := rows.Scan(&s.File, &s.Room); err != nil {
			return d, err
		}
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

// Near is the published hotels closest to a point, in a straight line. It
// looks in a small box first, so a busy city never reads the whole country.
func (g *Store) Near(ctx context.Context, lat, lng float64, limit int) ([]Card, error) {
	limit = clampLimit(limit)
	for _, km := range []float64{5, 25, 100, 400, 2500} {
		up := km / 111.2
		side := up / math.Max(.2, math.Cos(lat*math.Pi/180))
		rows, err := g.DB.QueryContext(ctx, `SELECT `+cardCols+` FROM hotels WHERE `+live+` AND lat_e6 IS NOT NULL AND lat_e6 BETWEEN ? AND ? AND lng_e6 BETWEEN ? AND ?`,
			int64((lat-up)*1e6), int64((lat+up)*1e6), int64((lng-side)*1e6), int64((lng+side)*1e6))
		if err != nil {
			return nil, err
		}
		out := []Card{}
		for rows.Next() {
			c, err := scanCard(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			if c.Km = Km(lat, lng, c.Lat, c.Lng); c.Km <= km {
				out = append(out, c)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		if len(out) >= limit || km == 2500 {
			sort.Slice(out, func(i, j int) bool { return out[i].Km < out[j].Km })
			for i := range out {
				out[i].Km = math.Round(out[i].Km*10) / 10
			}
			return out[:min(limit, len(out))], nil
		}
	}
	return nil, nil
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

// Links are published hotels' addresses for the site map, 5,000 at a time.
func (g *Store) Links(ctx context.Context, part int) ([]string, error) {
	rows, err := g.DB.QueryContext(ctx, `SELECT `+cardCols+` FROM hotels WHERE `+live+` AND id>? AND id<=? ORDER BY id`, part*5000, (part+1)*5000)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		c, err := scanCard(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c.URL)
	}
	return out, rows.Err()
}

// Parts is how many pieces Links has.
func (g *Store) Parts(ctx context.Context) (n int) {
	g.DB.QueryRowContext(ctx, `SELECT coalesce((max(id)-1)/5000+1,0) FROM hotels WHERE `+live).Scan(&n)
	return n
}
