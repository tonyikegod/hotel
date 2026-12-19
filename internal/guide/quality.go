package guide

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Tools for looking after many records at once (T90): how complete they are,
// numbers several hotels share, towns written two ways, and one change to many.

// quality is how complete a record is, 0 to 100. It says nothing about whether
// the facts are right.
const quality = `(20*(address_ok=1)+10*(state!='')+5*(city!='')+5*(lga!='')+20*(phone!='')+15*(lat_e6 IS NOT NULL)+15*(cover!='')+5*(facilities!=0)+5*(room_names!=''))`

// Parts are what the score is made of: name, points, and the list of the
// records that lack it.
var Parts = [][3]string{{"Street address", "20", "no_address"}, {"Approved phone", "20", "no_phone"}, {"Approved map pin", "15", "no_pin"}, {"Approved photo", "15", "no_cover"},
	{"State", "10", "no_state"}, {"Town", "5", "no_town"}, {"LGA", "5", "no_lga"}, {"Facilities", "5", "no_facilities"}, {"Rooms listed", "5", "no_rooms"}}

func init() {
	for k, v := range map[string]string{
		"no_phone": "phone=''", "no_pin": "lat_e6 IS NULL", "no_cover": "cover=''", "no_town": "city=''", "no_lga": "lga=''", "no_facilities": "facilities=0", "no_rooms": "room_names=''",
		"weak": quality + "<40", "middling": quality + " BETWEEN 40 AND 69", "good": quality + ">=70",
		"old": "updated_at<strftime('%Y-%m-%dT%H:%M:%SZ','now','-180 days')",
	} {
		queues[k] = v + " AND lifecycle!='archived'"
	}
}

// Quality is the score of all records together, and what is missing by state.
func (g *Store) Quality(ctx context.Context) (Row, error) {
	lacks := ""
	for _, p := range Parts {
		lacks += `,coalesce(sum(` + strings.TrimSuffix(queues[p[2]], " AND lifecycle!='archived'") + `),0) ` + p[2]
	}
	one, err := g.rows(ctx, `SELECT count(*) total,coalesce(round(avg(`+quality+`),1),0) average,coalesce(sum(`+quality+`<40),0) weak,coalesce(sum(`+quality+` BETWEEN 40 AND 69),0) middling,coalesce(sum(`+quality+`>=70),0) good,
	 coalesce(sum(`+strings.TrimSuffix(queues["old"], " AND lifecycle!='archived'")+`),0) old`+lacks+` FROM hotels WHERE lifecycle!='archived'`)
	if err != nil {
		return nil, err
	}
	r := one[0]
	if r["states"], err = g.rows(ctx, `SELECT CASE state WHEN '' THEN 'Not known' ELSE state END state,count(*) total,round(avg(`+quality+`),1) average`+lacks+` FROM hotels WHERE lifecycle!='archived' GROUP BY 1 ORDER BY average,1`); err != nil {
		return nil, err
	}
	r["parts"] = Parts
	return r, nil
}

// SamePhone lists phones that more than one record gives. It is often a chain,
// a booking agency, or one hotel twice: a person decides.
func (g *Store) SamePhone(ctx context.Context, page, size int) (map[string]any, error) {
	from := `(SELECT value,count(DISTINCT hotel_id) n,json_group_array(DISTINCT hotel_id) ids FROM contacts WHERE kind='phone' AND status!='rejected' AND value NOT IN (SELECT value FROM blocked_contacts) GROUP BY value HAVING min(hotel_id)!=max(hotel_id))`
	r, err := g.paged(ctx, `SELECT value,n,ids`, from, `n DESC,value`, page, size)
	if err != nil {
		return nil, err
	}
	for _, x := range r["rows"].([]Row) {
		if x["hotels"], err = g.rows(ctx, `SELECT id,name,city,state,lifecycle FROM hotels WHERE id IN (SELECT value FROM json_each(?)) ORDER BY name_key,id LIMIT 12`, x["ids"]); err != nil {
			return nil, err
		}
		delete(x, "ids")
	}
	return r, nil
}

