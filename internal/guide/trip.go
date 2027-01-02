package guide

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Dates, people and money in a search (T210): "hotel in Uyo for 2 this
// weekend under 30k" is a place, a party, two nights and a price. Each part
// is taken out wherever it stands and becomes the same field a visitor could
// fill in, so it can be seen and changed. What is only half said is never
// filled in: "3 nights" without a day gives no dates, and the page says what
// is missing.
//
// A hotel's own name is never taken apart: "Two Nights Inn" is a hotel.

// Trip is what a question says about the stay, and the words left.
type Trip struct {
	Rest                    string
	In, Out                 string // 2027-01-05
	Nights                  int    // said, but without a day to begin
	Adults, Children, Rooms int
	Min, Max                int64 // naira
	// What was said but can't be used, in the visitor's words.
	OddDate, OddPrice, OddParty string
	odds                        []string
	Group                       int // more people than can be booked here
	Changed                     bool
}

const (
	number = `[0-9]{1,3}|one|two|three|four|five|six|seven|eight|nine|ten|eleven|twelve`
	months = `jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|june?|july?|aug(?:ust)?|sept?(?:ember)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?`
	dayNo  = `([0-3]?[0-9])(?:st|nd|rd|th)?`
	cash   = `((?:₦|\bngn *|\bn)? *)([0-9]{1,3}(?:,[0-9]{3})+|[0-9]{1,8}(?:\.[0-9])?) *(k\b|thousand\b)? *(naira\b)?`
	perDay = `(?: *(?:/|per|a|each) *night)?`
)

