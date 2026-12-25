package guide

import (
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"

	"hms/internal/geoindex"
)

// Comparing a finished run with a second source of places, Overture Places
// (T140). It only reads the directory and writes a file for a person: nothing
// here proposes or changes a position. Whether the source is worth more than
// that is what the comparison is for.

// place is one place to stay in the Overture file.
type place struct {
	id, name, address, sources string
	names                      []string
	streets                    []string // StreetKeys of its address
	phones                     []string
	lat, lng, confidence       float64
	closed                     bool // for now, says the source
	same                       int  // how many places of the file have this very point
}

// overtureFeature is a line of "overturemaps download -f geojsonseq --type=place".
type overtureFeature struct {
	ID       string `json:"id"`
	Geometry struct {
		Type        string    `json:"type"`
		Coordinates []float64 `json:"coordinates"`
	} `json:"geometry"`
	Properties struct {
		ID    string `json:"id"`
		Names struct {
			Primary string          `json:"primary"`
			Common  json.RawMessage `json:"common"` // a map, or pairs, by version
		} `json:"names"`
		Basic    string `json:"basic_category"`
		Taxonomy struct {
			Primary   string   `json:"primary"`
			Hierarchy []string `json:"hierarchy"`
		} `json:"taxonomy"`
		Confidence *float64 `json:"confidence"`
		Status     string   `json:"operating_status"`
		Phones     []string `json:"phones"`
		Addresses  []struct {
			Freeform string `json:"freeform"`
			Locality string `json:"locality"`
			Country  string `json:"country"`
		} `json:"addresses"`
		Sources []struct {
			Dataset string `json:"dataset"`
		} `json:"sources"`
	} `json:"properties"`
}

var lodgingWords = map[string]bool{"hotel": true, "hotels": true, "suites": true, "motel": true, "hostel": true, "guesthouse": true,
	"lodge": true, "inn": true, "resort": true, "apartments": true, "shortlet": true}

func (f *overtureFeature) lodging() bool {
	p := f.Properties
	for _, c := range append([]string{p.Basic, p.Taxonomy.Primary}, p.Taxonomy.Hierarchy...) {
		if c == "lodging" || c == "hotel" {
			return true
		}
	}
	if p.Basic != "" || p.Taxonomy.Primary != "" {
		return false // it says it is something else: "Hotel supplies"
	}
	ws := geoindex.Words(p.Names.Primary)
	for i, w := range ws {
		if lodgingWords[w] || w == "guest" && i+1 < len(ws) && ws[i+1] == "house" {
			return true
		}
	}
	return false
}

// readOverture reads the places to stay in Nigeria from the file.
func readOverture(in io.Reader) (places []*place, all int, err error) {
	points := map[[2]int64]int{}
	r := bufio.NewReaderSize(in, 1<<20)
	for n := 1; ; n++ {
		line, e := r.ReadBytes('\n')
		if e != nil && e != io.EOF {
			return nil, 0, e
		}
		if line = bytes.Trim(line, "\x1e\r\n\t "); len(line) > 0 {
			var f overtureFeature
			if err := json.Unmarshal(line, &f); err != nil {
				return nil, 0, problem("line %d is not a place. Download the file with -f geojsonseq (%v)", n, err)
			}
			p := f.Properties
			if g := f.Geometry; g.Type == "Point" && len(g.Coordinates) >= 2 && InNigeria(g.Coordinates[1], g.Coordinates[0]) {
				at := &place{id: f.ID, name: p.Names.Primary, lat: g.Coordinates[1], lng: g.Coordinates[0], closed: p.Status == "temporarily_closed"}
				key := at.point()
				points[key]++
				if at.id == "" {
					at.id = p.ID
				}
				abroad := false
				for _, a := range p.Addresses {
					abroad = abroad || a.Country != "" && a.Country != "NG"
					if a.Freeform == "" {
						continue
					}
					if at.address == "" {
						at.address = strings.TrimSuffix(a.Freeform+", "+a.Locality, ", ")
					}
					for _, x := range parts(a.Freeform) {
						if x.street != "" && !x.near {
							at.streets = append(at.streets, x.street)
							break
						}
					}
				}
				if !abroad {
					all++
				}
				if at.name != "" && !abroad && p.Status != "permanently_closed" && f.lodging() {
					at.names = append([]string{at.name}, otherNames(p.Names.Common)...)
					for _, t := range p.Phones {
						if t = Phone(t); t != "" {
							at.phones = append(at.phones, t)
						}
					}
					if p.Confidence != nil {
						at.confidence = *p.Confidence
					}
					seen := map[string]bool{}
					for _, s := range p.Sources {
						if s.Dataset != "" && !seen[s.Dataset] {
							seen[s.Dataset] = true
							at.sources = strings.TrimPrefix(at.sources+", "+s.Dataset, ", ")
						}
					}
					places = append(places, at)
				}
			}
		}
		if e == io.EOF {
			break
		}
	}
	for _, p := range places {
		p.same = points[p.point()]
	}
	return places, all, nil
}

