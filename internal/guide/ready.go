package guide

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

// What a listed hotel needs before guests may see it (T85). The same rules
// hold whoever asks: the admin console, the command on the server or a test.
// They are worked out from the record each time, so they can't go stale.
//
// Public does not mean checked by us, and never means the hotel has joined:
// its phone, map position and photos are each private until a person approves
// that one thing, and nobody can book it.

// doubles are the hotels in an open question of whether two records are one.
const doubles = `(SELECT a FROM duplicates WHERE status='open' UNION SELECT b FROM duplicates WHERE status='open')`

// rules are what stands in the way. Those that need a fact put right make a
// hotel ineligible; one that only needs a decision leaves it pending.
var rules = []struct {
	when, why string
	pending   bool
}{
	{`state=''`, "State not known", false},
	{`address_ok=0`, "No street address", false},
	{`name_ok=0`, "The name is not a hotel's name", false},
	{`joined_like=1`, "A hotel with this name has already joined", false},
	{`lower(reuse) IN ('no','denied','prohibited','forbidden','not allowed','not_allowed')`, "The source does not allow its use", false},
	{`id IN ` + doubles, "May be the same hotel as another record", true},
}

var (
	ineligible, pendingOnly, whyNot = func() (string, string, string) {
		var facts, waits, why []string
		for _, r := range rules {
			if r.pending {
				waits = append(waits, r.when)
			} else {
				facts = append(facts, r.when)
			}
			why = append(why, `CASE WHEN `+r.when+` THEN '; `+strings.ReplaceAll(r.why, "'", "''")+`' ELSE '' END`)
		}
		return `(` + strings.Join(facts, ` OR `) + `)`, `(` + strings.Join(waits, ` OR `) + `)`, `substr(` + strings.Join(why, `||`) + `,3)`
	}()
	// A registered hotel has its own page, so it is in none of the groups.
	notYet = `lifecycle IN ('draft','reviewed') AND tenant_id IS NULL`
	groups = map[string]string{
		"eligible":   notYet + ` AND NOT ` + ineligible + ` AND NOT ` + pendingOnly,
		"pending":    notYet + ` AND NOT ` + ineligible + ` AND ` + pendingOnly,
		"ineligible": notYet + ` AND ` + ineligible,
		"published":  live,
	}
)

// mostAtOnce is how many hotels one decision may cover.
const mostAtOnce = 500

// minBasis is the shortest reason that can say anything.
const minBasis = 15

func oddName(name string) bool {
	k := Key(name)
	if len(strings.ReplaceAll(k, " ", "")) < 3 || strings.Contains(strings.ToLower(name), "http") || strings.ContainsAny(name, "<>{}") {
		return true
	}
	for _, w := range strings.Fields(k) {
		if w == "test" || w == "dummy" || w == "unknown" {
			return true
		}
	}
	return false
}

// Refusal is a hotel that could not be made public, and why.
type Refusal struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Why  string `json:"why"`
}

// Moved is what a decision on many hotels did.
type Moved struct {
	Changed int       `json:"changed"`
	Asked   int       `json:"asked"`
	Refused []Refusal `json:"refused"`
}

