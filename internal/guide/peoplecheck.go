package guide

// Questions by people who don't work on search (T233). The program that
// wrote search can't be the one that says how good it is: people write how
// they would ask, and what a right answer is, before anybody asks search.
// This reads their file, says whether it is good enough to judge by, asks
// every question once, and never says "99%" unless the numbers do.

import (
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
)

const (
	peopleLeast  = 300 // questions, by people
	peopleMost   = .6  // of them one person may have written
	peopleStates = 12  // at least so many states are asked for
	peopleTarget = .99
)

// PeopleQuestion is one of them. Exactly one kind of right answer is given.
type PeopleQuestion struct {
	Line    int
	Q       string
	Writer  string
	Hotels  []int64 // any of these is right
	Named   bool    // it is a hotel's own name that was asked
	State   string  // or: every hotel shown is there
	Town    string
	Has     int    // and said to have these
	Expects string // or: "ask" (which place is meant), "nothing"
}

// PeopleSet is a file of them.
type PeopleSet struct {
	Questions []PeopleQuestion
	Seal      string // changes when any letter of the file does
	Lacks     []string
}

// ReadPeople reads a CSV file with the columns question, writer, and hotel,
// place, has or expect. docs/search-people.md says how it is filled in.
func (g *Store) ReadPeople(ctx context.Context, r io.Reader) (PeopleSet, error) {
	var set PeopleSet
	raw, err := io.ReadAll(io.LimitReader(r, 8<<20))
	if err != nil {
		return set, err
	}
	sum := sha256.Sum256(raw)
	set.Seal = hex.EncodeToString(sum[:8])
	c := csv.NewReader(strings.NewReader(strings.TrimPrefix(string(raw), "\ufeff")))
	c.FieldsPerRecord = -1
	rows, err := c.ReadAll()
	if err != nil {
		return set, problem("the file can't be read as CSV: %v", err)
	}
	if len(rows) == 0 {
		return set, problem("the file is empty")
	}
	at := map[string]int{}
	for i, x := range rows[0] {
		at[Key(x)] = i
	}
	if _, ok := at["question"]; !ok {
		return set, problem("the first line must name the columns: question, writer, hotel, place, has, expect")
	}
	if _, ok := at["writer"]; !ok {
		return set, problem("the file must say who wrote each question, in a column called writer")
	}
	seen, writers, states := map[string]int{}, map[string]int{}, map[string]bool{}
	for i, row := range rows[1:] {
		get := func(k string) string {
			if n, ok := at[k]; ok && n < len(row) {
				return strings.TrimSpace(row[n])
			}
			return ""
		}
		q := PeopleQuestion{Line: i + 2, Q: clean(get("question"), 240), Writer: strings.ToLower(clean(get("writer"), 60)), Expects: strings.ToLower(get("expect"))}
		if q.Q == "" {
			continue
		}
		if q.Writer == "" {
			return set, problem("line %d: say who wrote it", q.Line)
		}
		if other := seen[Key(q.Q)]; other != 0 {
			return set, problem("line %d: the same question is on line %d", q.Line, other)
		}
		seen[Key(q.Q)] = q.Line
		kinds := 0
		for _, x := range strings.FieldsFunc(get("hotel"), func(c rune) bool { return c == ' ' || c == ';' || c == ',' }) {
			id, err := strconv.ParseInt(x, 10, 64)
			if err != nil || id < 1 {
				return set, problem("line %d: “hotel” holds the hotels' numbers", q.Line)
			}
			var n int
			var name string
			if g.DB.QueryRowContext(ctx, `SELECT count(*),coalesce(max(name),'') FROM hotels WHERE id=? AND `+live, id).Scan(&n, &name); n == 0 {
				return set, problem("line %d: no public hotel has the number %d", q.Line, id)
			}
			q.Hotels = append(q.Hotels, id)
			q.Named = q.Named || strings.Contains(" "+Key(q.Q)+" ", " "+Key(guestName(name))+" ")
		}
		if len(q.Hotels) > 0 {
			kinds++
			for _, id := range q.Hotels {
				var s string
				g.DB.QueryRowContext(ctx, `SELECT state FROM hotels WHERE id=?`, id).Scan(&s)
				states[s] = true
			}
		}
		if p := get("place"); p != "" {
			kinds++
			s, town, _ := strings.Cut(p, "/")
			if q.State, q.Town = State(strings.TrimSpace(s)), strings.TrimSpace(town); q.State == "" {
				return set, problem("line %d: write the place as State/Town, for example Lagos/Ikeja", q.Line)
			}
			states[q.State] = true
		}
		if h := get("has"); h != "" {
			asked := strings.FieldsFunc(strings.ToLower(h), func(c rune) bool { return c == ' ' || c == ';' || c == ',' })
			bits, keys := Wanted(asked)
			if q.State == "" || len(strings.Split(keys, ",")) != len(asked) || bits == 0 {
				return set, problem("line %d: “has” goes with a place, and holds only: wifi pool parking restaurant bar gym ac power events", q.Line)
			}
			q.Has = bits
		}
		if q.Expects != "" {
			if kinds++; q.Expects != "ask" && q.Expects != "nothing" {
				return set, problem("line %d: “expect” is ask or nothing", q.Line)
			}
		}
		if kinds != 1 {
			return set, problem("line %d: give one right answer: a hotel, a place, or what to expect", q.Line)
		}
		writers[q.Writer]++
		set.Questions = append(set.Questions, q)
	}
	n := len(set.Questions)
	if n < peopleLeast {
		set.Lacks = append(set.Lacks, fmt.Sprintf("%d questions, and at least %d are needed", n, peopleLeast))
	}
	most := 0
	for _, x := range writers {
		most = max(most, x)
	}
	if len(writers) < 2 || float64(most) > peopleMost*float64(n) {
		set.Lacks = append(set.Lacks, "at least two people must have written them, neither more than 60 in 100")
	}
	if len(states) < peopleStates {
		set.Lacks = append(set.Lacks, fmt.Sprintf("they are about %d states, and at least %d are needed", len(states), peopleStates))
	}
	return set, nil
}

