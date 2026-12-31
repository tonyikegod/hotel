package guide

import (
	"context"
	"slices"
	"sort"
	"strings"
	"sync"
)

// Points. A word in the name is worth more than one in the address; the whole
// name is worth more than any number of words.
const (
	forName    = 60 // the word is in the name
	forTown    = 40 // it is the town, LGA or state
	forAddress = 15
	lessBegin  = 25  // only the beginning of a word was typed
	lessInside = 35  // it was found in the middle of a word
	lessSlip   = 20  // for each letter put right
	forKind    = 8   // "suites" was typed, and it is called Suites
	forWhole   = 900 // the name is just what was typed
	forCore    = 600 // the same without "hotel", "suites"…
	otherKind  = 300 // …but "guest house" was typed, and it is not one
	forPhrase  = 400 // all that was typed stands in the name
	forOrder   = 120 // the words stand together, in this order
	forOwnTown = 30  // in the place asked for, by its own record
	forNear    = 20  // its address names that place
	lessOther  = 6   // for each other word of the name, ten at most
	mostShared = 8   // places offered for a name many hotels have
)

// PlaceChoice is a place to choose, when a name or town could mean several.
type PlaceChoice struct {
	Name, State, Town string
	N                 int
}

// Listing is one numbered page of a list, and how many hotels it has in all.
// Meant is the spelling used instead of what was typed. Close says nothing
// matched, and these hotels have only some of the words.
type Listing struct {
	Hotels  []Card
	Total   int
	Meant   string
	Close   bool
	Plan    Plan
	Choices []PlaceChoice // several places it could be
	Clash   string        // the place asked for in words isn't the one chosen in the filter
	Maybe   *PlaceChoice  // a much bigger place one slip away
	Unsaid  int           // hotels left out only because nobody told us whether they have it
}

// sought is one hotel found, and its points.
type sought struct {
	i      uint32
	points int32
}

// hunt finds the hotels with all of some words.
type hunt struct {
	f      *finder
	last   []int32 // the last word each hotel had
	points []int32
	most   []int32 // what that word was worth
	round  int32
	needed int32
	hits   []uint32
}

// Each active query gets its own scratch space. Store only integer slices
// between requests, never the index, the query or returned results.
var huntPool sync.Pool

func newHunt(f *finder) *hunt {
	n := len(f.list)
	h, _ := huntPool.Get().(*hunt)
	if h == nil || cap(h.last) < n {
		return &hunt{f: f, last: make([]int32, n), points: make([]int32, n), most: make([]int32, n)}
	}
	h.f = f
	h.last, h.points, h.most = h.last[:n], h.points[:n], h.most[:n]
	clear(h.last) // points and most are assigned on the first match
	h.round = 0
	return h
}

func (h *hunt) release() {
	if cap(h.last) > 100000 || cap(h.hits) > 200000 {
		return
	}
	h.f = nil
	h.hits = h.hits[:0]
	huntPool.Put(h)
}

func (h *hunt) begin() { h.round++; h.needed = 0; h.hits = h.hits[:0] }

// word gives points to every hotel that has word no; only those that had every
// word before it count.
func (h *hunt) word(no, less int32) {
	want := h.round<<5 | h.needed // the words before it
	for _, x := range h.f.seen[no] {
		i := x >> fieldBits
		worth := int32(forAddress)
		if x&inName != 0 {
			worth = forName
		} else if x&inTown != 0 {
			worth = forTown
		}
		worth = max(worth-less, 1)
		switch {
		case h.last[i] == want+1: // this word again, by another spelling
			if worth > h.most[i] {
				h.points[i] += worth - h.most[i]
				h.most[i] = worth
			}
		case h.needed == 0 || h.last[i] == want:
			if h.needed == 0 {
				h.points[i] = 0
			}
			h.last[i], h.most[i] = want+1, worth
			h.points[i] += worth
			h.hits = append(h.hits, i)
		}
	}
}

func (h *hunt) next() { h.needed++ }

// found is the hotels that had them all.
func (h *hunt) found() []sought {
	want, out := h.round<<5|h.needed, make([]sought, 0, min(len(h.hits), len(h.f.list)))
	for _, i := range h.hits {
		if h.last[i] == want {
			h.last[i] = -1 // once
			out = append(out, sought{i, h.points[i]})
		}
	}
	return out
}

// spelt is a known word and how far it is from the one typed.
type spelt struct{ no, less int32 }

