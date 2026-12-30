package guide

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"time"
)

// The hotel says where it is itself (T144). Someone at the platform makes a
// link and sends it to the hotel. Whoever opens it at the gate can send one
// position. That is good evidence, not proof: a person still approves it.

// ClassOwner is a position the hotel sent itself.
const ClassOwner = "owner"

const (
	placeLinkLife = 14 * 24 * time.Hour
	ownerSource   = "The hotel itself, by link"
)

// PlaceLink is a new link's token, and what the message to the hotel needs.
type PlaceLink struct {
	Token, Name, Phone, Expires string // Phone is the approved mobile number, or ""
}

// MakePlaceLink makes a link for a hotel. An older one stops working.
func (g *Store) MakePlaceLink(ctx context.Context, who string, hotel int64) (PlaceLink, error) {
	var out PlaceLink
	token, err := random(16)
	if err != nil {
		return out, err
	}
	err = g.tx(ctx, false, func(tx *sql.Tx) error {
		if err := tx.QueryRow(`SELECT name,phone FROM hotels WHERE id=? AND lifecycle!='archived' AND tenant_id IS NULL`, hotel).Scan(&out.Name, &out.Phone); err != nil {
			return problem("only a hotel of the directory that hasn't registered can get a link")
		}
		var stop int
		if err := tx.QueryRow(`SELECT count(*) FROM opt_outs WHERE phone=? AND phone!=''`, out.Phone).Scan(&stop); err != nil {
			return err
		}
		if stop > 0 {
			return problem("this hotel's number asked us not to message it")
		}
		if !Mobile(out.Phone) {
			out.Phone = ""
		}
		if _, err := tx.Exec(`UPDATE place_links SET ended_at=? WHERE hotel_id=? AND used_at='' AND ended_at=''`, g.ts(), hotel); err != nil {
			return err
		}
		out.Expires = g.Now().Add(placeLinkLife).UTC().Format(time.RFC3339)
		if _, err := tx.Exec(`INSERT INTO place_links(hotel_id,token_hash,made_by,created_at,expires_at) VALUES(?,?,?,?,?)`, hotel, tokenHash(token), who, g.ts(), out.Expires); err != nil {
			return err
		}
		return g.log(tx, who, "place_link_made", hotel, "")
	})
	out.Token = token
	return out, err
}

// Placing is what the page behind a link shows.
type Placing struct {
	Hotel       int64
	Name, Where string
	State, City string
}

func (g *Store) placing(tx *sql.Tx, token string) (link int64, p Placing, by string, err error) {
	err = tx.QueryRow(`SELECT l.id,l.hotel_id,l.made_by,h.name,h.city,h.state FROM place_links l JOIN hotels h ON h.id=l.hotel_id
	 WHERE l.token_hash=? AND l.used_at='' AND l.ended_at='' AND l.expires_at>? AND h.lifecycle!='archived' AND h.tenant_id IS NULL`, tokenHash(token), g.ts()).Scan(&link, &p.Hotel, &by, &p.Name, &p.City, &p.State)
	p.Where = Card{City: p.City, State: p.State}.Where()
	return link, p, by, missing(err)
}

// OpenPlaceLink finds the hotel of a link that still works.
func (g *Store) OpenPlaceLink(ctx context.Context, token string) (p Placing, err error) {
	err = g.tx(ctx, false, func(tx *sql.Tx) error {
		var link int64
		if link, p, _, err = g.placing(tx, token); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE place_links SET opened_at=? WHERE id=? AND opened_at=''`, g.ts(), link)
		return err
	})
	return p, err
}

// How a position was put on the link's map (T144): the phone's own
// location (with how close it said it was), a tap or drag by hand, numbers
// typed or a map link pasted, or the address search. It is evidence for the
// person who checks, never proof: every position still waits for approval.
type How struct {
	Way      string  // phone | hand | typed | search | "" (not known, e.g. no script)
	Accuracy float64 // metres, as the phone reported it; 0 when not known
}

func (h How) words() string {
	switch h.Way {
	case "phone":
		if h.Accuracy > 0 && h.Accuracy < 100000 {
			return fmt.Sprintf("Placed by the phone's own location, which said it was within about %.0f m", math.Ceil(h.Accuracy))
		}
		return "Placed by the phone's own location"
	case "hand":
		return "Placed by hand on the map"
	case "typed":
		return "A position typed or a map link pasted"
	case "search":
		return "Placed from the address search, not checked on the ground"
	}
	return "How the pin was placed is not known"
}

// SendPlace keeps the position the hotel sent, for a person to check. The link
// is then used up.
func (g *Store) SendPlace(ctx context.Context, token, name, role, address string, how How, lat, lng float64) (p Placing, err error) {
	if math.IsNaN(lat) || math.IsNaN(lng) || math.IsInf(lat, 0) || math.IsInf(lng, 0) {
		return p, problem("Put the pin on your gate.")
	}
	if name, role, address = clean(name, 100), clean(role, 80), clean(address, 160); len(name) < 3 || role == "" {
		return p, problem("Give your full name and what you do at the hotel.")
	}
	err = g.tx(ctx, false, func(tx *sql.Tx) error {
		link, found, by, err := g.placing(tx, token)
		if err != nil {
			return err
		}
		p = found
		if w := CheckPin(p.State, lat, lng); w != "" {
			return problem("That place can't be right for a hotel in %s: %s. Put the pin on your gate.", p.Where, w)
		}
		why := fmt.Sprintf("Sent by %s, %s, with the link %s made. %s", name, role, by, how.words())
		if address != "" {
			why += ". The address, they say: " + address
		}
		// Sent again from the same spot after a rejection, it waits again.
		if _, err := tx.Exec(`INSERT INTO pins(hotel_id,lat_e6,lng_e6,source,evidence,precision,warning,class,score,created_at) VALUES(?,?,?,?,?,'building','',?,90,?)
		 ON CONFLICT(hotel_id,lat_e6,lng_e6,source) DO UPDATE SET evidence=excluded.evidence,precision='building',status='candidate',created_at=excluded.created_at WHERE status='rejected'`,
			p.Hotel, int64(math.Round(lat*1e6)), int64(math.Round(lng*1e6)), ownerSource, clean(why, 400), ClassOwner, g.ts()); err != nil {
			return err
		}
		// Used up in the same transaction, and only if nobody used it a
		// moment before (two taps, two phones): then this one changes nothing.
		res, err := tx.Exec(`UPDATE place_links SET used_at=? WHERE id=? AND used_at=''`, g.ts(), link)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNotFound
		}
		return g.log(tx, "the hotel", "place_sent", p.Hotel, "")
	})
	return p, err
}
