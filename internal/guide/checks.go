package guide

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
)

// Comparing a record with what other websites say (T90). The program that
// searches is in cloud/ai_check.go; what may be done with its answer is here.
// It proposes and never decides.

func sortBy[T any](l []T, less func(a, b T) bool) {
	sort.SliceStable(l, func(i, j int) bool { return less(l[i], l[j]) })
}

// Fact is one thing a page says, and that page.
type Fact struct {
	Value string `json:"value"`
	URL   string `json:"url"`
	Seen  string `json:"seen,omitempty"` // ours: we had it already; new; bad: not a number we can use
	Sites int    `json:"sites,omitempty"`
}

// Spot is a position a page states.
type Spot struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
	URL string  `json:"url"`
}

// WebPage is a web page the search gave back.
type WebPage struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// Found is what a search said about one hotel.
type Found struct {
	Open    string `json:"open"` // open, closed or unsure
	Name    Fact   `json:"name"`
	Address Fact   `json:"address"`
	Town    string `json:"town"`
	State   string `json:"state"`
	Phones  []Fact `json:"phones"`
	Emails  []Fact `json:"emails"`
	Website Fact   `json:"website"`
	Spot    *Spot  `json:"position"`
	Note    string `json:"note"`

	Pages   []WebPage         `json:"pages"`   // what was really looked at
	Compare map[string]string `json:"compare"` // name, address, town, state, phone: same, different or nothing
	Dropped int               `json:"dropped"` // claims without a page we saw: never kept
}

// AskCheck puts hotels in line. Those that joined, are archived, or wait already are passed over.
func (g *Store) AskCheck(ctx context.Context, who string, ids []int64) (n int64, err error) {
	if len(ids) == 0 || len(ids) > 500 {
		return 0, problem("choose between 1 and 500 records")
	}
	list, _ := json.Marshal(ids)
	err = g.tx(ctx, false, func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT OR IGNORE INTO checks(hotel_id,status,asked_by,created_at) SELECT id,'queued',?,? FROM hotels WHERE id IN (SELECT value FROM json_each(?)) AND lifecycle!='archived' AND tenant_id IS NULL ORDER BY id`, who, g.ts(), string(list))
		if err != nil {
			return err
		}
		n, _ = res.RowsAffected()
		return g.log(tx, who, "checks_asked", 0, fmt.Sprintf("%d hotels", n))
	})
	return n, err
}

// DropChecks empties the line.
func (g *Store) DropChecks(ctx context.Context, who string) (n int64, err error) {
	err = g.tx(ctx, false, func(tx *sql.Tx) error {
		res, err := tx.Exec(`DELETE FROM checks WHERE status='queued'`)
		if err != nil {
			return err
		}
		n, _ = res.RowsAffected()
		return g.log(tx, who, "checks_dropped", 0, fmt.Sprintf("%d hotels", n))
	})
	return n, err
}

// CheckNext takes the next hotel in line, unless the day's number is used up.
// since is when the day began. A nil answer means there is nothing to do now.
func (g *Store) CheckNext(ctx context.Context, since string, daily int) (r Row, err error) {
	err = g.tx(ctx, false, func(tx *sql.Tx) error {
		var id, hotel int64
		var used int
		if err := tx.QueryRow(`SELECT count(*) FROM checks WHERE started_at!='' AND started_at>=?`, since).Scan(&used); err != nil || used >= daily {
			return err
		}
		err := tx.QueryRow(`SELECT id,hotel_id FROM checks WHERE status='queued' ORDER BY tries,id LIMIT 1`).Scan(&id, &hotel)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE checks SET status='running',tries=tries+1,started_at=? WHERE id=?`, g.ts(), id); err != nil {
			return err
		}
		r = Row{"check": id, "hotel": hotel}
		var name, address, town, lga, state string
		if err := tx.QueryRow(`SELECT name,address,city,lga,state FROM hotels WHERE id=?`, hotel).Scan(&name, &address, &town, &lga, &state); err != nil {
			return err
		}
		r["name"], r["address"], r["town"], r["lga"], r["state"] = name, address, town, lga, state
		return nil
	})
	return r, err
}

// CheckAgain puts a hotel back in line: after a restart, or when the service
// was busy. After three tries it is given up.
func (g *Store) CheckAgain(ctx context.Context, id int64, why string) error {
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		where, a := `status='running'`, []any{clean(why, 300), g.ts()}
		if id > 0 {
			where += ` AND id=?`
			a = append(a, id)
		}
		_, err := tx.Exec(`UPDATE checks SET status=CASE WHEN tries<3 THEN 'queued' ELSE 'failed' END,note=?,done_at=CASE WHEN tries<3 THEN '' ELSE ? END WHERE `+where, a...)
		return err
	})
}

// onPage says whether a claim names a page the search really gave.
func onPage(pages []WebPage, link string) bool {
	k := pageKey(link)
	for _, p := range pages {
		if k != "" && pageKey(p.URL) == k {
			return true
		}
	}
	return false
}

func pageKey(link string) string {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Host), "www.") + strings.TrimRight(u.Path, "/") + "?" + u.RawQuery
}

