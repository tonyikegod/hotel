package guide

// What the directory really knows, place by place, and what a person could
// do next (T233). Every number says what it is a part of. Something we don't
// know is counted as not known: never as "no", as none or as exact. It only
// reads.

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// WorkKind is one list of work.
type WorkKind struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Why  string `json:"why"`
}

// WorkKinds are the lists of work, the most harmful to a guest first. One
// hotel can be in several, so they are never added up.
var WorkKinds = []WorkKind{
	{"wrong", "Positions with something against them", "Guests are sent there now"},
	{"audit", "Positions no approval stands behind", "Shown, but nobody can say who checked it"},
	{"town", "Addresses that name another place", "It may be listed in the wrong town or state"},
	{"shared", "Three or more hotels at one address", "The address may be the website’s it was copied from, not the hotel’s"},
	{"doubles", "Records that may be one hotel", "Guests see it twice"},
	{"proof", "Checked, but not how", "The approval doesn’t say who, when or how"},
	{"waiting", "Proposed positions to check", "One look puts the hotel on the map"},
	{"upgrade", "Right street, building proposed", "One look may give directions to the gate"},
	{"second", "Seen by one person only", "A second person should check it"},
	{"old", "Checked more than a year ago", "The hotel may have moved or closed"},
	{"phone", "No phone number", "A guest can’t call"},
	{"address", "No street address", "Nothing can be put on the map without one"},
	{"none", "An address, but no position proposed", "Pin desk, or the hotel’s own link"},
	{"photo", "No photo we may show", "Ask the hotel for its own"},
}

const oldCheck = 365 * 24 * time.Hour

var workBit = func() map[string]uint32 {
	m := map[string]uint32{}
	for i, k := range WorkKinds {
		m[k.Key] = 1 << i
	}
	return m
}()

const ( // after the kinds of work
	knowsPhone uint32 = 1 << (iota + 20)
	knowsPhoto
	knowsRate
	twoAgree
)

// fact is one public hotel.
type fact struct {
	id               int64
	state, town, lga string
	outcome          string
	bits             uint32
	same             int64  // the lowest number among the records that may be this hotel
	why              string // what speaks against its position or address
}

