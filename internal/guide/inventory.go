package guide

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"
)

// What the directory has and lacks, by state and town (T210). It only reads,
// counts every record once, and gives no names, phones or addresses, except
// Doubts, which is for the people who look after the records.

// InventoryRow is one state or town in numbers.
type InventoryRow struct {
	State, Town                             string
	Public, Waiting, Registered, Put        int // Put: archived, closed or a double
	Street, LGA, Phone, Pin, Photo, Has     int // of the public ones
	Rooms, Old, Claimed, Doubles, Bookable  int
	TownOnly, NoTown, Building, StreetPoint int
}

// Inventory counts the records, by state or by state and town. bookable is
// how many hotels of each state take bookings here, which only the platform's
// own records know.
func (g *Store) Inventory(ctx context.Context, byTown bool, bookable map[string]int) ([]InventoryRow, error) {
	town, group := "''", "state"
	if byTown {
		town, group = "max(city)", "state,city COLLATE NOCASE"
	}
	pub := `(lifecycle='published' AND tenant_id IS NULL)`
	sum := func(what string) string { return ",coalesce(sum(" + pub + " AND " + what + "),0)" }
	rows, err := g.DB.QueryContext(ctx, `SELECT state,`+town+`,coalesce(sum`+pub+`,0),coalesce(sum(lifecycle IN ('draft','reviewed') AND tenant_id IS NULL),0),count(tenant_id),coalesce(sum(lifecycle='archived' AND tenant_id IS NULL),0)`+
		sum("address_ok=1")+sum("lga!=''")+sum("phone!=''")+sum("lat_e6 IS NOT NULL")+sum("cover!=''")+sum("facilities!=0")+sum("room_names!=''")+
		sum("updated_at<strftime('%Y-%m-%dT%H:%M:%SZ','now','-180 days')")+sum("claim_state!='unclaimed'")+sum("id IN (SELECT a FROM duplicates WHERE status='open' UNION SELECT b FROM duplicates WHERE status='open')")+
		sum("address_ok!=1 AND city!=''")+sum("city=''")+sum("pin_precision='building'")+sum("pin_precision='street'")+
		` FROM hotels GROUP BY `+group)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InventoryRow
	for rows.Next() {
		var r InventoryRow
		if err := rows.Scan(&r.State, &r.Town, &r.Public, &r.Waiting, &r.Registered, &r.Put, &r.Street, &r.LGA, &r.Phone, &r.Pin, &r.Photo, &r.Has, &r.Rooms, &r.Old, &r.Claimed, &r.Doubles, &r.TownOnly, &r.NoTown, &r.Building, &r.StreetPoint); err != nil {
			return nil, err
		}
		if r.State == "" {
			r.State = NoState
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !byTown { // a state with nothing at all is what this list is for
		seen := map[string]bool{}
		for i := range out {
			seen[out[i].State] = true
			out[i].Bookable = bookable[out[i].State]
		}
		for _, s := range States {
			if !seen[s] {
				out = append(out, InventoryRow{State: s, Bookable: bookable[s]})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (a.State == NoState) != (b.State == NoState) {
			return b.State == NoState
		}
		if a.State != b.State {
			return a.State < b.State
		}
		return a.Public > b.Public || a.Public == b.Public && a.Town < b.Town
	})
	return out, nil
}

// WriteInventory prints the counts, with the total last.
func WriteInventory(w io.Writer, list []InventoryRow, byTown bool) {
	t := tabwriter.NewWriter(w, 2, 0, 2, ' ', tabwriter.AlignRight)
	first := "State"
	if byTown {
		first = "State, town"
	}
	fmt.Fprintln(t, first+"\tpublic\twaiting\tregistered\tput away\tbook online\tstreet\tLGA\tphone\tmap place\tphoto\tfacilities\trooms\told\tdoubles\t")
	line := func(name string, r InventoryRow) {
		pc := func(n int) string {
			if r.Public == 0 {
				return "–"
			}
			return fmt.Sprintf("%d%%", 100*n/r.Public)
		}
		book := fmt.Sprint(r.Bookable)
		if byTown {
			book = "–"
		}
		fmt.Fprintf(t, "%s\t%d\t%d\t%d\t%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%d\t\n", name, r.Public, r.Waiting, r.Registered, r.Put, book, pc(r.Street), pc(r.LGA), pc(r.Phone), pc(r.Pin), pc(r.Photo), pc(r.Has), pc(r.Rooms), pc(r.Old), r.Doubles)
	}
	var all InventoryRow
	for _, r := range list {
		name := r.State
		if byTown {
			if name += ", " + r.Town; r.Town == "" {
				name = r.State + ", no town"
			}
		}
		line(name, r)
		for _, x := range [][2]*int{{&all.Public, &r.Public}, {&all.Waiting, &r.Waiting}, {&all.Registered, &r.Registered}, {&all.Put, &r.Put}, {&all.Street, &r.Street}, {&all.LGA, &r.LGA}, {&all.Phone, &r.Phone}, {&all.Pin, &r.Pin},
			{&all.Photo, &r.Photo}, {&all.Has, &r.Has}, {&all.Rooms, &r.Rooms}, {&all.Old, &r.Old}, {&all.Doubles, &r.Doubles}, {&all.Bookable, &r.Bookable}} {
			*x[0] += *x[1]
		}
	}
	line("All", all)
	t.Flush()
}

// Doubt is a public record that contradicts itself, for a person to look at.
type Doubt struct {
	ID                              int64
	Name, Address, Town, State, Why string
}

// Doubts are public hotels whose address ends in a town that is only in
// another state, or whose address has letters broken by a wrong conversion.
// Nothing is changed: an address can rightly name another town.
func (g *Store) Doubts(ctx context.Context) ([]Doubt, error) {
	f, err := g.finder(ctx) // for the names of towns: one from before the last change will do
	if err != nil {
		return nil, err
	}
	rows, err := g.DB.QueryContext(ctx, `SELECT id,name,address,city,state FROM hotels WHERE `+live+` ORDER BY state,city,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Doubt
	for rows.Next() {
		var d Doubt
		if err := rows.Scan(&d.ID, &d.Name, &d.Address, &d.Town, &d.State); err != nil {
			return nil, err
		}
		if strings.ContainsAny(d.Address+d.Name, "ÂÃ\uFFFD") {
			d.Why = "letters broken in copying"
		} else if s := f.elsewhere(d.Address, f.stateNo(d.State)); s != "" {
			d.Why = s
		}
		if d.Why != "" {
			out = append(out, d)
		}
	}
	return out, rows.Err()
}

// elsewhere says which other place an address ends in, when no part of it is
// a place of its own state.
func (f *finder) elsewhere(address string, state int16) (why string) {
	if state == 0 {
		return ""
	}
	for _, part := range strings.Split(address, ",") {
		w := plain(part)
		for len(w) > 0 && (w[len(w)-1] == "nigeria" || w[len(w)-1] == "state") {
			w = w[:len(w)-1]
		}
		if len(w) == 0 {
			continue
		}
		s, towns := f.placeOf(w)
		if s == state {
			return ""
		}
		if s > 0 {
			why = "the address ends in " + States[s-1]
			continue
		}
		other := ""
		for _, t := range towns {
			if f.towns[t].state == state {
				return ""
			}
			if f.towns[t].n >= TownPage {
				other = f.towns[t].name + ", " + States[f.towns[t].state-1]
			}
		}
		if other != "" {
			why = "the address names " + other
		}
	}
	return why
}
