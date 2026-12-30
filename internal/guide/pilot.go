package guide

// The 200-hotel map pilot (T175): a sample people can check, drawn the same
// way every time from the published directory, spread across where each
// hotel stands on the map (checked building, street only, proposed, two
// places, nowhere) and across states, so it isn't a list of easy cases; then
// a report from what the reviewers wrote.
//
// It reads only. It never changes a hotel or a proposal: reviewers check
// outside the system, and what they find is applied through the console's
// own review, with its history. Numbers from a synthetic test database
// prove the tool works, not that the map is right.

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Where a hotel stands on the map, one each.
const (
	StandBuilding  = "building"          // a checked position at the building
	StandStreet    = "street"            // a checked position of its street only
	StandArea      = "area"              // a checked position of its area only
	StandProposedB = "proposed-building" // waiting: a source says the building
	StandProposedS = "proposed-street"   // waiting: the street, or the area
	StandConflict  = "conflict"          // waiting: two or more places, or a source says so
	StandWeak      = "weak"              // waiting: a name and little else
	StandNone      = "unlocated"         // nothing at all
)

// PilotStands is the order the sample and report use.
var PilotStands = []string{StandBuilding, StandStreet, StandArea, StandProposedB, StandProposedS, StandConflict, StandWeak, StandNone}

// pilotSQL gives each published directory hotel (not a registered one) one
// stand, with what a reviewer needs: the original address, never a phone.
const pilotSQL = `
WITH waiting AS (
  SELECT hotel_id, count(DISTINCT lat_e6||','||lng_e6) places, max(class='conflict') conflict,
         max(class='high') high, max(class IN ('street','area')) street, max(class='weak') weak,
         min(lat_e6) lat, min(lng_e6) lng, group_concat(DISTINCT source) sources
  FROM pins WHERE status='candidate' GROUP BY hotel_id)
SELECT h.id, h.name, h.address, h.city, h.state, h.lat_e6, h.lng_e6, h.pin_precision,
  CASE WHEN h.lat_e6 IS NOT NULL THEN CASE h.pin_precision WHEN 'building' THEN 'building' WHEN 'street' THEN 'street' ELSE 'area' END
       WHEN w.hotel_id IS NULL THEN 'unlocated'
       WHEN w.places > 1 OR w.conflict THEN 'conflict'
       WHEN w.high THEN 'proposed-building'
       WHEN w.street THEN 'proposed-street'
       ELSE 'weak' END stand,
  w.lat wlat, w.lng wlng, coalesce(w.sources,'') sources
FROM hotels h LEFT JOIN waiting w ON w.hotel_id=h.id
WHERE h.lifecycle='published' AND h.tenant_id IS NULL`

// PilotHotel is one hotel of the sample.
type PilotHotel struct {
	ID                         int64
	Name, Address, City, State string
	Stand                      string
	Address3                   string // numbered | street | none: how much address there is
	Lat, Lng                   float64
	Sources                    string
}

// PilotPopulation is how many published directory hotels there are in each
// stand, the population the sample is drawn from.
func (g *Store) PilotPopulation(ctx context.Context) (map[string]int, int, error) {
	all, err := g.pilotAll(ctx)
	if err != nil {
		return nil, 0, err
	}
	by := map[string]int{}
	for _, h := range all {
		by[h.Stand]++
	}
	return by, len(all), nil
}

