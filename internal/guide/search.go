package guide

import (
	"context"
	"sort"
	"strings"
)

// Finding a hotel without knowing how its name is spelt (T84, T187). What was
// typed is read first (plan.go): a place, something the hotel must have, and
// the words left. The words are tried as typed, then as beginnings, then
// inside words, then with each unknown word put right, and last with any of
// them, closest first. The page always says when it shows something other than
// what was asked.
//
// The order is worked out in whole points, the same every time, and written
// out in points below. No hotel can pay for a place in it.

// Words are what to look for in a search, with short forms written out and
// without the words that say nothing.
func Words(q string) (out []string) {
	for _, w := range plain(q) {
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

// Suggestion is one line under the search box while someone types.
type Suggestion struct {
	Name  string `json:"name"`
	Where string `json:"where,omitempty"`
	URL   string `json:"url"`
	Kind  string `json:"kind"` // state, town or hotel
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
