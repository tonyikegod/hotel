package guide

import (
	"context"
	"database/sql"
	"math"
	"slices"
	"sort"
	"strings"
)

// Places nobody's hotel has written down (#278). Search knows a town because
// hotels say they are in it. Somebody who asks for Ekpoma or Trans-Ekulu,
// where we list none, used to be told to check the spelling, or was shown
// hotels whose names only look like it. The map on this server knows those
// places, so the page can say where it is and which towns with hotels are
// close. It never calls a hotel "in" a place the hotel doesn't name, and a
// place's middle is never the position of a hotel.

// Ground is a place of the map somebody asked for.
type Ground struct {
	Name     string
	Kind     string // "Town", "Neighbourhood", "Airport"
	State    string // "" when the map can't say which state it is in
	LGA      string
	Lat, Lng float64
	Area     bool       // a town or a part of one, not a landmark
	Meant    bool       // the spelling was put right
	Near     []NearTown // the closest towns where we list hotels
	Which    []Ground   // several places have the name: nobody chooses for them
	Beside   string     // the closest big town, when no state is sure: "Benin City, Edo"
	Away     bool       // not in the state asked for; Which says where it is
}

// Where is the place in words.
func (g Ground) Where() string {
	s := g.State
	if s == "FCT" {
		s = "Abuja"
	}
	if g.LGA != "" && s != "" && Key(g.LGA) != Key(g.Name) {
		return g.LGA + ", " + s
	}
	return s
}

// NearTown is a town with hotels, and how far its middle is in a straight line.
type NearTown struct {
	State, Name string
	N           int
	Km          float64
}

// WhichArea says which state and local government area a point is in, from
// real borders. ok is false when the borders can't say for sure.
type WhichArea func(ctx context.Context, lat, lng float64) (state, lga string, ok bool)

// MoreNames gives points of a bigger list of settlements that have a name.
type MoreNames func(ctx context.Context, key string) []MapPlace

type landSpot struct {
	name, kind string
	lat, lng   int32
	area       bool
}

// land is every named place of the map by its name, without spaces: "Trans-
// Ekulu", "Trans Ekulu" and "Transekulu" are one. About 100 bytes a place.
type land struct {
	read string // which reading of the map
	at   map[string][]landSpot
	keys [26][]string // by first letter, for a slip of the finger
	// The names that begin with some words: "Ogui" is how people say Ogui New
	// Layout. Only parts of towns and towns, by their own first words.
	begin map[string][]string
}

func landKey(s string) string { return strings.Join(plain(s), "") }