func (g *Store) known(ctx context.Context) ([]fact, error) {
	now := g.Now().UTC()
	return keep(ctx, g, "facts|"+now.Format("2006-01-02"), func(ctx context.Context) ([]fact, error) {
		wrong, town := map[int64]string{}, map[int64]string{}
		pins, err := g.PinDoubts(ctx)
		if err != nil {
			return nil, err
		}
		for _, d := range pins {
			if wrong[d.Hotel] == "" {
				wrong[d.Hotel] = d.Why
			}
		}
		doubts, err := g.Doubts(ctx)
		if err != nil {
			return nil, err
		}
		for _, d := range doubts {
			town[d.ID] = strings.ToUpper(d.Why[:1]) + d.Why[1:]
		}
		same, err := g.doubles(ctx)
		if err != nil {
			return nil, err
		}
		crowd, err := g.sharedAddresses(ctx)
		if err != nil {
			return nil, err
		}
		rows, err := g.DB.QueryContext(ctx, outcomesSQL("public")+`, ok AS (SELECT p.hotel_id,p.decided_by,p.decided_at,p.review_note!='' OR p.evidence!='' said,
		  (SELECT count(*) FROM pin_checks c WHERE c.pin_id=p.id AND c.created_at>=p.decided_at AND c.verdict='agree') agrees
		  FROM pins p WHERE p.status='approved')
		 SELECT h.id,r.state,trim(h.city),trim(h.lga),r.outcome,r.proposals,h.phone!='',h.cover!='',
		  EXISTS (SELECT 1 FROM observed_rooms o WHERE o.hotel_id=h.id AND o.rate_kobo>0),
		  coalesce(ok.decided_by,''),coalesce(ok.decided_at,''),coalesce(ok.said,0),coalesce(ok.agrees,0)
		 FROM result r JOIN hotels h ON h.id=r.id LEFT JOIN ok ON ok.hotel_id=h.id AND r.outcome IN ('building','street')
		 ORDER BY r.state='`+NoState+`',r.state,h.city COLLATE NOCASE,h.name COLLATE NOCASE,h.id`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []fact
		before := now.Add(-oldCheck).Format(time.RFC3339)
		for rows.Next() {
			var f fact
			var proposals, agrees int
			var phone, photo, rate, said bool
			var by, at string
			if err := rows.Scan(&f.id, &f.state, &f.town, &f.lga, &f.outcome, &proposals, &phone, &photo, &rate, &by, &at, &said, &agrees); err != nil {
				return nil, err
			}
			is := func(yes bool, bit uint32) {
				if yes {
					f.bits |= bit
				}
			}
			placed := f.outcome == "building" || f.outcome == "street"
			is(phone, knowsPhone)
			is(!phone, workBit["phone"])
			is(photo, knowsPhoto)
			is(!photo, workBit["photo"])
			is(rate, knowsRate)
			is(wrong[f.id] != "", workBit["wrong"])
			is(town[f.id] != "", workBit["town"])
			is(crowd[f.id] != 0, workBit["shared"])
			is(same[f.id] != 0, workBit["doubles"])
			is(f.outcome == "audit", workBit["audit"])
			is(f.outcome == "review", workBit["waiting"])
			is(f.outcome == "address", workBit["address"])
			is(f.outcome == "none", workBit["none"])
			is(f.outcome == "street" && proposals > 0, workBit["upgrade"])
			is(f.outcome == "building" && agrees == 0, workBit["second"])
			is(f.outcome == "building" && agrees > 0, twoAgree)
			is(placed && (by == "" || at == "" || !said), workBit["proof"])
			is(placed && at != "" && at < before, workBit["old"])
			f.same, f.why = same[f.id], wrong[f.id]
			if f.why == "" {
				f.why = town[f.id]
			}
			out = append(out, f)
		}
		return out, rows.Err()
	})
}

// sharedAddresses is the public hotels whose street address three or more
// give, letter for letter but for commas and capitals.
func (g *Store) sharedAddresses(ctx context.Context) (map[int64]int, error) {
	rows, err := g.DB.QueryContext(ctx, `SELECT id,address,state FROM hotels WHERE `+live+` AND address_ok=1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	at := map[string][]int64{}
	for rows.Next() {
		var id int64
		var address, state string
		if err := rows.Scan(&id, &address, &state); err != nil {
			return nil, err
		}
		if k := Key(address); strings.ContainsAny(k, "0123456789") { // "Aba Road" has room for many
			at[state+"|"+k] = append(at[state+"|"+k], id)
		}
	}
	out := map[int64]int{}
	for _, ids := range at {
		if len(ids) >= sharedSpot {
			for _, id := range ids {
				out[id] = len(ids)
			}
		}
	}
	return out, rows.Err()
}

// doubles gives each public record in an undecided pair the lowest number of
// all the records it hangs together with.
func (g *Store) doubles(ctx context.Context) (map[int64]int64, error) {
	rows, err := g.DB.QueryContext(ctx, `SELECT d.a,d.b FROM duplicates d JOIN hotels x ON x.id=d.a JOIN hotels y ON y.id=d.b WHERE d.status='open' AND x.lifecycle='published' AND y.lifecycle='published' AND x.tenant_id IS NULL AND y.tenant_id IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	up := map[int64]int64{}
	var top func(int64) int64
	top = func(x int64) int64 {
		if up[x] == 0 || up[x] == x {
			up[x] = x
			return x
		}
		up[x] = top(up[x])
		return up[x]
	}
	for rows.Next() {
		var a, b int64
		if err := rows.Scan(&a, &b); err != nil {
			return nil, err
		}
		if a, b = top(a), top(b); a != b {
			up[max(a, b)] = min(a, b)
		}
	}
	for x := range up {
		up[x] = top(x)
	}
	return up, rows.Err()
}

// TruthRow is one state, town or local government area in numbers. Hotels is
// the public records; every other number is a part of it.
type TruthRow struct {
	Name     string         `json:"name"`
	Hotels   int            `json:"hotels"`
	Least    int            `json:"least"`    // hotels, if every possible double is one
	Building int            `json:"building"` // the outcomes of the coverage screen: they add up to Hotels
	Street   int            `json:"street"`
	Audit    int            `json:"audit"`
	Review   int            `json:"review"`
	Address  int            `json:"address"`
	None     int            `json:"none"`
	Two      int            `json:"two"` // part of Building: a second person agrees
	Phone    int            `json:"phone"`
	Photo    int            `json:"photo"`
	Rate     int            `json:"rate"` // a price seen on another site: never shown as ours
	Work     map[string]int `json:"work"`
	doubles  map[int64]bool
}

func (r *TruthRow) add(f fact) {
	r.Hotels++
	if f.same == 0 {
		r.Least++
	} else if !r.doubles[f.same] {
		if r.doubles == nil {
			r.doubles = map[int64]bool{}
		}
		r.doubles[f.same] = true
		r.Least++
	}
	*map[string]*int{"building": &r.Building, "street": &r.Street, "audit": &r.Audit, "review": &r.Review, "address": &r.Address, "none": &r.None}[f.outcome]++
	for bit, to := range map[uint32]*int{twoAgree: &r.Two, knowsPhone: &r.Phone, knowsPhoto: &r.Photo, knowsRate: &r.Rate} {
		if f.bits&bit != 0 {
			*to++
		}
	}
	if r.Work == nil {
		r.Work = map[string]int{}
	}
	for k, bit := range workBit {
		if f.bits&bit != 0 {
			r.Work[k]++
		}
	}
}

// Truth is the numbers for the country by state, or for one state by town
// or LGA.
type Truth struct {
	State string     `json:"state"`
	By    string     `json:"by"` // state, town, lga
	All   TruthRow   `json:"all"`
	Rows  []TruthRow `json:"rows"`
	// Records outside the numbers above, for the whole country.
	Waiting    int `json:"waiting"`
	Put        int `json:"put_away"`
	Registered int `json:"registered"`
}

// NotSaid is a record without a town or LGA.
const NotSaid = "Not known"

// TruthOf counts.
func (g *Store) TruthOf(ctx context.Context, state, by string) (Truth, error) {
	out := Truth{State: state, By: "state", Rows: []TruthRow{}}
	switch {
	case state != "" && state != NoState && !isState(state):
		return out, problem("choose one of the states")
	case state != "" && by == "lga":
		out.By = "lga"
	case state != "":
		out.By = "town"
	}
	return keep(ctx, g, "truth|"+state+"|"+out.By+"|"+g.Now().UTC().Format("2006-01-02"), func(ctx context.Context) (Truth, error) {
		list, err := g.known(ctx)
		if err != nil {
			return out, err
		}
		at := map[string]int{}
		for _, f := range list {
			if state != "" && f.state != state {
				continue
			}
			name := f.state
			if out.By != "state" {
				if name = f.town; out.By == "lga" {
					name = f.lga
				}
				if name == "" {
					name = NotSaid
				}
			}
			k := strings.ToLower(name)
			i, ok := at[k]
			if !ok {
				i = len(out.Rows)
				at[k] = i
				out.Rows = append(out.Rows, TruthRow{Name: name, Work: map[string]int{}})
			}
			out.Rows[i].add(f)
			out.All.add(f)
		}
		if out.By == "state" { // a state with nothing at all is worth seeing
			for _, s := range States {
				if _, ok := at[strings.ToLower(s)]; !ok {
					out.Rows = append(out.Rows, TruthRow{Name: s, Work: map[string]int{}})
				}
			}
		}
		if out.All.Work == nil {
			out.All.Work = map[string]int{}
		}
		err = g.DB.QueryRowContext(ctx, `SELECT coalesce(sum(lifecycle NOT IN ('published','archived') AND tenant_id IS NULL),0),coalesce(sum(lifecycle='archived' AND tenant_id IS NULL),0),count(tenant_id) FROM hotels`).Scan(&out.Waiting, &out.Put, &out.Registered)
		return out, err
	})
}

// WorkLine is one hotel of a list of work.
type WorkLine struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Where string `json:"where"`
	Why   string `json:"why,omitempty"`
	state string
}

func (g *Store) work(ctx context.Context, kind, state, town string) ([]fact, error) {
	bit := workBit[kind]
	if bit == 0 {
		return nil, problem("choose one of the lists")
	}
	all, err := g.known(ctx)
	if err != nil {
		return nil, err
	}
	var out []fact
	for _, f := range all {
		if f.bits&bit != 0 && (state == "" || f.state == state) && (town == "" || strings.EqualFold(f.town, town) || town == NotSaid && f.town == "") {
			out = append(out, f)
		}
	}
	return out, nil
}

func (g *Store) workLines(ctx context.Context, kind string, list []fact) ([]WorkLine, error) {
	out := make([]WorkLine, 0, len(list))
	for _, f := range list {
		var name, address, city, state string
		if err := g.DB.QueryRowContext(ctx, `SELECT name,address,city,state FROM hotels WHERE id=?`, f.id).Scan(&name, &address, &city, &state); err != nil {
			return nil, err
		}
		x := WorkLine{ID: f.id, Name: guestName(name), Where: Card{Address: unbroken(address), City: city, State: state}.Where(), state: state}
		if kind == "wrong" || kind == "town" {
			x.Why = f.why
		}
		out = append(out, x)
	}
	return out, nil
}

// Work is one page of a list of work.
func (g *Store) Work(ctx context.Context, kind, state, town string, page, size int) (Row, error) {
	list, err := g.work(ctx, kind, state, town)
	if err != nil {
		return nil, err
	}
	size = min(max(size, 10), 100)
	page = max(1, min(page, (len(list)+size-1)/size))
	from := min((page-1)*size, len(list))
	rows, err := g.workLines(ctx, kind, list[from:min(from+size, len(list))])
	return Row{"rows": rows, "total": len(list), "page": page, "size": size}, err
}

// WriteWork writes a whole list as a file for a person to work through. No
// phone numbers and no names of people are in it.
func (g *Store) WriteWork(ctx context.Context, w io.Writer, kind, state, town string) error {
	list, err := g.work(ctx, kind, state, town)
	if err != nil {
		return err
	}
	c := csv.NewWriter(w)
	c.Write([]string{"hotel_id", "name", "where", "state", "why", "what_you_found", "how_you_know", "done_on"})
	for len(list) > 0 {
		n := min(500, len(list))
		lines, err := g.workLines(ctx, kind, list[:n])
		if err != nil {
			return err
		}
		for _, x := range lines {
			c.Write([]string{strconv.FormatInt(x.ID, 10), sheetText(x.Name), sheetText(x.Where), x.state, sheetText(x.Why), "", "", ""})
		}
		list = list[n:]
	}
	c.Flush()
	return c.Error()
}

// WriteTruth prints the numbers with what each is a part of.
func WriteTruth(w io.Writer, t Truth) {
	pc := func(n, of int) string {
		if of == 0 {
			return "–"
		}
		return fmt.Sprintf("%d (%d%%)", n, 100*n/of)
	}
	line := func(r TruthRow) {
		fmt.Fprintf(w, "| %s | %d | %d | %s | %s | %s | %d | %d | %d | %d | %s | %s |\n", r.Name, r.Hotels, r.Least, pc(r.Building, r.Hotels), pc(r.Two, r.Building), pc(r.Street, r.Hotels), r.Audit, r.Review, r.Address, r.None, pc(r.Phone, r.Hotels), pc(r.Photo, r.Hotels))
	}
	fmt.Fprintf(w, "Public records, by %s. Not in the table: %d not public yet, %d put away, %d registered hotels.\n\n", t.By, t.Waiting, t.Put, t.Registered)
	fmt.Fprintln(w, "| | public records | hotels at least | building checked | of those, by two people | street checked | needs an audit | waiting | no address | nothing proposed | phone | photo |\n|---|---|---|---|---|---|---|---|---|---|---|---|")
	for _, r := range t.Rows {
		line(r)
	}
	t.All.Name = "All"
	line(t.All)
	fmt.Fprintln(w, "\nWork (one hotel can be in several lists):")
	for _, k := range WorkKinds {
		fmt.Fprintf(w, "- %s: %d. %s.\n", k.Name, t.All.Work[k.Key], k.Why)
	}
}