// asTyped is the word itself, or its plural.
func (f *finder) asTyped(w string) (out []spelt) {
	for _, x := range []string{w, w + "s", strings.TrimSuffix(w, "s")} {
		if no, ok := f.words[x]; ok && (x == w || len(w) > 3) && (len(out) == 0 || out[0].no != no) {
			less := int32(0)
			if x != w {
				less = 2
			}
			out = append(out, spelt{no, less})
		}
	}
	return out
}

// beginning is the words that begin with w.
func (f *finder) beginning(w string) (out []spelt) {
	at := sort.Search(len(f.sorted), func(i int) bool { return f.vocab[f.sorted[i]] >= w })
	for ; at < len(f.sorted) && strings.HasPrefix(f.vocab[f.sorted[at]], w); at++ {
		if no := f.sorted[at]; !f.glued[no] && len(f.vocab[no]) > len(w) {
			out = append(out, spelt{no, lessBegin})
		}
	}
	return out
}

// longBeginning leaves out one and two letters, which begin a word of almost
// every hotel.
func (f *finder) longBeginning(w string) []spelt {
	if len(w) < 3 {
		return nil
	}
	return f.beginning(w)
}

func (f *finder) middle(w string) (out []spelt) {
	if len(w) < 3 {
		return nil
	}
	for no, x := range f.vocab {
		if !f.glued[no] && len(x) > len(w) && strings.Contains(x, w) {
			out = append(out, spelt{int32(no), lessInside})
		}
	}
	return out
}

