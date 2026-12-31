package guide

// The second check (Agent D, D5): every building pin one person approved is
// looked at by another. They agree, dispute it (with what they found) or say
// they can't tell. An approval made again (the address changed, say) starts
// the checks again: only those made since it count. A dispute doesn't move or hide the pin: it marks it, and a
// third person settles it, by agreeing or by correcting the pin through the
// usual review. Hotels a guest said were in the wrong place come first, then
// disputed pins waiting for a third person, then the oldest.
//
// Checked once and twice are counted apart, so the owner can see how many
// exact pins rest on one person's word.

import (
	"context"
	"database/sql"
	"time"
)

// SecondChecks of a pin.
const (
	CheckNone     = "one_person" // approved, nobody else has looked
	CheckAgreed   = "agreed"     // more agree than dispute, besides the approver
	CheckDisputed = "disputed"   // a dispute nobody has outweighed
)

// checkable are public building pins whose approval stands, with their
// checks. One row per hotel (the one approval that agrees, see outcomesSQL).
const checkable = `SELECT p.id pin, h.id hotel, h.name, h.address, h.city, h.state, p.lat_e6, p.lng_e6, p.source, p.review_note, p.decided_by, p.decided_at,
	 coalesce(sum(c.verdict='agree'),0) agrees, coalesce(sum(c.verdict='dispute'),0) disputes, coalesce(group_concat(CASE WHEN c.verdict='dispute' THEN c.note END, ' / '),'') why,
	 (SELECT count(*) FROM reports r WHERE r.hotel_id=h.id AND r.status='open' AND r.why='place') reported
	 FROM hotels h JOIN pins p ON p.hotel_id=h.id AND p.status='approved' AND p.lat_e6=h.lat_e6 AND p.lng_e6=h.lng_e6 AND p.precision='building'
	 LEFT JOIN pin_checks c ON c.pin_id=p.id AND c.created_at>=p.decided_at
	 WHERE h.` + live + ` AND h.pin_precision='building' AND h.pin_stale=0`

// NextCheck gives a person the next pin to check: not one they approved, not
// one they checked. Nil when none is left.
func (g *Store) NextCheck(ctx context.Context, who, state string) (Row, error) {
	rows, err := g.rows(ctx, checkable+` AND p.decided_by!=? AND NOT EXISTS (SELECT 1 FROM pin_checks m WHERE m.pin_id=p.id AND m.who=? AND m.created_at>=p.decided_at) AND (?='' OR h.state=?)
	 GROUP BY p.id HAVING agrees<=disputes
	 ORDER BY reported>0 DESC, disputes>0 DESC, p.decided_at, p.id LIMIT 1`, who, who, state, state)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	r := rows[0]
	delete(r, "decided_by") // the checker judges the spot, not the person
	if r["disputes"] == int64(0) {
		// How the first person knew would steer the second. Only the person
		// who settles a dispute sees what was said.
		r["review_note"] = ""
	}
	return r, nil
}

// SecondCheckCounts are the second check's numbers, for the desk's header.
func (g *Store) SecondCheckCounts(ctx context.Context, who string) (Row, error) {
	rows, err := g.rows(ctx, `WITH x AS (`+checkable+` GROUP BY p.id)
	 SELECT count(*) exact, coalesce(sum(agrees>disputes),0) agreed, coalesce(sum(disputes>0 AND agrees<=disputes),0) disputed,
	  coalesce(sum(agrees=0 AND disputes=0),0) one_person,
	  (SELECT count(*) FROM reports WHERE status='open' AND why='place') reports,
	  (SELECT count(*) FROM pin_checks WHERE who=? AND created_at>=?) mine_today FROM x`, who, g.Now().UTC().Add(-24*time.Hour).Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	return rows[0], nil
}

// CheckPinAgain records a second (or third) person's verdict. at is the
// pin's decided_at as the screen showed it: if the pin was moved or decided
// again since, the check is refused, so an old screen can't speak for a new
// pin.
func (g *Store) CheckPinAgain(ctx context.Context, who string, pin int64, at, verdict, note string) error {
	note = clean(note, 300)
	switch {
	case verdict != "agree" && verdict != "dispute" && verdict != "unsure":
		return problem("say whether the pin is right, not right, or you can't tell")
	case verdict == "dispute" && len(note) < 10:
		return problem("write what you found, for example: the hotel is across the road, by the filling station")
	}
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		var hotel int64
		var by, decided string
		err := tx.QueryRow(`SELECT p.hotel_id,p.decided_by,p.decided_at FROM pins p JOIN hotels h ON h.id=p.hotel_id
		 WHERE p.id=? AND p.status='approved' AND p.precision='building' AND p.lat_e6=h.lat_e6 AND p.lng_e6=h.lng_e6 AND h.pin_precision='building' AND h.pin_stale=0 AND h.`+live, pin).Scan(&hotel, &by, &decided)
		if err != nil {
			return missing(err)
		}
		if decided != at {
			return problem("this pin was changed since you opened it; look at it again")
		}
		if by == who {
			return problem("you approved this pin, so someone else must check it")
		}
		res, err := tx.Exec(`INSERT INTO pin_checks(pin_id,hotel_id,who,verdict,note,created_at) VALUES(?,?,?,?,?,?) ON CONFLICT(pin_id,who) DO UPDATE SET verdict=excluded.verdict,note=excluded.note,created_at=excluded.created_at WHERE pin_checks.created_at<?`, pin, hotel, who, verdict, note, g.ts(), decided)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return problem("you have already checked this pin")
		}
		return g.log(tx, who, "pin_"+verdict, hotel, note)
	})
}

// secondCheckOf says where a pin stands, from its counts.
func secondCheckOf(agrees, disputes int64) string {
	switch {
	case agrees > disputes:
		return CheckAgreed
	case disputes > 0:
		return CheckDisputed
	}
	return CheckNone
}
