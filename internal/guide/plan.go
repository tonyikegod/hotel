package guide

import (
	"context"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Reading what somebody typed (T187): which part is a place, which part is
// something the hotel must have, and which words are left to look for. Every
// rule is written out here; nothing is guessed by a model. What isn't
// understood stays a word to look for.

// Plan is a question, understood.
type Plan struct {
	Words  []string // needed: in the name, or where it is
	Kinds  []string // "suites", "guest house": better with it
	Has    int      // facilities asked for in words
	State  string   // the place, when one is named
	Town   string
	Sure   bool // "in Aba": the place itself, not a hotel's name
	Near   bool // "near me"
	Clash  string
	Lack   []string // asked for, but not something we keep a record of: "spa"
	Not    []string // "without a bar": nobody told us who has none
	Chat   []string // ordinary words with nothing to look for: "prices", "dey"
	Inside Inside   // "Oredo", "Ikeja airport": what is said isn't a town, but is in one
	Vague  string   // "near the airport": which one?
	Wrong  string   // the state typed beside a town that is in another one
	Old    string   // a state that is now several
	Typed  string   // all of it but the place, as Key writes it
	Said   string   // the place, as typed
	Meant  string   // the place's right spelling, when it was put right
	Almost string   // a place with hotels one slip away from a real place that was typed
	lead   string   // all of it, when the place came first and could be part of a name
	itself bool     // the town a state is called after, not the state
	towns  []int32
	state  int16
	either []string // the place's words, in case they are part of a name
}

// Place is the place as looked for, one spelling for each.
func (p Plan) Place() string { return strings.Join(p.either, " ") }

// Read says how a question is understood.
func (g *Store) Read(ctx context.Context, q string) (Plan, error) {
	f, err := g.finder(ctx)
	if err != nil {
		return Plan{}, err
	}
	return f.plan(q, true), nil
}

const mostWords = 16

// needWords are the ways people ask for a facility, in Facilities' order. The
// first are clear by themselves; the others only after "with".
var needWords = []struct{ clear, with string }{
	{"wifi,wi fi,free wifi,free internet,wify,wiffi,wify connection", "internet,wireless"},
	{"swimming pool", "pool,swimming"},
	{"car park,parking space,free parking,space to park,where to park,place to park", "parking"},
	{"", "restaurant,food"},
	{"", "bar,lounge"},
	{"gymnasium,fitness centre,fitness center", "gym,fitness"},
	{"air conditioning,air conditioner,air condition,air conditioned", "ac,a c"},
	{"24 hours light,24 hour light,24hrs light,constant light,24 hours electricity,constant electricity,steady light,24 hours power,power backup,backup power,uninterrupted light,uninterrupted electricity,uninterrupted power,uninterrupted power supply,stable light,stable electricity,stable power,regular light,24 7 electricity,24 7 power,24 7 power supply,24 hour electricity,24 hour power", "generator,gen,light,electricity,power,inverter,solar,solar power,24 7 light,nepa"},
	{"conference hall,event hall,meeting room", "conference,event space,event centre,event center,hall"},
}

var needs, needsWith = func() (a, b map[string]int) {
	a, b = map[string]int{}, map[string]int{}
	for i, x := range needWords {
		for _, w := range strings.Split(x.clear, ",") {
			if w != "" {
				a[w], b[w] = 1<<i, 1<<i
			}
		}
		for _, w := range strings.Split(x.with, ",") {
			b[w] = 1 << i
		}
	}
	return a, b
}()

var into = words2("in at around within near for inside on along off")

// withWords come before something the hotel must have.
var withWords = words2("with has have having get gets offer offers")

// chat are words people write to a person. Beside a place or something the
// hotel must have they say nothing more; alone they may be a name.
var chat = words2(`make see dey wey abeg which what where who can please pls kindly could you we me us looking look search give get sleep somewhere list names name number numbers phone contact contacts address price prices cost rate rates cheapest
 their there very really that this it be or and but also so do does open now safe clean neat decent quiet popular nearest closest top rated hour hours hrs 24 7 online reservation reservations booked spend night nights going travelling visiting around between from people family
 one all more other best standard currently available vacancy vacancies`)

// lacks are things people ask for that no hotel's record says anything about.
// The first are clear by themselves, the others only after "with".
var lacksClear, lacksWith = func() (a, b map[string]string) {
	a, b = map[string]string{}, map[string]string{}
	for say, x := range map[string][2]string{
		"breakfast": {"free breakfast,bed and breakfast", "breakfast"}, "room for pets": {"pet friendly,pets allowed", "pets,pet"}, "a spa": {"", "spa,massage,sauna"}, "a jacuzzi": {"", "jacuzzi,bathtub,bath tub"},
		"a lift": {"", "lift,elevator"}, "a tennis court": {"tennis court", ""}, "a nightclub": {"", "nightclub,night club,club"}, "a casino": {"", "casino"}, "laundry": {"", "laundry"}, "a kitchen": {"", "kitchen,kitchenette"},
		"a balcony": {"", "balcony"}, "television": {"", "tv,dstv,television,netflix"}, "airport pickup": {"airport pickup,airport shuttle", "shuttle,pickup"}, "step-free access": {"wheelchair access,wheelchair friendly", "wheelchair"},
		"hot water": {"", "hot water,water heater"}, "a star rating": {"1 star,2 star,3 star,4 star,5 star,one star,two star,three star,four star,five star,3 stars,4 stars,5 stars", ""},
		"security": {"", "security,cctv"}, "a sea view": {"sea view,ocean view", ""}, "room service": {"", "room service"}, "a playground": {"", "playground"},
	} {
		for i, m := range []map[string]string{a, b} {
			for _, w := range strings.Split(x[i], ",") {
				if w != "" {
					m[w], b[w] = say, say
				}
			}
		}
	}
	return a, b
}()

// oldStates are states that were divided.
var oldStates = map[string][2]string{"bendel": {"edo", "delta"}, "gongola": {"adamawa", "taraba"}}

// plan reads a question. whole is for a search; while someone still types, a
// place alone is left as words.
func (f *finder) plan(q string, whole bool) Plan {
	w := plain(q)
	w = w[:min(len(w), mostWords)]
	var p Plan
	if len(w) == 0 {
		return p
	}
	// a hotel's whole name is that, whatever words are in it
	asked := whole && len(f.named(strings.Join(w, " "))) == 0
	var after []string // what came after "with" and isn't a facility
	if asked {
		w, after = p.takeLacks(w)
		w = p.takeNeeds(w)
	}
	w, p.Near = takeNear(w)
	if asked {
		p.Vague = vague(w)
		w = f.takeInside(&p, w)
	}
	if asked { // "hotels in Onitsha not Asaba": the second only says which isn't meant
		if i := slices.Index(w, "not"); i > 0 && i+1 < len(w) && f.isPlace(w[:i]) > 0 && f.isPlace(w[i+1:]) == len(w)-i-1 {
			w = w[:i]
		}
	}
	if asked { // "Garki, AC, parking"
		w = f.takeTail(&p, w)
	}
	w = f.takePlace(&p, w, whole, asked)
	p.Typed = strings.Join(w, " ")
	for _, x := range w {
		switch {
		case kindWords[x]:
			p.Kinds = append(p.Kinds, x)
		case !quiet[x]:
			p.Words = append(p.Words, x)
		}
	}
	if asked {
		f.talk(&p, after)
	}
	if len(p.Words) == 0 {
		p.Words, p.Kinds = p.Kinds, nil
		for i, x := range p.Words { // few hotels call themselves one; many are
			if strings.HasPrefix(x, "shortlet") {
				p.Words, p.Kinds = []string{"apartments"}, append(p.Words[:i:i], p.Words[i+1:]...)
				break
			}
		}
	}
	if len(p.Words) == 0 && p.Said == "" && len(p.Lack)+len(p.Not) == 0 && p.Has == 0 && !p.Near && len(p.Chat) > 0 {
		p.Words, p.Chat = p.Chat, nil
	}
	if len(p.Words) == 1 && p.Said == "" {
		if now, ok := oldStates[p.Words[0]]; ok {
			p.Old, p.Clash, p.Said, p.either, p.Words = strings.ToUpper(p.Words[0][:1])+p.Words[0][1:], now[0], now[1], []string{now[1]}, nil
		}
	}
	return p
}

// takeLacks takes out what no record can answer. What follows "with" and
// isn't known at all is given back too, in case it is one more such thing.
func (p *Plan) takeLacks(w []string) (out, after []string) {
	with := false
next:
	for i := 0; i < len(w); {
		no := 0
		if w[i] == "except" || w[i] == "excluding" { // "except ones with a gym"
			for no = 1; i+no < len(w) && (w[i+no] == "ones" || w[i+no] == "those" || w[i+no] == "the" || w[i+no] == "with" || w[i+no] == "a"); no++ {
			}
		}
		if w[i] == "without" || w[i] == "no" {
			no = 1
			if i+1 < len(w) && (w[i+1] == "a" || w[i+1] == "any") {
				no = 2
			}
		}
		for n := min(3, len(w)-i-no); n > 0; n-- {
			k := strings.Join(w[i+no:i+no+n], " ")
			say := lacksClear[k]
			if say == "" && (with || no > 0) {
				say = lacksWith[k]
			}
			if no > 0 && needsWith[k] != 0 {
				say = k
			}
			if say == "" {
				continue
			}
			if no > 0 {
				p.Not = append(p.Not, say)
			} else {
				p.Lack = append(p.Lack, say)
			}
			for len(out) > 0 && (withWords[out[len(out)-1]] || out[len(out)-1] == "a" || out[len(out)-1] == "and") {
				out = out[:len(out)-1]
			}
			i += no + n
			continue next
		}
		switch {
		case withWords[w[i]]:
			with = true
		case into[w[i]]:
			with = false
		case with:
			after = append(after, w[i])
		}
		out = append(out, w[i])
		i++
	}
	return out, after
}

// whereWords ask for nothing by themselves: "where is the nearest hotel".
var whereWords = words2("where is are what which find show")

// takeNear takes out "near me" and its like.
func takeNear(w []string) ([]string, bool) {
	k := " " + strings.Join(w, " ") + " "
	near := false
	for _, x := range []string{" close to me ", " closest to me ", " nearest to me ", " near to me ", " near me ", " around me ", " to me ", " near us ", " around us ", " around here ", " near here ", " close by ", " within my area ", " in my area ", " around my area ", " my area ", " my location ", " where i am ", " my current location "} {
		if strings.Contains(k, x) {
			k, near = strings.Replace(k, x, " ", 1), true
		}
	}
	if !near { // "nearest hotel", "hotels nearby", with nothing else said
		var rest []string
		for _, x := range w {
			if x == "nearest" || x == "closest" || x == "nearby" {
				near = true
			} else if !quiet[x] && !withWords[x] && !whereWords[x] {
				rest = append(rest, x)
			}
		}
		if near = near && len(rest) == 0; !near {
			return w, false
		}
		k = strings.NewReplacer(" nearest ", " ", " closest ", " ", " nearby ", " ").Replace(k)
	}
	return strings.Fields(k), true
}

// talk drops ordinary words, but only when everything that is left is one:
// "hotel prices in Lokoja" asks for Lokoja, "Good Price Hotel" for a hotel.
func (f *finder) talk(p *Plan, after []string) {
	if p.Said == "" && p.Has == 0 && !p.Near && len(p.Lack)+len(p.Not) == 0 || len(p.Words) == 0 {
		return
	}
	var said, lack []string
	has := 0
	for _, x := range p.Words {
		n, err := strconv.Atoi(x)
		switch {
		case chat[x] || err == nil && n < 100:
			said = append(said, x)
		case needsWith[x] != 0 && p.Said != "": // "Garki, ac, parking"
			has |= needsWith[x]
			said = append(said, x) // or a hotel called "Pool" in that place
		case slices.Contains(after, x):
			lack = append(lack, x)
		default:
			return
		}
	}
	if has != 0 && f.inNames(append(append([]string{}, p.Words...), p.Kinds...), p.state) { // "Light House Calabar"
		return
	}
	if p.Has |= has; len(lack) > 0 {
		p.Lack = append(p.Lack, strings.Join(lack, " "))
	}
	p.Words, p.Chat = nil, said
}

func (p *Plan) takeNeeds(w []string) []string {
	var out []string
	with := false
next:
	for i := 0; i < len(w); {
		for n := min(4, len(w)-i); n > 0; n-- {
			k := strings.Join(w[i:i+n], " ")
			bit := needs[k]
			if with && bit == 0 {
				bit = needsWith[k]
			}
			if bit != 0 {
				p.Has |= bit
				i += n
				continue next
			}
		}
		switch w[i] {
		case "in", "at", "near", "around", "for":
			with = false
		default:
			with = with || withWords[w[i]]
		}
		out = append(out, w[i])
		i++
	}
	if len(out) > 0 && p.Has != 0 { // "with", "and" and "a" that are left hanging
		kept := out[:0]
		for i, x := range out {
			last := i == len(out)-1
			if (withWords[x] || x == "and" || x == "a") && (last || into[out[i+1]] || out[i+1] == "and" || x != "and") {
				continue
			}
			kept = append(kept, x)
		}
		out = kept
	}
	return out
}

// placeOf is the state or towns some words name.
func (f *finder) placeOf(w []string) (int16, []int32) {
	k := strings.Join(w, " ")
	towns := f.byTown[k]
	if also := townAlso[k]; also != "" { // some records say "Benin", others "Benin City"
		towns = append(append([]int32{}, f.byTown[also]...), towns...)
	}
	return f.states[k], towns
}

// placeEnds may follow a place without changing it: "Aba town", "Bonny Island".
var placeEnds = words2("city town island metropolis capital lga axis area centre center")

// takeTail takes facilities written after a place and nothing else.
func (f *finder) takeTail(p *Plan, w []string) []string {
	bits, end := 0, len(w)
	for end > 0 {
		x := w[end-1]
		if end > 1 && needsWith[w[end-2]+" "+x] != 0 {
			bits |= needsWith[w[end-2]+" "+x]
			end -= 2
		} else if needsWith[x] != 0 {
			bits |= needsWith[x]
			end--
		} else if x == "and" && end < len(w) {
			end--
		} else {
			break
		}
	}
	for end > 0 && quiet[w[end-1]] && !into[w[end-1]] {
		end--
	}
	n := f.isPlace(w[:end])
	if bits == 0 || n == 0 || !idle(w[:end-n]) && !(f.isPlace(w[:end-n]) > 0) {
		return w
	}
	p.Has |= bits
	return w[:end]
}

// takePlace finds the place a question ends with, and gives the words before
// it. "Royal Hotel Aba", "hotels in Aba, Abia", "Aba hotels".
func (f *finder) takePlace(p *Plan, all []string, whole, asked bool) []string {
	end := len(all)
	for end > 0 && quiet[all[end-1]] && !into[all[end-1]] || end > 1 && placeEnds[all[end-1]] && f.isPlace(all[:end]) == 0 {
		end--
	}
	if asked { // "Aba with phone numbers", "Yola and their prices"
		e := end
		for e > 0 && f.isPlace(all[:e]) == 0 && (chat[all[e-1]] || quiet[all[e-1]] || withWords[all[e-1]] || placeEnds[all[e-1]]) {
			e--
		}
		if e > 0 && f.isPlace(all[:e]) > 0 {
			end = e
		}
	}
	w := all[:end]
	n := f.isPlace(w)
	if n == 0 && asked {
		if rest, ok := f.placeFirst(p, w); ok {
			return rest
		}
	}
	if n == 0 {
		if n = f.nearlyPlace(p, w); n == 0 {
			return all
		}
		if p.Meant != "" {
			w = append(append([]string{}, w[:len(w)-n]...), strings.Fields(p.Meant)...)
			n = len(strings.Fields(p.Meant))
		}
	}
	at := len(w) - n
	state, towns := f.placeOf(w[at:])
	said := w[at:]
	if state > 0 && at > 0 { // "Ikeja Lagos", "Oyo Oyo": the town of that state
		before := w[:at]
		if x := before[len(before)-1]; len(before) > 1 && (x == "in" || x == "or" || x == "and" || x == "to") || x == "in" {
			before = before[:len(before)-1]
		}
		if m := f.isPlace(before); m > 0 {
			s, t := f.placeOf(before[len(before)-m:])
			var in []int32
			for _, x := range t {
				if f.towns[x].state == state {
					in = append(in, x)
				}
			}
			switch {
			case len(in) > 0:
				towns, at = in, len(before)-m
				said = w[at:]
			case s == state:
				towns, at = nil, len(before)-m
				said = w[at:]
			case s == 0 && f.countOf(t) > f.inState(before[len(before)-m:], state): // "Suleja Abuja": it is in Niger
				p.Wrong = States[state-1]
				state, towns, at = 0, t, len(before)-m
				said = w[at : at+m]
			case idle(before[:len(before)-m]): // "Lagos Kano": two different places and nothing else
				p.Clash = strings.Join(before[len(before)-m:], " ")
				towns, at = nil, len(before)-m
			default:
				towns = nil
			}
		} else {
			towns = nil
		}
	} else if state > 0 {
		towns = nil // "Kano" alone is the whole state
	} else if at > 1 && (w[at-1] == "or" || w[at-1] == "and") { // "Lekki or Yaba"
		if m := f.isPlace(w[:at-1]); m > 0 && idle(w[:at-1-m]) {
			p.Clash = strings.Join(w[at-1-m:at-1], " ")
			towns, at = nil, at-1-m
		}
	}
	// "Oyo town" is the town, "Oyo" the whole state. Abuja and Lagos are both.
	p.itself = state > 0 && len(towns) == 0 && end < len(all) && all[end] == "town" && States[state-1] != "FCT" && States[state-1] != "Lagos"
	left := w[:at]
	sure := len(left) > 0 && into[left[len(left)-1]]
	if sure {
		left = left[:len(left)-1]
	}
	left = append([]string{}, left...)
	for _, x := range all[end:] {
		if !placeEnds[x] {
			left = append(left, x)
		}
	}
	bare := onlyQuiet(left)
	if bare && !whole {
		p.Meant = ""
		return all
	}
	p.Sure = sure || bare
	p.Said, p.either = strings.Join(said, " "), said
	p.towns, p.state = towns, state
	one := len(towns) > 0
	for _, t := range towns {
		one = one && f.towns[t].state == f.towns[towns[0]].state
	}
	if one {
		p.state = f.towns[towns[0]].state
		p.Town, p.State = f.towns[towns[0]].name, States[p.state-1]
	} else if state > 0 {
		p.State = States[state-1]
	}
	return left
}

// idle is words that say nothing about which hotel is meant.
func idle(w []string) bool {
	for _, x := range w {
		if !quiet[x] && !chat[x] && !into[x] {
			return false
		}
	}
	return true
}

// countOf is how many hotels say they are in one of the towns.
func (f *finder) countOf(towns []int32) (n int) {
	for _, t := range towns {
		n += f.towns[t].n
	}
	return n
}

// inState is how many hotels of a state have all the words in their address
// or town: a part of Lagos may be called like a town of another state.
func (f *finder) inState(w []string, state int16) (n int) {
	no, ok := f.words[w[0]]
	if !ok {
		return 0
	}
next:
	for _, x := range f.seen[no] {
		i := x >> fieldBits
		if f.list[i].state != state || x&(inTown|inAddress) == 0 {
			continue
		}
		for _, other := range w[1:] {
			if no, ok := f.words[other]; !ok || f.whereIs(i, no)&(inTown|inAddress) == 0 {
				continue next
			}
		}
		n++
	}
	return n
}

// inNames says whether a hotel there has all the words in its name.
func (f *finder) inNames(w []string, state int16) bool {
	no, ok := f.words[w[0]]
	if !ok {
		return false
	}
	for _, x := range f.seen[no] {
		if i := x >> fieldBits; x&inName != 0 && (state == 0 || f.list[i].state == state) && f.saysIt(i, w) {
			return true
		}
	}
	return false
}

// whereIs is the fields of hotel i that have word no.
func (f *finder) whereIs(i uint32, no int32) uint32 {
	l := f.seen[no]
	if at := sort.Search(len(l), func(j int) bool { return l[j]>>fieldBits >= i }); at < len(l) && l[at]>>fieldBits == i {
		return l[at] & (1<<fieldBits - 1)
	}
	return 0
}

// placeFirst finds the place a question begins with: "Lokoja transit hotel".
// It may as well be the start of a name ("Lagos Palace"), so it isn't sure.
func (f *finder) placeFirst(p *Plan, w []string) ([]string, bool) {
	at := 0
	for at < len(w) && (idle(w[at : at+1])) && f.isPlace(w[:at+1]) == 0 {
		at++
	}
	for n := min(3, len(w)-at-1); n > 0; n-- {
		said := w[at : at+n]
		state, towns := f.placeOf(said)
		if state == 0 && len(towns) == 0 || f.isRoad(w, at+n) {
			continue
		}
		rest := append([]string{}, w[at+n:]...)
		if placeEnds[rest[0]] && len(rest) > 1 {
			rest = rest[1:]
		}
		if state > 0 {
			towns, p.state, p.State = nil, state, States[state-1]
		} else {
			for _, t := range towns {
				if f.towns[t].state != f.towns[towns[0]].state {
					return nil, false // several towns, and it may be a name
				}
			}
			p.state = f.towns[towns[0]].state
			p.Town, p.State = f.towns[towns[0]].name, States[p.state-1]
		}
		p.Said, p.either, p.towns, p.lead = strings.Join(said, " "), said, towns, strings.Join(w, " ")
		return rest, true
	}
	return nil, false
}

func onlyQuiet(w []string) bool {
	for _, x := range w {
		if !quiet[x] {
			return false
		}
	}
	return true
}

// isPlace is how many of the last words are one place.
func (f *finder) isPlace(w []string) int {
	for n := min(3, len(w)); n > 0; n-- {
		if s, t := f.placeOf(w[len(w)-n:]); s > 0 || len(t) > 0 {
			return n
		}
	}
	return 0
}

// nearlyPlace is a place spelt wrong at the end: "port harcort", "in lekky".
// A word some hotel really has is left alone.
func (f *finder) nearlyPlace(p *Plan, w []string) int {
	for n := min(3, len(w)); n > 0; n-- {
		tail := w[len(w)-n:]
		unknown := false
		for _, x := range tail {
			if no, ok := f.words[x]; !ok || f.glued[no] {
				unknown = true
			}
		}
		k := strings.Join(tail, " ")
		slips := 1
		if len(k) > 7 {
			slips = 2
		}
		if !unknown || len(k) < 4 || into[tail[0]] {
			continue
		}
		best, at, many := "", slips+1, 0
		try := func(x string, size int) {
			if d := len(x) - len(k); d > slips || d < -slips || x[0] != k[0] && len(k) < 7 {
				return
			}
			if d := slip(k, x, min(at, slips)); d < at || d == at && d <= slips && (size > many || size == many && x < best) {
				best, at, many = x, d, size
			}
		}
		for x := range f.states {
			try(x, 1<<30)
		}
		for x, t := range f.byTown {
			try(x, f.towns[t[0]].n)
		}
		if best != "" && f.land.real(tail) { // Gombi is a town, and not Gombe spelt wrong
			p.Almost = best
			return 0
		}
		if best != "" {
			p.Meant = best
			return n
		}
	}
	return 0
}