// nearly is the known words a slip or two away: one in a word of four to six
// letters, two in a longer one. At most twelve, the closest and commonest.
func (f *finder) nearly(w string) []spelt {
	slips := 1
	switch {
	case len(w) < 4 || len(w) > 36 || strings.ContainsAny(w, "0123456789"):
		return nil
	case len(w) > 6:
		slips = 2
	}
	var out []spelt
	for size := len(w) - slips; size <= len(w)+slips; size++ {
		for _, no := range f.bySize[size] {
			x := f.vocab[no]
			// People rarely miss the first letter, and "cape" isn't "tape".
			if x[0] != w[0] && len(w) < 7 {
				continue
			}
			if d := slip(w, x, slips); d > 0 && d <= slips {
				out = append(out, spelt{no, int32(d) * lessSlip})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.less != b.less {
			return a.less < b.less
		}
		if x, y := len(f.seen[a.no]), len(f.seen[b.no]); x != y {
			return x > y
		}
		return f.vocab[a.no] < f.vocab[b.no]
	})
	return out[:min(12, len(out))]
}

// named is the hotels called exactly that.
func (f *finder) named(key string) (out []uint32) {
	w := strings.Fields(key)
	if len(w) == 0 {
		return nil
	}
	rare := int32(-1)
	for _, x := range w {
		no, ok := f.words[x]
		if !ok {
			return nil
		}
		if rare < 0 || len(f.seen[no]) < len(f.seen[rare]) {
			rare = no
		}
	}
	for _, x := range f.seen[rare] {
		if i := x >> fieldBits; x&inName != 0 && f.list[i].key == key {
			out = append(out, i)
		}
	}
	return out
}

// where is which hotels may be shown, and what being in the place is worth.
type where struct {
	f      *finder
	state  int16 // chosen in a filter
	has    uint16
	in     map[uint32]bool // chosen town → own record
	limits bool
}

func (w where) ok(i uint32) bool {
	e := &w.f.list[i]
	if w.state != 0 && e.state != w.state || w.has&^e.has != 0 {
		return false
	}
	if w.limits {
		_, in := w.in[i]
		return in
	}
	return true
}

// members is the hotels in the towns, and whether their own record says so.
func (f *finder) members(towns []int32) []byte {
	// 0 absent, 1 nearby, 2 own town. A direct match always wins.
	out := make([]byte, len(f.list))
	for _, t := range towns {
		for _, x := range f.towns[t].hotels {
			out[x>>1] = max(out[x>>1], 2-byte(x&1))
		}
	}
	return out
}

// answer is every hotel that fits, best first.
func (f *finder) answer(fd Find) (Listing, []sought) {
	p := f.plan(fd.Q, true)
	l := Listing{Plan: p}
	ok := where{f: f, state: f.stateNo(fd.State), has: uint16(fd.Has | p.Has)}
	if fd.State != "" && ok.state == 0 {
		return l, nil
	}
	if fd.City != "" { // chosen, so exactly that
		ok.limits, ok.in = true, map[uint32]bool{}
		for _, t := range f.byTown[strings.Join(plain(fd.City), " ")] {
			for _, x := range f.towns[t].hotels {
				if x&1 == 0 {
					ok.in[x>>1] = true
				}
			}
		}
		if ok.state != 0 && f.states[strings.Join(plain(fd.City), " ")] == ok.state { // "Kano" in Kano
			for i, e := range f.list {
				if e.state == ok.state && e.capital {
					ok.in[uint32(i)] = true
				}
			}
		}
	}
	placed := p.Said != ""
	var in []byte
	if len(p.towns) > 0 {
		in = f.members(p.towns)
	}
	if p.itself = p.itself && slices.ContainsFunc(f.list, func(e entry) bool { return e.state == p.state && e.capital }); p.itself {
		p.Town = p.State
	}
	inPlace := func(i uint32) (int32, bool) {
		if len(p.towns) > 0 {
			if in[i] == 2 {
				return forOwnTown, true
			}
			return forNear, in[i] != 0
		}
		if f.list[i].state != p.state {
			return 0, false
		}
		if f.list[i].capital { // "in Enugu": the city before the rest of the state
			return forOwnTown, true
		}
		return forNear, !p.itself
	}
	if ok.state != 0 && placed && len(p.Words) == 0 {
		there := p.state == ok.state
		for _, t := range p.towns {
			there = there || f.towns[t].state == ok.state
		}
		if !there {
			l.Clash = p.Said
			return l, nil
		}
	}

	if p.Clash != "" { // "Lagos Kano": which one is asked, not guessed
		l.Choices = f.which(p, ok)
		return l, nil
	}
	if len(p.Words) == 0 { // a place, something it must have, or nothing at all
		var out []sought
		all := func(ok where) (n []sought) {
			for i := range f.list {
				if !ok.ok(uint32(i)) {
					continue
				}
				points := int32(0)
				if placed {
					var yes bool
					if points, yes = inPlace(uint32(i)); !yes {
						continue
					}
				}
				n = append(n, sought{uint32(i), points})
			}
			return n
		}
		out = all(ok)
		if need := ok.has; need != 0 {
			loose := ok
			loose.has = 0
			l.Unsaid = len(all(loose)) - len(out)
		}
		if placed { // "Delta Hotel" may be one hotel's name
			for _, i := range f.named(strings.Join(plain(fd.Q), " ")) {
				if ok.ok(i) && len(plain(fd.Q)) > len(p.either) {
					at := -1
					for j := range out {
						if out[j].i == i {
							at = j
						}
					}
					if at < 0 {
						out = append(out, sought{i, 0})
						at = len(out) - 1
					}
					out[at].points += forWhole
				}
			}
		}
		if len(strings.Fields(p.Typed)) > 1 { // "My Place Hotel Ibadan": only ordinary words, and still a name
			for _, i := range f.named(p.Typed) {
				for j := range out {
					if out[j].i == i {
						out[j].points += forWhole
					}
				}
			}
		}
		for j := range out { // "good price hotel kaduna": ordinary words, but one hotel has them all
			if len(p.Chat) > 0 && f.saysIt(out[j].i, p.Chat) {
				out[j].points += forPhrase
			}
		}
		l.Meant = p.Meant
		l.Choices = f.which(p, ok)
		return l, f.order(out)
	}

	h := newHunt(f)
	defer h.release()
	core := []string{}
	for _, w := range p.Words {
		if !kindWords[w] {
			core = append(core, w)
		}
	}
	typed, coreKey := p.Typed, strings.Join(core, " ")
	kind := sameKind(typed)
	words := make([][]spelt, len(p.Words))
	try := func(list [][]spelt, place bool) []sought {
		h.begin()
		for _, w := range list {
			for _, x := range w {
				h.word(x.no, x.less)
			}
			h.next()
		}
		matches := h.found()
		out := matches[:0]
		for _, x := range matches {
			if !ok.ok(x.i) {
				continue
			}
			if place {
				points, yes := inPlace(x.i)
				if !yes && !p.Sure && f.saysIt(x.i, p.either) { // "Lagos Palace" in Abuja
					points, yes = forNear/4, true
				}
				if !yes {
					continue
				}
				x.points += points
			}
			x.points += f.nameIs(x.i, typed, coreKey, kind, p)
			out = append(out, x)
		}
		return out
	}
	each := func(find func(string) []spelt, only func(int) bool) [][]spelt {
		out := make([][]spelt, len(words))
		for i, w := range p.Words {
			if out[i] = words[i]; only == nil || only(i) {
				out[i] = append(append([]spelt{}, words[i]...), find(w)...)
			}
		}
		return out
	}
	unknown := func(i int) bool { return len(words[i]) == 0 }
	words = each(f.asTyped, nil)
	exact := words
	list := try(words, placed)
	if len(list) == 0 { // beginnings: of the words nobody has, then of all
		words = each(f.longBeginning, unknown)
		if list = try(words, placed); len(list) == 0 {
			list = try(each(f.longBeginning, nil), placed)
		}
	}
	if len(list) == 0 {
		list = try(each(f.middle, nil), placed)
	}
	if len(list) == 0 && placed && !p.Sure { // the place was only a word of the name or address
		again := p
		again.Words = append(append([]string{}, p.Words...), p.either...)
		more := append(append([][]spelt{}, words...), make([][]spelt, len(p.either))...)
		for i, w := range p.either {
			more[len(words)+i] = f.asTyped(w)
		}
		list = try(more, false)
	}
	right := append([]string{}, p.Words...)
	if len(list) == 0 { // a slip of the finger
		words = exact
		fixed := each(f.nearly, unknown)
		if list = try(fixed, placed); len(list) == 0 {
			fixed = each(f.nearly, nil)
			list = try(fixed, placed)
		}
		if len(list) > 0 {
			list = f.order(list)
			for i := range right {
				if s := f.usedBy(list[0].i, fixed[i]); s != "" {
					right[i] = s
				}
			}
		}
	}
	if len(list) > 0 {
		if fixed := strings.Join(right, " "); fixed != strings.Join(p.Words, " ") || p.Meant != "" {
			l.Meant = strings.TrimSpace(fixed + " " + strings.Join(p.either, " "))
		}
		l.Choices = f.shared(list, coreKey, p, ok)
		return l, f.order(list)
	}

	// Nothing has them all: those with some of them, the most first.
	some := map[uint32]int32{}
	longs := 0
	for i, w := range append(append([]string{}, p.Words...), p.either...) {
		if len(w) < 3 { // "11" alone says nothing
			continue
		}
		longs++
		h.begin()
		var list []spelt
		if list = f.asTyped(w); len(list) == 0 && i < len(p.Words) {
			if list = f.beginning(w); len(list) == 0 {
				list = f.nearly(w)
			}
		}
		for _, x := range list {
			h.word(x.no, x.less)
		}
		h.next()
		for _, x := range h.found() {
			if ok.ok(x.i) {
				worth := x.points + 100
				if i < len(p.Words) { // the hotel's name says more than the place
					worth *= 3
				}
				some[x.i] += worth
			}
		}
	}
	if len(p.Words)+len(p.either) < 2 || longs == 0 {
		return l, nil
	}
	if placed { // the place was understood: hotels there, and that name if it is somewhere else
		there, any := map[uint32]int32{}, false
		for i := range f.list {
			if points, yes := inPlace(uint32(i)); yes && ok.ok(uint32(i)) {
				there[uint32(i)], any = some[uint32(i)]+points, true
			}
		}
		if any {
			for i := range some {
				if _, yes := there[i]; !yes && len(core) > 0 && f.saysIt(i, p.Words) {
					there[i] = some[i] + forWhole
				}
			}
			some = there
		}
	}
	for i, n := range some {
		list = append(list, sought{i, n + f.nameIs(i, typed, coreKey, kind, p)})
	}
	l.Close = len(list) > 0
	return l, f.order(list)
}

// saysIt says whether the hotel's name has all these words.
func (f *finder) saysIt(i uint32, w []string) bool {
	k := " " + f.list[i].key + " "
	for _, x := range w {
		if !strings.Contains(k, " "+x+" ") {
			return false
		}
	}
	return true
}

// sameKind writes hotel, suite and apartment always the same way.
var singular = strings.NewReplacer(" hotels ", " hotel ", " suites ", " suite ", " apartments ", " apartment ", " resorts ", " resort ", " lodges ", " lodge ")

func sameKind(key string) string { return singular.Replace(" " + key + " ") }

// nameIs is what the name as a whole is worth.
func (f *finder) nameIs(i uint32, typed, core, kind string, p Plan) (n int32) {
	e := &f.list[i]
	switch {
	case e.key == typed || e.key == typed+" "+strings.Join(p.either, " "):
		n = forWhole + forCore
	case e.singular == kind: // "Royal Hotels" for "royal hotel"
		n = forWhole + forCore - 10
	case core != "" && e.core == core:
		n = forCore
		if len(p.Kinds) > 0 {
			n = otherKind
			for _, w := range p.Kinds {
				if strings.Contains(" "+e.key+" ", " "+w+" ") {
					n = forCore
				}
			}
		}
	case strings.HasPrefix(typed, "the ") && e.key == typed[4:], strings.HasPrefix(e.key, "the ") && e.key[4:] == typed:
		n = forWhole
	}
	k := " " + e.key + " "
	if p.lead != "" && strings.Contains(sameKind(e.key), sameKind(p.lead)) { // "Delta Continental": the place is part of the name
		n += forWhole + forPhrase
	}
	if strings.Contains(typed, " ") && strings.Contains(k, " "+typed+" ") {
		n += forPhrase
	}
	if strings.Contains(core, " ") && strings.Contains(k, " "+core+" ") {
		n += forOrder
	}
	if strings.HasPrefix(k, " "+core+" ") {
		n += forOrder / 4
	}
	for _, w := range p.Kinds {
		if strings.Contains(k, " "+w+" ") {
			n += forKind
		}
	}
	if x, y := strings.Count(e.core, " "), strings.Count(core, " "); x > y {
		n -= lessOther * int32(min(x-y, 10))
	}
	return n
}

// usedBy is the spelling, of these, that a hotel has.
func (f *finder) usedBy(i uint32, list []spelt) string {
	for _, s := range list {
		l := f.seen[s.no]
		at := sort.Search(len(l), func(j int) bool { return l[j]>>fieldBits >= i })
		if at < len(l) && l[at]>>fieldBits == i {
			return f.vocab[s.no]
		}
	}
	return ""
}

func (f *finder) order(list []sought) []sought {
	sort.Slice(list, func(a, b int) bool {
		return list[a].points > list[b].points || list[a].points == list[b].points && list[a].i < list[b].i
	})
	return list
}

// which is the places a town's name could be, when it is in several states.
func (f *finder) which(p Plan, ok where) (out []PlaceChoice) {
	seen := map[int16]bool{}
	for _, t := range p.towns {
		x := f.towns[t]
		if ok.state != 0 && x.state != ok.state || seen[x.state] || ok.limits {
			continue
		}
		seen[x.state] = true
		out = append(out, PlaceChoice{x.name, States[x.state-1], x.name, x.n})
	}
	if p.Clash != "" {
		out = nil
		for _, k := range []string{p.Clash, p.Said} {
			s, t := f.placeOf(strings.Fields(k))
			c := PlaceChoice{}
			if s > 0 {
				c.State = States[s-1]
			} else if len(t) > 0 {
				c.State, c.Town = States[f.towns[t[0]].state-1], f.towns[t[0]].name
			}
			c.Name = c.Town
			for _, e := range f.list {
				if c.Town == "" && e.state == s {
					c.N++
				}
			}
			if c.Town != "" {
				c.N = f.towns[t[0]].n
			}
			out = append(out, c)
		}
	}
	if len(out) < 2 {
		return nil
	}
	return out[:min(len(out), mostShared)]
}

// shared is where the hotels with just this name are, when they are in
// several places and none was asked for.
func (f *finder) shared(list []sought, core string, p Plan, ok where) (out []PlaceChoice) {
	if core == "" || p.Said != "" || ok.limits {
		return nil
	}
	at := map[string]int{}
	for _, x := range list {
		e := &f.list[x.i]
		if e.core != core || e.state == 0 {
			continue
		}
		s := States[e.state-1]
		i, had := at[s]
		if !had {
			i = len(out)
			at[s] = i
			out = append(out, PlaceChoice{State: s})
		}
		out[i].N++
	}
	if len(out) < 2 {
		return nil
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].N > out[j].N || out[i].N == out[j].N && out[i].State < out[j].State })
	return out[:min(len(out), mostShared)]
}