// SetLifecycle moves up to 500 hotels between draft, reviewed, published and
// archived, all in one transaction with a line in the history for each.
//
// Publishing needs a basis: why we may show them. Each hotel must also have a
// known state, a street address, a real name and no open question of a double;
// the others are left as they were and come back with the reason. It approves
// the listing and nothing else: no contact, map position or photo.
func (g *Store) SetLifecycle(ctx context.Context, who string, ids []int64, to, basis string) (m Moved, err error) {
	if to != "draft" && to != "reviewed" && to != "published" && to != "archived" {
		return m, problem("unknown step")
	}
	if len(ids) == 0 || len(ids) > mostAtOnce {
		return m, problem("choose between 1 and %d hotels", mostAtOnce)
	}
	if basis = clean(basis, 300); to == "published" && len(basis) < minBasis {
		return m, problem("write why these hotels may be published, such as who confirmed it and when")
	}
	list, _ := json.Marshal(ids)
	m = Moved{Refused: []Refusal{}}
	err = g.tx(ctx, true, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id,name,`+whyNot+`,tenant_id IS NOT NULL FROM hotels WHERE id IN (SELECT value FROM json_each(?)) AND lifecycle!=? ORDER BY id`, string(list), to)
		if err != nil {
			return err
		}
		var pass []int64
		for rows.Next() {
			var r Refusal
			var joined bool
			if err := rows.Scan(&r.ID, &r.Name, &r.Why, &joined); err != nil {
				rows.Close()
				return err
			}
			if joined {
				r.Why = "It has joined, and has its own page"
			}
			m.Asked++
			if to == "published" && r.Why != "" {
				m.Refused = append(m.Refused, r)
			} else {
				pass = append(pass, r.ID)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, id := range pass {
			if to == "published" {
				_, err = tx.Exec(`UPDATE hotels SET lifecycle='published',publish_basis=?1,publish_by=?2,publish_at=?3,updated_at=?3 WHERE id=?4`, basis, who, g.ts(), id)
			} else {
				_, err = tx.Exec(`UPDATE hotels SET lifecycle=?,updated_at=? WHERE id=?`, to, g.ts(), id)
			}
			if err != nil {
				return err
			}
			if err := g.log(tx, who, "set_"+to, id, basis); err != nil {
				return err
			}
			m.Changed++
		}
		return nil
	})
	if err != nil {
		m = Moved{Refused: []Refusal{}}
	}
	return m, err
}

// PublishNext publishes the next hotels that are eligible, at most 500, and
// says how many are still left.
func (g *Store) PublishNext(ctx context.Context, who, basis, state string) (m Moved, left int, err error) {
	rows, err := g.DB.QueryContext(ctx, `SELECT id FROM hotels WHERE `+groups["eligible"]+` AND (?1='' OR state=?1) ORDER BY id LIMIT ?2`, state, mostAtOnce)
	if err != nil {
		return m, 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return m, 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return m, 0, err
	}
	if len(ids) == 0 {
		return Moved{Refused: []Refusal{}}, 0, nil
	}
	if m, err = g.SetLifecycle(ctx, who, ids, "published", basis); err != nil {
		return m, 0, err
	}
	err = g.DB.QueryRowContext(ctx, `SELECT count(*) FROM hotels WHERE `+groups["eligible"]+` AND (?1='' OR state=?1)`, state).Scan(&left)
	return m, left, err
}

// Joined is a hotel registered on the platform, by name and state.
type Joined struct{ Name, State string }

// MarkJoined notes which records look like a hotel that has joined, so it
// isn't listed a second time as one nobody can book.
func (g *Store) MarkJoined(ctx context.Context, joined []Joined) error {
	here := map[string]bool{}
	for _, j := range joined {
		if l := loose(j.Name); l != "" {
			here[j.State+"|"+l] = true
		}
	}
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id,name,state,joined_like FROM hotels WHERE lifecycle!='archived'`)
		if err != nil {
			return err
		}
		change := map[int64]bool{}
		for rows.Next() {
			var id int64
			var name, state string
			var was bool
			if err := rows.Scan(&id, &name, &state, &was); err != nil {
				rows.Close()
				return err
			}
			if now := here[state+"|"+loose(name)]; now != was {
				change[id] = now
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for id, now := range change {
			if _, err := tx.Exec(`UPDATE hotels SET joined_like=? WHERE id=?`, now, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// far says two records with like names are plainly not one hotel: both towns
// are known and differ, and so do the streets.
const far = `d.status='open' AND a.city!='' AND b.city!='' AND a.city!=b.city COLLATE NOCASE AND a.address_ok=1 AND b.address_ok=1 AND lower(a.address)!=lower(b.address)`

// SettleFar records a person's word that up to 500 pairs of like names in
// different towns, on different streets, are different hotels.
func (g *Store) SettleFar(ctx context.Context, who, basis string) (done, left int, err error) {
	if basis = clean(basis, 300); len(basis) < minBasis {
		return 0, 0, problem("write how you decided that these are different hotels")
	}
	const from = ` FROM duplicates d JOIN hotels a ON a.id=d.a JOIN hotels b ON b.id=d.b WHERE ` + far
	err = g.tx(ctx, false, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE duplicates SET status='different',decided_by=? WHERE id IN (SELECT d.id`+from+` ORDER BY d.id LIMIT ?)`, who, mostAtOnce)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if done = int(n); n == 0 {
			return nil
		}
		return g.log(tx, who, "duplicates_far_apart", 0, fmt.Sprintf("%d pairs in different towns: %s", n, basis))
	})
	if err == nil {
		err = g.DB.QueryRowContext(ctx, `SELECT count(*)`+from).Scan(&left)
	}
	return done, left, err
}

// Publishing is what the person who publishes needs to see: how many hotels
// are in each group, what stands in the way, and one page of a group.
func (g *Store) Publishing(ctx context.Context, group, state string, after int64, page int) (Row, error) {
	where, ok := groups[group]
	if !ok {
		return nil, problem("unknown list")
	}
	page = max(1, page)
	out := Row{"size": adminPage, "most": mostAtOnce, "page": page}
	count := func(to string, query string, a ...any) error {
		var n int
		if err := g.DB.QueryRowContext(ctx, query, a...).Scan(&n); err != nil {
			return err
		}
		out[to] = n
		return nil
	}
	for name, w := range groups {
		if err := count(name, `SELECT count(*) FROM hotels WHERE `+w+` AND (?1='' OR state=?1)`, state); err != nil {
			return nil, err
		}
	}
	if err := count("far", `SELECT count(*) FROM duplicates d JOIN hotels a ON a.id=d.a JOIN hotels b ON b.id=d.b WHERE `+far); err != nil {
		return nil, err
	}
	reasons := []Row{}
	for _, r := range rules {
		var n int
		if err := g.DB.QueryRowContext(ctx, `SELECT count(*) FROM hotels WHERE `+notYet+` AND (?1='' OR state=?1) AND (`+r.when+`)`, state).Scan(&n); err != nil {
			return nil, err
		}
		if n > 0 {
			reasons = append(reasons, Row{"why": r.why, "n": n, "pending": r.pending})
		}
	}
	out["reasons"] = reasons
	list, err := g.rows(ctx, `SELECT id,name,city,state,address,source,source_id,reuse,phone!='' phone,lat_e6 IS NOT NULL pin,cover!='' photo,publish_basis,publish_by,publish_at,`+whyNot+` why FROM hotels WHERE `+where+` AND (?1='' OR state=?1) AND id>?2 ORDER BY id LIMIT ?3 OFFSET ?4`, state, after, adminPage, (page-1)*adminPage)
	out["hotels"] = list
	return out, err
}

// Counts prints where every record stands.
func (g *Store) Counts(ctx context.Context, w io.Writer) error {
	o, err := g.Overview(ctx)
	if err != nil {
		return err
	}
	p, err := g.Publishing(ctx, "eligible", "", 0, 1)
	if err != nil {
		return err
	}
	line := func(label string, v any) { fmt.Fprintf(w, "  %-46s %7v\n", label, v) }
	fmt.Fprintln(w, "Hotels")
	line("Imported, all time", o["imported"])
	line("PUBLIC in the directory", p["published"])
	line("Eligible, not public yet", p["eligible"])
	line("Pending: may be the same as another record", p["pending"])
	line("Not eligible until a fact is put right", p["ineligible"])
	for _, r := range p["reasons"].([]Row) {
		if r["pending"] == false {
			line("    "+fmt.Sprint(r["why"]), r["n"])
		}
	}
	line("Put away (doubles, closed)", o["archived"])
	var rejected int
	g.DB.QueryRowContext(ctx, `SELECT skipped FROM imports WHERE kind='hotels' AND dry=0 AND status='done' ORDER BY id DESC LIMIT 1`).Scan(&rejected)
	line("Rejected in the last import (unreadable)", rejected)
	line("Joined hotels linked to a record", o["linked"])
	if n := p["far"].(int); n > 0 {
		fmt.Fprintf(w, "  %d of the possible doubles are in different towns and streets. Settle them together in\n  the admin: Hotel guide, Publishing.\n", n)
	}
	fmt.Fprintln(w, "What the records hold")
	line("With a street address", o["with_address"])
	line("No street address", o["no_address"])
	line("With facilities", o["with_facilities"])
	line("With kinds of room", o["with_rooms"])
	line("With a reported number of rooms", o["with_room_count"])
	line("Checked phone numbers", o["verified_contacts"])
	line("Checked map positions", o["verified_pins"])
	line("Map positions waiting", o["pins_waiting"])
	fmt.Fprintln(w, "Photos")
	line("Hotels with a photo guests can see", o["licensed_photos"])
	line("Photos waiting for permission", o["images_waiting"])
	line("Hotels those are of", o["hotels_photo_waiting"])
	fmt.Fprintln(w, "Public hotels by state")
	var states []string
	count, err := g.Count(ctx)
	if err != nil {
		return err
	}
	for s := range count {
		states = append(states, s)
	}
	sort.Slice(states, func(i, j int) bool {
		return count[states[i]] > count[states[j]] || count[states[i]] == count[states[j]] && states[i] < states[j]
	})
	for _, s := range states {
		line(s, count[s])
	}
	return nil
}
