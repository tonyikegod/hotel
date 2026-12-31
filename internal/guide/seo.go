package guide

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// What search engines are told about the guide (T77). Only pages that help
// somebody are offered: a bare name and town isn't a page worth finding, and
// thousands of them would make the whole site look poor.

// Bare says we know nothing but a name and a town: no phone, street, map
// position, photo or kinds of room.
func (c Card) Bare() bool { return c.thin == 15 }

// Facts is a state or town in numbers.
type Facts struct {
	Name              string
	N, Phones, Photos int
	Pins              int    // with a checked map position
	Has               [9]int // how many are said to have each of Facilities
	Updated           string // the last change to any of its hotels
	Towns             []Facts
}

// TownPage is how many hotels a town needs before its page is offered to
// search engines.
const TownPage = 3

// Own says a town deserves its own page: enough hotels, and not only the
// state again ("Kano, Kano").
func (f Facts) Own(state string) bool {
	return f.N >= TownPage && !strings.EqualFold(f.Name, state) && !(state == "FCT" && strings.EqualFold(f.Name, "Abuja"))
}

// Town finds a town however it is typed.
func (f Facts) Town(name string) (Facts, bool) {
	for _, t := range f.Towns {
		if strings.EqualFold(t.Name, name) {
			return t, true
		}
	}
	if key := Key(name); key != "" { // "port-harcourt", as in an address (T238)
		for _, t := range f.Towns {
			if Key(t.Name) == key {
				return t, true
			}
		}
	}
	return Facts{}, false
}

// FacilityPage is how many hotels need a facility before the list of them
// ("Hotels with a swimming pool in Lagos") is offered to search engines.
const FacilityPage = 6

// Lists says the hotels with facility i are a list worth its own page: enough
// of them, and not simply every hotel again.
func (f Facts) Lists(i int) bool { return f.Has[i] >= FacilityPage && f.Has[i] < f.N }

// TownIn is the town an address ends with, for a hotel whose town we were
// never given: "42 Umuebulu 2 Etche" is in Etche, but "12 Aba Road" says
// nothing about Aba.
func (f Facts) TownIn(address string) (best Facts, ok bool) {
	parts := strings.Split(address, ",")
	for i := len(parts) - 1; i >= 0 && !ok; i-- {
		part := " " + Key(parts[i])
		for _, t := range f.Towns {
			if k := Key(t.Name); k != "" && !strings.EqualFold(t.Name, f.Name) && strings.HasSuffix(part, " "+k) && len(k) > len(Key(best.Name)) {
				best, ok = t, true
			}
		}
	}
	return best, ok
}

