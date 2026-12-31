package guide

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strings"

	"hms/internal/geoindex"
)

// Finding a hotel's position on our own copy of OpenStreetMap (T111). The
// map is searched through an index made once from the extract; nothing
// outside the server is asked, and nothing is guessed. A result is a
// candidate: a person approves it.

// The classes of a result. "Verified" is not one: only a person verifies.
const (
	ClassHigh      = "high"      // the map has this hotel, and its name and place agree with ours
	ClassStreet    = "street"    // the hotel's street, not the hotel
	ClassArea      = "area"      // only the area of town
	ClassUnmatched = "unmatched" // nothing we can trust
	ClassConflict  = "conflict"  // the evidence points to more than one place
	ClassWeak      = "weak"      // a second source has the name, and little else speaks for it (T143)
)

// Seeking is a hotel as we have it.
type Seeking struct {
	ID                              int64
	Name, Address, City, State, LGA string
}

// Asked is a fingerprint of what was looked for. Results are only used while
// the record still says the same.
func (s Seeking) Asked() string {
	h := sha256.Sum256([]byte(strings.Join([]string{Key(s.Name), Key(s.Address), Key(s.City), s.State}, "|")))
	return hex.EncodeToString(h[:8])
}

// MapSpot is a position found on the map, with where it came from.
type MapSpot struct {
	Lat   float64 `json:"lat"`
	Lng   float64 `json:"lng"`
	Label string  `json:"label"`
	URL   string  `json:"url,omitempty"`
}

// Located is what the finder concluded.
type Located struct {
	Class     string    `json:"class"`
	Lat       float64   `json:"lat,omitempty"`
	Lng       float64   `json:"lng,omitempty"`
	Precision string    `json:"precision,omitempty"` // what a person would be asked to confirm
	Score     int       `json:"score"`
	Evidence  string    `json:"evidence"`
	Others    []MapSpot `json:"others,omitempty"`
}

// scope is where a hotel can be: near its town if we know the town, else in
// its state.
func scope(state, city string) (geoindex.Box, bool) {
	var box geoindex.Box
	found := false
	grow := func(lat, lng, km float64) {
		b := geoindex.Around(lat, lng, km)
		if !found {
			box, found = b, true
			return
		}
		box.South, box.West = math.Min(box.South, b.South), math.Min(box.West, b.West)
		box.North, box.East = math.Max(box.North, b.North), math.Max(box.East, b.East)
	}
	for _, p := range Places {
		if p.State == state && city != "" && Key(p.City) == Key(city) {
			grow(p.Lat, p.Lng, 35)
		}
	}
	if found {
		return box, true
	}
	for _, p := range Places {
		if p.State == state {
			grow(p.Lat, p.Lng, 60)
		}
	}
	return box, found
}

// alike is how alike two names are, 0 to 1, going by the words that tell
// them apart.
func alike(a, b string) float64 {
	ka, kb := geoindex.NameKey(a), geoindex.NameKey(b)
	if ka == "" || kb == "" {
		return 0
	}
	if ka == kb || strings.ReplaceAll(ka, " ", "") == strings.ReplaceAll(kb, " ", "") {
		return 1
	}
	wa, wb := strings.Fields(ka), strings.Fields(kb)
	in := map[string]bool{}
	for _, w := range wa {
		in[w] = true
	}
	same := 0
	union := len(in)
	seen := map[string]bool{}
	for _, w := range wb {
		if seen[w] {
			continue
		}
		seen[w] = true
		if in[w] {
			same++
		} else {
			union++
		}
	}
	return float64(same) / float64(union)
}

// branch is what makes a name one of several hotels of a family: "annex", or
// the number at its end ("Royal Hotel 2", "Royal Hotel II"). A place after a
// comma or in brackets ("Chelsea Hotel (Wuse 2)") is not one.
func branch(name string) string {
	if i := strings.IndexAny(name, "(,"); i > 0 {
		name = name[:i]
	}
	ws := geoindex.Words(name)
	out := ""
	for i, w := range ws {
		switch w {
		case "annex", "annexe":
			out = "annex " + out
		case "ii":
			w = "2"
		case "iii":
			w = "3"
		case "iv":
			w = "4"
		}
		if i > 0 && i == len(ws)-1 && strings.Trim(w, "0123456789") == "" {
			out += w
		}
	}
	return strings.TrimSpace(out)
}

// part of an address: a street (with its house number) or other words.
type part struct {
	street, number string // street is a StreetKey
	near           bool   // "off", "opposite", "beside": close to it, not on it
	words          string // the part as written, for areas
}

