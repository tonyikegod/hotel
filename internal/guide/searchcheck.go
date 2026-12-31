package guide

// How well does search find hotels? (T187, docs/discovery-quality-standard.md)
//
// Questions are made from the published directory itself, the same ones for
// the same seed, and each is asked the way the /find page asks. The right
// answer is known because the question was made from that hotel or town. That
// measures whether search finds what it holds; how real people word things
// needs people, so a file of their questions is scored the same way.
//
// It reads only. Hotels are split by a hash into "dev" (for looking at while
// working on search) and "holdout" (looked at once, at the end). Every hotel
// gives at most one question of a kind, so the answers are independent.

import (
	"context"
	"encoding/csv"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"math/rand"
	"sort"
	"strconv"
	"strings"

	"hms/internal/geoindex"
)

// Kinds of question.
const (
	AskNameTown = "name and town" // the hotel's name and its town
	AskName     = "name"          // the name alone, when only one hotel has it
	AskShort    = "short name"    // without "Hotel", "Suites"…, with the town
	AskTypo     = "typo"          // one slip in the name's longest word, with the town
	AskShared   = "shared name"   // hotels in several towns have it: all of them must be offered
	AskPlace    = "place"         // "hotels in Aba"
	AskHas      = "facility"      // "hotels with a pool in Aba"
	AskPerson   = "person"        // a person's own question, from a file
)

// AskKinds is the order reports use.
var AskKinds = []string{AskNameTown, AskName, AskShort, AskTypo, AskShared, AskPlace, AskHas, AskPerson}

// SearchQuestion is a question whose answer is known.
type SearchQuestion struct {
	Kind, Q     string
	Hotel       int64   // the one right answer
	Same        []int64 // a shared name: every hotel that has it
	State, Town string  // a place: every answer must be there
	Has         int     // and have these facilities
}

// Asker answers a question with one page of hotels.
type Asker func(ctx context.Context, q string, size int) (Listing, error)

type checked struct {
	id                              int64
	name, city, state, address, key string
	bits                            int
}