// PeopleScore is how one group of questions went.
type PeopleScore struct {
	Name         string
	N, Top1, OK  int // OK: right among the first three, or the whole page right, or the right thing said
	WrongState   int // hotels shown in another state than asked for
	NotSaidToHas int // hotels shown that nobody says have what was asked for
	Low          float64
}

// PeopleReport is the whole result.
type PeopleReport struct {
	Seal   string
	Groups []PeopleScore
	All    PeopleScore
	Lacks  []string // why no claim may rest on it
	Misses []string
}

// ScorePeople asks every question as the results page does.
func (g *Store) ScorePeople(ctx context.Context, set PeopleSet, ask Asker) (PeopleReport, error) {
	rep := PeopleReport{Seal: set.Seal, Lacks: slices.Clone(set.Lacks), All: PeopleScore{Name: "all"}}
	list, err := g.checkedHotels(ctx)
	if err != nil {
		return rep, err
	}
	byID := map[int64]checked{}
	for _, h := range list {
		byID[h.id] = h
	}
	at := map[string]*PeopleScore{}
	for _, q := range set.Questions {
		name := "a hotel, not by its whole name"
		switch {
		case q.Named:
			name = "a hotel by its name"
		case q.Expects != "":
			name = "to be asked, or told nothing is there"
		case q.Has != 0:
			name = "a place, with something"
		case q.State != "":
			name = "a place"
		}
		s := at[name]
		if s == nil {
			s = &PeopleScore{Name: name}
			at[name] = s
		}
		l, err := ask(ctx, q.Q, 10)
		if err != nil {
			return rep, fmt.Errorf("line %d: %w", q.Line, err)
		}
		first, ok := false, false
		switch {
		case len(q.Hotels) > 0:
			for i, c := range l.Hotels[:min(3, len(l.Hotels))] {
				if slices.Contains(q.Hotels, c.ID) {
					first, ok = first || i == 0, true
				}
			}
		case q.Expects == "ask":
			ok = l.Clash != "" || len(l.Choices) > 1
			first = ok
		case q.Expects == "nothing": // an empty page, or one that says these are only close
			ok = len(l.Hotels) == 0 || l.Close
			first = ok
		default:
			ok = len(l.Hotels) > 0
			for i, c := range l.Hotels {
				h, right := byID[c.ID], true
				if !h.in(q.State, "") {
					s.WrongState++
					rep.All.WrongState++
					right = false
				} else if h.bits&q.Has != q.Has {
					s.NotSaidToHas++
					rep.All.NotSaidToHas++
					right = false
				} else if !h.in(q.State, q.Town) {
					right = false
				}
				first = first || i == 0 && right
				ok = ok && right
			}
		}
		for _, x := range []*PeopleScore{s, &rep.All} {
			x.N++
			if first {
				x.Top1++
			}
			if ok {
				x.OK++
			}
		}
		if !ok {
			got := "nothing"
			if len(l.Hotels) > 0 {
				got = l.Hotels[0].Name + ", " + l.Hotels[0].Where()
			}
			rep.Misses = append(rep.Misses, fmt.Sprintf("line %d %q gave %s", q.Line, q.Q, got))
		}
	}
	for _, s := range at {
		s.Low = AtLeast(s.OK, s.N)
		rep.Groups = append(rep.Groups, *s)
	}
	sort.Slice(rep.Groups, func(i, j int) bool { return rep.Groups[i].Name < rep.Groups[j].Name })
	for _, s := range rep.Groups {
		if s.Name == "a hotel by its name" && float64(s.Top1) < peopleTarget*float64(s.N) {
			rep.Lacks = append(rep.Lacks, fmt.Sprintf("%d of %d hotels asked for by name came first", s.Top1, s.N))
		}
	}
	if rep.All.Low = AtLeast(rep.All.OK, rep.All.N); rep.All.Low < peopleTarget {
		rep.Lacks = append(rep.Lacks, fmt.Sprintf("%d of %d right, so we can only be sure of %.1f%%", rep.All.OK, rep.All.N, 100*rep.All.Low))
	}
	if n := rep.All.WrongState; n > 0 {
		rep.Lacks = append(rep.Lacks, fmt.Sprintf("%d hotels of another state were shown", n))
	}
	return rep, nil
}