var nearWords = []string{" off ", " opposite ", " opp ", " beside ", " behind ", " near ", " by ", " adjacent to ", " close to ", " after ", " before "}

// parts splits an address into its parts, the hotel's own street first.
func parts(address string) []part {
	var out []part
	carry := "" // "No 5, Okumagba Avenue": the number is the next part's
	for _, seg := range strings.FieldsFunc(address, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == '(' || r == ')' }) {
		ws := geoindex.Words(seg)
		if n := houseNumber(ws); n != "" {
			carry = n
			continue
		}
		if carry != "" {
			ws, carry = append([]string{carry}, ws...), ""
		}
		rest := " " + strings.Join(ws, " ") + " "
		near := false
		for strings.TrimSpace(rest) != "" {
			if w := firstNear(rest); w != "" { // the part starts with "off", "opposite"…
				near, rest = true, " "+rest[len(w):]
			}
			cut := len(rest)
			for _, w := range nearWords {
				if j := strings.Index(rest, w); j > 0 && j < cut {
					cut = j
				}
			}
			out = append(out, readPart(rest[:cut], near))
			rest, near = rest[cut:], false
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return !out[i].near && out[j].near })
	return out
}

// houseNumber is the number when a part is only that: "12", "No 5", "Plot 4b".
func houseNumber(ws []string) string {
	if len(ws) == 2 && (ws[0] == "no" || ws[0] == "plot" || ws[0] == "number") {
		ws = ws[1:]
	}
	if len(ws) == 1 && ws[0][0] >= '0' && ws[0][0] <= '9' && len(ws[0]) <= 6 {
		return ws[0]
	}
	return ""
}

var shortStreet = map[string]string{"st": "street", "str": "street", "rd": "road", "ave": "avenue", "av": "avenue", "cres": "crescent", "cl": "close", "dr": "drive", "ln": "lane", "blvd": "boulevard", "expy": "expressway", "hwy": "highway"}

// lead are words written before a street that are not its name.
var lead = map[string]bool{"address": true, "along": true, "at": true, "on": true, "in": true}

// readPart finds the street in one part, and the house number before it.
func readPart(p string, near bool) part {
	pt := part{near: near, words: strings.TrimSpace(p)}
	ws := strings.Fields(p)
	for len(ws) > 1 && lead[ws[0]] {
		ws = ws[1:]
	}
	ending := func(j int) bool {
		w := ws[j]
		if long, ok := shortStreet[w]; ok {
			w = long
		}
		return geoindex.Streets[w]
	}
	for j := 1; j < len(ws); j++ {
		if !ending(j) {
			continue
		}
		for j+1 < len(ws) && ending(j+1) { // "NTA-Apara Link Road", not "NTA-Apara Link"
			j++
		}
		// "Block 21 Fatai Arobieke Street": the name starts after the number
		from := 0
		for k := 0; k < j-1; k++ {
			if plainNumber(ws[k]) && !ending(k+1) {
				from = k + 1
			}
		}
		pt.street = geoindex.StreetKey(strings.Join(ws[from:j+1], " "))
		for _, n := range ws[:j] {
			if n == "no" || n == "plot" || n == "number" {
				continue
			}
			if plainNumber(n) {
				pt.number = n
			}
			break
		}
		if len(strings.Fields(pt.street)) < 2 {
			pt.street = "" // "road" alone names nothing
		}
		break
	}
	return pt
}

// plainNumber is "12" or "12b", not "4th".
func plainNumber(w string) bool {
	d := strings.TrimRight(w, "abcdefghijklmnopqrstuvwxyz")
	return d != "" && len(w)-len(d) <= 1 && strings.Trim(d, "0123456789") == ""
}

func startsNear(p string) bool { return firstNear(p) != "" }

func firstNear(p string) string {
	for _, w := range nearWords {
		if strings.HasPrefix(p, w) {
			return w
		}
	}
	return ""
}

// sameStreet says whether two StreetKeys name one street: the same words,
// whether or not one says "road".
func sameStreet(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a, b = geoindex.StreetPlain(a), geoindex.StreetPlain(b); a == b {
		return true
	}
	trim := func(s string) string {
		ws := strings.Fields(s)
		if len(ws) > 1 && geoindex.Streets[ws[len(ws)-1]] {
			ws = ws[:len(ws)-1]
		}
		return strings.Join(ws, " ")
	}
	return trim(a) == trim(b) && len(trim(a)) >= 4
}