var (
	twoDays = regexp.MustCompile(`(?i)\b(?:from +|between +|on +)?` + dayNo + ` *(?:-|–|to|and|till|until) *` + dayNo + ` +(?:of +)?(` + months + `)\b(?:,? +(20[0-9]{2})\b)?`)
	oneDay  = regexp.MustCompile(`(?i)\b(?:(?:on|from|starting|for|over) +)?(?:` +
		`(20[0-9]{2})-([01]?[0-9])-([0-3]?[0-9])` + // 1 2 3
		`|([0-3]?[0-9])[/.]([01]?[0-9])(?:[/.](20[0-9]{2}))?` + // 4 5 6
		`|` + dayNo + ` +(?:of +)?(` + months + `)\b(?:,? +(20[0-9]{2}))?` + // 7 8 9
		`|(` + months + `) +` + dayNo + `(?:,? +(20[0-9]{2}))?` + // 10 11 12
		`|(tonight|this night|today|tomorrow(?: night)?|(?:this|the) weekend|next weekend)` + // 13
		`|(?:this +|coming +)?(monday|tuesday|wednesday|thursday|friday|saturday|sunday)(?: night)?)\b`) // 14
	tomorrows = regexp.MustCompile(`(?i)\b(?:tommorr?ow|tomorow|tommoro|tomoro|2mor?row|2moro)\b`)
	dayJoin   = regexp.MustCompile(`(?i)^ *(?:-|–|to|till|until|and) *$`)
	vagueDay  = regexp.MustCompile(`(?i)\b(?:(?:(?:in|for|by|during|early|late|mid|from) +)*(?:next|this|coming) +(?:week|month|year|monday|tuesday|wednesday|thursday|friday|saturday|sunday)|(?:in|by|during|around|early|late|mid) +(?:` + months + `)|(?:at|for|over|during) +(?:the +)?(?:christmas|xmas|easter|sallah|new year|holidays?|festive (?:season|period))|very soon|soon)\b`)
	nextDay   = regexp.MustCompile(`(?i)\b(?:on +|from +)?next +(?:monday|tuesday|wednesday|thursday|friday|saturday|sunday)\b`) // this week's or next week's?
	howLong   = regexp.MustCompile(`(?i)\b(?:for +|x *)?(` + number + `|a|1) *-?(nights?|weeks?|days?)\b`)

	grownUps = regexp.MustCompile(`(?i)\b(?:for +)?(?:and +)?(` + number + `) +(?:adults?|people|persons?|guests?|pax|friends|colleagues|women|ladies|men|of us)\b`)
	kids     = regexp.MustCompile(`(?i)\b(?:and +|with +|for +)?(` + number + `|a) +(?:child(?:ren)?|kids?|bab(?:y|ies)|toddlers?)\b`)
	pair     = regexp.MustCompile(`(?i)\b(?:for +)?(?:a +|1 +|one +)?couples?\b|\b(?:for +)?(?:me|myself) +(?:and|with) +my +(?:wife|husband|spouse|partner|girlfriend|boyfriend|fianc[eé]e?)\b|\b(?:for +)?my +(?:wife|husband|partner) +and +(?:i|me)\b`)
	pairs    = regexp.MustCompile(`(?i)\b(?:for +)?(` + number + `) +couples\b`)
	manyRoom = regexp.MustCompile(`(?i)\b(?:for +|need +)?(` + number + `) +rooms?\b( +(?:apartments?|flats?|suites?|bungalow|duplex))?`)
	justFor  = regexp.MustCompile(`(?i)\bfor +(` + number + `) *($|[,.;]|in\b|at\b|with\b|under\b|below\b|and\b|tonight\b|on\b|from\b|\x02)`)

	priceSpan  = regexp.MustCompile(`(?i)\b(?:(?:price[sd]? +)?(?:between|from) +)?` + cash + perDay + ` *(?:-|–|to|and) *` + cash + perDay)
	priceMost  = regexp.MustCompile(`(?i)(?:\b(under|below|less than|cheaper than|not more than|no more than|not above|not over|(?:do(?:es)? )?(?:not|no|don't|doesn't) pass|not exceeding|up to|at most|maximum(?: of)?|max(?: of)?|within(?: a budget of)?|(?:my +)?budget(?: of| is)?|around|about|for|at) *:? *)` + cash + perDay)
	priceLeast = regexp.MustCompile(`(?i)\b(above|over|more than|at least|minimum(?: of)?|min(?: of)?|starting (?:from|at)|from) +` + cash + perDay + `(?: *(?:and|or) (?:above|more|up))?`)
	priceFrom  = regexp.MustCompile(`(?i)` + cash + perDay + ` *(?:(?:and|or) +(?:above|more|up|upwards?|over)\b|upwards?\b|\+)`) // "50k and above"
	wordsCash  = regexp.MustCompile(`(?i)\b(ten|fifteen|twenty|thirty|forty|fifty|sixty|seventy|eighty|ninety|(?:a|one) hundred)(?:[ -](five))? +(k|thousand)\b`)
	priceBare  = regexp.MustCompile(`(?i)` + cash + perDay + `(?: *(?:and|or) (below|less|under)|(?: +(max(?:imum)?|budget)\b))?`)
	priceWord  = regexp.MustCompile(`(?i)\b(?:under|below|less than|not more than|up to) +(?:ten|fifteen|twenty|thirty|forty|fifty|sixty|seventy|eighty|ninety)(?:[ -](?:five))?( *(?:k|thousand))?\b(?: naira)?`)
	spareSpace = regexp.MustCompile(` *\x02[ \x02]*`)
	looseEnds  = regexp.MustCompile(`(?i)(?:[ ,;:.\-–/|]|\b(?:and|from|for|on|with|per night|a night|between|at|budget)$)+$`)
	looseStart = regexp.MustCompile(`(?i)^(?:[ ,;:.\-–/|]|(?:and|for|on|from)\b)+`)
)

