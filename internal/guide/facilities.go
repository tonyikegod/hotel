package guide

import (
	"context"
	"strings"
)

// Facility is something a hotel is said to have that guests can filter by.
type Facility struct{ Key, Name string }

// Facilities are in the order of their bits in 0002_facilities.sql: add new
// ones at the end, with a migration.
var Facilities = []Facility{{"wifi", "Wi-Fi"}, {"pool", "Swimming pool"}, {"parking", "Parking"}, {"restaurant", "Restaurant"}, {"bar", "Bar"}, {"gym", "Gym"}, {"ac", "Air conditioning"}, {"power", "Power backup"}, {"events", "Event space"}}

// Wanted reads facility keys ("wifi", "wifi,pool") as bits, and gives them
// back in one fixed order, so each choice has one address.
func Wanted(asked []string) (bits int, keys string) {
	all := "," + strings.ToLower(strings.Join(asked, ",")) + ","
	var out []string
	for i, f := range Facilities {
		if strings.Contains(all, ","+f.Key+",") {
			bits |= 1 << i
			out = append(out, f.Key)
		}
	}
	return bits, strings.Join(out, ",")
}

func facilityNames(bits int) (out []string) {
	for i, f := range Facilities {
		if bits&(1<<i) != 0 {
			out = append(out, f.Name)
		}
	}
	return out
}

// Listing is one numbered page of a list, and how many hotels it has in all.
type Listing struct {
	Hotels []Card
	Total  int
}

// Numbered is page n of a list. Lists people page through are a state or a
// search at most, so counting to the page costs nothing that can be felt; the
// API, which anyone may walk from end to end, uses the marks of List.
func (g *Store) Numbered(ctx context.Context, f Find, n, size int) (Listing, error) {
	for _, loosely := range []bool{false, true} {
		w, a := f.where(loosely)
		var l Listing
		if l.Total = f.Known; l.Total > 0 && f.Q == "" && f.Has == 0 {
			// counted already
		} else if err := g.DB.QueryRowContext(ctx, `SELECT count(*) FROM hotels WHERE `+w, a...).Scan(&l.Total); err != nil {
			return l, err
		}
		if l.Total == 0 {
			if len(f.words()) == 0 {
				return l, nil
			}
			continue
		}
		rows, err := g.DB.QueryContext(ctx, `SELECT `+cardCols+` FROM hotels WHERE `+w+` ORDER BY thin,name_key,id LIMIT ? OFFSET ?`, append(a, size, (max(n, 1)-1)*size)...)
		if err != nil {
			return l, err
		}
		defer rows.Close()
		for rows.Next() {
			c, err := scanCard(rows)
			if err != nil {
				return l, err
			}
			l.Hotels = append(l.Hotels, c)
		}
		return l, rows.Err()
	}
	return Listing{}, nil
}