// Numbered is page n of what was asked for. The order depends only on the
// directory and the question, so pages never repeat or skip a hotel while the
// directory stays the same.
func (g *Store) Numbered(ctx context.Context, fd Find, n, size int) (Listing, error) {
	f, err := g.finder(ctx)
	if err != nil {
		return Listing{}, err
	}
	// The unfiltered index already has the final listing order. Only
	// materialize this page, even when there are thousands more results.
	if fd.Q == "" && fd.City == "" && fd.State == "" && fd.Has == 0 && size > 0 {
		l := Listing{Total: len(f.list)}
		if n > 1 && n-1 > l.Total/size {
			return l, nil
		}
		first := min((max(n, 1)-1)*size, l.Total)
		page := make([]sought, min(size, l.Total-first))
		for i := range page {
			page[i].i = uint32(first + i)
		}
		l.Hotels, err = g.cards(ctx, f, page)
		return l, err
	}
	l, list := f.answer(fd)
	l.Total = len(list)
	if n <= 1 && strings.TrimSpace(fd.Q) != "" {
		few := l.Total
		if l.Close { // only some of the words: not found
			few = 0
		}
		if c, ok := f.maybe(fd, l.Plan, few); ok {
			l.Maybe = &c
		}
	}
	if l.Close {
		l.Total = min(l.Total, 5*size) // past a few pages they are hardly close
	}
	from := min((max(n, 1)-1)*size, l.Total)
	page := list[from:min(from+size, l.Total)]
	if l.Hotels, err = g.cards(ctx, f, page); err != nil || strings.TrimSpace(fd.Q) == "" && fd.Has == 0 {
		return l, err
	}
	at := 0
	for i := range l.Hotels { // a hotel taken down since is missing here
		for f.list[page[at].i].id != l.Hotels[i].ID {
			at++
		}
		l.Hotels[i].Why = f.why(page[at].i, l.Plan, fd, l.Close)
	}
	return l, nil
}