var numberWords = map[string]int{"a": 1, "one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7, "eight": 8, "nine": 9, "ten": 10, "eleven": 11, "twelve": 12}

var tens = map[string]int{"ten": 10, "fifteen": 15, "twenty": 20, "thirty": 30, "forty": 40, "fifty": 50, "sixty": 60, "seventy": 70, "eighty": 80, "ninety": 90, "a hundred": 100, "one hundred": 100}

func howMany(s string) int {
	if n, ok := numberWords[strings.ToLower(s)]; ok {
		return n
	}
	n, _ := strconv.Atoi(s)
	return n
}

// Trip reads what a question says about the stay. also says whether a hotel
// outside the directory has a name.
func (g *Store) Trip(ctx context.Context, q string, now time.Time, also func(key string) bool) (Trip, error) {
	f, err := g.finder(ctx)
	if err != nil {
		return Trip{}, err
	}
	return ReadTrip(q, now, func(key string) bool { return len(f.named(key)) > 0 || also != nil && also(key) }), nil
}

// ReadTrip reads a question. now is the time in Nigeria; named says whether a
// hotel has that name.
func ReadTrip(q string, now time.Time, named func(string) bool) Trip {
	var t Trip
	text, kept := keepNames(strings.Join(strings.Fields(q), " "), named)
	text = tomorrows.ReplaceAllString(text, "tomorrow")
	before := text
	cut := func(from, to int) { text = text[:from] + "\x02" + text[to:] }
	odd := func(where *string, s string) {
		if s = strings.Trim(spareSpace.ReplaceAllString(s, " "), " "); *where == "" {
			*where = s
		}
		t.odds = append(t.odds, s)
	}
	t.days(&text, cut, odd, now)
	t.party(&text, cut, odd)
	t.money(&text, cut, odd)
	t.Changed = text != before
	if !t.Changed {
		t.Rest = q
		return t
	}
	text = spareSpace.ReplaceAllString(text, " ")
	text = looseEnds.ReplaceAllString(looseStart.ReplaceAllString(strings.TrimSpace(text), ""), "")
	for _, name := range kept {
		text = strings.Replace(text, "\x01", name, 1)
	}
	t.Rest = strings.Join(strings.Fields(text), " ")
	return t
}

// Left is the question without what was understood: the words to look for,
// and what was said but not understood, so a page made from it says so again.
func (t Trip) Left() string { return strings.TrimSpace(t.Rest + " " + strings.Join(t.odds, " ")) }

// keepNames puts a mark in the place of each hotel's name of two words or
// more, the longest first.
func keepNames(q string, named func(string) bool) (string, []string) {
	w := strings.Fields(q)
	if named == nil || len(w) > mostWords {
		return q, nil
	}
	var out, kept []string
next:
	for i := 0; i < len(w); {
		for n := min(6, len(w)-i); n > 1; n-- {
			name := strings.Join(w[i:i+n], " ")
			if k := strings.Join(plain(name), " "); strings.Contains(k, " ") && named(k) {
				out, kept = append(out, "\x01"), append(kept, name)
				i += n
				continue next
			}
		}
		out = append(out, w[i])
		i++
	}
	return strings.Join(out, " "), kept
}

func monthNo(s string) time.Month {
	return time.Month(strings.Index("janfebmaraprmayjunjulaugsepoctnovdec", strings.ToLower(s[:3]))/3 + 1)
}

// day is a real day, or false. Without a year it is the next one to come.
func day(now time.Time, year, d int, m time.Month) (time.Time, bool) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	for y := range 5 { // 29 February
		at := time.Date(max(year, today.Year()+y), m, d, 0, 0, 0, 0, time.UTC)
		if year > 0 {
			at = time.Date(year, m, d, 0, 0, 0, 0, time.UTC)
		}
		if at.Day() == d && at.Month() == m && !at.Before(today) {
			return at, true
		}
		if year > 0 {
			break
		}
	}
	return time.Time{}, false
}