func (p *place) point() [2]int64 {
	return [2]int64{int64(math.Round(p.lat * 1e5)), int64(math.Round(p.lng * 1e5))}
}

func otherNames(raw json.RawMessage) (out []string) {
	var m map[string]string
	var pairs [][]string
	if json.Unmarshal(raw, &m) == nil {
		for _, n := range m {
			out = append(out, n)
		}
	} else if json.Unmarshal(raw, &pairs) == nil {
		for _, p := range pairs {
			if len(p) == 2 {
				out = append(out, p[1])
			}
		}
	}
	sort.Strings(out)
	return out
}

// How well a place of the second source fits a hotel of ours.
const (
	FitGood    = "good"      // the name, and the phone or street too, in one place
	FitName    = "name only" // the name alone, in one place
	FitSeveral = "several"   // more than one place fits
	FitDoubt   = "doubtful"  // it fits, but something speaks against its point
	FitNone    = "not found" //
	stacked    = 5           // a point this many places share is a street's or town's middle, not a hotel
	sameKm     = 0.3         // two points this close are one place
	secondName = "Overture Places"
)

type fit struct {
	class, why string
	p          *place
}

// second finds the place that fits a hotel.
func second(h Seeking, own string, phones map[string]bool, words map[string][]*place, byPhone map[string][]*place, home *quarter) fit {
	mine := branch(h.Name)
	seen := map[*place]bool{}
	var good, named []*place
	why := map[*place]string{}
	look := func(p *place) {
		if seen[p] || !inPlace(h.State, h.City, p.lat, p.lng) {
			return
		}
		seen[p] = true
		sim := 0.0
		for _, n := range p.names {
			if branch(n) == mine {
				sim = math.Max(sim, alike(h.Name, n))
			}
		}
		phone, street := false, false
		for _, t := range p.phones {
			phone = phone || phones[t] && len(byPhone[t]) == 1
		}
		for _, s := range p.streets {
			street = street || sameStreet(own, s)
		}
		switch {
		case sim >= 0.8 && (phone || street), sim >= 0.5 && phone:
			var with []string
			if phone {
				with = append(with, "the same phone")
			}
			if street {
				with = append(with, "the same street")
			}
			why[p] = strings.Join(with, " and ")
			good = append(good, p)
		case sim >= 0.8:
			named = append(named, p)
		}
	}
	for _, w := range geoindex.Telling(h.Name) {
		for _, p := range words[w] {
			look(p)
		}
	}
	pick, class := good, FitGood
	if len(pick) == 0 {
		pick, class = named, FitName
	}
	if len(pick) == 0 {
		return fit{class: FitNone}
	}
	sort.Slice(pick, func(i, j int) bool {
		return pick[i].confidence > pick[j].confidence || pick[i].confidence == pick[j].confidence && pick[i].id < pick[j].id
	})
	best := pick[0]
	for _, p := range pick[1:] {
		if Km(best.lat, best.lng, p.lat, p.lng) > sameKm {
			return fit{FitSeveral, fmt.Sprintf("%d places fit, not all at one point", len(pick)), best}
		}
	}
	out := fit{class, "the name is the same", best}
	if why[best] != "" {
		out.why = "the name and " + why[best]
	}
	at := geoindex.Feature{Lat: best.lat, Lng: best.lng}
	switch {
	case best.same >= stacked:
		return fit{FitDoubt, fmt.Sprintf("%d places in the file have this very point, so it is probably the middle of a street or town", best.same), best}
	case home.far(at):
		return fit{FitDoubt, fmt.Sprintf("it is %.1f km from %s", home.away(at), h.City), best}
	case best.closed:
		return fit{FitDoubt, "the source says it is closed for now", best}
	}
	return out
}

