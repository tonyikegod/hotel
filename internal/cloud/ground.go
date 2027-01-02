package cloud

import (
	"cmp"
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"hms/internal/guide"
)

// The results page for a place that is on the map and that no listed hotel
// names (#278). guide/ground.go finds it. The page says where the place is and
// shows the hotels of the closest town under that town's own name, so nobody
// takes them for hotels in the place asked for.

// groundSaid is what the page shows about it.
type groundSaid struct {
	Name, Kind, Where, Beside string
	Meant                     bool
	Towns                     []choiceLink
	Shown                     string // the town whose hotels are listed
}

// borders says which state and local government area a point is in.
func borders(ctx context.Context, lat, lng float64) (state, lga string, ok bool) {
	var at *mappedLocation
	if x := indexedGeographyAt(); x != nil {
		at, _ = x.borders(ctx, lat, lng, 30)
	} else {
		at = offlineBoundaries().locate(lat, lng, 30)
	}
	if at == nil || mappedState(at.State) == "" {
		return "", "", false
	}
	return mappedState(at.State), at.LGA, true
}

func moreNames(ctx context.Context, key string) []guide.MapPlace {
	if x := indexedGeographyAt(); x != nil {
		return x.named(ctx, key)
	}
	return nil
}

func (s *Server) ground(ctx context.Context, typed string, l guide.Listing) *guide.Ground {
	ctx, stop := context.WithTimeout(ctx, 400*time.Millisecond)
	defer stop()
	x, _ := s.locateMap()
	g, err := s.guide.Ground(ctx, clip(typed, 100), l, borders, moreNames, func(state, town string) (float64, float64, bool) {
		return s.guide.TownSpot(ctx, x, state, town)
	})
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error("a place on the map", "err", err)
		}
		return nil // the page is then as it was without this
	}
	return g
}

