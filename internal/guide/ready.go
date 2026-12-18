package guide

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"sort"
	"strings"
)

// Publishing many hotels at once (T85). A hotel goes public by itself only
// when what we hold is enough to help a guest and nothing about it is in
// doubt. Everything else waits for a person, with the reason written on it.
// It never touches a hotel a person has already decided on.

// Why a hotel waits. The text is what the admin console shows.
const (
	waitState  = "The state is not known"
	waitStreet = "No street address, only a town"
	waitName   = "The name does not look like a hotel's"
	waitTwin   = "Same name in the same town as another hotel"
	waitJoined = "Looks like a hotel that has already joined"
)

// Joined is a hotel registered on the platform, by name and state.
type Joined struct{ Name, State string }

// Batch is what PublishReady did, or would do.
type Batch struct {
	Published int            // now public by this run
	Waits     map[string]int // drafts left, by reason
}

// twins says whether two hotels with like names may be one: in the same town,
// or at the same address, or we don't know the town of one of them.
func twins(cityA, addrA, cityB, addrB string) bool {
	a, b := Key(cityA), Key(cityB)
	return a == b || a == "" || b == "" || Key(addrA) == Key(addrB)
}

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

// PublishReady makes every draft that is ready public, and writes on the
// others why they wait. Of hotels with like names in one town it publishes the
// one we can show most of, so a guest never sees a hotel twice. Hotels stay
// open to later imports: only a person's decision locks one. With dry, it
// only counts.
func (g *Store) PublishReady(ctx context.Context, who string, joined []Joined, dry bool) (Batch, error) {
	b := Batch{Waits: map[string]int{}}
	here := map[string]bool{}
	for _, j := range joined {
		if l := loose(j.Name); l != "" {
			here[j.State+"|"+l] = true
		}
	}
	err := g.tx(ctx, !dry, func(tx *sql.Tx) error {
		type row struct {
			id                        int64
			name, state, city, street string
			streetOK                  bool
			lifecycle, waits          string
			thin                      int
		}
		// Public hotels come first, then the fullest, so the choice is the
		// same every time.
		apart := map[[2]int64]bool{} // a person said these are two hotels
		pairs, err := tx.Query(`SELECT a,b FROM duplicates WHERE status='different'`)
		if err != nil {
			return err
		}
		for pairs.Next() {
			var p [2]int64
			if err := pairs.Scan(&p[0], &p[1]); err != nil {
				pairs.Close()
				return err
			}
			apart[p] = true
		}
		pairs.Close()
		if err := pairs.Err(); err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT id,name,state,city,address,address_ok,lifecycle,waits,thin FROM hotels WHERE lifecycle!='archived' ORDER BY lifecycle!='published',thin,id`)
		if err != nil {
			return err
		}
		var list []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.id, &r.name, &r.state, &r.city, &r.street, &r.streetOK, &r.lifecycle, &r.waits, &r.thin); err != nil {
				rows.Close()
				return err
			}
			list = append(list, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		out := map[string][]row{} // public, or about to be, by state and plain name
		for _, r := range list {
			key := r.state + "|" + loose(r.name)
			if r.lifecycle == "published" {
				out[key] = append(out[key], r)
				continue
			}
			if r.lifecycle != "draft" {
				continue // a person has it
			}
			why := ""
			switch {
			case r.state == "":
				why = waitState
			case oddName(r.name):
				why = waitName
			case !r.streetOK:
				why = waitStreet
			case here[key]:
				why = waitJoined
			default:
				for _, o := range out[key] {
					if twins(r.city, r.street, o.city, o.street) && !apart[[2]int64{min(r.id, o.id), max(r.id, o.id)}] {
						why = waitTwin
						break
					}
				}
			}
			if why == "" {
				out[key] = append(out[key], r)
				b.Published++
			} else {
				b.Waits[why]++
			}
			if dry {
				continue
			}
			if why == "" {
				_, err = tx.Exec(`UPDATE hotels SET lifecycle='published',waits='',updated_at=? WHERE id=?`, g.ts(), r.id)
			} else if why != r.waits {
				_, err = tx.Exec(`UPDATE hotels SET waits=? WHERE id=?`, why, r.id)
			}
			if err != nil {
				return err
			}
		}
		if dry || b.Published == 0 {
			return nil
		}
		return g.log(tx, who, "published_ready", 0, fmt.Sprintf("%d hotels with a known state and street address, and no double", b.Published))
	})
	return b, err
}

// Counts prints where every record stands.
func (g *Store) Counts(ctx context.Context, w io.Writer) error {
	o, err := g.Overview(ctx)
	if err != nil {
		return err
	}
	line := func(label string, v any) { fmt.Fprintf(w, "  %-44s %7v\n", label, v) }
	fmt.Fprintln(w, "Hotels")
	line("Imported, all time", o["imported"])
	line("PUBLIC in the directory", o["published"])
	line("Waiting for a person", o["drafts"])
	for _, r := range o["waits"].([]Row) {
		line("    "+fmt.Sprint(r["why"]), r["n"])
	}
	line("Checked by a person, not public", o["reviewed"])
	line("Put away (doubles, closed)", o["archived"])
	var rejected int
	g.DB.QueryRowContext(ctx, `SELECT skipped FROM imports WHERE kind='hotels' AND dry=0 AND status='done' ORDER BY id DESC LIMIT 1`).Scan(&rejected)
	line("Rejected in the last import (unreadable)", rejected)
	line("Joined hotels linked to a record", o["linked"])
	fmt.Fprintln(w, "What the records hold")
	line("With a street address", fmt.Sprint(o["with_address"]))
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