// Facts is every state in numbers, with its towns, busiest first. Kept until
// something public changes, and shared: callers only read it.
func (g *Store) Facts(ctx context.Context) (map[string]Facts, error) {
	rev := g.Rev(ctx)
	g.factsMu.Lock()
	defer g.factsMu.Unlock()
	if g.facts != nil && g.factsRev == rev {
		return g.facts, nil
	}
	each := ""
	for i := range Facilities {
		each += fmt.Sprintf(",sum(facilities&%d!=0)", 1<<i)
	}
	rows, err := g.DB.QueryContext(ctx, `SELECT state,max(city),count(*),sum(phone!=''),sum(cover!=''),count(lat_e6),max(updated_at)`+each+` FROM hotels WHERE `+live+` GROUP BY state,city COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Facts{}
	for rows.Next() {
		var state string
		var t Facts
		into := []any{&state, &t.Name, &t.N, &t.Phones, &t.Photos, &t.Pins, &t.Updated}
		for i := range t.Has {
			into = append(into, &t.Has[i])
		}
		if err := rows.Scan(into...); err != nil {
			return nil, err
		}
		s := out[state]
		s.Name, s.N, s.Phones, s.Photos, s.Pins, s.Updated = state, s.N+t.N, s.Phones+t.Phones, s.Photos+t.Photos, s.Pins+t.Pins, max(s.Updated, t.Updated)
		for i, n := range t.Has {
			s.Has[i] += n
		}
		if t.Name != "" {
			s.Towns = append(s.Towns, t)
		}
		out[state] = s
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, s := range out {
		sort.Slice(s.Towns, func(i, j int) bool {
			return s.Towns[i].N > s.Towns[j].N || s.Towns[i].N == s.Towns[j].N && s.Towns[i].Name < s.Towns[j].Name
		})
	}
	g.facts, g.factsRev = out, rev
	return out, nil
}

// Link is a hotel's page for a site map.
type Link struct {
	ID                  int64
	URL, Photo, Updated string
	Photos              []string // every approved one, for the image part of the map
}

// OfferAll says whether hotels with only a name and town go to search
// engines too (T136). Nil means no, as before.
func (g *Store) offerAll() bool { return g.OfferAll != nil && g.OfferAll() }

// linkCols picks the hotels a site map offers: every published one, or only
// those with something more than a name (thin<15).
func (g *Store) linkCols() string {
	q := `SELECT ` + cardCols + `,updated_at FROM hotels WHERE ` + live
	if !g.offerAll() {
		q += ` AND thin<15`
	}
	return q
}

func (g *Store) links(ctx context.Context, query string, args ...any) ([]Link, error) {
	rows, err := g.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Link
	for rows.Next() {
		var l Link
		c, err := scanCard(also{rows, &l.Updated})
		if err != nil {
			return nil, err
		}
		l.ID, l.URL, l.Photo = c.ID, c.URL, c.Photo
		out = append(out, l)
	}
	return out, rows.Err()
}

// also reads one more column than scanCard asks for.
type also struct {
	r    interface{ Scan(...any) error }
	last any
}

func (a also) Scan(v ...any) error { return a.r.Scan(append(v, a.last)...) }

// Links are hotels' pages for the site map, 5,000 records at a time.
func (g *Store) Links(ctx context.Context, part int) ([]Link, error) {
	list, err := g.links(ctx, g.linkCols()+` AND id>? AND id<=? ORDER BY id`, part*5000, (part+1)*5000)
	if err != nil {
		return nil, err
	}
	rows, err := g.DB.QueryContext(ctx, `SELECT hotel_id,sha256 FROM images WHERE hotel_id>? AND hotel_id<=? AND status='approved' ORDER BY hotel_id,`+photoOrder, part*5000, (part+1)*5000)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	photos := map[int64][]string{}
	for rows.Next() {
		var id int64
		var sha string
		if err := rows.Scan(&id, &sha); err != nil {
			return nil, err
		}
		if len(photos[id]) < 20 { // as many as the page shows
			photos[id] = append(photos[id], "/directory/photo/"+sha+"-800.jpg")
		}
	}
	for i := range list {
		list[i].Photos = photos[list[i].ID]
	}
	return list, rows.Err()
}

// Parts is how many pieces Links has.
func (g *Store) Parts(ctx context.Context) (n int) {
	g.DB.QueryRowContext(ctx, `SELECT coalesce((max(id)-1)/5000+1,0) FROM hotels WHERE `+live).Scan(&n)
	return n
}

// PartDates is when each piece of Links last changed, so a search engine
// reads again only the pieces that did. Piece 0 also holds the states and
// towns, which change with any hotel.
func (g *Store) PartDates(ctx context.Context) map[int]string {
	out, err := keep(ctx, g, "part dates", func(ctx context.Context) (map[int]string, error) {
		out := map[int]string{}
		rows, err := g.DB.QueryContext(ctx, `SELECT (id-1)/5000,max(updated_at) FROM hotels WHERE `+live+` GROUP BY 1`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var part int
			var at string
			if err := rows.Scan(&part, &at); err != nil {
				return nil, err
			}
			out[part] = at
			out[0] = max(out[0], at)
		}
		return out, rows.Err()
	})
	if err != nil {
		return nil // no date is better than a wrong one
	}
	return out
}

// Changed is the hotels' pages that changed after a point, oldest first, so
// search engines can be told. after is the last time and id already told.
func (g *Store) Changed(ctx context.Context, after string, id int64, limit int) ([]Link, error) {
	return g.links(ctx, g.linkCols()+` AND (updated_at,id)>(?,?) ORDER BY updated_at,id LIMIT ?`, after, id, limit)
}

// Others is a few more hotels for the foot of a hotel's page: the closest
// ones when its position is checked, else the ones that follow it in its
// town or state, so every hotel is linked from its neighbours.
func (g *Store) Others(ctx context.Context, c Card) (list []Card, close bool, err error) {
	const n = 6
	if c.Lat != 0 {
		if list, err = g.Near(ctx, c.Lat, c.Lng, n+1); err != nil {
			return nil, false, err
		}
		out := []Card{}
		for _, o := range list {
			if o.ID != c.ID && o.Km <= 25 && len(out) < n {
				out = append(out, o)
			}
		}
		if len(out) > 0 {
			return out, true, nil
		}
	}
	seen := map[int64]bool{c.ID: true}
	out := []Card{}
	for _, f := range []Find{{State: c.State, City: c.City, After: mark(c)}, {State: c.State, City: c.City}, {State: c.State, After: mark(c)}} {
		f.Limit = n + 1
		p, err := g.List(ctx, f)
		if err != nil {
			return nil, false, err
		}
		for _, o := range p.Hotels {
			if !seen[o.ID] && len(out) < n {
				seen[o.ID] = true
				out = append(out, o)
			}
		}
		if len(out) >= n {
			break
		}
	}
	return out, false, nil
}

// Told is how far search engines have been told of changes; SetTold moves it
// on.
func (g *Store) Told(ctx context.Context) (after string, id int64) {
	g.DB.QueryRowContext(ctx, `SELECT at,hotel_id FROM told WHERE one=1`).Scan(&after, &id)
	return after, id
}

func (g *Store) SetTold(ctx context.Context, after string, id int64) error {
	_, err := g.DB.ExecContext(ctx, `INSERT INTO told(one,at,hotel_id) VALUES(1,?,?) ON CONFLICT(one) DO UPDATE SET at=excluded.at,hotel_id=excluded.hotel_id`, after, id)
	return err
}