// sayGround puts the place on the page. p is the listing, which becomes the
// hotels of the closest town.
func (s *Server) sayGround(ctx context.Context, d map[string]any, path string, asked url.Values, f guide.Find, g *guide.Ground, p *guide.Listing) {
	with := func(change map[string]string) string {
		v := url.Values{}
		for k, x := range asked {
			v[k] = x
		}
		for _, k := range []string{"page", "city", "state"} {
			v.Del(k)
		}
		for k, x := range change {
			v.Set(k, x)
		}
		return pageURL(path, v, 1)
	}
	// Hotels that only share a word with the place are no answer.
	meant := p.Meant
	p.Hotels, p.Total, p.Close, p.Meant, p.Maybe, p.Unsaid = nil, 0, false, "", nil, 0
	d["NotThere"], d["Meant"], d["Maybe"], d["Close"] = nil, nil, nil, false
	if len(g.Which) > 0 {
		var links []choiceLink
		seen := map[string]bool{}
		for _, x := range g.Which {
			where := ""
			if x.State != "" {
				where = place(x.State)
			}
			look := x.Name + " " + guide.State(x.State)
			if x.State == "FCT" {
				look = x.Name + " Abuja"
			}
			label := x.Name
			if w := x.Where(); w != "" {
				label += ", " + w
			}
			if seen[label] && len(x.Near) > 0 { // two in one state: by the town beside it
				label, look = x.Name+", near "+x.Near[0].Name+", "+where, x.Name+" "+x.Near[0].Name+" "+where
			}
			if where == "" && x.Beside != "" {
				label, look = x.Name+", near "+x.Beside, x.Name
			}
			if seen[label] {
				continue
			}
			seen[label] = true
			links = append(links, choiceLink{label, with(map[string]string{"q": strings.TrimSpace(look)}), 0})
		}
		if len(links) == 0 {
			return
		}
		d["Which"] = "There is more than one " + g.Name + ". Which one?"
		if g.Away {
			d["Which"] = "Our map has no " + g.Name + " in " + stateSaid(g.State) + ". Is this the one?"
		}
		d["Choices"] = links
		return
	}
	said := groundSaid{Name: g.Name, Kind: strings.ToLower(g.Kind), Where: g.Where(), Beside: g.Beside, Meant: g.Meant}
	bits, keys := guide.Wanted(asked["has"])
	bits |= p.Plan.Has | f.Has
	for _, t := range g.Near {
		if said.Shown == "" {
			x, err := s.guide.Numbered(ctx, guide.Find{State: t.State, City: t.Name, Has: bits, Limit: pageHotels}, 1, pageHotels)
			if err != nil {
				s.log.Error("hotels of the closest town", "err", err)
			} else if x.Total > 0 && !x.Close {
				p.Hotels, p.Total = x.Hotels, x.Total
				said.Shown = townSaid(t.Name, t.State)
				more := townURL(t.State, t.Name)
				if keys != "" {
					more += "?" + url.Values{"has": {keys}}.Encode()
				}
				d["GroundMore"] = more
			}
		}
		look := cmp.Or(map[string]string{"FCT": "Abuja"}[t.State], t.State)
		if !strings.EqualFold(t.Name, look) {
			look = t.Name + " " + look
		}
		far := "about " + strconv.Itoa(int(max(1, t.Km))) + " km"
		said.Towns = append(said.Towns, choiceLink{townSaid(t.Name, t.State) + ", " + far, with(map[string]string{"q": look}), t.N})
	}
	d["Ground"] = said
	if a := cmp.Or(p.Plan.Almost, meant); a != "" { // what was typed is real, and may still be a slip
		if x, err := s.guide.Numbered(ctx, guide.Find{Q: a, Has: bits, Limit: 1}, 1, 1); err == nil && x.Total > 0 && !x.Close && x.Plan.State != "" {
			d["Maybe"] = choiceLink{placeSaid(x.Plan.Town, x.Plan.State), with(map[string]string{"q": cmp.Or(x.Plan.Town, place(x.Plan.State))}), x.Total}
		}
	}
	if d["Spot"] == nil { // measured from its middle, and said so
		at := guide.Known{Name: g.Name, Lat: g.Lat, Lng: g.Lng, Middle: g.Area}
		f.Has = bits
		if list, n, err := s.guide.NearSpot(ctx, at, f, pageHotels); err == nil && n > 0 {
			d["Spot"], d["SpotNear"], d["SpotCount"] = at, list, hotelsN(n)
			seen := map[int64]bool{}
			for _, c := range list {
				seen[c.ID] = true
			}
			var rest []guide.Card
			for _, c := range p.Hotels {
				if !seen[c.ID] {
					rest = append(rest, c)
				}
			}
			p.Hotels = rest
		}
	}
}

// townSaid is a town as people say it; one called like its state is not the
// whole state.
func townSaid(town, state string) string {
	if strings.EqualFold(town, state) || state == "FCT" && strings.EqualFold(town, "Abuja") {
		return town
	}
	return town + ", " + place(state)
}

// sayAirports asks which airport, and lists them, when none was named.
func (s *Server) sayAirports(ctx context.Context, d map[string]any, asked url.Values, path string, p guide.Plan) bool {
	if p.Vague != "airport" || d["Spot"] != nil {
		return false
	}
	list, err := s.guide.Airports(ctx, p.State)
	if err != nil || len(list) < 2 {
		return false
	}
	var links []choiceLink
	for _, x := range list[:min(len(list), 12)] {
		name := x.Name
		if w := cmp.Or(x.Beside, x.Where()); w != "" && !strings.Contains(guide.Key(name), guide.Key(w)) {
			name += ", " + w
		}
		v := url.Values{}
		for k, a := range asked {
			v[k] = a
		}
		v.Del("page")
		v.Set("q", "near "+x.Name)
		links = append(links, choiceLink{name, pageURL(path, v, 1), 0})
	}
	d["Which"], d["Choices"] = "Which airport? If yours isn’t here, type its town.", links
	return true
}
