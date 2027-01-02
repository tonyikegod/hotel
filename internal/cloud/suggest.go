package cloud

import (
	"cmp"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"unicode/utf8"

	"hms/internal/guide"
)

// Suggestions while someone types in the search box (T84): places first, then
// hotels that can be booked, then the rest. Everything in it is already
// public, and what people type here is not counted or kept.

const mostSuggestions = 8

func (s *Server) suggest(w http.ResponseWriter, r *http.Request) {
	if !s.suggestLimit.allow(s.network(r)) {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "Too many requests", http.StatusTooManyRequests)
		return
	}
	q := strings.TrimSpace(clip(r.URL.Query().Get("q"), 60))
	out := []guide.Suggestion{}
	if utf8.RuneCountInString(q) >= 2 {
		out = append(out, s.placesLike(r, q)...)
		for _, h := range s.joinedLike(guide.Words(q), 3) {
			out = append(out, guide.Suggestion{Name: h.Name, Where: h.Area + ", " + h.City, URL: h.Link + "?from=directory", Kind: "book"})
		}
		if n := mostSuggestions - len(out); n > 0 && guideOn() {
			more, err := s.guide.Suggest(r.Context(), q, n)
			if err != nil {
				s.log.Error("suggestions", "err", err)
			}
			out = append(out, more...)
		}
	}
	w.Header().Set("Cache-Control", "public, max-age=60")
	writeJSON(w, http.StatusOK, out[:min(len(out), mostSuggestions)])
}

// placesLike is the states and towns whose names begin as typed.
func (s *Server) placesLike(r *http.Request, q string) (out []guide.Suggestion) {
	k := strings.Join(guide.Words(q), " ")
	if k == "" {
		return nil
	}
	if !guideOn() {
		for _, c := range cities {
			if strings.HasPrefix(guide.Key(c.City), k) && len(out) < 4 {
				out = append(out, guide.Suggestion{Name: c.City, Where: place(c.State), URL: "/hotels/" + strings.ReplaceAll(c.State, " ", "%20") + "/" + strings.ReplaceAll(c.City, " ", "%20"), Kind: "town"})
			}
		}
		return out
	}
	count, err := s.guide.Count(r.Context())
	if err != nil {
		return nil
	}
	for _, st := range guide.States {
		if count[st] > 0 && len(out) < 3 && (strings.HasPrefix(guide.Key(st), k) || st == "FCT" && strings.HasPrefix("abuja", k)) {
			// "Enugu State" and "Town in Enugu State": a state and its
			// capital often share a name, and both are listed (T165).
			out = append(out, guide.Suggestion{Name: stateSaid(st), Where: "Whole state · " + hotelsN(count[st]), URL: stateURL(st), Kind: "state"})
		}
	}
	towns, states := s.guide.TownsLike(r.Context(), k, 3)
	for i, t := range towns {
		out = append(out, guide.Suggestion{Name: t.Name, Where: "Town in " + stateSaid(states[i]) + " · " + hotelsN(t.N), URL: townURL(states[i], t.Name), Kind: "town"})
	}
	if len(out) == 0 && len(k) > 3 { // a place spelt wrong: "port harcort"
		if p, ok := s.reading(q); ok && p.Meant != "" && p.State != "" && len(p.Words) == 0 {
			if p.Town == "" {
				return []guide.Suggestion{{Name: stateSaid(p.State), Where: "Whole state · " + hotelsN(count[p.State]), URL: stateURL(p.State), Kind: "state"}}
			}
			return []guide.Suggestion{{Name: p.Town, Where: "Town in " + stateSaid(p.State), URL: townURL(p.State, p.Town), Kind: "town"}}
		}
	}
	// A place the map knows, where we list no hotel yet: the answer then says
	// where it is and which towns are close (#278).
	if len(towns) == 0 && len(out) == 0 {
		found, err := s.guide.PlacesLike(r.Context(), k, borders, 2)
		if err != nil {
			s.log.Error("places for the search box", "err", err)
		}
		for _, x := range found {
			where, look := x.Kind, "hotels in "+x.Name
			switch {
			case x.State != "":
				where, look = where+" in "+stateSaid(x.State), look+" "+cmp.Or(map[string]string{"FCT": "Abuja"}[x.State], x.State)
			case x.Beside != "":
				where += " near " + x.Beside
			}
			out = append(out, guide.Suggestion{Name: x.Name, Where: where, URL: "/find?" + url.Values{"q": {look}}.Encode(), Kind: "town"})
		}
	}
	return out
}

// stateSaid is how people say a state in a short list: "Enugu State",
// "Abuja (FCT)".
func stateSaid(st string) string {
	if st == "FCT" {
		return place(st)
	}
	return stateName(st)
}

func joinedText(h listing) string { return h.Name + " " + h.Area + " " + h.City + " " + h.State }

func (s *Server) joinedLike(words []string, n int) (out []listing) {
	if len(words) == 0 {
		return nil
	}
	for _, h := range s.current() {
		text, all := " "+guide.Key(joinedText(h)), true
		for _, w := range words {
			all = all && strings.Contains(text, " "+w)
		}
		if all {
			out = append(out, h)
		}
	}
	first := " " + words[0]
	sort.SliceStable(out, func(i, j int) bool {
		return strings.Contains(" "+guide.Key(out[i].Name), first) && !strings.Contains(" "+guide.Key(out[j].Name), first)
	})
	return out[:min(n, len(out))]
}

// rightFor puts the spelling of a search right against the hotels that take
// bookings.
func (s *Server) rightFor(q string) (string, bool) {
	known := map[string]int{}
	for _, h := range s.current() {
		for _, w := range strings.Fields(guide.Key(joinedText(h))) {
			if len(w) > 2 {
				known[w]++
			}
		}
	}
	words := guide.Words(q)
	right, ok := guide.Correct(words, known)
	if fixed := strings.Join(right, " "); ok || fixed != guide.Key(q) && fixed != "" {
		return fixed, true
	}
	return "", false
}
