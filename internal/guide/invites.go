package guide

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Invitations to hotels we list but that haven't joined. Each one is drafted,
// read and sent by a person. An invitation only names the hotel and points to
// the normal claim page: it gives nobody any right to the hotel.

// DraftInvite writes an invitation to a hotel's approved number.
func (g *Store) DraftInvite(ctx context.Context, who, site, brand string, hotel int64, basis string) (string, error) {
	if basis = clean(basis, 300); len(basis) < 10 {
		return "", problem("write why we may message this hotel, for example that they asked for details on a call")
	}
	stop, err := random(5)
	if err != nil {
		return "", err
	}
	var text string
	err = g.tx(ctx, false, func(tx *sql.Tx) error {
		var name, phone string
		if err := tx.QueryRow(`SELECT name,phone FROM hotels WHERE id=? AND claim_state='unclaimed' AND `+live, hotel).Scan(&name, &phone); err != nil {
			return problem("only a published hotel that nobody has claimed can be invited")
		}
		if !Mobile(phone) {
			return problem("this hotel has no approved mobile number")
		}
		var out int
		if err := tx.QueryRow(`SELECT count(*) FROM opt_outs WHERE phone=?`, phone).Scan(&out); err != nil {
			return err
		}
		if out > 0 {
			return problem("this number asked us not to message it")
		}
		rest := fmt.Sprintf(" is listed on %s. If you run it, claim it free: %s/claim/%d Stop: %s/stop/%s", brand, site, hotel, site, stop)
		n := []rune(asciiOnly(name))
		if room := 160 - len(rest); len(n) > room {
			n = n[:max(0, room)]
		}
		text = string(n) + rest
		if _, err := tx.Exec(`INSERT INTO invites(hotel_id,phone,text,basis,stop_code,created_by,created_at) VALUES(?,?,?,?,?,?,?)`, hotel, phone, text, basis, stop, who, g.ts()); err != nil {
			return problem("this number already has an invitation")
		}
		return g.log(tx, who, "invite_drafted", hotel, basis)
	})
	return text, err
}

func asciiOnly(s string) string {
	b := []byte{}
	for _, r := range accents.Replace(s) {
		if r >= ' ' && r < 127 && r != '{' && r != '}' && r != '[' && r != ']' && r != '~' && r != '^' && r != '\\' && r != '|' {
			b = append(b, byte(r))
		}
	}
	return string(b)
}

// TakeInvite marks one draft as being sent, once, within the day's limit.
func (g *Store) TakeInvite(ctx context.Context, who string, id int64, perDay int) (phone, text string, err error) {
	err = g.tx(ctx, false, func(tx *sql.Tx) error {
		var hotel int64
		var today int
		day := g.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339)
		if err := tx.QueryRow(`SELECT count(*) FROM invites WHERE status IN ('sending','sent','failed') AND sent_at>?`, day).Scan(&today); err != nil {
			return err
		}
		if today >= perDay {
			return problem("today's limit of %d invitations is reached", perDay)
		}
		if err := tx.QueryRow(`SELECT i.phone,i.text,i.hotel_id FROM invites i JOIN hotels h ON h.id=i.hotel_id WHERE i.id=? AND i.status='draft' AND h.phone=i.phone AND h.claim_state='unclaimed'
			AND h.lifecycle='published' AND NOT EXISTS(SELECT 1 FROM opt_outs WHERE phone=i.phone)`, id).Scan(&phone, &text, &hotel); err != nil {
			return problem("this invitation can't be sent any more. The hotel's details or wishes have changed")
		}
		if _, err := tx.Exec(`UPDATE invites SET status='sending',sent_by=?,sent_at=? WHERE id=?`, who, g.ts(), id); err != nil {
			return err
		}
		return g.log(tx, who, "invite_sent", hotel, "to "+Masked(phone))
	})
	return phone, text, err
}

// InviteDone records how the sending went.
func (g *Store) InviteDone(ctx context.Context, id int64, sendErr error) error {
	status, why := "sent", ""
	if sendErr != nil {
		status, why = "failed", clean(sendErr.Error(), 200)
	}
	_, err := g.DB.ExecContext(ctx, `UPDATE invites SET status=?,error=? WHERE id=? AND status='sending'`, status, why, id)
	return err
}

// Stop ends all invitations to the number an invitation went to.
func (g *Store) Stop(ctx context.Context, code string) error {
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		var phone string
		var hotel int64
		if err := tx.QueryRow(`SELECT phone,hotel_id FROM invites WHERE stop_code=?`, code).Scan(&phone, &hotel); err != nil {
			return missing(err)
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO opt_outs(phone,created_at) VALUES(?,?)`, phone, g.ts()); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE invites SET status='cancelled' WHERE phone=? AND status='draft'`, phone); err != nil {
			return err
		}
		return g.log(tx, "recipient", "invite_stop", hotel, Masked(phone))
	})
}