func (g *Store) land(ctx context.Context) (*land, error) {
	var read string
	if err := g.DB.QueryRowContext(ctx, `SELECT version||'|'||places||'|'||at FROM map_read`).Scan(&read); err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	g.landMu.Lock()
	defer g.landMu.Unlock()
	if g.lands != nil && g.lands.read == read && read != "" {
		return g.lands, nil
	}
	rows, err := g.DB.QueryContext(ctx, `SELECT name,kind,hotel,lat_e6,lng_e6 FROM map_places WHERE hotel IN (0,2,3) ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	l := &land{read: read, at: map[string][]landSpot{}, begin: map[string][]string{}}
	for rows.Next() {
		var s landSpot
		var hotel int
		if err := rows.Scan(&s.name, &s.kind, &hotel, &s.lat, &s.lng); err != nil {
			return nil, err
		}
		k := landKey(s.name)
		if len(k) < 3 || plainKinds[k] {
			continue
		}
		s.area = hotel == 2
		if len(l.at[k]) == 0 && k[0] >= 'a' && k[0] <= 'z' {
			l.keys[k[0]-'a'] = append(l.keys[k[0]-'a'], k)
		}
		if w := plain(s.name); s.area && s.kind != "village" && len(l.at[k]) == 0 {
			for n := 1; n < len(w); n++ {
				if b := strings.Join(w[:n], ""); len(b) > 3 && !into[w[n-1]] && !plainKinds[b] && !quiet[b] {
					l.begin[b] = append(l.begin[b], k)
				}
			}
		}
		l.at[k] = append(l.at[k], s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	g.lands = l
	return l, nil
}

// real says whether the map has a place with this name. Search then doesn't "put right" a real place into another one.
func (l *land) real(words []string) bool {
	if l == nil {
		return false
	}
	k := strings.Join(words, "")
	return len(l.begin[k]) > 0 || slices.ContainsFunc(l.at[k], func(s landSpot) bool { return s.area })
}

// slipped is the one name of an area closest to what was typed.
func (l *land) slipped(k string) string {
	if len(k) < 6 || k[0] < 'a' || k[0] > 'z' {
		return ""
	}
	most := 1
	if len(k) > 8 {
		most = 2
	}
	best, at, same := "", most+1, false
	for _, x := range l.keys[k[0]-'a'] {
		if d := len(x) - len(k); d > most || d < -most || !l.at[x][0].area {
			continue
		}
		if d := slip(k, x, most); d < at {
			best, at, same = x, d, false
		} else if d == at && d <= most {
			same = true
		}
	}
	if same {
		return "" // two places are as close: don't guess
	}
	return best
}

// BesidePlace says whether a question asks for what is near somewhere.
func BesidePlace(q string, p Plan) bool {
	words, _, beside := asksPlace(q, p)
	return beside && len(words) > 0 && !p.Near
}

// asksPlace gives the place's words when a question asks for a place: words
// after "in", "near" and so on, or nothing but the words themselves. whole has
// the town or state too, which may be part of the name: "Katsina-Ala".
func asksPlace(q string, p Plan) (words, whole []string, beside bool) {
	w := plain(q)
	at := -1
	for i, x := range w {
		if into[x] && x != "for" || besideWords[x] {
			at, beside = i, besideWords[x] && x != "around"
		}
	}
	placed := map[string]bool{}
	for _, x := range p.either {
		placed[x] = true
	}
	for i, x := range w {
		switch {
		case i > at && at >= 0 && quiet[x] && i > at+1: // "Ago-Are"
			whole = append(whole, x)
		case i == at || quiet[x] || x == "close" || chat[x] && at >= 0 && i < at:
		case i < at: // "Royal Hotel in Ekpoma" asks for a hotel
			return nil, nil, false
		case placeEnds[x] && i == len(w)-1 && len(words) > 0:
		default:
			whole = append(whole, x)
			if !placed[x] {
				words = append(words, x)
			}
		}
	}
	if at < 0 && slices.ContainsFunc(w, func(x string) bool { return kindWords[x] }) {
		return nil, nil, false // "Ekulu Lodge" is a name
	}
	return words, whole, beside
}

// Ground finds the place a question asks for, when search itself found no
// hotel that names it. which may be nil: then no state is claimed unless the
// closest big town leaves no doubt.
func (g *Store) Ground(ctx context.Context, q string, l Listing, which WhichArea, more MoreNames, spot func(state, town string) (lat, lng float64, ok bool)) (*Ground, error) {
	p := l.Plan
	if p.Near || p.Inside.What != "" && l.Total > 0 || p.Clash != "" || len(l.Choices) > 0 || l.Clash != "" {
		return nil, nil
	}
	words, whole, beside := asksPlace(q, p)
	if len(words) == 0 || len(whole) > 6 {
		return nil, nil
	}
	land, err := g.land(ctx)
	if err != nil {
		return nil, err
	}
	// The longest name the map has: "Nasarawa Egon Nasarawa" is Nasarawa Egon.
	state, k := p.State, strings.Join(words, "")
	for n := len(whole); n > 0; n-- {
		if x := strings.Join(whole[:n], ""); len(land.at[x]) > 0 {
			if k = x; n == len(whole) {
				state = ""
			}
			break
		}
		if !slices.Contains(p.either, whole[n-1]) {
			break
		}
	}
	if len(land.at[k]) == 0 {
		k = strings.TrimSuffix(k, "busstop")
	}
	if len(k) < 3 || plainKinds[k] {
		return nil, nil
	}
	if l.Total > 0 && !l.Close {
		// Hotels were found, but only by words that look like it: "Kware" is a
		// town in Sokoto, not Kwara.
		f, err := g.finder(ctx)
		if err != nil {
			return nil, err
		}
		known := true
		for _, x := range words {
			no, ok := f.words[x]
			known = known && ok && !f.glued[no]
		}
		if known || len(land.at[k])+len(land.begin[k]) == 0 {
			return nil, nil
		}
	}
	var all []landSpot
	meant := false
	look := func(k string) {
		all = append([]landSpot{}, land.at[k]...)
		if more != nil {
			for _, x := range more(ctx, k) {
				all = append(all, landSpot{x.Name, x.Kind, int32(math.Round(x.Lat * 1e6)), int32(math.Round(x.Lng * 1e6)), true})
			}
		}
	}
	look(k)
	if len(all) == 0 && len(land.begin[k]) <= 8 {
		for _, x := range land.begin[k] {
			all = append(all, land.at[x]...)
		}
	}
	if len(all) == 0 {
		if r := land.slipped(k); r != "" {
			look(r)
			meant = true
		}
	}
	if len(all) == 0 {
		return nil, nil
	}
	// "in Warri" is never the airport; "near" may be either.
	if areas := slices.DeleteFunc(slices.Clone(all), func(s landSpot) bool { return !s.area }); len(areas) > 0 {
		all = areas
	} else if !beside && len(words) == 1 {
		return nil, nil // one word that is only some shop or office
	}
	sort.SliceStable(all, func(i, j int) bool { return placeRank[all[i].kind] < placeRank[all[j].kind] })
	var found []Ground
next:
	for _, s := range all[:min(len(all), 60)] {
		x := Ground{Name: s.name, Kind: cmpOr(Landmarks[s.kind], stops[s.kind], areaSaid[s.kind], "Place"), Lat: float64(s.lat) / 1e6, Lng: float64(s.lng) / 1e6, Area: s.area, Meant: meant}
		for _, o := range found { // one place drawn twice, by two maps
			if Key(o.Name) == Key(x.Name) && Km(o.Lat, o.Lng, x.Lat, x.Lng) < 5 {
				continue next
			}
		}
		if which != nil {
			x.State, x.LGA, _ = which(ctx, x.Lat, x.Lng)
		}
		if x.State == "" {
			if x.State = plainState(x.Lat, x.Lng); x.State == "" {
				x.Beside = bigTown(x.Lat, x.Lng)
			}
		}
		found = append(found, x)
	}
	if state != "" {
		in := slices.DeleteFunc(slices.Clone(found), func(x Ground) bool { return x.State != state })
		if len(in) == 0 {
			if meant { // neither the spelling nor the state is right: that is a guess too many
				return nil, nil
			}
			return &Ground{Name: found[0].Name, State: state, Away: true, Which: found[:min(len(found), 8)]}, nil
		}
		if p.Town != "" && spot != nil && len(in) > 1 { // "Sabon Gari, Zaria"
			if lat, lng, ok := spot(state, p.Town); ok {
				if close := slices.DeleteFunc(slices.Clone(in), func(x Ground) bool { return Km(x.Lat, x.Lng, lat, lng) > 25 }); len(close) > 0 {
					in = close
				}
			}
		}
		found = in
	}
	for i := range found {
		if i < 8 {
			if found[i].Near, err = g.nearTowns(ctx, found[i], spot); err != nil {
				return nil, err
			}
		}
	}
	if len(found) > 1 {
		return &Ground{Name: found[0].Name, Meant: meant, Which: found[:min(len(found), 8)]}, nil
	}
	return &found[0], nil
}

func cmpOr(list ...string) string {
	for _, s := range list {
		if s != "" {
			return s
		}
	}
	return ""
}

// plainState is the state of the closest big town, but only when every other
// state's is much further away. Close to a border it says nothing.
func plainState(lat, lng float64) string {
	best, next, in := math.Inf(1), math.Inf(1), ""
	for _, p := range Places {
		d := Km(lat, lng, p.Lat, p.Lng)
		switch {
		case p.State == in:
			best = min(best, d)
		case d < best:
			next, best, in = best, d, p.State
		case d < next:
			next = d
		}
	}
	if best > 20 || next < 4*best || next-best < 25 {
		return ""
	}
	if in == "FCT" { // Karu and Mararaba touch Abuja, and are in Nasarawa
		return ""
	}
	return in
}

// bigTown is the big town closest to a place, within 100 km.
func bigTown(lat, lng float64) string {
	best, out := 100.0, ""
	for _, p := range Places {
		if d := Km(lat, lng, p.Lat, p.Lng); d < best {
			best, out = d, p.City
			if p.State != p.City && p.State != "FCT" {
				out += ", " + p.State
			}
		}
	}
	return out
}

// nearKm is how far the towns offered may be.
const nearKm = 60

// nearTowns is up to four towns with hotels around a place, the closest
// first. One with a single hotel gives way to a bigger one hardly further.
func (g *Store) nearTowns(ctx context.Context, x Ground, spot func(state, town string) (float64, float64, bool)) ([]NearTown, error) {
	facts, err := g.Facts(ctx)
	if err != nil || spot == nil {
		return nil, err
	}
	states := map[string]bool{}
	if x.State != "" {
		states[x.State] = true
	}
	for _, p := range Places {
		if Km(x.Lat, x.Lng, p.Lat, p.Lng) < nearKm+40 {
			states[p.State] = true
		}
	}
	var out []NearTown
	for _, st := range States {
		if !states[st] {
			continue
		}
		for _, t := range facts[st].Towns {
			if t.N == 0 || Key(t.Name) == Key(x.Name) {
				continue
			}
			if lat, lng, ok := spot(st, t.Name); ok {
				if d := Km(x.Lat, x.Lng, lat, lng); d <= nearKm {
					out = append(out, NearTown{st, t.Name, t.N, math.Round(d)})
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Km != b.Km {
			return a.Km < b.Km
		}
		if a.N != b.N {
			return a.N > b.N
		}
		return a.Name < b.Name
	})
	return out[:min(len(out), 4)], nil
}

// PlacesLike is towns and parts of towns of the map whose name begins as
// typed, for the lines under the search box.
func (g *Store) PlacesLike(ctx context.Context, q string, which WhichArea, n int) ([]Ground, error) {
	k := landKey(q)
	if len(k) < 4 || k[0] < 'a' || k[0] > 'z' {
		return nil, nil
	}
	l, err := g.land(ctx)
	if err != nil {
		return nil, err
	}
	var list []landSpot
	for _, x := range l.keys[k[0]-'a'] {
		if strings.HasPrefix(x, k) {
			for _, s := range l.at[x] {
				if s.area {
					list = append(list, s)
				}
			}
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := placeRank[list[i].kind], placeRank[list[j].kind]
		return a < b || a == b && len(list[i].name) < len(list[j].name)
	})
	var out []Ground
next:
	for _, s := range list[:min(len(list), 4*n)] {
		x := Ground{Name: s.name, Kind: cmpOr(areaSaid[s.kind], "Place"), Lat: float64(s.lat) / 1e6, Lng: float64(s.lng) / 1e6, Area: true}
		if which != nil {
			x.State, x.LGA, _ = which(ctx, x.Lat, x.Lng)
		}
		if x.State == "" {
			if x.State = plainState(x.Lat, x.Lng); x.State == "" {
				x.Beside = bigTown(x.Lat, x.Lng)
			}
		}
		for _, o := range out {
			if Key(o.Name) == Key(x.Name) && o.State == x.State && o.Beside == x.Beside {
				continue next
			}
		}
		if out = append(out, x); len(out) == n {
			break
		}
	}
	return out, nil
}

// flights are the cities most people fly to, the busiest first. Their airports
// lead the list, whatever letter they begin with.
var flights = []string{"Lagos", "Abuja", "Port Harcourt", "Kano", "Enugu", "Owerri", "Benin City", "Asaba", "Warri", "Uyo", "Calabar", "Ibadan", "Ilorin", "Kaduna"}

// Airports are the map's airports with "airport" in their name, those of the
// busiest cities first, then the international ones, for "close to the
// airport": which one? Beside is the big town it serves.
func (g *Store) Airports(ctx context.Context, state string) ([]Ground, error) {
	l, err := g.land(ctx)
	if err != nil {
		return nil, err
	}
	var out []Ground
	for _, list := range l.at {
	next:
		for _, s := range list {
			if s.kind != "aerodrome" || !strings.Contains(Key(s.name), "airport") {
				continue
			}
			name, _, _ := strings.Cut(s.name, ",") // "..., Ilorin, Ilorin, Nigeria"
			x := Ground{Name: name, Kind: "Airport", Lat: float64(s.lat) / 1e6, Lng: float64(s.lng) / 1e6}
			x.State = plainState(x.Lat, x.Lng)
			if state != "" && x.State != state {
				continue
			}
			best := 50.0
			for _, p := range Places {
				if d := Km(x.Lat, x.Lng, p.Lat, p.Lng); d < best {
					best, x.Beside = d, p.City
				}
			}
			if x.Beside == "Ikeja" {
				x.Beside = "Lagos"
			}
			for i, o := range out {
				if Km(o.Lat, o.Lng, x.Lat, x.Lng) < 5 { // the terminals of one airport
					if len(x.Name) > len(o.Name) {
						out[i] = x
					}
					continue next
				}
			}
			out = append(out, x)
		}
	}
	big := func(x Ground) bool { return strings.Contains(Key(x.Name), "international") }
	busy := func(x Ground) int {
		if n := slices.Index(flights, x.Beside); n >= 0 {
			return n
		}
		return len(flights)
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := busy(out[i]), busy(out[j]); a != b {
			return a < b
		}
		if big(out[i]) != big(out[j]) {
			return big(out[i])
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}
