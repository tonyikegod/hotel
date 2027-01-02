package cloud

import (
	"cmp"
	"context"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"hms/internal/guide"
)

// What a search was read as, and what to say about it (T187). The reading is
// the directory's (guide/plan.go), so the hotels that take bookings and the
// directory answer the same question.

// nearWhat is the thing somebody wants to be near.
var nearWhat = regexp.MustCompile(`(?i)\b(?:near|around|close to|beside|opposite|next to|behind) +(?:the +)?(.{3,})$`)

// joinedFits says whether a hotel that takes bookings is what was asked for,
// and how much of its name was typed.
func joinedFits(h listing, p guide.Plan) (inName int, ok bool) {
	name, all := guide.ExpandPlaces(h.Name), guide.ExpandPlaces(joinedText(h))
	for _, w := range p.Words {
		if !strings.Contains(all, " "+w) {
			return 0, false
		}
		if strings.Contains(name, " "+w) {
			inName++
		}
	}
	if p.Said == "" {
		return inName, true
	}
	if p.State == "" || h.State == p.State {
		// several towns could be meant, or this is its state: is it the town?
		if p.Town == "" && p.State != "" || strings.Contains(guide.ExpandPlaces(h.Area+" | "+h.City), " "+p.Place()+" ") {
			return inName, true
		}
	}
	return inName, !p.Sure && strings.Contains(name, " "+p.Place()+" ") // "Lagos Palace" in Abuja
}

// placeSaid is "Aba, Abia" or "Enugu State".
func placeSaid(town, state string) string {
	switch {
	case state == "":
		return town
	case town == "" || strings.EqualFold(town, state):
		return stateSaid(state)
	}
	return town + ", " + place(state)
}

type choiceLink struct {
	Name, URL string
	N         int
}