func (g *Store) pilotAll(ctx context.Context) ([]PilotHotel, error) {
	rows, err := g.DB.QueryContext(ctx, pilotSQL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PilotHotel
	for rows.Next() {
		var h PilotHotel
		var lat, lng, wlat, wlng *int64
		var prec string
		if err := rows.Scan(&h.ID, &h.Name, &h.Address, &h.City, &h.State, &lat, &lng, &prec, &h.Stand, &wlat, &wlng, &h.Sources); err != nil {
			return nil, err
		}
		switch {
		case lat != nil:
			h.Lat, h.Lng = float64(*lat)/1e6, float64(*lng)/1e6
		case wlat != nil:
			h.Lat, h.Lng = float64(*wlat)/1e6, float64(*wlng)/1e6
		}
		h.Address3 = addressAmount(h.Address)
		out = append(out, h)
	}
	return out, rows.Err()
}

func addressAmount(a string) string {
	a = strings.TrimSpace(a)
	switch {
	case a == "":
		return "none"
	case strings.ContainsAny(a, "0123456789"):
		return "numbered"
	}
	return "street"
}

// PilotSample draws n hotels the same way for the same seed and directory:
// an equal share for each stand that has hotels (a stand with fewer gives
// its rest to the others), and inside a stand, states taken in turn so no
// state fills the sample. The order inside a state comes from the seed.
func (g *Store) PilotSample(ctx context.Context, seed int64, n int) ([]PilotHotel, error) {
	if n < 1 || n > 2000 {
		return nil, problem("choose between 1 and 2,000 hotels")
	}
	all, err := g.pilotAll(ctx)
	if err != nil {
		return nil, err
	}
	key := func(id int64) uint64 {
		var b [16]byte
		binary.BigEndian.PutUint64(b[:8], uint64(seed))
		binary.BigEndian.PutUint64(b[8:], uint64(id))
		s := sha256.Sum256(b[:])
		return binary.BigEndian.Uint64(s[:8])
	}
	// stand → state → hotels in seeded order
	by := map[string]map[string][]PilotHotel{}
	for _, h := range all {
		if by[h.Stand] == nil {
			by[h.Stand] = map[string][]PilotHotel{}
		}
		by[h.Stand][h.State] = append(by[h.Stand][h.State], h)
	}
	size := map[string]int{}
	for s, st := range by {
		for _, list := range st {
			sort.Slice(list, func(a, b int) bool { return key(list[a].ID) < key(list[b].ID) })
			size[s] += len(list)
		}
	}
	// quotas: equal shares, the rest passed on by stands that run out
	quota := map[string]int{}
	left, open := n, []string{}
	for _, s := range PilotStands {
		if size[s] > 0 {
			open = append(open, s)
		}
	}
	for left > 0 && len(open) > 0 {
		share := max(1, left/len(open))
		var still []string
		for _, s := range open {
			if left == 0 {
				break
			}
			give := min(share, size[s]-quota[s], left)
			quota[s] += give
			left -= give
			if quota[s] < size[s] {
				still = append(still, s)
			}
		}
		open = still
	}
	var out []PilotHotel
	for _, s := range PilotStands {
		states := make([]string, 0, len(by[s]))
		for st := range by[s] {
			states = append(states, st)
		}
		sort.Slice(states, func(a, b int) bool { // the same turn order for the same seed
			return hash(fmt.Sprint(seed, states[a])) < hash(fmt.Sprint(seed, states[b]))
		})
		taken := map[string]int{}
		for got := 0; got < quota[s]; {
			moved := false
			for _, st := range states {
				if got == quota[s] {
					break
				}
				if i := taken[st]; i < len(by[s][st]) {
					out = append(out, by[s][st][i])
					taken[st]++
					got++
					moved = true
				}
			}
			if !moved {
				break
			}
		}
	}
	return out, nil
}

func hash(s string) uint64 {
	h := sha256.Sum256([]byte(s))
	return binary.BigEndian.Uint64(h[:8])
}

// PilotColumns are the sample file's columns. The ones after "sources" are
// for the reviewer.
var PilotColumns = []string{"hotel_id", "name", "address", "city", "state", "stand", "address_detail", "shown_or_proposed_lat", "shown_or_proposed_lng", "sources",
	"reviewer", "verdict", "true_lat", "true_lng", "evidence", "minutes", "notes"}

// Verdicts a reviewer may write.
var PilotVerdicts = map[string]string{
	"building": "the position is on the hotel's building or gate",
	"street":   "the position is on the hotel's street, not its building",
	"area":     "the right area of town, not the street",
	"wrong":    "the position is somewhere else in the right town",
	"town":     "the position is in the wrong town or state",
	"none":     "no position, and the reviewer couldn't find the hotel either",
	"found":    "no position, but the reviewer found where the hotel is (true_lat, true_lng)",
	"unsure":   "the reviewer couldn't tell",
}

// WritePilotSample writes the sample as CSV, reviewer columns empty.
func WritePilotSample(w io.Writer, list []PilotHotel) error {
	c := csv.NewWriter(w)
	c.Write(PilotColumns)
	for _, h := range list {
		lat, lng := "", ""
		if h.Lat != 0 || h.Lng != 0 {
			lat, lng = strconv.FormatFloat(h.Lat, 'f', 6, 64), strconv.FormatFloat(h.Lng, 'f', 6, 64)
		}
		c.Write([]string{strconv.FormatInt(h.ID, 10), h.Name, h.Address, h.City, h.State, h.Stand, h.Address3, lat, lng, h.Sources, "", "", "", "", "", "", ""})
	}
	c.Flush()
	return c.Error()
}

// PilotReview is one reviewer's line about one hotel.
type PilotReview struct {
	Hotel             int64
	Stand, Reviewer   string
	Verdict, Evidence string
}

// ReadPilotReviews reads filled-in sample files (one per reviewer, or one
// with several reviewers' lines). Lines without a verdict are skipped; an
// unknown verdict is an error, so a typo isn't counted as an answer.
func ReadPilotReviews(r io.Reader) ([]PilotReview, error) {
	c := csv.NewReader(r)
	head, err := c.Read()
	if err != nil {
		return nil, err
	}
	col := map[string]int{}
	for i, h := range head {
		col[strings.TrimSpace(h)] = i
	}
	for _, need := range []string{"hotel_id", "stand", "reviewer", "verdict"} {
		if _, ok := col[need]; !ok {
			return nil, fmt.Errorf("the file has no %q column", need)
		}
	}
	var out []PilotReview
	for line := 2; ; line++ {
		row, err := c.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		get := func(k string) string {
			if i, ok := col[k]; ok && i < len(row) {
				return strings.TrimSpace(row[i])
			}
			return ""
		}
		v := strings.ToLower(get("verdict"))
		if v == "" {
			continue
		}
		if PilotVerdicts[v] == "" {
			return nil, fmt.Errorf("line %d: %q is not a verdict (use %s)", line, v, strings.Join(verdictNames(), ", "))
		}
		id, err := strconv.ParseInt(get("hotel_id"), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("line %d: no hotel_id", line)
		}
		who := get("reviewer")
		if who == "" {
			return nil, fmt.Errorf("line %d: say who reviewed it", line)
		}
		out = append(out, PilotReview{Hotel: id, Stand: get("stand"), Reviewer: who, Verdict: v, Evidence: get("evidence")})
	}
	return out, nil
}

func verdictNames() []string {
	var k []string
	for v := range PilotVerdicts {
		k = append(k, v)
	}
	sort.Strings(k)
	return k
}

// Ratio is a count out of a count, so a percentage never hides how few.
type Ratio struct{ Of, In int }

func (r Ratio) String() string {
	if r.In == 0 {
		return "– (0 reviewed)"
	}
	return fmt.Sprintf("%d of %d (%.0f%%)", r.Of, r.In, math.Round(float64(r.Of)*100/float64(r.In)))
}

// PilotReport is what the reviews add up to. Each hotel counts once: when
// reviewers disagree, the hotel counts as inconclusive in the accuracy
// figures (and in Agreement), never as the answer someone preferred.
type PilotReport struct {
	Hotels, Reviewed          int
	Reviewers                 []string
	Coverage                  Ratio // hotels in the sample with a shown or proposed position
	BuildingRight             Ratio // building and proposed-building: judged on the building
	StreetRight               Ratio // street and proposed-street: judged on the street (or better)
	FalseExact                Ratio // building and proposed-building: judged not on the building
	WrongTown                 Ratio // every hotel with a position: judged in the wrong town or state
	Conflicting, Unlocated    Ratio // shares of the sample
	FoundUnlocated            Ratio // unlocated: a reviewer found the hotel
	Agreement                 Ratio // hotels with two or more reviews that agree
	Inconclusive              Ratio // reviewed hotels judged unsure, or disagreed on
	ByStand                   map[string]map[string]int
	Errors                    map[string]int // verdict → count, for positions judged wrong
	WithoutEvidenceReferences int
}

// MakePilotReport adds the reviews up against the sample.
func MakePilotReport(sample []PilotHotel, reviews []PilotReview) PilotReport {
	rep := PilotReport{Hotels: len(sample), ByStand: map[string]map[string]int{}, Errors: map[string]int{}}
	stand := map[int64]string{}
	for _, h := range sample {
		stand[h.ID] = h.Stand
		switch h.Stand {
		case StandNone:
			rep.Unlocated.Of++
		case StandConflict:
			rep.Conflicting.Of++
		}
		if h.Stand != StandNone {
			rep.Coverage.Of++
		}
	}
	rep.Coverage.In, rep.Unlocated.In, rep.Conflicting.In = len(sample), len(sample), len(sample)
	by := map[int64][]PilotReview{}
	who := map[string]bool{}
	for _, r := range reviews {
		if _, ok := stand[r.Hotel]; !ok {
			continue // not in this sample
		}
		by[r.Hotel] = append(by[r.Hotel], r)
		who[r.Reviewer] = true
		if r.Evidence == "" {
			rep.WithoutEvidenceReferences++
		}
	}
	for w := range who {
		rep.Reviewers = append(rep.Reviewers, w)
	}
	sort.Strings(rep.Reviewers)
	ids := make([]int64, 0, len(by))
	for id := range by {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(a, b int) bool { return ids[a] < ids[b] })
	for _, id := range ids {
		rs, s := by[id], stand[id]
		rep.Reviewed++
		v, agreed := rs[0].Verdict, true
		for _, r := range rs[1:] {
			if r.Verdict != v {
				agreed = false
			}
		}
		if len(rs) > 1 {
			rep.Agreement.In++
			if agreed {
				rep.Agreement.Of++
			}
		}
		rep.Inconclusive.In++
		if !agreed || v == "unsure" {
			rep.Inconclusive.Of++
			v = "unsure"
		}
		if rep.ByStand[s] == nil {
			rep.ByStand[s] = map[string]int{}
		}
		rep.ByStand[s][v]++
		if v == "unsure" {
			continue
		}
		switch s {
		case StandBuilding, StandProposedB:
			rep.BuildingRight.In++
			rep.FalseExact.In++
			if v == "building" {
				rep.BuildingRight.Of++
			} else {
				rep.FalseExact.Of++
				rep.Errors[v]++
			}
		case StandStreet, StandProposedS:
			rep.StreetRight.In++
			if v == "street" || v == "building" {
				rep.StreetRight.Of++
			} else {
				rep.Errors[v]++
			}
		case StandNone:
			rep.FoundUnlocated.In++
			if v == "found" {
				rep.FoundUnlocated.Of++
			}
		}
		if s != StandNone {
			rep.WrongTown.In++
			if v == "town" {
				rep.WrongTown.Of++
			}
		}
	}
	return rep
}

// Markdown writes the report for the owner: counts beside every percentage,
// and what the numbers can't say.
func (r PilotReport) Markdown(w io.Writer, population map[string]int, total int, seed int64) {
	fmt.Fprintf(w, "# Map pilot report\n\nSample: %d of %d published directory hotels (seed %d). Reviewed: %d hotels by %d reviewer(s): %s.\n\n",
		r.Hotels, total, seed, r.Reviewed, len(r.Reviewers), strings.Join(r.Reviewers, ", "))
	fmt.Fprintf(w, "| Measure | Result |\n|---|---|\n")
	for _, m := range []struct {
		name string
		v    Ratio
	}{
		{"Hotels in the sample with a shown or proposed position", r.Coverage},
		{"Building positions that are on the building", r.BuildingRight},
		{"Street positions on the right street (or better)", r.StreetRight},
		{"False building pins (said building, wasn't)", r.FalseExact},
		{"Positions in the wrong town or state", r.WrongTown},
		{"Hotels with conflicting proposals", r.Conflicting},
		{"Hotels with no position at all", r.Unlocated},
		{"Unlocated hotels a reviewer could find", r.FoundUnlocated},
		{"Agreement where two or more reviewed", r.Agreement},
		{"Inconclusive (unsure, or reviewers disagreed)", r.Inconclusive},
	} {
		fmt.Fprintf(w, "| %s | %s |\n", m.name, m.v)
	}
	if r.BuildingRight.In > 0 {
		fmt.Fprintf(w, "\nBuilding positions: one-sided 95%% lower bound %.3f. A pilot finds mistakes; it can't certify 99%% (that needs `pilot-sample -cohort exact`, at least %d pins).\n",
			LowerBound(r.BuildingRight.Of, r.BuildingRight.In, .95), MinAuditForTarget(.99, .95, 0))
	}
	fmt.Fprintf(w, "\n## By stand\n\n| Stand | In the directory | In the sample, by verdict |\n|---|---|---|\n")
	for _, s := range PilotStands {
		var parts []string
		for _, v := range verdictNames() {
			if n := r.ByStand[s][v]; n > 0 {
				parts = append(parts, fmt.Sprintf("%s %d", v, n))
			}
		}
		fmt.Fprintf(w, "| %s | %d | %s |\n", s, population[s], strings.Join(parts, ", "))
	}
	if len(r.Errors) > 0 {
		fmt.Fprintf(w, "\n## Wrong positions, by kind\n\n")
		for _, v := range verdictNames() {
			if n := r.Errors[v]; n > 0 {
				fmt.Fprintf(w, "- %s: %d (%s)\n", v, n, PilotVerdicts[v])
			}
		}
	}
	if r.WithoutEvidenceReferences > 0 {
		fmt.Fprintf(w, "\n%d review line(s) have no evidence reference; ask the reviewer to add one before relying on them.\n", r.WithoutEvidenceReferences)
	}
	fmt.Fprintf(w, "\n## What these numbers can't say\n\n- A street position being right says nothing about the building.\n- The sample gives each stand an equal share, so its percentages are per stand, not for the whole directory.\n- Reviews done from satellite pictures or calls are weaker than a visit; the evidence column says which.\n- Nothing here changed the map. Corrections go through the console's review, with its history.\n")
}

// ---- the certification audit (Agent D) ----
//
// The 200-hotel pilot finds mistakes; it can't prove 99%. The audit that can
// is drawn only from public pins graded verified_building (the location
// contract), as a simple random sample with a seed, leaving out every hotel
// the pilot looked at so the audit is a fresh holdout. Its manifest names
// the seed, the population, the cohort's fingerprint and the directory's
// revision; a report against another cohort is refused.

// PilotCohort draws n of the public exact pins (all of them when there are
// fewer), leaving out the hotels in exclude.
func (g *Store) PilotCohort(ctx context.Context, seed int64, n int, exclude map[int64]bool) (sample []PilotHotel, fingerprint string, population int, err error) {
	if n < 1 || n > 5000 {
		return nil, "", 0, problem("choose between 1 and 5,000 pins")
	}
	all, err := g.pilotAll(ctx)
	if err != nil {
		return nil, "", 0, err
	}
	ids := make([]int64, 0, len(all))
	for _, h := range all {
		ids = append(ids, h.ID)
	}
	grade := map[int64]string{}
	for len(ids) > 0 { // in chunks the contract accepts
		k := min(len(ids), MaxLocationRecords)
		recs, err := g.LocationRecords(ctx, ids[:k])
		if err != nil {
			return nil, "", 0, err
		}
		for id, r := range recs {
			grade[id] = r.Grade
		}
		ids = ids[k:]
	}
	var pool []PilotHotel
	for _, h := range all {
		if grade[h.ID] == GradeBuilding && !exclude[h.ID] {
			pool = append(pool, h)
		}
	}
	sort.Slice(pool, func(a, b int) bool { return pool[a].ID < pool[b].ID })
	f := sha256.New()
	for _, h := range pool {
		fmt.Fprintf(f, "%d|%.6f|%.6f\n", h.ID, h.Lat, h.Lng)
	}
	fingerprint = fmt.Sprintf("%x", f.Sum(nil))[:16]
	key := func(id int64) uint64 { return hash(fmt.Sprint("cohort", seed, id)) }
	sort.Slice(pool, func(a, b int) bool { return key(pool[a].ID) < key(pool[b].ID) })
	return pool[:min(n, len(pool))], fingerprint, len(pool), nil
}

// PilotIDs reads the hotel_id column of a sample file, for -exclude.
func PilotIDs(r io.Reader) (map[int64]bool, error) {
	c := csv.NewReader(r)
	head, err := c.Read()
	if err != nil {
		return nil, err
	}
	col := -1
	for i, h := range head {
		if strings.TrimSpace(h) == "hotel_id" {
			col = i
		}
	}
	if col < 0 {
		return nil, fmt.Errorf("the file has no hotel_id column")
	}
	out := map[int64]bool{}
	for {
		row, err := c.Read()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if col < len(row) {
			if id, err := strconv.ParseInt(strings.TrimSpace(row[col]), 10, 64); err == nil {
				out[id] = true
			}
		}
	}
}

// Precision is the audit's answer: how many exact pins were right, with
// "unsure" and disagreements counted as not right (the strict figure the
// claim rests on), and the same leaving those out, for comparison.
type Precision struct {
	Strict, Decided   Ratio
	Lower, Upper      float64 // one-sided 95% bounds of Strict
	Meets99           bool
	NeededForFailures int // audit size that would show 99% with the failures seen
}

// AuditPrecision works out Precision for the exact pins in the sample.
func AuditPrecision(sample []PilotHotel, reviews []PilotReview) Precision {
	rep := MakePilotReport(sample, reviews)
	exact := 0
	for _, h := range sample {
		if h.Stand == StandBuilding {
			exact++
		}
	}
	unsure := rep.ByStand[StandBuilding]["unsure"]
	var p Precision
	p.Decided = Ratio{rep.ByStand[StandBuilding]["building"], rep.ByStand[StandBuilding]["building"]}
	for v, n := range rep.ByStand[StandBuilding] {
		if v != "unsure" && v != "building" {
			p.Decided.In += n
		}
	}
	_ = unsure
	p.Strict = Ratio{p.Decided.Of, exact} // unsure, disagreed and not reviewed all count as not right
	p.Lower, p.Upper = LowerBound(p.Strict.Of, p.Strict.In, .95), UpperBound(p.Strict.Of, p.Strict.In, .95)
	p.Meets99 = p.Lower >= .99
	p.NeededForFailures = MinAuditForTarget(.99, .95, p.Strict.In-p.Strict.Of)
	return p
}