func (t *Trip) days(text *string, cut func(int, int), odd func(*string, string), now time.Time) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	var in, out time.Time
	fits := true
	said := []string{} // every word about dates, in case they don't fit together
	take := func(from, to int) {
		said = append(said, strings.Trim(strings.ReplaceAll((*text)[from:to], "\x02", ""), " "))
		cut(from, to)
	}
	no := func() { odd(&t.OddDate, strings.Join(said, " ")) }
	if m := nextDay.FindStringIndex(*text); m != nil {
		fits = false
		take(m[0], m[1])
	}
	if m := twoDays.FindStringSubmatchIndex(*text); m != nil {
		x := twoDays.FindStringSubmatch(*text)
		y, _ := strconv.Atoi(x[4])
		a, b := howMany(x[1]), howMany(x[2])
		var ok1, ok2 bool
		in, ok1 = day(now, y, a, monthNo(x[3]))
		if ok1 {
			out, ok2 = day(in, in.Year(), b, monthNo(x[3]))
		}
		if !ok1 || !ok2 || !out.After(in) {
			fits = false
		}
		take(m[0], m[1])
	}
	weekend := false
	found := 0
	for range 4 {
		m := oneDay.FindStringSubmatchIndex(*text)
		if m == nil {
			break
		}
		x := oneDay.FindStringSubmatch(*text)
		at, ok := time.Time{}, false
		n := func(i int) int { v, _ := strconv.Atoi(x[i]); return v }
		switch {
		case x[1] != "":
			at, ok = day(now, n(1), n(3), time.Month(n(2)))
		case x[4] != "": // 05/01 is 5 January here
			at, ok = day(now, n(6), n(4), time.Month(n(5)))
		case x[8] != "":
			at, ok = day(now, n(9), n(7), monthNo(x[8]))
		case x[10] != "":
			at, ok = day(now, n(12), n(11), monthNo(x[10]))
		case x[13] != "":
			ok = true
			switch s := strings.Replace(strings.ToLower(x[13]), "this night", "tonight", 1); {
			case strings.HasPrefix(s, "to"):
				if at = today; strings.HasPrefix(s, "tomorrow") {
					at = today.AddDate(0, 0, 1)
				}
			default:
				at, weekend = today, true
				if today.Weekday() != time.Saturday {
					at = today.AddDate(0, 0, (5-int(today.Weekday())+7)%7)
				}
				if strings.HasPrefix(s, "next") {
					at = at.AddDate(0, 0, (5-int(at.Weekday())+7)%7) // from Saturday, the Friday to come
					if today.Weekday() != time.Saturday {
						at = at.AddDate(0, 0, 7)
					}
				}
			}
		default:
			for i, d := range []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"} {
				if strings.HasPrefix(strings.ToLower(x[14]), d) {
					at, ok = today.AddDate(0, 0, (i-int(today.Weekday())+7)%7), true
				}
			}
		}
		// "5 jan to 8 jan": the words that join two days go with them
		from := m[0]
		if i := strings.LastIndexByte((*text)[:from], '\x02'); found > 0 && i >= 0 && dayJoin.MatchString((*text)[i+1:from]) {
			from = i
		}
		switch {
		case !ok:
			fits = false
		case in.IsZero():
			in = at
		case out.IsZero() && fits:
			if out = at; !out.After(in) && x[1] == "" && x[6] == "" && x[9] == "" && x[12] == "" {
				if next := out.AddDate(1, 0, 0); in.Month() > out.Month() {
					out = next
				}
			}
			if !out.After(in) {
				fits = false
			}
		default:
			fits = false
		}
		found++
		take(from, m[1])
	}
	nights, long := 0, false
	if m := howLong.FindStringSubmatchIndex(*text); m != nil {
		x := howLong.FindStringSubmatch(*text)
		switch unit := strings.ToLower(x[2]); {
		case strings.HasPrefix(unit, "day"): // 3 days may be 2 nights or 3
			if strings.HasPrefix(strings.ToLower(x[0]), "for") {
				long = true
				take(m[0], m[1])
			}
		case strings.HasPrefix(unit, "week"):
			nights = 7 * howMany(x[1])
			take(m[0], m[1])
		default:
			if nights = howMany(x[1]); strings.ToLower(x[1]) == "a" { // "20k a night"
				nights = 0
				break
			}
			take(m[0], m[1])
		}
	}
	if m := vagueDay.FindStringIndex(*text); m != nil {
		take(m[0], m[1])
	}
	if in.IsZero() || !fits {
		if nights > 0 && nights <= 365 && fits {
			t.Nights = nights
			if len(said) == 1 { // clear, only not enough by itself
				t.odds = append(t.odds, said[0])
				return
			}
		}
		if len(said) > 0 {
			no()
		}
		return
	}
	switch {
	case long:
		no()
		return
	case !out.IsZero():
		if nights > 0 && int(out.Sub(in).Hours()/24) != nights {
			no()
			return
		}
	case weekend && nights > 0 && nights != 2:
		no()
		return
	case weekend && in.Weekday() == time.Friday:
		out = in.AddDate(0, 0, 2)
	default:
		if nights > 365 {
			no()
			return
		}
		out = in.AddDate(0, 0, max(nights, 1))
	}
	if out.Sub(in) > 365*24*time.Hour {
		no()
		return
	}
	t.In, t.Out = in.Format("2006-01-02"), out.Format("2006-01-02")
}