// Compared counts what a comparison found, for a state or for all.
type Compared struct {
	Hotels, First, Good, New, Agree, Differ int
}

// CompareReport is the result of CompareOverture.
type CompareReport struct {
	Read, Lodging int // places in Nigeria in the file, and those to stay at
	Fits          map[string]int
	States        map[string]*Compared
	Total         Compared
}

// CompareOverture looks for each hotel of a finished run in an Overture
// Places file and writes both answers side by side. x may be nil: then the
// hotel's part of town isn't used as a check.
func (g *Store) CompareOverture(ctx context.Context, x *geoindex.Index, run int64, in io.Reader, out io.Writer) (*CompareReport, error) {
	var status string
	if err := g.DB.QueryRowContext(ctx, `SELECT status FROM locate_runs WHERE id=?`, run).Scan(&status); err != nil {
		return nil, missing(err)
	}
	if status == "waiting" || status == "working" || status == "paused" {
		return nil, problem("run %d has not finished yet", run)
	}
	places, all, err := readOverture(in)
	if err != nil {
		return nil, err
	}
	if len(places) == 0 {
		return nil, errors.New("the file has no places to stay in Nigeria")
	}
	words, byPhone := map[string][]*place{}, map[string][]*place{}
	for _, p := range places {
		seen := map[string]bool{}
		for _, n := range p.names {
			for _, w := range geoindex.Telling(n) {
				if !seen[w] {
					seen[w] = true
					words[w] = append(words[w], p)
				}
			}
		}
		for _, t := range p.phones {
			if !seen[t] {
				seen[t] = true
				byPhone[t] = append(byPhone[t], p)
			}
		}
	}
	phones, err := g.ownPhones(ctx)
	if err != nil {
		return nil, err
	}
	hotels, err := g.rows(ctx, `SELECT i.hotel_id id,h.name,h.address,h.city,h.state,i.class,coalesce(i.lat_e6,0) la,coalesce(i.lng_e6,0) lo FROM locate_items i JOIN hotels h ON h.id=i.hotel_id
	 WHERE i.run_id=? AND i.status='done' ORDER BY h.state,i.hotel_id`, run)
	if err != nil {
		return nil, err
	}
	rep := &CompareReport{Read: all, Lodging: len(places), Fits: map[string]int{}, States: map[string]*Compared{}}
	w := csv.NewWriter(out)
	w.Write([]string{"hotel_id", "name", "address", "town", "state", "our_map", "our_map_link", "second", "why", "second_name", "second_address", "second_link", "km_apart",
		"confidence_it_exists", "from", "second_id", "right (yes / no / unsure)"})
	for _, r := range hotels {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h := Seeking{ID: r["id"].(int64), Name: r["name"].(string), Address: r["address"].(string), City: r["city"].(string), State: r["state"].(string)}
		class, la, lo := r["class"].(string), float64(r["la"].(int64))/1e6, float64(r["lo"].(int64))/1e6
		var home *quarter
		if box, ok := scope(h.State, h.City); ok && x != nil {
			if home, err = findQuarter(ctx, x, h, box, func(f geoindex.Feature) bool {
				return inPlace(h.State, h.City, f.Lat, f.Lng) && CheckPin(h.State, f.Lat, f.Lng) == ""
			}); err != nil {
				return nil, err
			}
		}
		own := ""
		for _, p := range parts(h.Address) {
			if p.street != "" && !p.near {
				own = p.street
				break
			}
		}
		f := second(h, own, phones[h.ID], words, byPhone, home)
		st := rep.States[h.State]
		if st == nil {
			st = &Compared{}
			rep.States[h.State] = st
		}
		rep.Fits[f.class]++
		apart, link := "", ""
		km := 0.0
		if la != 0 && (class == ClassHigh || class == ClassStreet) {
			link = mapLink(la, lo)
			if f.p != nil {
				km = Km(la, lo, f.p.lat, f.p.lng)
				apart = fmt.Sprintf("%.1f", km)
			}
		}
		for _, c := range []*Compared{st, &rep.Total} {
			c.Hotels++
			if class == ClassHigh {
				c.First++
			}
			if f.class != FitGood {
				continue
			}
			c.Good++
			if class != ClassHigh {
				c.New++
			}
			switch {
			case apart == "":
			case class == ClassHigh && km <= sameKm, class == ClassStreet && km <= 1.5:
				c.Agree++
			default:
				c.Differ++
			}
		}
		row := []string{strconv.FormatInt(h.ID, 10), sheetCell(h.Name), sheetCell(h.Address), sheetCell(h.City), h.State, class, link, f.class, sheetCell(f.why), "", "", "", apart, "", "", "", ""}
		if p := f.p; p != nil {
			row[9], row[10], row[11] = sheetCell(p.name), sheetCell(p.address), mapLink(p.lat, p.lng)
			row[13], row[14], row[15] = fmt.Sprintf("%.2f", p.confidence), sheetCell(p.sources), sheetCell(p.id)
		}
		w.Write(row)
	}
	w.Flush()
	return rep, w.Error()
}

