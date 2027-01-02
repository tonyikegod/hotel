package guide

import (
	"context"
	"sort"
	"strings"
	"time"
	"unicode"
)

// What search looks in (T187): every public hotel's words, town and what it is
// said to have, in memory, in the order lists are shown. It is made again when
// something public changes. Hotels on a page are still read from the database,
// which leaves out any that is no longer public, so an old copy of this can
// never show a hotel that was taken down.

// Where a word is in a hotel's record.
const (
	inName = 1 << iota
	inTown
	inAddress
	fieldBits = 3
)

type entry struct {
	singular string // normalized hotel type, shared across all name comparisons
	id       int64
	key      string // the name, as Key writes it
	core     string // without "hotel", "suites" and its own town or state
	state    int16
	has      uint16
	// its town is called like its state: "Kano, Kano"
	capital bool
}

// townAt is one town of one state.
type townAt struct {
	name, key string
	state     int16
	n         int      // hotels that give it as their town
	hotels    []uint32 // entry<<1, and 1 more when only the address names it
}

type finder struct {
	rev    int64
	took   time.Duration
	made   time.Time
	list   []entry
	words  map[string]int32
	vocab  []string // by number
	sorted []int32  // word numbers in the order of the words
	bySize [40][]int32
	glued  []bool     // "palmcourt" of "Palm Court": known, but not a spelling to offer
	seen   [][]uint32 // word → entry<<fieldBits | where
	towns  []townAt
	byTown map[string][]int32 // a town's key → towns
	states map[string]int16
	land   *land // the map's own places, also those without hotels
}

// kindWords are words for a kind of place to stay. Asked for with a name they
// only help to order; asked for alone ("apartments in Lekki") they are needed.
var kindWords = map[string]bool{"suites": true, "suite": true, "guest": true, "house": true, "lodge": true, "lodges": true, "inn": true, "motel": true, "resort": true, "resorts": true, "apartment": true, "apartments": true,
	"international": true, "ltd": true, "limited": true, "luxury": true, "annex": true, "hostel": true, "villa": true, "villas": true, "shortlet": true, "shortlets": true, "homes": true}

// quiet words say nothing about which hotel is meant.
var quiet = words2(`hotel hotels in the near at and nigeria state of me best cheap affordable good nice top a an for with to by around within my is are there any some i need want find show book booking
 place places stay lodging accommodation room rooms tonight today close nearby beside opposite within`)

