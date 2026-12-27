package guide

import (
	"context"
	"sort"
	"strings"
)

// Finding a hotel without knowing how its name is spelt (T84). A search is
// tried as typed, then inside words, then with each unknown word put right,
// and last with any of the words, closest first. The page always says when it
// shows something other than what was asked.

// short are the ways people shorten places and kinds of hotel.
var short = strings.NewReplacer(" portharcourt ", " port harcourt ", " ph ", " port harcourt ", " phc ", " port harcourt ", " v i ", " victoria island ", " vi ", " victoria island ",
	" abj ", " abuja ", " fct ", " abuja ", " guesthouse ", " guest house ", " rd ", " road ", " str ", " street ", " apt ", " apartment ", " benin ", " benin ", " calaba ", " calabar ", " int l ", " international ", " intl ", " international ")

var quiet = map[string]bool{"hotel": true, "hotels": true, "in": true, "the": true, "near": true, "at": true, "and": true, "nigeria": true, "state": true, "of": true, "me": true, "best": true, "cheap": true}

// ExpandPlaces gives both hotel catalogues the same spelling for a
// location. Double spaces allow neighbouring short forms to both match.
func ExpandPlaces(q string) string {
	return short.Replace(" " + strings.ReplaceAll(Key(q), " ", "  ") + " ")
}

// Words are what to look for in a search, with short forms written out and
// without the words that say nothing.
func Words(q string) (out []string) {
	spaced := ExpandPlaces(q)
	for _, w := range strings.Fields(spaced) {
		if !quiet[w] && len(out) < 6 {
			out = append(out, w)
		}
	}
	return out
}

// Right is the known word most like w, when one is close enough: one slip in a
// word of four or five letters, two in a longer one. The commoner word wins.
func Right(w string, known map[string]int) (string, bool) {
	slips := 1
	switch {
	case len(w) < 4 || strings.ContainsAny(w, "0123456789"):
		return "", false
	case len(w) > 6:
		slips = 2
	}
	best, at, seen := "", slips+1, 0
	for k, n := range known {
		if d := len(k) - len(w); d > slips || d < -slips {
			continue
		}
		// People rarely miss the first letter, and "cape" isn't "tape".
		if k[0] != w[0] && len(w) < 7 {
			continue
		}
		if d := slip(w, k, at); d < at || d == at && at <= slips && (n > seen || n == seen && k < best) {
			best, at, seen = k, d, n
		}
	}
	return best, best != ""
}

// slip counts the letters added, dropped, changed or swapped between a and b,
// giving up past most.
func slip(a, b string, most int) int {
	var old, prev, cur [64]int
	if len(a) > 62 || len(b) > 62 {
		return most + 1
	}
	for j := 0; j <= len(b); j++ {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		low := i
		for j := 1; j <= len(b); j++ {
			c := 1
			if a[i-1] == b[j-1] {
				c = 0
			}
			d := min(prev[j]+1, cur[j-1]+1, prev[j-1]+c)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				d = min(d, old[j-2]+1)
			}
			cur[j] = d
			low = min(low, d)
		}
		if low > most {
			return most + 1
		}
		old, prev = prev, cur
	}
	return prev[len(b)]
}

// Correct puts unknown words right. It says false when there was nothing it
// could change.
func Correct(words []string, known map[string]int) ([]string, bool) {
	out, changed := make([]string, len(words)), false
	for i, w := range words {
		out[i] = w
		if known[w] > 0 {
			continue
		}
		if r, ok := Right(w, known); ok {
			out[i], changed = r, true
		}
	}
	return out, changed
}

// known is every word of the hotels guests can see, with how often it is used.
// Drafts are left out, so a suggestion never gives one away.
func (g *Store) known(ctx context.Context) map[string]int {
	rev := g.Rev(ctx)
	g.knownMu.Lock()
	defer g.knownMu.Unlock()
	if g.knownWords != nil && g.knownRev == rev {
		return g.knownWords
	}
	rows, err := g.DB.QueryContext(ctx, `SELECT find_key FROM hotels WHERE `+live)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var s string
		if rows.Scan(&s) != nil {
			return nil
		}
		for _, w := range strings.Fields(Key(s)) {
			if len(w) > 2 && len(w) < 40 {
				out[w]++
			}
		}
	}
	if rows.Err() != nil {
		return nil
	}
	g.knownWords, g.knownRev = out, rev
	return out
}

// Suggestion is one line under the search box while someone types.
type Suggestion struct {
	Name  string `json:"name"`
	Where string `json:"where,omitempty"`
	URL   string `json:"url"`
	Kind  string `json:"kind"` // state, town or hotel
}

