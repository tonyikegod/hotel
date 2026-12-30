package guide

import (
	"context"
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
	Typed  string // all of it but the place, as Key writes it
	Said   string // the place, as typed
	Meant  string // the place's right spelling, when it was put right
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
	{"wifi,wi fi,free wifi,free internet", "internet"},
	{"swimming pool", "pool,swimming"},
	{"car park,parking space,free parking", "parking"},
	{"", "restaurant,food"},
	{"", "bar,lounge"},
	{"", "gym,fitness"},
	{"air conditioning,air conditioner,air condition", "ac,a c"},
	{"24 hours light,24 hour light,24hrs light,constant light,24 hours electricity,constant electricity,steady light,24 hours power,power backup,backup power", "generator,light,electricity,power,inverter"},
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

var into = words2("in at around within near")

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
	if whole && len(f.named(strings.Join(w, " "))) == 0 {
		w = p.takeNeeds(w)
	}
	for i := 0; i+1 < len(w); i++ {
		if w[i+1] == "me" && (w[i] == "near" || w[i] == "around" || w[i] == "to") {
			p.Near = true
			w = append(append([]string{}, w[:i]...), w[i+2:]...)
			break
		}
	}
	w = f.takePlace(&p, w, whole)
	p.Typed = strings.Join(w, " ")
	for _, x := range w {
		switch {
		case kindWords[x]:
			p.Kinds = append(p.Kinds, x)
		case !quiet[x]:
			p.Words = append(p.Words, x)
		}
	}
	if len(p.Words) == 0 {
		p.Words, p.Kinds = p.Kinds, nil
	}
	return p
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
		case "with", "has", "have", "having":
			with = true
		case "in", "at", "near", "around":
			with = false
		}
		out = append(out, w[i])
		i++
	}
	if len(out) > 0 && p.Has != 0 { // "with", "and" and "a" that are left hanging
		kept := out[:0]
		for i, x := range out {
			last := i == len(out)-1
			if (x == "with" || x == "has" || x == "have" || x == "having" || x == "and" || x == "a") && (last || into[out[i+1]] || out[i+1] == "and" || x != "and") {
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

// takePlace finds the place a question ends with, and gives the words before
// it. "Royal Hotel Aba", "hotels in Aba, Abia", "Aba hotels".
func (f *finder) takePlace(p *Plan, all []string, whole bool) []string {
	end := len(all)
	for end > 0 && quiet[all[end-1]] && !into[all[end-1]] || end > 1 && (all[end-1] == "city" || all[end-1] == "town") && f.isPlace(all[:end]) == 0 {
		end--
	}
	w := all[:end]
	n := f.isPlace(w)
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
		if before[len(before)-1] == "in" {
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
			case onlyQuiet(before[:len(before)-m]): // "Lagos Kano": two different places and nothing else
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
	}
	left := w[:at]
	sure := len(left) > 0 && into[left[len(left)-1]]
	if sure {
		left = left[:len(left)-1]
	}
	left = append(append([]string{}, left...), all[end:]...)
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
		if best != "" {
			p.Meant = best
			return n
		}
	}
	return 0
}