type cluster struct {
	at   []geoindex.Feature
	best float64 // how alike, for hotels
}

func (g cluster) middle() (float64, float64) {
	var la, lo float64
	for _, f := range g.at {
		la, lo = la+f.Lat, lo+f.Lng
	}
	return la / float64(len(g.at)), lo / float64(len(g.at))
}

// nearest is the feature of the cluster closest to its middle: always a real
// point of the map, never an average.
func (g cluster) nearest() geoindex.Feature {
	la, lo := g.middle()
	best := g.at[0]
	for _, f := range g.at[1:] {
		if Km(la, lo, f.Lat, f.Lng) < Km(la, lo, best.Lat, best.Lng) {
			best = f
		}
	}
	return best
}

// groups puts features within km of each other together.
func clusters(fs []geoindex.Feature, km float64) []cluster {
	var out []cluster
	used := make([]bool, len(fs))
	for i := range fs {
		if used[i] {
			continue
		}
		g := cluster{at: []geoindex.Feature{fs[i]}}
		used[i] = true
		for grew := true; grew; {
			grew = false
			for j := range fs {
				if used[j] {
					continue
				}
				for _, f := range g.at {
					if Km(f.Lat, f.Lng, fs[j].Lat, fs[j].Lng) <= km {
						g.at = append(g.at, fs[j])
						used[j] = true
						grew = true
						break
					}
				}
			}
		}
		out = append(out, g)
	}
	return out
}

// townName says whether a name is a state or one of the towns we know. Those
// are never a part of town. "Abuja" matters most: it ends every address in
// the FCT, and the map has it as an old name of Suleja, 45 km away.
func townName(state, name string) bool {
	key := geoindex.NameKey(name)
	if State(key) != "" {
		return true
	}
	for _, p := range Places {
		if p.State == state && geoindex.NameKey(p.City) == key {
			return true
		}
	}
	return false
}

// quarter is where the map has the hotel's own town or part of town, when it
// isn't one of the towns we know the middle of.
type quarter struct {
	geoindex.Feature
	km float64 // a street further away than this is not in it
}

func (q *quarter) far(f geoindex.Feature) bool { return q != nil && q.away(f) > q.km }

func (q *quarter) away(f geoindex.Feature) float64 { return Km(q.Lat, q.Lng, f.Lat, f.Lng) }

// partOfTown is true when the hotel's "town" is only a part of one, so its
// place on the map is worth showing as the area.
func (q *quarter) partOfTown() bool {
	return q != nil && (q.Type == "suburb" || q.Type == "neighbourhood" || q.Type == "quarter")
}

func findQuarter(ctx context.Context, x *geoindex.Index, h Seeking, box geoindex.Box, fits func(geoindex.Feature) bool) (*quarter, error) {
	if h.City == "" || townName(h.State, h.City) {
		return nil, nil
	}
	f, err := called(ctx, x, []string{"area", "town"}, geoindex.NameKey(h.City), box, fits)
	if f == nil || err != nil {
		return nil, err
	}
	km := 5.0
	switch f.Type {
	case "town":
		km = 12
	case "city":
		km = 20
	}
	return &quarter{*f, km}, nil
}

// called finds the one place of these kinds with this name. The name it has
// now counts before its other and old names. Two places of the name, or none:
// nil.
func called(ctx context.Context, x *geoindex.Index, kinds []string, key string, box geoindex.Box, fits func(geoindex.Feature) bool) (*geoindex.Feature, error) {
	if len(key) < 3 {
		return nil, nil
	}
	cands, err := x.Named(ctx, kinds, strings.Fields(key), box, 400)
	if err != nil {
		return nil, err
	}
	var now, other []geoindex.Feature
	for _, c := range cands {
		if !fits(c) {
			continue
		}
		for i, n := range c.Names() {
			if geoindex.NameKey(n) == key {
				if i == 0 {
					now = append(now, c)
				} else {
					other = append(other, c)
				}
				break
			}
		}
	}
	if len(now) == 0 {
		now = other
	}
	if gs := clusters(now, 1); len(gs) == 1 {
		f := gs[0].nearest()
		return &f, nil
	}
	return nil, nil
}

// mainRoad are endings people use for the same long road: the map's
// "Asaba-Agbor Expressway" is an address's "Asaba-Agbor Road".
var mainRoad = []string{"road", "expressway", "highway"}

