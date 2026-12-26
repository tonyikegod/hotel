package guide

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"time"
)

// The Pin desk (T145): people find the hotels no list could place, one after
// the other. Each sees another hotel, big towns first. The position they put
// is approved at once, because a person has just checked it; they say how.

const (
	deskHold  = 20 * time.Minute    // how long a hotel is kept for one person
	deskAgain = 60 * 24 * time.Hour // when a hotel that was left comes back
	deskFrom  = "Pin desk"
)

// deskLeft is why a hotel can be left.
var deskLeft = map[string]string{"not_found": "Could not be found", "address": "The address is wrong or too short", "closed": "Seems to have closed"}

// deskOpen are the hotels to place: with an address, without a position. One
// without a street address can't be approved, so it isn't given out.
const deskOpen = `h.lifecycle!='archived' AND h.tenant_id IS NULL AND h.lat_e6 IS NULL AND h.address_ok=1 AND h.state!=''`

// DeskNext gives a person the next hotel to place, and keeps it for them. The
// one they already have comes first. Nil: nothing is left.
func (g *Store) DeskNext(ctx context.Context, who, state string) (Row, error) {
	if state != "" && !isState(state) {
		return nil, problem("choose one of the states")
	}
	now, back := g.ts(), g.Now().Add(-deskAgain).UTC().Format(time.RFC3339)
	var id int64
	err := g.tx(ctx, false, func(tx *sql.Tx) error {
		err := tx.QueryRow(`WITH towns AS (SELECT h.state st,h.city COLLATE NOCASE ci,count(*) n FROM hotels h WHERE `+deskOpen+` GROUP BY 1,2)
		 SELECT h.id FROM hotels h LEFT JOIN towns t ON t.st=h.state AND t.ci=h.city COLLATE NOCASE LEFT JOIN pin_desk k ON k.hotel_id=h.id
		 WHERE `+deskOpen+` AND (?='' OR h.state=?) AND (k.hotel_id IS NULL OR k.left_at='' AND (k.who=? OR k.until<?) OR k.left_at!='' AND k.left_at<?)
		 ORDER BY k.left_at='' AND k.who=? AND k.until>=? DESC, h.lifecycle='published' DESC, h.city='', t.n DESC, h.state, h.city COLLATE NOCASE, h.id LIMIT 1`,
			state, state, who, now, back, who, now).Scan(&id)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO pin_desk(hotel_id,who,until) VALUES(?,?,?) ON CONFLICT(hotel_id) DO UPDATE SET who=excluded.who,until=excluded.until,left_as='',left_at=''`,
			id, who, g.Now().Add(deskHold).UTC().Format(time.RFC3339))
		return err
	})
	if err != nil || id == 0 {
		return nil, err
	}
	rows, err := g.rows(ctx, `SELECT id,name,address,city,state,lga,phone,lifecycle FROM hotels WHERE id=?`, id)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	out := rows[0]
	if out["phones"], err = g.rows(ctx, `SELECT value,status,source FROM contacts WHERE hotel_id=? AND kind='phone' AND status!='rejected' ORDER BY status='approved' DESC,id LIMIT 4`, id); err != nil {
		return nil, err
	}
	out["points"], err = g.rows(ctx, `SELECT id,lat_e6,lng_e6,source,class,evidence FROM pins WHERE hotel_id=? AND status='candidate' ORDER BY score DESC,id LIMIT 6`, id)
	return out, err
}

// DeskCounts is how much is left, and what this person did today.
func (g *Store) DeskCounts(ctx context.Context, who, state string) (Row, error) {
	day := g.Now().UTC().Add(time.Hour).Format("2006-01-02") // Lagos is an hour ahead, all year
	start, _ := time.Parse("2006-01-02", day)
	from := start.Add(-time.Hour).Format(time.RFC3339)
	rows, err := g.rows(ctx, `SELECT
	 (SELECT count(*) FROM hotels h LEFT JOIN pin_desk k ON k.hotel_id=h.id WHERE `+deskOpen+` AND (?='' OR h.state=?) AND coalesce(k.left_at,'')='') left_,
	 (SELECT count(*) FROM pin_desk k JOIN hotels h ON h.id=k.hotel_id WHERE k.left_at!='' AND h.lat_e6 IS NULL AND (?='' OR h.state=?)) set_aside,
	 (SELECT count(*) FROM pins WHERE source=? AND status='approved' AND decided_by=? AND decided_at>=?) mine_today,
	 (SELECT count(*) FROM hotels h WHERE h.lifecycle!='archived' AND h.tenant_id IS NULL AND h.lat_e6 IS NULL AND h.address_ok!=1 AND (?='' OR h.state=?)) no_address`,
		state, state, state, state, deskFrom, who, from, state, state)
	if err != nil {
		return nil, err
	}
	return rows[0], nil
}

// mine says the hotel is kept for this person and still needs a place.
func (g *Store) mine(tx *sql.Tx, who string, hotel int64) (state string, err error) {
	err = tx.QueryRow(`SELECT h.state FROM pin_desk k JOIN hotels h ON h.id=k.hotel_id WHERE k.hotel_id=? AND k.who=? AND k.left_at='' AND `+deskOpen, hotel, who).Scan(&state)
	if err == sql.ErrNoRows {
		return "", problem("someone else has this hotel now, or it was placed already. Take the next one")
	}
	return state, err
}

// DeskPlace puts a hotel on the map: a person found it and says how.
func (g *Store) DeskPlace(ctx context.Context, who string, hotel int64, lat, lng float64, exact, how string) error {
	how = clean(how, 300)
	switch {
	case exact != "building" && exact != "street":
		return problem("say whether this is the building, or only the right street")
	case len(how) < 10:
		return problem("write how you know it is there, for example: called the hotel, it is opposite First Bank")
	}
	return g.tx(ctx, true, func(tx *sql.Tx) error {
		state, err := g.mine(tx, who, hotel)
		if err != nil {
			return err
		}
		if w := CheckPin(state, lat, lng); w != "" {
			return problem("this position can't be used: %s", w)
		}
		la, lo := int64(math.Round(lat*1e6)), int64(math.Round(lng*1e6))
		if err := g.addPin(tx, hotel, state, lat, lng, deskFrom, how, exact); err != nil {
			return err
		}
		var pin int64
		if err := tx.QueryRow(`SELECT id FROM pins WHERE hotel_id=? AND lat_e6=? AND lng_e6=? AND source=?`, hotel, la, lo, deskFrom).Scan(&pin); err != nil {
			return err
		}
		// In the same step as the check that the hotel is still theirs (T149).
		if err := g.decidePin(tx, who, PinChoice{ID: pin, Exact: exact}, true, how, false); err != nil {
			return err
		}
		_, err = tx.Exec(`DELETE FROM pin_desk WHERE hotel_id=?`, hotel)
		return err
	})
}

// DeskLeave puts a hotel aside for two months, with the reason. Why it was
// left is a note for people; it changes nothing in the record.
func (g *Store) DeskLeave(ctx context.Context, who string, hotel int64, why string) error {
	text, ok := deskLeft[why]
	if !ok {
		return problem("say why you leave it")
	}
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		if _, err := g.mine(tx, who, hotel); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE pin_desk SET left_as=?,left_at=? WHERE hotel_id=?`, why, g.ts(), hotel); err != nil {
			return err
		}
		return g.log(tx, who, "pin_desk_left", hotel, fmt.Sprintf("%s: %s", deskFrom, text))
	})
}