// sayPlan puts on the page how the search was read, and what to choose when
// it could mean several places. path and asked are where the visitor is.
func (s *Server) sayPlan(d map[string]any, path string, asked url.Values, l guide.Listing) {
	p := l.Plan
	with := func(change map[string]string) string {
		v := url.Values{}
		for k, x := range asked {
			v[k] = x
		}
		v.Del("page")
		for k, x := range change {
			if v.Set(k, x); x == "" {
				v.Del(k)
			}
		}
		return pageURL(path, v, 1)
	}
	var need []string
	for i, f := range guide.Facilities {
		if p.Has&(1<<i) != 0 {
			need = append(need, f.With())
		}
	}
	notes, _ := d["Notes"].([]string)
	if len(p.Lack) > 0 {
		notes = append(notes, "Hotels here don’t say whether they have "+listed(p.Lack)+". Call to ask.")
	}
	if len(p.Not) > 0 {
		notes = append(notes, "Hotels tell us what they have, not what they don’t. Call to check about: "+strings.Join(p.Not, ", ")+".")
	}
	if x := p.Inside; x.What != "" && p.State != "" && d["SpotNear"] == nil {
		where := placeSaid(p.Town, p.State)
		switch {
		case x.What != guide.LocalGovernment:
			notes = append(notes, x.Name+" is in "+where+". These are hotels there; we haven’t measured how far each is from it.")
		case p.Town != "":
			notes = append(notes, x.Name+" is a local government area. These are hotels in "+where+".")
		default:
			notes = append(notes, x.Name+" is a local government area in "+where+". We don’t know which hotels are inside it, so these are from anywhere in "+place(p.State)+". Try the name of a town in it.")
		}
	}
	if p.Vague != "" && d["Choices"] == nil && p.Said == "" && d["Spot"] == nil {
		notes = append(notes, "Which "+p.Vague+"? Add its name or the town.")
	}
	if p.Wrong != "" && p.State != "" {
		notes = append(notes, p.Town+" is in "+place(p.State)+", not "+place(p.Wrong)+".")
	}
	d["Notes"] = notes
	if len(p.Words) == 0 && l.Clash == "" && p.Clash == "" && (p.Said != "" && len(l.Choices) == 0 || len(need) > 0) {
		read := "Hotels"
		if p.Said != "" && len(l.Choices) == 0 {
			read += " in " + placeSaid(p.Town, p.State)
		}
		if len(need) > 0 {
			read += " said to have " + listed(need)
		}
		d["Read"] = read
	} else if x := nearWhat.FindStringSubmatch(asked.Get("q")); x != nil && p.Said == "" && !p.Near && len(p.Words) > 0 && l.Clash == "" && p.Clash == "" {
		d["Read"] = "Hotels matching “" + clip(strings.TrimSpace(x[1]), 50) + "”" // not "near": nobody measured it
	}
	if m := l.Maybe; m != nil {
		d["Maybe"] = choiceLink{placeSaid(m.Town, m.State), with(map[string]string{"q": cmp.Or(m.Town, place(m.State))}), m.N}
		if path != "/find" {
			d["Maybe"] = choiceLink{placeSaid(m.Town, m.State), pageURL("/find", url.Values{"q": {cmp.Or(m.Town, place(m.State))}}, 1), m.N}
		}
	}
	if l.Unsaid > 0 {
		d["Unsaid"] = l.Unsaid
	}
	if p.Near && asked.Get("lat") == "" {
		d["NearMe"] = true
	}
	if l.Clash != "" {
		filter := asked.Get("city")
		if filter == "" {
			filter = stateSaid(guide.State(asked.Get("state")))
		}
		d["Clash"] = map[string]string{"Said": placeSaid(p.Town, p.State), "Filter": filter,
			"Words": with(map[string]string{"state": "", "city": ""}), "Keep": with(map[string]string{"q": ""})}
		if p.Town == "" && p.State == "" {
			d["Clash"].(map[string]string)["Said"] = "“" + l.Clash + "”"
		}
		return
	}
	if l.Close && p.Said != "" && len(p.Words) > 0 && len(l.Choices) == 0 {
		d["NotThere"] = "Nothing for “" + strings.Join(p.Words, " ") + "” in " + placeSaid(p.Town, p.State)
		if p.State == "" {
			d["NotThere"] = nil
		}
	}
	if len(l.Choices) < 2 {
		return
	}
	var links []choiceLink
	for _, c := range l.Choices {
		change := map[string]string{"state": c.State}
		name := placeSaid(c.Town, c.State)
		if p.Clash != "" { // two places and nothing else: either one
			change["q"], change["city"] = "", c.Town
		} else if path != "/find" { // the directory keeps a state in the address
			delete(change, "state")
			links = append(links, choiceLink{name, stateURL(c.State) + "?" + url.Values{"q": {asked.Get("q")}}.Encode(), c.N})
			continue
		}
		links = append(links, choiceLink{name, with(change), c.N})
	}
	switch {
	case p.Old != "":
		d["Which"] = p.Old + " State is now two states. Which one?"
	case p.Clash != "":
		d["Which"] = "You named two places. Which one?"
	case p.Said != "":
		d["Which"] = "There is more than one " + l.Choices[0].Town + ". Which one?"
	default:
		d["Which"] = "Hotels in several places have this name. Which one?"
	}
	d["Choices"] = links
}

// reading is how a search is read; without the directory there is none.
func (s *Server) reading(q string) (guide.Plan, bool) {
	if !guideOn() || s.guide == nil || strings.TrimSpace(q) == "" {
		return guide.Plan{}, false
	}
	p, err := s.guide.Read(context.Background(), clip(q, 100))
	if err != nil {
		s.log.Error("reading a search", "err", err)
		return p, false
	}
	return p, true
}

// byName puts the hotels whose name was typed before those that only match by
// their area, and says how many of the first there are.
func byName(list []listing) int {
	sort.SliceStable(list, func(i, j int) bool { return list[i].named > list[j].named })
	n := 0
	for n < len(list) && list[n].named == list[0].named {
		n++
	}
	return n
}