// site is the website a page is on.
func site(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

// sameAddress compares two addresses by their numbers and longer words.
func sameAddress(a, b string) bool {
	parts := func(s string) map[string]bool {
		m := map[string]bool{}
		for _, w := range strings.Fields(Key(s)) {
			switch w {
			case "street", "road", "avenue", "close", "crescent", "estate", "state", "nigeria", "off", "the", "way", "lane", "drive", "along", "beside", "opposite", "near", "behind", "junction", "bus", "stop":
			default:
				if len(w) > 2 || w[0] >= '0' && w[0] <= '9' {
					m[w] = true
				}
			}
		}
		return m
	}
	x, y := parts(a), parts(b)
	if len(x) > len(y) {
		x, y = y, x
	}
	if len(x) == 0 {
		return false
	}
	n := 0
	for w := range x {
		if y[w] {
			n++
		}
	}
	return n*10 >= len(x)*6
}

// KeepCheck stores an answer. Claims whose page the search never gave are
// thrown away. Phones, emails and a position become proposals on the record.
func (g *Store) KeepCheck(ctx context.Context, id, hotel int64, f Found, searches int, cost int64) error {
	link := func(x *Fact) {
		x.Value = clean(x.Value, 300)
		if x.Value != "" && !onPage(f.Pages, x.URL) {
			*x = Fact{}
			f.Dropped++
		}
	}
	f.Dropped = 0
	if len(f.Pages) > 40 {
		f.Pages = f.Pages[:40]
	}
	link(&f.Name)
	link(&f.Address)
	link(&f.Website)
	f.Note = clean(f.Note, 400)
	if f.Spot != nil && !onPage(f.Pages, f.Spot.URL) {
		f.Spot = nil
		f.Dropped++
	}
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		var name, address, town, state string
		if err := tx.QueryRow(`SELECT name,address,city,state FROM hotels WHERE id=?`, hotel).Scan(&name, &address, &town, &state); err != nil {
			return err
		}
		ours := map[string]bool{}
		rows, err := tx.Query(`SELECT value FROM contacts WHERE hotel_id=? AND status!='rejected'`, hotel)
		if err != nil {
			return err
		}
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				rows.Close()
				return err
			}
			ours[v] = true
		}
		rows.Close()
		agrees := false
		contacts := func(kind string, list []Fact) ([]Fact, error) {
			at, out := map[string]int{}, []Fact{}
			from := map[string]map[string]bool{}
			for _, x := range list {
				if len(out) == 8 {
					break
				}
				raw := clean(x.Value, 120)
				if !onPage(f.Pages, x.URL) {
					f.Dropped++
					continue
				}
				v := Phone(raw)
				if kind == "email" {
					if v = strings.ToLower(raw); !strings.Contains(v, "@") || strings.ContainsAny(v, " <>") {
						v = ""
					}
				}
				if v == "" {
					f.Dropped++
					continue
				}
				if i, ok := at[v]; ok {
					from[v][site(x.URL)] = true
					out[i].Sites = len(from[v])
					continue
				}
				at[v], from[v] = len(out), map[string]bool{site(x.URL): true}
				y := Fact{Value: v, URL: x.URL, Seen: "new", Sites: 1}
				if ours[v] {
					y.Seen, agrees = "ours", agrees || kind == "phone"
				} else {
					if _, err := tx.Exec(`INSERT OR IGNORE INTO contacts(hotel_id,kind,raw,value,source,source_url,import_id,created_at) SELECT ?,?,?,?,?,?,0,? WHERE NOT EXISTS(SELECT 1 FROM blocked_contacts WHERE value=?)`,
						hotel, kind, raw, v, "Web check: "+site(x.URL), safeURL(x.URL), g.ts(), v); err != nil {
						return nil, err
					}
				}
				out = append(out, y)
			}
			return out, nil
		}
		if f.Phones, err = contacts("phone", f.Phones); err != nil {
			return err
		}
		if f.Emails, err = contacts("email", f.Emails); err != nil {
			return err
		}
		if f.Spot != nil {
			if inPlace(state, town, f.Spot.Lat, f.Spot.Lng) {
				if err := g.addPin(tx, hotel, state, f.Spot.Lat, f.Spot.Lng, "Web check: "+site(f.Spot.URL), "Stated on "+safeURL(f.Spot.URL), "unknown"); err != nil {
					return err
				}
			} else { // a wrong town is worse than no position
				f.Spot = nil
				f.Dropped++
			}
		}
		is := func(found, same bool) string {
			if !found {
				return ""
			}
			return map[bool]string{true: "same", false: "different"}[same]
		}
		a, b := loose(name), loose(f.Name.Value)
		f.Compare = map[string]string{
			"name":    is(b != "", a == b || min(len(a), len(b)) >= 5 && (strings.Contains(a, b) || strings.Contains(b, a))),
			"address": is(f.Address.Value != "", sameAddress(address, f.Address.Value)),
			"town":    is(f.Town != "", Key(f.Town) == Key(town) || strings.Contains(Key(f.Address.Value), Key(town)) && Key(town) != ""),
			"state":   is(f.State != "", State(f.State) == state && state != ""),
			"phone":   is(len(f.Phones) > 0, agrees),
		}
		score, verdict := 0, "differs"
		for k, n := range map[string]int{"name": 30, "address": 25, "town": 10, "state": 10, "phone": 25} {
			if f.Compare[k] == "same" {
				score += n
			}
		}
		switch {
		case f.Open == "closed":
			verdict = "closed"
		case f.Name.Value == "" && f.Address.Value == "" && len(f.Phones) == 0:
			verdict, score = "not_found", 0
		case score >= 65 && f.Compare["name"] == "same":
			verdict = "agrees"
		}
		body, err := json.Marshal(f)
		if err != nil {
			return err
		}
		if err := one(tx.Exec(`UPDATE checks SET status='done',verdict=?,score=?,found=?,note='',searches=?,cost_micro=cost_micro+?,done_at=? WHERE id=? AND status='running'`, verdict, score, string(body), searches, cost, g.ts(), id)); err != nil {
			return err
		}
		return g.log(tx, "system", "web_check", hotel, fmt.Sprintf("%s, %d of 100", strings.ReplaceAll(verdict, "_", " "), score))
	})
}