// streetPieces finds a street on the map: by its name, else as a main road
// written with another ending, else by another name the map gives it.
func streetPieces(ctx context.Context, x *geoindex.Index, key string, box geoindex.Box, fits func(geoindex.Feature) bool) ([]geoindex.Feature, error) {
	keys := []string{key}
	for _, w := range mainRoad {
		if stem, ok := strings.CutSuffix(key, " "+w); ok {
			for _, o := range mainRoad {
				if o != w {
					keys = append(keys, stem+" "+o)
				}
			}
		}
	}
	for _, k := range keys {
		all, err := x.Street(ctx, k, box, 400)
		if err != nil {
			return nil, err
		}
		if on := filter(all, fits); len(on) > 0 {
			return on, nil
		}
	}
	all, err := x.OtherStreet(ctx, key, box)
	if on := filter(all, fits); err != nil || len(on) > 0 {
		return on, err
	}
	for _, k := range geoindex.StreetForms(key) { // "Dr. Nnamdi Azikiwe Road", "Murtala Mohammed Way"
		all, err := x.Street(ctx, k, box, 400)
		if err != nil {
			return nil, err
		}
		if on := filter(all, fits); len(on) > 0 {
			return on, nil
		}
	}
	return nil, nil
}

func mapSpotOf(f geoindex.Feature, what string) MapSpot {
	return MapSpot{Lat: f.Lat, Lng: f.Lng, Label: what, URL: f.URL()}
}