// ownPhones are each hotel's numbers, without those of booking agencies and
// those more than one hotel gives: they don't say which hotel it is.
func (g *Store) ownPhones(ctx context.Context) (map[int64]map[string]bool, error) {
	rows, err := g.rows(ctx, `SELECT hotel_id id,value v FROM contacts WHERE kind='phone' AND status!='rejected' UNION SELECT id,phone FROM hotels WHERE phone!=''`)
	if err != nil {
		return nil, err
	}
	blocked, err := g.rows(ctx, `SELECT value v FROM blocked_contacts`)
	if err != nil {
		return nil, err
	}
	shared := map[string]int64{}
	for _, b := range blocked {
		shared[b["v"].(string)] = -1
	}
	for _, r := range rows {
		id, v := r["id"].(int64), r["v"].(string)
		if had, ok := shared[v]; ok && had != id {
			shared[v] = -1
		} else {
			shared[v] = id
		}
	}
	out := map[int64]map[string]bool{}
	for v, id := range shared {
		if id > 0 {
			if out[id] == nil {
				out[id] = map[string]bool{}
			}
			out[id][v] = true
		}
	}
	return out, nil
}

func mapLink(lat, lng float64) string {
	return fmt.Sprintf("https://www.openstreetmap.org/?mlat=%.6f&mlon=%.6f#map=18/%.6f/%.6f", lat, lng, lat, lng)
}

// sheetCell keeps a spreadsheet from reading a name as a formula.
func sheetCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func (r *CompareReport) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %d places in Nigeria, %d of them places to stay.\n", secondName, r.Read, r.Lodging)
	fmt.Fprintf(&b, "%d hotels: good %d, name only %d, several %d, doubtful %d, not found %d\n", r.Total.Hotels, r.Fits[FitGood], r.Fits[FitName], r.Fits[FitSeveral], r.Fits[FitDoubt], r.Fits[FitNone])
	line := func(name string, c *Compared) {
		fmt.Fprintf(&b, "%-14s %4d hotels · high on our map %d · good in the second source %d, %d of them not high on our map · the two agree %d, differ %d\n", name, c.Hotels, c.First, c.Good, c.New, c.Agree, c.Differ)
	}
	var states []string
	for s := range r.States {
		states = append(states, s)
	}
	sort.Strings(states)
	for _, s := range states {
		line(s, r.States[s])
	}
	line("All", &r.Total)
	b.WriteString("Nothing was changed. None of these is a confirmed place: many of the source's points are worked out from an address, so check each on the satellite view.\n")
	return b.String()
}