// AddCost writes down what a try without a usable answer cost.
func (g *Store) AddCost(ctx context.Context, id, cost int64) error {
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE checks SET cost_micro=cost_micro+? WHERE id=?`, cost, id)
		return err
	})
}

// SeenCheck says a person has dealt with an answer.
func (g *Store) SeenCheck(ctx context.Context, who string, id int64) error {
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		return one(tx.Exec(`UPDATE checks SET seen_by=?,seen_at=? WHERE id=? AND status='done' AND seen_at=''`, who, g.ts(), id))
	})
}

// Checks is a page of answers, newest first. is is new, agrees, differs,
// closed, not_found, failed, waiting or "" for all.
func (g *Store) Checks(ctx context.Context, is, state, q string, hotel int64, page, size int) (map[string]any, error) {
	where, ok := map[string]string{"": "1", "new": "c.status='done' AND c.seen_at=''", "failed": "c.status='failed'", "waiting": "c.status IN ('queued','running')",
		"agrees": "c.verdict='agrees'", "differs": "c.verdict='differs'", "closed": "c.verdict='closed'", "not_found": "c.verdict='not_found'"}[is]
	if !ok {
		return nil, problem("unknown list")
	}
	var a []any
	if state != "" {
		where += " AND h.state=?"
		a = append(a, state)
	}
	if hotel > 0 {
		where += " AND c.hotel_id=?"
		a = append(a, hotel)
	}
	for i, w := range strings.Fields(Key(q)) {
		if i < 6 {
			where += " AND instr(h.find_key,?)>0"
			a = append(a, w)
		}
	}
	r, err := g.paged(ctx, `SELECT c.id,c.hotel_id,c.status,c.verdict,c.score,c.found,c.note,c.searches,c.cost_micro,c.asked_by,c.created_at,c.done_at,c.seen_by,c.seen_at,h.name,h.address,h.city,h.lga,h.state,h.property_type`, `checks c JOIN hotels h ON h.id=c.hotel_id WHERE `+where, `c.id DESC`, page, size, a...)
	if err != nil {
		return nil, err
	}
	for _, x := range r["rows"].([]Row) {
		x["found"] = json.RawMessage(x["found"].(string))
	}
	return r, nil
}

// CheckCounts are the numbers above the list.
func (g *Store) CheckCounts(ctx context.Context, since string) (Row, error) {
	r, err := g.rows(ctx, `SELECT coalesce(sum(status IN ('queued','running')),0) waiting,coalesce(sum(status='done'),0) done,coalesce(sum(status='done' AND seen_at=''),0) new,coalesce(sum(status='failed'),0) failed,
	 coalesce(sum(verdict='agrees'),0) agrees,coalesce(sum(verdict='differs'),0) differs,coalesce(sum(verdict='closed'),0) closed,coalesce(sum(verdict='not_found'),0) not_found,
	 coalesce(sum(started_at>=?),0) today,coalesce(sum(cost_micro),0) cost_micro,(SELECT count(*) FROM hotels WHERE lifecycle!='archived' AND tenant_id IS NULL AND id NOT IN (SELECT hotel_id FROM checks)) never FROM checks`, since)
	if err != nil {
		return nil, err
	}
	r[0]["map"], r[0]["map_places"], r[0]["map_at"] = g.MapRead(ctx)
	return r[0], nil
}

// Unchecked finds the next records to look up in a list: public ones first.
func (g *Store) Unchecked(ctx context.Context, w Work, n int) ([]int64, error) {
	c, a, err := w.where()
	if err != nil {
		return nil, err
	}
	list, err := g.rows(ctx, `SELECT id FROM hotels h WHERE `+c+` AND lifecycle!='archived' AND tenant_id IS NULL AND id NOT IN (SELECT hotel_id FROM checks) ORDER BY lifecycle!='published',id LIMIT ?`, append(a, max(1, min(n, 500)))...)
	ids := []int64{}
	for _, x := range list {
		ids = append(ids, x["id"].(int64))
	}
	return ids, err
}