// Suggest is a few hotels with at least one of the words in their name, and
// the rest anywhere. Typing a town alone offers the town, not its hotels.
func (g *Store) Suggest(ctx context.Context, q string, n int) ([]Suggestion, error) {
	f := Find{Q: q}
	words := f.words()
	if len(words) == 0 {
		return nil, nil
	}
	l, err := g.look(ctx, f, words, all, 1, n, false)
	if err == nil && len(l.Hotels) == 0 {
		if right, ok := Correct(words, g.known(ctx)); ok {
			words = right
			l, err = g.look(ctx, f, right, all, 1, n, false)
		}
	}
	var out []Suggestion
	for _, c := range l.Hotels {
		named := false
		for _, w := range words {
			named = named || strings.Contains(" "+c.key, " "+w)
		}
		if !named {
			continue
		}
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

type how int

const (
	all    how = iota // every word, from its beginning
	inside            // every word, anywhere: "court" in "Palmcourt"
	anyOf             // at least one word
)

// look is one page of hotels for some words. Hotels with the words in their
// name come before those with them in the address.
func (g *Store) look(ctx context.Context, f Find, words []string, h how, n, size int, count bool) (l Listing, err error) {
	w, a := f.place()
	switch {
	case len(words) == 0:
	case h == inside:
		for _, x := range words {
			w += ` AND instr(find_key,?)>0`
			a = append(a, x)
		}
	default: // Key leaves only letters and digits, so the quotes are safe
		join := `"* "`
		if h == anyOf {
			join = `"* OR "`
		}
		w += ` AND id IN (SELECT rowid FROM hotels_words WHERE hotels_words MATCH ?)`
		a = append(a, `"`+strings.Join(words, join)+`"*`)
	}
	if count {
		if l.Total = f.Known; l.Total > 0 && len(words) == 0 && f.Has == 0 {
			// counted already
		} else if err = g.DB.QueryRowContext(ctx, `SELECT count(*) FROM hotels WHERE `+w, a...).Scan(&l.Total); err != nil || l.Total == 0 {
			return l, err
		}
	}
	order := ``
	if len(words) > 0 {
		var parts []string
		if h == anyOf { // the more of the words, the closer
			for _, x := range words {
				parts = append(parts, `(instr(' '||find_key,?)>0)`)
				a = append(a, " "+x)
			}
			order, parts = strings.Join(parts, `+`)+` DESC,`, nil
		}
		for _, x := range words {
			parts = append(parts, `(instr(' '||name_key,?)>0)`)
			a = append(a, " "+x)
		}
		order += strings.Join(parts, `+`) + ` DESC,`
	}
	rows, err := g.DB.QueryContext(ctx, `SELECT `+cardCols+` FROM hotels WHERE `+w+` ORDER BY `+order+`thin,name_key,id LIMIT ? OFFSET ?`, append(a, size, (max(n, 1)-1)*size)...)
	if err != nil {
		return l, err
	}
	defer rows.Close()
	for rows.Next() {
		c, err := scanCard(rows)
		if err != nil {
			return l, err
		}
		l.Hotels = append(l.Hotels, c)
	}
	return l, rows.Err()
}

// Listing is one numbered page of a list, and how many hotels it has in all.
// Meant is the spelling used instead of what was typed. Close says nothing
// matched, and these hotels have only some of the words.
type Listing struct {
	Hotels []Card
	Total  int
	Meant  string
	Close  bool
}

// Numbered is page n of a list. Lists people page through are a state or a
// search at most, so counting to the page costs nothing that can be felt; the
// API, which anyone may walk from end to end, uses the marks of List.
func (g *Store) Numbered(ctx context.Context, f Find, n, size int) (Listing, error) {
	words := f.words()
	l, err := g.look(ctx, f, words, all, n, size, true)
	if err != nil || l.Total > 0 || len(words) == 0 {
		return l, err
	}
	if l, err = g.look(ctx, f, words, inside, n, size, true); err != nil || l.Total > 0 {
		return l, err
	}
	if right, ok := Correct(words, g.known(ctx)); ok {
		if l, err = g.look(ctx, f, right, all, n, size, true); err != nil || l.Total > 0 {
			l.Meant = strings.Join(right, " ")
			return l, err
		}
		words = right
	}
	var long []string // "11" alone says nothing
	for _, w := range words {
		if len(w) > 2 {
			long = append(long, w)
		}
	}
	if len(words) > 1 && len(long) > 0 {
		l, err = g.look(ctx, f, long, anyOf, n, size, true)
		l.Close = l.Total > 0
		l.Total = min(l.Total, 5*size) // past a few pages they are hardly close
	}
	return l, err
}

// Towns whose name begins as typed, biggest first.
func (g *Store) TownsLike(ctx context.Context, q string, n int) (out []Facts, states []string) {
	facts, err := g.Facts(ctx)
	k := Key(q)
	if err != nil || k == "" {
		return nil, nil
	}
	type row struct {
		f     Facts
		state string
	}
	var found []row
	for s, f := range facts {
		for _, t := range f.Towns {
			if t.N >= TownPage && strings.HasPrefix(Key(t.Name), k) {
				found = append(found, row{t, s})
			}
		}
	}
	sort.Slice(found, func(i, j int) bool {
		return found[i].f.N > found[j].f.N || found[i].f.N == found[j].f.N && found[i].state < found[j].state
	})
	for _, r := range found[:min(n, len(found))] {
		out, states = append(out, r.f), append(states, r.state)
	}
	return out, states
}
