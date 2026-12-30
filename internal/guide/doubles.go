package guide

import (
	"context"
	"database/sql"
)

// Two records of one hotel (T196): the address of the one put away leads to
// the one that stayed, and the decision can be taken back.

// KeptFor is the record that stands for one that was put away as a double,
// or 0. It follows a few decisions in a row and never goes in circles.
func (g *Store) KeptFor(ctx context.Context, id int64) int64 {
	from := id
	for range 5 {
		var kept int64
		if g.DB.QueryRowContext(ctx, `SELECT d.kept FROM duplicates d JOIN hotels h ON h.id=?1 WHERE d.status='same' AND d.kept!=0 AND d.kept!=?1 AND ?1 IN (d.a,d.b) AND h.lifecycle='archived' ORDER BY d.id DESC LIMIT 1`, from).Scan(&kept) != nil {
			break
		}
		from = kept
	}
	var shown bool
	if from == id || g.DB.QueryRowContext(ctx, `SELECT lifecycle='published' FROM hotels WHERE id=?`, from).Scan(&shown) != nil || !shown {
		return 0
	}
	return from
}

// SettledDoubles lists the pairs decided to be one hotel, newest first.
func (g *Store) SettledDoubles(ctx context.Context, before int64) ([]Row, error) {
	return g.rows(ctx, `SELECT d.id,d.decided_by,d.was,k.id kept,k.name kept_name,k.address kept_address,k.city kept_city,x.id away,x.name away_name,x.address away_address,x.city away_city
		FROM duplicates d JOIN hotels k ON k.id=d.kept JOIN hotels x ON x.id=CASE WHEN d.kept=d.a THEN d.b ELSE d.a END
		WHERE d.status='same' AND x.lifecycle='archived' AND (?1=0 OR d.id<?1) ORDER BY d.id DESC LIMIT ?2`, before, adminPage)
}

// UndoDuplicate says two records are different hotels after all: the one put
// away is again what it was, with everything it had.
func (g *Store) UndoDuplicate(ctx context.Context, who string, id int64, why string) error {
	if why = clean(why, 300); len(why) < 5 {
		return problem("write why they are two hotels")
	}
	return g.tx(ctx, true, func(tx *sql.Tx) error {
		var a, b, kept int64
		var was string
		if err := tx.QueryRow(`SELECT a,b,kept,was FROM duplicates WHERE id=? AND status='same' AND kept!=0`, id).Scan(&a, &b, &kept, &was); err != nil {
			return missing(err)
		}
		away := a
		if kept == a {
			away = b
		}
		var others int
		if err := tx.QueryRow(`SELECT count(*) FROM duplicates WHERE id!=?1 AND status='same' AND kept NOT IN (0,?2) AND ?2 IN (a,b)`, id, away).Scan(&others); err != nil {
			return err
		}
		if others > 0 {
			return problem("that record was also put away as a double of another hotel. Take that decision back first")
		}
		if err := one(tx.Exec(`UPDATE hotels SET lifecycle=?,updated_at=? WHERE id=? AND lifecycle='archived'`, was, g.ts(), away)); err != nil {
			return problem("that record isn't put away any more")
		}
		if _, err := tx.Exec(`UPDATE duplicates SET status='different',kept=0,decided_by=? WHERE id=?`, who, id); err != nil {
			return err
		}
		return g.log(tx, who, "duplicate_undone", away, "back to "+was+": "+why)
	})
}