func (t *Trip) party(text *string, cut func(int, int), odd func(*string, string)) {
	take := func(r *regexp.Regexp) []string {
		m := r.FindStringSubmatchIndex(*text)
		if m == nil {
			return nil
		}
		x := r.FindStringSubmatch(*text)
		cut(m[0], m[1])
		return x
	}
	if m := manyRoom.FindStringSubmatchIndex(*text); m != nil && m[4] < 0 { // not "2 room apartment"
		if n := howMany((*text)[m[2]:m[3]]); n > 1 {
			t.Rooms = n
			cut(m[0], m[1])
		}
	}
	if x := take(kids); x != nil {
		t.Children = howMany(x[1])
	}
	if x := take(grownUps); x != nil {
		t.Adults = howMany(x[1])
	} else if x := take(pairs); x != nil {
		t.Adults = 2 * howMany(x[1])
	} else if x := take(pair); x != nil {
		t.Adults = 2
	} else if m := justFor.FindStringSubmatchIndex(*text); m != nil && !(m[4] >= 0 && (*text)[m[4]:m[5]] == "," && m[5] < len(*text) && (*text)[m[5]] >= '0' && (*text)[m[5]] <= '9') { // "for 10,000" is money
		t.Adults = howMany((*text)[m[2]:m[3]])
		cut(m[0], m[3])
	}
	if m := grownUps.FindStringIndex(*text); m != nil && t.Adults > 0 { // "2 adults 1 adult"
		odd(&t.OddParty, (*text)[m[0]:m[1]])
		cut(m[0], m[1])
		t.Adults, t.Children = 0, 0
	}
	if t.Adults > 20 || t.Children > 20 || t.Rooms > 5 {
		t.Group = max(t.Adults, t.Children, t.Rooms)
		if t.odds = append(t.odds, strconv.Itoa(t.Adults+t.Children)+" people"); t.Rooms > 5 {
			t.odds[len(t.odds)-1] = strconv.Itoa(t.Rooms) + " rooms"
		}
		t.Adults, t.Children, t.Rooms = 0, 0, 0
	}
	if t.Rooms > 1 && t.Adults == 0 { // each room needs an adult
		t.Adults = t.Rooms
	}
}

// naira is an amount as written, and whether it is surely money: "20k",
// "₦20,000", "20000 naira". A bare number needs a word like "under" before it.
func naira(sign, figure, k, word string) (n int64, sure bool) {
	v, err := strconv.ParseFloat(strings.ReplaceAll(figure, ",", ""), 64)
	if err != nil {
		return 0, false
	}
	if k != "" {
		v *= 1000
	}
	return int64(v), k != "" || strings.TrimSpace(sign) != "" || word != ""
}