func words2(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

// samePlace are other ways people write a place, after Key. The same change is
// made to what is asked and to what is looked in, so only spellings of one
// place belong here, never places that are merely close to each other.
var samePlace = map[string]string{
	"portharcourt": "port harcourt", "ph": "port harcourt", "phc": "port harcourt", "p h": "port harcourt", "v i": "victoria island", "vi": "victoria island",
	"cross river": "cross river", "crossriver": "cross river", "akwaibom": "akwa ibom", "a ibom": "akwa ibom", "aibom": "akwa ibom", "river state": "rivers state", "short let": "shortlet", "short lets": "shortlets", "abj": "abuja", "fct": "abuja", "f c t": "abuja", "federal capital territory": "abuja", "calaba": "calabar", "yenegoa": "yenagoa", "abakiliki": "abakaliki",
	"oshogbo": "osogbo", "ogbomoso": "ogbomosho", "shagamu": "sagamu", "otta": "ota", "ilesha": "ilesa", "ife": "ile ife", "ile ife": "ile ife", "ileife": "ile ife", "nassarawa": "nasarawa",
	"ikotekpene": "ikot ekpene", "ijebuode": "ijebu ode", "adoekiti": "ado ekiti", "birninkebbi": "birnin kebbi", "g r a": "gra",
	"lekki phase one": "lekki phase 1", "wuse ii": "wuse 2", "garki ii": "garki 2",
	"guesthouse": "guest house", "guesthouses": "guest house", "rd": "road", "str": "street", "ave": "avenue", "cres": "crescent", "expy": "expressway",
	"unilag": "university of lagos", "uniben": "university of benin", "uniport": "university of port harcourt", "unical": "university of calabar", "uniuyo": "university of uyo", "unijos": "university of jos",
	"unilorin": "university of ilorin", "unimaid": "university of maiduguri", "uniabuja": "university of abuja", "futa": "federal university of technology akure", "futo": "federal university of technology owerri",
	"unizik": "nnamdi azikiwe university awka", "lasu": "lagos state university", "luth": "lagos university teaching hospital", "lasuth": "lagos state university teaching hospital",
	"ubth": "university of benin teaching hospital", "upth": "university of port harcourt teaching hospital", "ucth": "university of calabar teaching hospital",
	"apt": "apartment", "apts": "apartments", "int l": "international", "intl": "international", "wi fi": "wifi",
}

// placeStarts are the words samePlace's begin with, so other words cost nothing.
var placeStarts = func() map[string]bool {
	m := map[string]bool{}
	for k := range samePlace {
		first, _, _ := strings.Cut(k, " ")
		m[first] = true
	}
	return m
}()

// townAlso are short names of towns, used only where a place is meant.
var townAlso = map[string]string{"benin": "benin city", "bini": "benin city", "ado": "ado ekiti", "kebbi": "birnin kebbi"}

// plain writes words one way: small letters, "Mama's" as one word, and each
// place by one spelling.
func plain(s string) []string {
	s = strings.Map(func(r rune) rune {
		if r == '\'' || r == '’' || r == '`' || unicode.Is(unicode.Mn, r) {
			return -1
		}
		return r
	}, s)
	in := strings.Fields(Key(s))
	out := make([]string, 0, len(in)+2)
next:
	for i := 0; i < len(in); {
		for n := min(3, len(in)-i); n > 0 && placeStarts[in[i]]; n-- {
			if to, ok := samePlace[strings.Join(in[i:i+n], " ")]; ok {
				out = append(out, strings.Fields(to)...)
				i += n
				continue next
			}
		}
		out = append(out, in[i])
		i++
	}
	return out
}

// ExpandPlaces gives both hotel catalogues the same spelling for a location.
func ExpandPlaces(q string) string { return " " + strings.Join(plain(q), " ") + " " }

// isRoad says whether the words from i on turn the place before them into the
// name of a road: "Aba Road", "Lagos Asaba Road", "Enugu Onitsha Expressway".
func (f *finder) isRoad(w []string, i int) bool {
	for n := 0; n < 3 && i+n < len(w); n++ {
		x := w[i+n]
		if roadKinds[x] || roadWords[x] != "" {
			return true
		}
		if len(f.byTown[x]) == 0 && f.states[x] == 0 && x != "old" && x != "express" {
			return false
		}
	}
	return false
}

func newFinder(ctx context.Context, g *Store, rev int64) (*finder, error) {
	start := time.Now()
	land, err := g.land(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := g.DB.QueryContext(ctx, `SELECT id,name,state,city,lga,address,facilities FROM hotels WHERE `+live+` ORDER BY thin,name_key,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	f := &finder{rev: rev, words: map[string]int32{}, byTown: map[string][]int32{}, states: map[string]int16{}}
	for i, s := range States {
		f.states[Key(s)] = int16(i + 1)
	}
	f.land = land
	delete(f.states, "fct")
	f.states["abuja"] = f.stateNo("FCT")
	type rest struct{ name, city, lga, address []string }
	var more []rest
	townNo := map[string]int32{}
	for rows.Next() {
		var e entry
		var name, state, city, lga, address string
		var has int
		if err := rows.Scan(&e.id, &name, &state, &city, &lga, &address, &has); err != nil {
			return nil, err
		}
		x := rest{plain(name), plain(city), plain(lga), plain(address)}
		e.state, e.has, e.key = f.stateNo(state), uint16(has), strings.Join(x.name, " ")
		e.singular = sameKind(e.key)
		k := strings.Join(x.city, " ")
		e.capital = e.state > 0 && f.states[k] == e.state
		if at := e.state; at > 0 && k != "" && !e.capital {
			no, ok := townNo[state+"|"+k]
			if !ok {
				no = int32(len(f.towns))
				townNo[state+"|"+k] = no
				f.towns = append(f.towns, townAt{name: city, key: k, state: at})
				f.byTown[k] = append(f.byTown[k], no)
			}
			f.towns[no].n++
		}
		f.list, more = append(f.list, e), append(more, x)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	begins := map[string]bool{}
	for k := range f.byTown {
		first, _, _ := strings.Cut(k, " ")
		begins[first] = true
	}
	marks := map[string]uint32{}
	for i := range f.list {
		e, x := &f.list[i], more[i]
		clear(marks)
		put := func(list []string, where uint32) {
			for _, w := range list {
				if len(w) < 40 {
					marks[w] |= where
				}
			}
		}
		put(x.name, inName)
		put(x.city, inTown)
		put(x.lga, inTown)
		put(x.address, inAddress)
		if e.state > 0 {
			put(strings.Fields(f.stateKey(e.state)), inTown)
		}
		for w, where := range marks {
			f.put(w, uint32(i)<<fieldBits|where, false)
		}
		for j := 1; j < len(x.name); j++ {
			if w := x.name[j-1] + x.name[j]; len(w) > 5 && len(w) < 40 && marks[w] == 0 {
				marks[w] = inName
				f.put(w, uint32(i)<<fieldBits|inName, true)
			}
		}
		e.core = f.coreOf(x.name, x.city, e.state)
		// the towns it is in: its own, and those of its state its address names
		in := map[int32]uint32{}
		for j := range x.address {
			for n := min(3, len(x.address)-j); n > 0 && begins[x.address[j]]; n-- {
				k := strings.Join(x.address[j:j+n], " ")
				if len(f.byTown[k]) == 0 {
					continue
				}
				if !f.isRoad(x.address, j+n) {
					for _, t := range f.byTown[k] {
						if f.towns[t].state == e.state {
							in[t] = 1
						}
					}
				}
				break
			}
		}
		for _, k := range []string{strings.Join(x.lga, " "), strings.Join(x.city, " ")} {
			for _, t := range f.byTown[k] {
				if f.towns[t].state == e.state {
					in[t] = 0
				}
			}
		}
		for t, far := range in {
			f.towns[t].hotels = append(f.towns[t].hotels, uint32(i)<<1|far)
		}
	}
	f.sorted = make([]int32, len(f.vocab))
	for i, w := range f.vocab {
		f.sorted[i] = int32(i)
		if !f.glued[i] {
			f.bySize[len(w)] = append(f.bySize[len(w)], int32(i))
		}
	}
	sort.Slice(f.sorted, func(i, j int) bool { return f.vocab[f.sorted[i]] < f.vocab[f.sorted[j]] })
	for _, l := range f.byTown { // the biggest first
		sort.Slice(l, func(i, j int) bool {
			return f.towns[l[i]].n > f.towns[l[j]].n || f.towns[l[i]].n == f.towns[l[j]].n && l[i] < l[j]
		})
	}
	f.took, f.made = time.Since(start), time.Now()
	return f, nil
}

func (f *finder) put(w string, hit uint32, glued bool) {
	no, ok := f.words[w]
	if !ok {
		w = strings.Clone(w)
		no = int32(len(f.vocab))
		f.words[w] = no
		f.vocab, f.seen, f.glued = append(f.vocab, w), append(f.seen, nil), append(f.glued, true)
	}
	f.glued[no] = f.glued[no] && glued
	f.seen[no] = append(f.seen[no], hit)
}

func (f *finder) stateNo(s string) int16 {
	for i, x := range States {
		if x == s {
			return int16(i + 1)
		}
	}
	return 0
}

func (f *finder) stateKey(n int16) string {
	if s := States[n-1]; s != "FCT" {
		return Key(s)
	}
	return "abuja"
}

// coreOf is what is left of a name without the words many hotels share and
// without the hotel's own town or state at its end. A name of only such words
// keeps them.
func (f *finder) coreOf(name, city []string, state int16) string {
	w := name
	for _, tail := range [][]string{strings.Fields(f.stateOrNone(state)), city} {
		if n := len(w) - len(tail); n > 0 && len(tail) > 0 && strings.Join(w[n:], " ") == strings.Join(tail, " ") {
			w = w[:n]
		}
	}
	out := ""
	for _, x := range w {
		if !kindWords[x] && !quiet[x] {
			out += " " + x
		}
	}
	if out == "" {
		return strings.Join(w, " ")
	}
	return out[1:]
}

func (f *finder) stateOrNone(n int16) string {
	if n == 0 {
		return ""
	}
	return f.stateKey(n)
}

// slowBuild is when making the finder again takes long enough to notice. Then
// the last one answers while a new one is made.
const slowBuild = 150 * time.Millisecond

// finder is what search looks in, as of now.
func (g *Store) finder(ctx context.Context) (*finder, error) {
	rev := g.Rev(ctx)
	if f := g.find.Load(); f != nil && f.rev == rev {
		return f, nil
	} else if f != nil && f.took > slowBuild {
		// never more than a tenth of the time, however often things change
		if time.Since(f.made) > 10*f.took && g.finding.CompareAndSwap(false, true) {
			go func() {
				defer g.finding.Store(false)
				ctx, stop := context.WithTimeout(context.Background(), time.Minute)
				defer stop()
				if n, err := newFinder(ctx, g, rev); err == nil {
					g.find.Store(n)
				}
			}()
		}
		return f, nil
	}
	g.knownMu.Lock() // one at a time; the others then find it made
	defer g.knownMu.Unlock()
	old := g.find.Load()
	if old != nil && old.rev == rev {
		return old, nil
	}
	f, err := newFinder(context.WithoutCancel(ctx), g, rev) // the one who asked may leave; the others wait for it
	if err != nil {
		if old != nil {
			return old, nil
		}
		return nil, err
	}
	g.find.Store(f)
	return f, nil
}