// TownNames are the towns of a state as written, with the way most records
// write what looks like the same town.
func (g *Store) TownNames(ctx context.Context, state string) ([]Row, error) {
	if State(state) == "" {
		return nil, problem("choose a state")
	}
	list, err := g.rows(ctx, `SELECT city town,count(*) n FROM hotels WHERE state=? AND city!='' AND lifecycle!='archived' GROUP BY city ORDER BY n DESC,city LIMIT 1000`, state)
	if err != nil {
		return nil, err
	}
	for i, x := range list {
		a := Key(x["town"].(string))
		x["like"] = ""
		for _, y := range list[:i] { // only towns with more records, or the same number and earlier
			b := Key(y["town"].(string))
			if y["like"] == "" && (a == b || strings.ReplaceAll(a, " ", "") == strings.ReplaceAll(b, " ", "") || min(len(a), len(b)) >= 5 && a[0] == b[0] && apart(a, b) == 1) {
				x["like"] = y["town"]
				break
			}
		}
	}
	return list, nil
}

// apart is how many letters must change to turn a into b.
func apart(a, b string) int {
	if len(a)-len(b) > 2 || len(b)-len(a) > 2 {
		return 3
	}
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := 1; i <= len(a); i++ {
		last := row[0]
		row[0] = i
		for j := 1; j <= len(b); j++ {
			cost := last
			if a[i-1] != b[j-1] {
				cost++
			}
			last = row[j]
			row[j] = min(row[j]+1, row[j-1]+1, cost)
		}
	}
	return row[len(b)]
}