// cards reads hotels as they are now; one no longer public is left out.
func (g *Store) cards(ctx context.Context, f *finder, list []sought) ([]Card, error) {
	if len(list) == 0 {
		return nil, nil
	}
	items := make([]Measured, len(list))
	for i, x := range list {
		items[i].ID = f.list[x.i].id
	}
	return g.guestCards(ctx, items, false)
}

// Suggest is a few hotels with at least one of the words in their name, and
// the rest anywhere. Typing a town alone offers the town, not its hotels.
func (g *Store) Suggest(ctx context.Context, q string, n int) ([]Suggestion, error) {
	f, err := g.finder(ctx)
	if err != nil {
		return nil, err
	}
	cards, err := g.cards(ctx, f, f.suggest(q, n))
	var out []Suggestion
	for _, c := range cards {
		where := c.City
		if s := c.State; s != "" && !strings.EqualFold(s, where) {
			if s == "FCT" {
				s = "Abuja"
			}
			if where != "" {
				where += ", "
			}
			where += s
		}
		out = append(out, Suggestion{c.Name, where, c.URL, "hotel"})
	}
	return out, err
}

func (f *finder) suggest(q string, n int) []sought {
	p := f.plan(q, false)
	if p.Said != "" { // the place's words must be there too, wherever that is
		p.Words = append(p.Words, p.either...)
	}
	if len(p.Words) == 0 {
		return nil
	}
	h := newHunt(f)
	defer h.release()
	core := strings.Join(p.Words, " ")
	kind := sameKind(p.Typed)
	for _, find := range []func(string) []spelt{f.beginning, f.nearly} {
		h.begin()
		for i, w := range p.Words {
			list := f.asTyped(w)
			if i == len(p.Words)-1 || len(list) == 0 { // still being typed
				list = append(list, find(w)...)
			}
			for _, x := range list {
				h.word(x.no, x.less)
			}
			h.next()
		}
		matches := h.found()
		out := matches[:0]
		for _, x := range matches {
			k := " " + f.list[x.i].key
			named := false
			for _, w := range p.Words {
				named = named || strings.Contains(k, " "+w[:min(3, len(w))])
			}
			if named && x.points >= forName-2*lessSlip {
				x.points += f.nameIs(x.i, p.Typed, core, kind, p)
				if strings.HasPrefix(k, " "+p.Typed) {
					x.points += forOrder
				}
				out = append(out, x)
			}
		}
		if len(out) > 0 {
			out = f.order(out)
			return out[:min(n, len(out))]
		}
	}
	return nil
}