func (g *Store) checkedHotels(ctx context.Context) (out []checked, err error) {
	rows, err := g.DB.QueryContext(ctx, `SELECT id,name,city,state,address,facilities FROM hotels WHERE `+live+` ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var h checked
		if err := rows.Scan(&h.id, &h.name, &h.city, &h.state, &h.address, &h.bits); err != nil {
			return nil, err
		}
		h.name = guestName(h.name)
		h.key = geoindex.NameKey(h.name) // not search's own idea of a name
		out = append(out, h)
	}
	return out, rows.Err()
}

// searchPart says which half a record belongs to, for good.
func searchPart(id string) string {
	f := fnv.New32a()
	io.WriteString(f, "ghms search "+id)
	if f.Sum32()>>4%2 == 0 {
		return "dev"
	}
	return "holdout"
}

func (h checked) in(state, town string) bool {
	if h.state != state {
		return false
	}
	return town == "" || strings.EqualFold(h.city, town) || strings.Contains(" "+Key(h.address)+" ", " "+Key(town)+" ")
}

// SearchQuestions makes up to n questions of each kind.
func (g *Store) SearchQuestions(ctx context.Context, seed int64, n int, part string) ([]SearchQuestion, error) {
	list, err := g.checkedHotels(ctx)
	if err != nil {
		return nil, err
	}
	byKey, byTown := map[string][]checked{}, map[string][]checked{}
	towns := map[string]map[string]bool{} // a town's name, and the states it is in
	for _, h := range list {
		byKey[h.key] = append(byKey[h.key], h)
		if k := Key(h.city); k != "" {
			byTown[h.state+"|"+k] = append(byTown[h.state+"|"+k], h)
			if towns[k] == nil {
				towns[k] = map[string]bool{}
			}
			towns[k][h.state] = true
		}
	}
	r := rand.New(rand.NewSource(seed))
	r.Shuffle(len(list), func(i, j int) { list[i], list[j] = list[j], list[i] })
	var out []SearchQuestion
	count := map[string]int{}
	add := func(q SearchQuestion) {
		if count[q.Kind] < n {
			count[q.Kind]++
			out = append(out, q)
		}
	}
	shared := map[string]bool{}
	for _, h := range list {
		if searchPart(strconv.FormatInt(h.id, 10)) != part || len(h.key) < 3 || h.city == "" || h.state == "" {
			continue
		}
		twins := 0 // the same name in the same state: a question with a town can't tell them apart for sure
		for _, x := range byKey[h.key] {
			if x.state == h.state {
				twins++
			}
		}
		if twins == 1 {
			forms := []string{h.name + " " + h.city, strings.ToLower(h.name) + " in " + strings.ToLower(h.city), h.name + ", " + h.city + ", " + saidState(h.state), strings.ToUpper(h.name + " " + h.city)}
			add(SearchQuestion{Kind: AskNameTown, Q: forms[r.Intn(len(forms))], Hotel: h.id})
			if short := h.key; short != Key(h.name) {
				add(SearchQuestion{Kind: AskShort, Q: short + " " + strings.ToLower(h.city), Hotel: h.id})
			}
			if q, ok := slipIn(r, h); ok {
				add(SearchQuestion{Kind: AskTypo, Q: q + " " + strings.ToLower(h.city), Hotel: h.id})
			}
		}
		same := byKey[h.key]
		if len(same) == 1 {
			add(SearchQuestion{Kind: AskName, Q: h.name, Hotel: h.id})
		} else if !shared[h.key] && len(same) <= 10 {
			shared[h.key] = true
			ids, states := []int64{}, map[string]bool{}
			for _, x := range same {
				ids, states[x.state] = append(ids, x.id), true
			}
			if len(states) > 1 {
				add(SearchQuestion{Kind: AskShared, Q: h.key + " hotel", Same: ids})
			}
		}
	}
	keys := make([]string, 0, len(byTown))
	for k := range byTown {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	r.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
	for _, k := range keys {
		in := byTown[k]
		if searchPart(k) != part || len(in) < TownPage {
			continue
		}
		state, town := in[0].state, in[0].city
		said := strings.ToLower(town)
		if len(towns[Key(town)]) > 1 { // which one? the question says
			said += " " + strings.ToLower(saidState(state))
		}
		forms := []string{"hotels in " + said, said + " hotels", "best hotels in " + said, said}
		if State(town) == "" { // "Kano" alone means the state
			add(SearchQuestion{Kind: AskPlace, Q: forms[r.Intn(len(forms))], State: state, Town: town})
		}
		for _, i := range r.Perm(len(Facilities)) {
			n := 0
			for _, h := range in {
				if h.bits&(1<<i) != 0 {
					n++
				}
			}
			if n >= 2 && n < len(in) && State(town) == "" {
				add(SearchQuestion{Kind: AskHas, Q: "hotels with " + strings.ToLower(Facilities[i].Name) + " in " + said, State: state, Town: town, Has: 1 << i})
				break
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return askOrder(out[i].Kind) < askOrder(out[j].Kind) })
	return out, nil
}

func askOrder(k string) int {
	for i, x := range AskKinds {
		if x == k {
			return i
		}
	}
	return len(AskKinds)
}

func saidState(s string) string {
	if s == "FCT" {
		return "Abuja"
	}
	return s
}

// slipIn writes the name with one slip in its longest telling word: a letter
// left out, doubled, changed or swapped, never the first one.
func slipIn(r *rand.Rand, h checked) (string, bool) {
	words, at := strings.Fields(Key(h.name)), -1
	telling := " " + h.key + " "
	for i, w := range words {
		if len(w) >= 5 && !strings.ContainsAny(w, "0123456789") && strings.Contains(telling, " "+w+" ") && (at < 0 || len(w) > len(words[at])) {
			at = i
		}
	}
	if at < 0 {
		return "", false
	}
	w := []byte(words[at])
	i := 1 + r.Intn(len(w)-2)
	switch r.Intn(4) {
	case 0:
		w = append(w[:i:i], w[i+1:]...)
	case 1:
		w = append(w[:i+1:i+1], w[i:]...)
	case 2:
		was := w[i]
		w[i] = "aeioulnrst"[r.Intn(10)]
		if w[i] == was {
			w[i] = 'z'
		}
	default:
		if w[i] == w[i+1] {
			w[i] = 'z'
		} else {
			w[i], w[i+1] = w[i+1], w[i]
		}
	}
	words[at] = string(w)
	return strings.Join(words, " "), true
}

// SearchScore is how one kind of question went.
type SearchScore struct {
	Kind                 string
	N, Top1, Top3, Top5  int
	MRR, Recall10, NDCG  float64 // means
	Low                  float64 // 95% sure that at least this share is right first
	WrongState, NoFilter int     // answers in another state; answers without the facility asked for
	Surely               int     // wrong, and said without any doubt
	Empty                int
	Missed               []string // a few, to look at
}

// ScoreSearch asks every question and adds up the answers.
func (g *Store) ScoreSearch(ctx context.Context, qs []SearchQuestion, ask Asker) ([]SearchScore, error) {
	list, err := g.checkedHotels(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[int64]checked{}
	for _, h := range list {
		byID[h.id] = h
	}
	at := map[string]*SearchScore{}
	for _, q := range qs {
		s := at[q.Kind]
		if s == nil {
			s = &SearchScore{Kind: q.Kind}
			at[q.Kind] = s
		}
		l, err := ask(ctx, q.Q, 10)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", q.Q, err)
		}
		s.N++
		if len(l.Hotels) == 0 {
			s.Empty++
		}
		rank := 0
		switch {
		case q.Hotel != 0:
			for i, c := range l.Hotels {
				if c.ID == q.Hotel {
					rank = i + 1
					break
				}
			}
			if rank > 0 {
				s.Recall10++
			}
			if rank != 1 && l.Meant == "" && !l.Close && len(l.Hotels) > 0 {
				s.Surely++
			}
		case len(q.Same) > 0: // each of them on the page, before any other
			found := 0
			for i, c := range l.Hotels {
				for _, id := range q.Same {
					if c.ID == id && i < len(q.Same) {
						found++
					}
				}
			}
			s.Recall10 += float64(found) / float64(len(q.Same))
			if found == len(q.Same) {
				rank = 1
			}
		default: // a place: every answer on the page must be right
			total, right, gain := 0, 0, 0.0
			for _, h := range list {
				if h.in(q.State, q.Town) && h.bits&q.Has == q.Has {
					total++
				}
			}
			for i, c := range l.Hotels {
				h := byID[c.ID]
				grade := 0.0 // 3: the town and the facility; 1: only the state
				if h.state != q.State {
					s.WrongState++
				} else if h.bits&q.Has != q.Has {
					s.NoFilter++
				} else if grade = 1; h.in(q.State, q.Town) {
					grade = 3
					right++
				}
				gain += (math.Exp2(grade) - 1) / math.Log2(float64(i+2))
			}
			best := 0.0
			for i := range min(10, total) {
				best += 7 / math.Log2(float64(i+2))
			}
			if best > 0 {
				s.NDCG += math.Min(1, gain/best)
				s.Recall10 += float64(right) / float64(min(10, total))
			}
			if len(l.Hotels) > 0 && right == len(l.Hotels) {
				rank = 1
			}
		}
		switch {
		case rank == 1:
			s.Top1++
			fallthrough
		case rank > 0 && rank <= 3:
			s.Top3++
			fallthrough
		case rank > 0 && rank <= 5:
			s.Top5++
		}
		if rank > 0 {
			s.MRR += 1 / float64(rank)
		}
		if rank != 1 && len(s.Missed) < 12 {
			first := "nothing"
			if len(l.Hotels) > 0 {
				c := l.Hotels[0]
				first = c.Name + ", " + c.Where()
			}
			s.Missed = append(s.Missed, fmt.Sprintf("%q gave %s", q.Q, first))
		}
	}
	var out []SearchScore
	for _, k := range AskKinds {
		if s := at[k]; s != nil {
			n := float64(s.N)
			s.MRR, s.Recall10, s.NDCG, s.Low = s.MRR/n, s.Recall10/n, s.NDCG/n, AtLeast(s.Top1, s.N)
			out = append(out, *s)
		}
	}
	return out, nil
}

// AtLeast is the exact (Clopper–Pearson) one-sided 95% lower bound for a
// share: with 299 right of 299, at least 99% are.
func AtLeast(right, n int) float64 { return bound(right, n, .05) }

// bound is the exact lower bound that is wrong with chance miss.
func bound(right, n int, miss float64) float64 {
	if n == 0 || right == 0 {
		return 0
	}
	lg := func(x int) float64 { v, _ := math.Lgamma(float64(x + 1)); return v }
	tail := func(p float64) (sum float64) { // P(X >= right)
		for k := right; k <= n; k++ {
			sum += math.Exp(lg(n) - lg(k) - lg(n-k) + float64(k)*math.Log(p) + float64(n-k)*math.Log1p(-p))
		}
		return sum
	}
	low, high := 0.0, 1.0
	for range 60 {
		if mid := (low + high) / 2; tail(mid) < miss {
			low = mid
		} else {
			high = mid
		}
	}
	return low
}

// WriteScores prints a report.
func WriteScores(w io.Writer, list []SearchScore, misses bool) {
	fmt.Fprintf(w, "%-14s %6s %8s %8s %8s %6s %7s %6s %7s %6s %7s %6s\n", "Question", "n", "first", "at least", "top 3", "top 5", "mean rr", "rec10", "ndcg10", "state", "filter", "empty")
	for _, s := range list {
		n := float64(s.N)
		pc := func(x int) string { return fmt.Sprintf("%.1f%%", 100*float64(x)/n) }
		ndcg := "–"
		if s.Kind == AskPlace || s.Kind == AskHas {
			ndcg = fmt.Sprintf("%.3f", s.NDCG)
		}
		fmt.Fprintf(w, "%-14s %6d %8s %7.1f%% %8s %6s %7.3f %6.3f %7s %6d %7d %6d\n", s.Kind, s.N, pc(s.Top1), 100*s.Low, pc(s.Top3), pc(s.Top5), s.MRR, s.Recall10, ndcg, s.WrongState, s.NoFilter, s.Empty)
	}
	if misses {
		for _, s := range list {
			for _, m := range s.Missed {
				fmt.Fprintf(w, "  %s: %s\n", s.Kind, m)
			}
		}
	}
}

// ReadPeopleQuestions reads people's own questions: a CSV with the columns
// "question" and "hotel" (the directory number that is right).
func ReadPeopleQuestions(r io.Reader) ([]SearchQuestion, error) {
	c := csv.NewReader(r)
	c.FieldsPerRecord = -1
	rows, err := c.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, problem("the file is empty")
	}
	q, h := -1, -1
	for i, x := range rows[0] {
		switch Key(x) {
		case "question":
			q = i
		case "hotel":
			h = i
		}
	}
	if q < 0 || h < 0 {
		return nil, problem("the first line must name the columns “question” and “hotel”")
	}
	var out []SearchQuestion
	for i, row := range rows[1:] {
		if len(row) <= max(q, h) || strings.TrimSpace(row[q]) == "" {
			continue
		}
		id, err := strconv.ParseInt(strings.TrimSpace(row[h]), 10, 64)
		if err != nil || id < 1 {
			return nil, problem("line %d: “hotel” must be the hotel's number", i+2)
		}
		out = append(out, SearchQuestion{Kind: AskPerson, Q: clean(row[q], 200), Hotel: id})
	}
	return out, nil
}

// AskAsPage asks as the /find page does.
func (g *Store) AskAsPage() Asker {
	return func(ctx context.Context, q string, size int) (Listing, error) {
		if t, err := g.Trip(ctx, q, g.Now(), nil); err == nil && t.Changed { // dates, people and money are read first
			q = t.Left()
		}
		f := Find{Q: q}
		if len(q) > 100 {
			f.Q = strings.ToValidUTF8(q[:100], "")
		}
		if st := State(f.Q); st != "" {
			f.State, f.Q = st, ""
		}
		return g.Numbered(ctx, f, 1, size)
	}
}

// Why prints how a question is read, and the points of the first answers. For
// whoever looks after the directory; guests never see points.
func (g *Store) Why(ctx context.Context, w io.Writer, q string) error {
	f, err := g.finder(ctx)
	if err != nil {
		return err
	}
	l, list := f.answer(Find{Q: q})
	p := l.Plan
	fmt.Fprintf(w, "Words: %q  kind: %q  has: %q\nPlace: %q state %q town %q sure %v near me %v\nPut right: %q  only close: %v  hotels: %d  don't say: %d\n",
		p.Words, p.Kinds, facilityNames(p.Has), p.Said, p.State, p.Town, p.Sure, p.Near, l.Meant, l.Close, len(list), l.Unsaid)
	for _, c := range l.Choices {
		fmt.Fprintf(w, "Could be: %s %s (%d)\n", c.Town, c.State, c.N)
	}
	for i, x := range list[:min(10, len(list))] {
		c, err := g.cards(ctx, f, list[i:i+1])
		if err != nil {
			return err
		}
		if len(c) == 1 {
			fmt.Fprintf(w, "%5d  %s, %s\n", x.points, c[0].Name, c[0].Where())
		}
	}
	return nil
}

// Between is the two-sided 95% interval (Clopper-Pearson) for a share seen as
// right of n.
func Between(right, n int) (low, high float64) {
	if n <= 0 {
		return 0, 1
	}
	return bound(right, n, .025), 1 - bound(n-right, n, .025)
}