const (
	leastPrice = 1000 // "under 20" may be anything
	mostPrice  = 100_000_000
)

func (t *Trip) money(text *string, cut func(int, int), odd func(*string, string)) {
	part := func(m []int, i int) string {
		if m[2*i] < 0 {
			return ""
		}
		return (*text)[m[2*i]:m[2*i+1]]
	}
	whole := func(m []int) bool { // the figure isn't the start of a longer one
		return m[1] == len(*text) || (*text)[m[1]] < '0' || (*text)[m[1]] > '9'
	}
	usable := func(n int64) bool { return n >= leastPrice && n <= mostPrice }
	*text = wordsCash.ReplaceAllStringFunc(*text, func(s string) string { // "thirty thousand"
		x := wordsCash.FindStringSubmatch(s)
		n := tens[strings.ToLower(x[1])]
		if x[2] != "" {
			n += 5
		}
		return strconv.Itoa(n) + " thousand"
	})
	if m := priceFrom.FindStringSubmatchIndex(*text); m != nil && whole(m) {
		if n, _ := naira(part(m, 1), part(m, 2), part(m, 3), part(m, 4)); usable(n) {
			t.Min = n
			cut(m[0], m[1])
			return
		}
	}
	if m := priceSpan.FindStringSubmatchIndex(*text); m != nil && whole(m) {
		a, sureA := naira(part(m, 1), part(m, 2), part(m, 3), part(m, 4))
		b, sureB := naira(part(m, 5), part(m, 6), part(m, 7), part(m, 8))
		if part(m, 7) != "" && part(m, 3) == "" && a < 1000 { // "20-40k"
			a *= 1000
		}
		if (sureA || sureB || a >= leastPrice && b >= leastPrice) && usable(a) && usable(b) {
			if a < b {
				t.Min, t.Max = a, b
			} else {
				odd(&t.OddPrice, part(m, 0))
			}
			cut(m[0], m[1])
			return
		}
	}
	if m := priceMost.FindStringSubmatchIndex(*text); m != nil && whole(m) {
		how := strings.ToLower(part(m, 1))
		n, sure := naira(part(m, 2), part(m, 3), part(m, 4), part(m, 5))
		if weak := how == "for" || how == "at" || how == "around" || how == "about" || how == "within"; sure || !weak {
			if !usable(n) {
				odd(&t.OddPrice, part(m, 0))
			} else if t.Max = n; how == "under" || how == "below" || strings.HasSuffix(how, "er than") || how == "less than" {
				t.Max--
			}
			cut(m[0], m[1])
			return
		}
	}
	if m := priceLeast.FindStringSubmatchIndex(*text); m != nil && whole(m) {
		how := strings.ToLower(part(m, 1))
		if n, sure := naira(part(m, 2), part(m, 3), part(m, 4), part(m, 5)); usable(n) && (sure || how != "from" && how != "over") {
			if t.Min = n; how == "above" || how == "over" || how == "more than" {
				t.Min++
			}
			cut(m[0], m[1])
			return
		}
	}
	if m := priceWord.FindStringIndex(*text); m != nil {
		odd(&t.OddPrice, (*text)[m[0]:m[1]])
		cut(m[0], m[1])
		return
	}
	for _, m := range priceBare.FindAllStringSubmatchIndex(*text, 4) {
		if m[0] > 0 && !strings.ContainsRune(" ,\x02(", rune((*text)[m[0]-1])) && (*text)[m[0]] != ' ' || !whole(m) {
			continue
		}
		less := part(m, 5) != "" || part(m, 6) != ""
		if n, sure := naira(part(m, 1), part(m, 2), part(m, 3), part(m, 4)); (sure || less) && usable(n) {
			t.Max = n
			cut(m[0], m[1])
			return
		}
	}
}