// RenameTown writes one town the same way on every record of a state. Imports
// leave it alone afterwards.
func (g *Store) RenameTown(ctx context.Context, who, state, from, to string) (n int64, err error) {
	if to = clean(to, 80); State(state) == "" || from == "" || Key(to) == "" || from == to {
		return 0, problem("choose a town and write how it should read")
	}
	err = g.tx(ctx, true, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE hotels SET city=?,fixed=CASE WHEN instr(fixed,',city,')>0 THEN fixed ELSE rtrim(fixed,',')||',city,' END,updated_at=? WHERE state=? AND city=?`, to, g.ts(), state, from)
		if err != nil {
			return err
		}
		if n, _ = res.RowsAffected(); n == 0 {
			return problem("no record has this town any more. Refresh the list")
		}
		return g.log(tx, who, "town_renamed", 0, fmt.Sprintf("%s: %q is now %q on %d records", state, from, to, n))
	})
	return n, err
}

var fixable = map[string][2]string{"lga": {"lga", "lga"}, "city": {"city", "city"}, "property_type": {"property_type", "type"}}

// FixMany writes one fact on up to 500 records.
func (g *Store) FixMany(ctx context.Context, who string, ids []int64, what, value string) (n int64, err error) {
	col, ok := fixable[what]
	if value = clean(value, 80); !ok || Key(value) == "" {
		return 0, problem("choose what to change and write its new value")
	}
	if len(ids) == 0 || len(ids) > 500 {
		return 0, problem("choose between 1 and 500 records")
	}
	list, _ := json.Marshal(ids)
	err = g.tx(ctx, true, func(tx *sql.Tx) error {
		if what != "property_type" { // a town or an LGA is in one state
			var states int
			if err := tx.QueryRow(`SELECT count(DISTINCT state) FROM hotels WHERE id IN (SELECT value FROM json_each(?))`, string(list)).Scan(&states); err != nil {
				return err
			}
			if states != 1 {
				return problem("these records are in more than one state. Choose one state first")
			}
		}
		mark := "," + col[1] + ","
		res, err := tx.Exec(`UPDATE hotels SET `+col[0]+`=?,fixed=CASE WHEN instr(fixed,?)>0 THEN fixed ELSE rtrim(fixed,',')||? END,updated_at=? WHERE id IN (SELECT value FROM json_each(?)) AND `+col[0]+`!=?`, value, mark, mark, g.ts(), string(list), value)
		if err != nil {
			return err
		}
		n, _ = res.RowsAffected()
		return g.log(tx, who, "facts_changed", 0, fmt.Sprintf("%s is now %q on %d records", strings.ReplaceAll(what, "_", " "), value, n))
	})
	return n, err
}

// EachRecord hands over a whole list, 500 at a time, for a file. Only approved
// phones and emails are in it.
func (g *Store) EachRecord(ctx context.Context, who string, w Work, fn func(Row) error) (n int, err error) {
	c, a, err := w.where()
	if err != nil {
		return 0, err
	}
	for after := int64(0); ; {
		list, err := g.rows(ctx, `SELECT id,name,state,city,lga,address,property_type,phone,email,lat_e6,lng_e6,lifecycle,claim_state,reported_rooms,source,source_id,source_url,`+quality+` quality,updated_at FROM hotels h WHERE `+c+` AND id>? ORDER BY id LIMIT 500`, append(a[:len(a):len(a)], after)...)
		if err != nil {
			return n, err
		}
		for _, r := range list {
			if err := fn(r); err != nil {
				return n, err
			}
			after = r["id"].(int64)
			n++
		}
		if len(list) < 500 {
			return n, g.Tell(ctx, who, "list_downloaded", 0, strconv.Itoa(n)+" records")
		}
	}
}

// Work done by each person between two moments.
func (g *Store) Done(ctx context.Context, from, to string) ([]Row, error) {
	return g.rows(ctx, `SELECT who,action,count(*) n,max(created_at) last FROM audit WHERE created_at>=? AND created_at<? GROUP BY 1,2`, from, to)
}

// Month is what changed in the directory between two moments.
func (g *Store) Month(ctx context.Context, from, to string) (Row, error) {
	r, err := g.rows(ctx, `SELECT (SELECT count(*) FROM hotels WHERE created_at>=?1 AND created_at<?2) records_added,(SELECT count(*) FROM hotels WHERE publish_at>=?1 AND publish_at<?2) made_public,
	 (SELECT count(*) FROM images WHERE status='approved' AND decided_at>=?1 AND decided_at<?2) photos_approved,(SELECT count(*) FROM contacts WHERE status='approved' AND decided_at>=?1 AND decided_at<?2) contacts_approved,
	 (SELECT count(*) FROM pins WHERE status='approved' AND decided_at>=?1 AND decided_at<?2) pins_approved,(SELECT count(*) FROM claims WHERE status='approved' AND decided_at>=?1 AND decided_at<?2) owners_approved,
	 (SELECT count(*) FROM reports WHERE created_at>=?1 AND created_at<?2) guest_reports,(SELECT count(*) FROM checks WHERE done_at>=?1 AND done_at<?2) web_checks`, from, to)
	if err != nil {
		return nil, err
	}
	return r[0], nil
}

// Tables counts every table, so nothing we hold is out of sight.
func (g *Store) Tables(ctx context.Context) ([]Row, error) { return CountTables(ctx, g.DB) }

// CountTables counts the rows of each table of a database.
func CountTables(ctx context.Context, db *sql.DB) ([]Row, error) {
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'hotels_words%' ORDER BY name`)
	if err != nil {
		return nil, err
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return nil, err
		}
		names = append(names, n)
	}
	rows.Close()
	out := []Row{}
	for _, name := range names {
		var n int64
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM "`+strings.ReplaceAll(name, `"`, ``)+`"`).Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, Row{"table": name, "rows": n})
		select { // counting a big table must not hold up the server
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Millisecond):
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i]["rows"].(int64) > out[j]["rows"].(int64) })
	return out, nil
}

// ByContact finds records by a phone or an email, checked or not.
func (g *Store) ByContact(ctx context.Context, text string) ([]Row, error) {
	v := strings.ToLower(strings.TrimSpace(text))
	if p := Phone(text); p != "" {
		v = p
	} else if !strings.Contains(v, "@") {
		return nil, nil
	}
	return g.rows(ctx, `SELECT c.id,c.hotel_id,c.value,c.status,h.name,h.city,h.state FROM contacts c JOIN hotels h ON h.id=c.hotel_id WHERE c.kind IN ('phone','email') AND c.value=? ORDER BY c.status='approved' DESC,c.id LIMIT 6`, v)
}
