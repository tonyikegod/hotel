package guide

import (
	"sort"
	"strings"
)

// Why a hotel is in the results (T210), worked out again from its record and
// not from its points, so a reason can only say what the record says. The
// codes are for tests and tools; Say is for guests.

// Reason codes.
const (
	WhyName    = "name"          // called just that
	WhyInName  = "name_words"    // the words are in its name
	WhyNear    = "name_spelling" // a word of its name is close to one typed
	WhyAddress = "address"       // the words are in its address
	WhyTown    = "town"          // its own record gives the town
	WhyThere   = "town_address"  // only its address names the town
	WhyState   = "state"
	WhyOnly    = "place_in_name" // the place is in its name; it is somewhere else
	WhyHas     = "facility"
	WhySome    = "some_words" // shown as close, not as an answer
)

// Reason is one reason, and how a guest is told.
type Reason struct {
	Code string `json:"code"`
	Say  string `json:"say"`
}

const mostReasons = 3

func quoted(w []string) string { return "“" + strings.Join(w, " ") + "”" }

// why is what in hotel i's record answers the question, the most telling
// first.
func (f *finder) why(i uint32, p Plan, fd Find, near bool) (out []Reason) {
	e := &f.list[i]
	add := func(code, say string) { out = append(out, Reason{code, say}) }
	var name, address, spelt []string
	for _, w := range append(append([]string{}, p.Words...), p.Chat...) {
		where := uint32(0)
		for _, x := range f.asTyped(w) {
			where |= f.whereIs(i, x.no)
		}
		talk := len(p.Words) == 0 // ordinary words only count in a name
		switch {
		case where&inName != 0:
			name = append(name, w)
		case talk:
		case where&(inAddress|inTown) != 0:
			address = append(address, w)
		default:
			for _, x := range strings.Fields(e.key) {
				if len(w) > 2 && strings.HasPrefix(x, w) || len(w) > 3 && (strings.Contains(x, w) || slip(w, x, 2) <= 1+len(w)/7) {
					spelt = append(spelt, x)
					break
				}
			}
		}
	}
	whole := strings.Join(plain(fd.Q), " ")
	switch {
	case len(p.Words) > 0 && len(name) == len(p.Words) && (e.core == strings.Join(p.Words, " ") || sameKind(e.key) == sameKind(p.Typed)), whole != "" && e.key == whole:
		add(WhyName, "Has the name you typed")
	case near && len(name)+len(address)+len(spelt) > 0:
		add(WhySome, "Has "+quoted(append(append(append([]string{}, name...), address...), spelt...))+" only")
	case len(name) > 0 && (len(p.Words) > 0 || len(name) == len(p.Chat)):
		add(WhyInName, quoted(name)+" is in its name")
	}
	if !near {
		if len(spelt) > 0 {
			add(WhyNear, "Its name has "+quoted(spelt))
		}
		if len(address) > 0 {
			add(WhyAddress, quoted(address)+" is in its address")
		}
	}
	if p.Said != "" && p.Clash == "" {
		own, there := false, false
		for _, t := range p.towns {
			if f.towns[t].state != e.state {
				continue
			}
			l := f.towns[t].hotels // sorted by hotel
			if at := sort.Search(len(l), func(j int) bool { return l[j]>>1 >= i }); at < len(l) && l[at]>>1 == i {
				own, there = own || l[at]&1 == 0, true
			}
		}
		switch {
		case own:
			add(WhyTown, "In "+f.townName(p, e.state))
		case there:
			add(WhyThere, "Its address names "+f.townName(p, e.state))
		case len(p.towns) == 0 && p.state > 0 && e.state == p.state:
			add(WhyState, "In "+stateSaid(States[p.state-1]))
		case f.saysIt(i, p.either) && e.state > 0:
			add(WhyOnly, quoted(p.either)+" is in its name, but it is in "+stateSaid(States[e.state-1]))
		}
	}
	if need := uint16(fd.Has | p.Has); need != 0 && e.has&need == need {
		var has []string
		for j, x := range Facilities {
			if need&(1<<j) != 0 {
				has = append(has, x.With())
			}
		}
		say := has[len(has)-1]
		if len(has) > 1 {
			say = strings.Join(has[:len(has)-1], ", ") + " and " + say
		}
		add(WhyHas, "Said to have "+say)
	}
	return out[:min(len(out), mostReasons)]
}

func (f *finder) townName(p Plan, state int16) string {
	for _, t := range p.towns {
		if f.towns[t].state == state {
			return f.towns[t].name
		}
	}
	return p.Town
}

func stateSaid(s string) string {
	if s == "FCT" {
		return "Abuja"
	}
	return s + " State"
}