// Locate finds where a hotel is on the map. web are positions the web check
// found for it, which can agree or disagree.
func Locate(ctx context.Context, x *geoindex.Index, h Seeking, web []MapSpot) (Located, error) {
	if h.State == "" || h.Name == "" {
		return Located{Class: ClassUnmatched, Evidence: "The record has no state or no name"}, nil
	}
	box, ok := scope(h.State, h.City)
	if !ok {
		return Located{Class: ClassUnmatched, Evidence: "We know no town in " + h.State}, nil
	}
	fits := func(f geoindex.Feature) bool {
		return inPlace(h.State, h.City, f.Lat, f.Lng) && CheckPin(h.State, f.Lat, f.Lng) == ""
	}
	ps := parts(h.Address)
	own := ""
	for _, p := range ps {
		if p.street != "" && !p.near {
			own = p.street
			break
		}
	}

	home, err := findQuarter(ctx, x, h, box, fits)
	if err != nil {
		return Located{}, err
	}

	// 1. The hotel itself, by its name.
	var stay *Located
	var maybe []MapSpot
	cands, err := x.Named(ctx, []string{"stay"}, geoindex.Telling(h.Name), box, 400)
	if err != nil {
		return Located{}, err
	}
	var strong []geoindex.Feature
	sims := map[string]float64{}
	branches := map[string]string{}
	mine := branch(h.Name)
	for _, c := range cands {
		best, which := 0.0, ""
		for _, n := range c.Names() {
			if a, b := alike(h.Name, n), branch(n); a > best || a == best && b == mine {
				best, which = a, b
			}
		}
		branches[c.OSM] = which
		if best < 0.6 || !fits(c) {
			continue
		}
		sims[c.OSM] = best
		if best >= 0.8 {
			strong = append(strong, c)
		} else {
			maybe = append(maybe, mapSpotOf(c, "“"+c.Name+"” on the map: the name is only partly the same"))
		}
	}
	// "Royal Hotel Annex" is the annex when the map has both.
	if same := filter(strong, func(f geoindex.Feature) bool { return branches[f.OSM] == mine }); len(same) > 0 {
		strong = same
	}
	if gs := clusters(strong, 0.3); len(gs) > 1 {
		var others []MapSpot
		for _, g := range gs {
			f := g.nearest()
			others = append(others, mapSpotOf(f, "“"+f.Name+"” on the map"))
		}
		return Located{Class: ClassConflict, Score: 0, Evidence: fmt.Sprintf("The map has %d places with this name in %s, too far apart to be one hotel. Choose the right one, if any", len(gs), placeName(h)), Others: others}, nil
	} else if len(gs) == 1 {
		f := gs[0].nearest()
		for _, c := range gs[0].at {
			if sims[c.OSM] > sims[f.OSM] {
				f = c
			}
		}
		sim := sims[f.OSM]
		score := int(math.Round(sim * 60))
		why := []string{"The map has “" + f.Name + "” (" + strings.ReplaceAll(f.Type, "_", " ") + ") here"}
		agree, disagree := false, ""
		if own != "" && f.StreetKey != "" {
			if sameStreet(own, f.StreetKey) {
				agree = true
				why = append(why, "the map gives the same street")
			} else {
				disagree = "The map puts it on “" + f.Street + "”, our address says another street"
			}
		} else if own != "" {
			near, err := x.Near(ctx, []string{"street"}, geoindex.Around(f.Lat, f.Lng, 0.25), 200)
			if err != nil {
				return Located{}, err
			}
			for _, s := range near {
				if sameStreet(own, s.Key) && Km(f.Lat, f.Lng, s.Lat, s.Lng) <= 0.25 {
					agree = true
					why = append(why, "it is beside the street of our address")
					break
				}
			}
		}
		for _, w := range web {
			d := Km(f.Lat, f.Lng, w.Lat, w.Lng)
			if d <= 0.3 {
				agree = true
				why = append(why, "the web check found the same place")
			} else if d > 2 && disagree == "" {
				disagree = fmt.Sprintf("The web check found it %.1f km away", d)
			}
		}
		if disagree == "" && home.far(f) { // even on a street of the same name: other parts of town have one too
			disagree = fmt.Sprintf("The map's hotel of this name is %.1f km from %s, so it may be another one", home.away(f), h.City)
		}
		if disagree == "" && branch(h.Name) != branches[f.OSM] {
			disagree = "The map has “" + f.Name + "”, which may be another branch or the main hotel, not " + h.Name
		}
		if agree {
			score += 30
		}
		if f.Website != "" {
			why = append(why, "the map gives its website "+f.Website)
		}
		spot := mapSpotOf(f, "“"+f.Name+"” on the map")
		switch {
		case disagree != "":
			others := []MapSpot{spot}
			for _, w := range web {
				others = append(others, MapSpot{Lat: w.Lat, Lng: w.Lng, Label: w.Label, URL: w.URL})
			}
			return Located{Class: ClassConflict, Score: score / 2, Evidence: disagree, Others: others}, nil
		case sim == 1 || agree:
			if sim == 1 {
				score += 10
			}
			stay = &Located{Class: ClassHigh, Lat: f.Lat, Lng: f.Lng, Precision: "building", Score: min(score, 100), Evidence: strings.Join(why, "; ") + ". " + f.URL()}
		default:
			maybe = append(maybe, spot)
		}
	}

	// 2. Its street, from the address.
	var street *Located
	var area *Located
	area, err = findArea(ctx, x, h, ps, box, fits)
	if err != nil {
		return Located{}, err
	}
	if area != nil && home.far(geoindex.Feature{Lat: area.Lat, Lng: area.Lng}) {
		area = nil // a place of that name in another town
	}
	first := true
	for _, p := range ps {
		if p.street == "" {
			continue
		}
		// Only the first street is the hotel's. Another one after it, "3 Kunle
		// Close, Airport Road", says no more than "near".
		also := !p.near && !first
		if !p.near {
			first = false
		}
		p.near = p.near || also
		if p.near && street != nil {
			continue
		}
		on, err := streetPieces(ctx, x, p.street, box, fits)
		if err != nil {
			return Located{}, err
		}
		if len(on) == 0 {
			continue
		}
		name := on[0].Name
		if p.number != "" && !p.near {
			if at, err := x.Addresses(ctx, p.street, p.number, box, 20); err != nil {
				return Located{}, err
			} else if g := clusters(filter(at, func(f geoindex.Feature) bool { return fits(f) && !home.far(f) }), 0.1); len(g) == 1 {
				f := g[0].nearest()
				street = &Located{Class: ClassStreet, Lat: f.Lat, Lng: f.Lng, Precision: "street", Score: 55, Evidence: "Number " + p.number + " " + name + " is on the map here, but the map doesn't say the hotel is. " + f.URL()}
				break
			}
		}
		gs := clusters(on, 1.5)
		if home != nil {
			var here []cluster
			off := math.Inf(1)
			for _, g := range gs {
				d := math.Inf(1)
				for _, f := range g.at {
					d = math.Min(d, home.away(f))
				}
				if d <= home.km {
					here = append(here, g)
				}
				off = math.Min(off, d)
			}
			if len(here) == 0 {
				if p.near {
					continue
				}
				if stay == nil {
					var others []MapSpot
					for _, g := range gs[:min(3, len(gs))] {
						others = append(others, mapSpotOf(g.nearest(), name+" on the map"))
					}
					return Located{Class: ClassConflict, Evidence: fmt.Sprintf("The map's %s is %.1f km from %s, so it may be another street of that name", name, off, h.City), Others: others}, nil
				}
				break
			}
			gs = here
		}
		if len(gs) > 1 && area != nil {
			var close []cluster
			for _, g := range gs {
				for _, f := range g.at {
					if Km(f.Lat, f.Lng, area.Lat, area.Lng) <= 3 {
						close = append(close, g)
						break
					}
				}
			}
			if len(close) == 1 {
				gs = close
			}
		}
		if len(gs) > 1 {
			if p.near {
				continue
			}
			var others []MapSpot
			for _, g := range gs[:min(3, len(gs))] {
				others = append(others, mapSpotOf(g.nearest(), name+" on the map"))
			}
			if stay == nil {
				return Located{Class: ClassConflict, Evidence: fmt.Sprintf("%s is on the map in %d separate places in %s: streets of the same name, or parts of one long road. Choose the right one, if any", name, len(gs), placeName(h)), Others: others}, nil
			}
			break
		}
		f := gs[0].nearest()
		what, score := "The hotel's street, "+name+", is here on the map. The hotel's own place on it is not known", 40
		if home == nil && h.City != "" && !townName(h.State, h.City) {
			what, score = what+". We could not check that it is in "+h.City+", which the map doesn't have in one place", 30
		}
		if p.near {
			says := "The address says the hotel is near "
			if also {
				says = "The hotel's own street is not on the map. The address also names "
			}
			what, score = says+name+", which is here on the map. Only the area is known", 25
			if area == nil {
				area = &Located{Class: ClassArea, Lat: f.Lat, Lng: f.Lng, Precision: "area", Score: score, Evidence: what + ". " + f.URL()}
			}
			continue
		}
		street = &Located{Class: ClassStreet, Lat: f.Lat, Lng: f.Lng, Precision: "street", Score: score, Evidence: what + ". " + f.URL()}
		break
	}

	if area == nil && home.partOfTown() {
		area = &Located{Class: ClassArea, Lat: home.Lat, Lng: home.Lng, Precision: "area", Score: 15, Evidence: "Its part of town, " + home.Name + " (" + home.Type + "), is here on the map. Only the area is known. " + home.URL()}
	}

	// 3. What to say.
	switch {
	case stay != nil && street != nil && Km(stay.Lat, stay.Lng, street.Lat, street.Lng) > 1.5 && !strings.Contains(stay.Evidence, "same street") && !strings.Contains(stay.Evidence, "beside the street"):
		return Located{Class: ClassConflict, Score: stay.Score / 2, Evidence: fmt.Sprintf("The map's hotel of this name is %.1f km from the street of our address", Km(stay.Lat, stay.Lng, street.Lat, street.Lng)),
			Others: []MapSpot{{Lat: stay.Lat, Lng: stay.Lng, Label: "The hotel of this name on the map"}, {Lat: street.Lat, Lng: street.Lng, Label: "The street of our address"}}}, nil
	case stay != nil:
		if street != nil {
			stay.Score = min(100, stay.Score+10)
		}
		return *stay, nil
	case street != nil:
		street.Others = maybe
		return *street, nil
	case area != nil:
		area.Others = maybe
		return *area, nil
	}
	return Located{Class: ClassUnmatched, Evidence: "Neither the name nor the street of the address is on the map in " + placeName(h), Others: maybe}, nil
}

// findArea looks for the part of town named in the address. A town or city
// itself never counts: its middle is not a hotel's place.
func findArea(ctx context.Context, x *geoindex.Index, h Seeking, ps []part, box geoindex.Box, fits func(geoindex.Feature) bool) (*Located, error) {
	town := geoindex.NameKey(h.City)
	for _, p := range ps {
		key := geoindex.NameKey(p.words)
		if key == "" || key == town || p.street != "" || townName(h.State, key) {
			continue
		}
		f, err := called(ctx, x, []string{"area"}, key, box, fits)
		if err != nil {
			return nil, err
		}
		if f != nil {
			return &Located{Class: ClassArea, Lat: f.Lat, Lng: f.Lng, Precision: "area", Score: 20, Evidence: "The address names " + f.Name + " (" + f.Type + "), which is here on the map. Only the area is known. " + f.URL()}, nil
		}
	}
	return nil, nil
}

func filter(fs []geoindex.Feature, keep func(geoindex.Feature) bool) []geoindex.Feature {
	var out []geoindex.Feature
	for _, f := range fs {
		if keep(f) {
			out = append(out, f)
		}
	}
	return out
}

func placeName(h Seeking) string {
	if h.City != "" {
		return h.City + ", " + h.State
	}
	return h.State
}
