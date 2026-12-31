package guide

import (
	"context"
	"database/sql"
	"strings"
)

// Reasons a guest can give, in the order the page lists them.
var Reasons = []struct{ Key, Text string }{{"closed", "It has closed down"}, {"contact", "The phone number is wrong"}, {"number", "I know its phone number"}, {"place", "The address or map is wrong"}, {"photo", "A photo is not of this hotel"}, {"fake", "It is not a real hotel"}, {"mine", "I work here and want it corrected or removed"}, {"other", "Something else"}}

// ReportHotel keeps what a guest says is wrong with a public listing. Nothing
// changes until a person has looked, so nobody can take a rival off the site.
func (g *Store) ReportHotel(ctx context.Context, hotel int64, why, note string) error {
	ok := false
	for _, r := range Reasons {
		ok = ok || r.Key == why
	}
	if !ok {
		return problem("choose what is wrong")
	}
	if note = clean(note, 500); why == "other" && note == "" {
		return problem("write a few words about what is wrong")
	}
	if why == "number" && !strings.ContainsAny(note, "0123456789") {
		return problem("write the hotel’s phone number")
	} else if why == "number" { // kept with the other reports about its phone
		why, note = "contact", "We have none. A guest says: "+note
	}
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		var n, open int
		if err := tx.QueryRow(`SELECT count(*),(SELECT count(*) FROM reports WHERE hotel_id=?1 AND status='open') FROM hotels WHERE id=?1 AND `+live, hotel).Scan(&n, &open); err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		if open >= 20 { // plenty for a person to act on
			return nil
		}
		_, err := tx.Exec(`INSERT INTO reports(hotel_id,why,note,created_at) VALUES(?,?,?,?)`, hotel, why, note, g.ts())
		return err
	})
}

// Reports lists them for a reviewer, the oldest waiting first, or the newest
// answered first.
func (g *Store) Reports(ctx context.Context, open bool, after int64) ([]Row, error) {
	const cols = `SELECT r.id,r.hotel_id,r.why,r.note,r.status,r.answer,r.decided_by,r.decided_at,r.created_at,h.name hotel,h.city,h.state,h.lifecycle,(SELECT count(*) FROM reports x WHERE x.hotel_id=r.hotel_id AND x.status='open') open FROM reports r JOIN hotels h ON h.id=r.hotel_id WHERE `
	if open {
		return g.rows(ctx, cols+`r.status='open' AND r.id>? ORDER BY r.id LIMIT ?`, after, adminPage)
	}
	return g.rows(ctx, cols+`r.status!='open' AND (?=0 OR r.id<?) ORDER BY r.id DESC LIMIT ?`, after, after, adminPage)
}

// AnswerReport settles one report, and with it every other open one on the
// same hotel for the same reason. hide takes the hotel off the site.
func (g *Store) AnswerReport(ctx context.Context, who string, id int64, fixed, hide bool, answer string) error {
	if answer = clean(answer, 300); len(answer) < 5 {
		return problem("write what you found, so the next person knows")
	}
	return g.tx(ctx, hide, func(tx *sql.Tx) error {
		var hotel int64
		var why string
		if err := tx.QueryRow(`SELECT hotel_id,why FROM reports WHERE id=? AND status='open'`, id).Scan(&hotel, &why); err != nil {
			return missing(err)
		}
		status := "nothing"
		if fixed || hide {
			status = "fixed"
		}
		if _, err := tx.Exec(`UPDATE reports SET status=?,answer=?,decided_by=?,decided_at=? WHERE hotel_id=? AND why=? AND status='open'`, status, answer, who, g.ts(), hotel, why); err != nil {
			return err
		}
		if hide {
			if _, err := tx.Exec(`UPDATE hotels SET lifecycle='archived',updated_at=? WHERE id=? AND tenant_id IS NULL`, g.ts(), hotel); err != nil {
				return err
			}
		}
		return g.log(tx, who, "report_"+status, hotel, why+": "+answer)
	})
}