// WritePeople prints the result. misses names what went wrong: from then on
// the file is for putting search right, and can't be used to judge it again.
func WritePeople(w io.Writer, r PeopleReport, misses bool) {
	fmt.Fprintf(w, "File %s\n\n%-40s %5s %14s %14s %9s %12s %13s\n", r.Seal, "People asked for", "n", "right first", "right", "at least", "other state", "not said has")
	for _, s := range append(slices.Clone(r.Groups), r.All) {
		pc := func(n int) string { return fmt.Sprintf("%d (%.1f%%)", n, 100*float64(n)/float64(max(s.N, 1))) }
		fmt.Fprintf(w, "%-40s %5d %14s %14s %8.1f%% %12d %13d\n", s.Name, s.N, pc(s.Top1), pc(s.OK), 100*s.Low, s.WrongState, s.NotSaidToHas)
	}
	fmt.Fprintln(w, "\n“right” is: one of the first three hotels, or every hotel on the page, or the right thing said. “at least” is what we can be 95% sure of.")
	if len(r.Lacks) == 0 {
		fmt.Fprintln(w, "These questions show that at least 99 in 100 are answered right, for people who ask as these did.")
	} else {
		fmt.Fprintln(w, "This does NOT show 99%:")
		for _, x := range r.Lacks {
			fmt.Fprintln(w, "- "+x)
		}
	}
	if misses {
		fmt.Fprintln(w, "\nWhat went wrong (this file can't be used to judge search again):")
		for _, m := range r.Misses {
			fmt.Fprintln(w, "- "+m)
		}
	}
}
