package guide

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Claiming a hotel. The only number that can start a claim is the one a
// reviewer already approved for that hotel; nobody types a number in. The
// code proves who holds that phone, not who owns the hotel: a person at the
// platform decides that afterwards.

const (
	codeLife  = 10 * time.Minute
	claimLife = 30 * 24 * time.Hour
)

// Started is what the claimant's browser needs. Code is for the SMS only.
type Started struct {
	Claim               int64
	Token, Code, Phone  string
	HotelName, MaskedTo string
}

func random(n int) (string, error) {
	b := make([]byte, n)
	_, err := rand.Read(b)
	return hex.EncodeToString(b), err
}

func tokenHash(t string) string { h := sha256.Sum256([]byte(t)); return hex.EncodeToString(h[:]) }

func (g *Store) codeHash(secret string, claim, hotel int64, phone, code string) string {
	h := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(h, "claim|%d|%d|%s|%s", claim, hotel, phone, code)
	return hex.EncodeToString(h.Sum(nil))
}

// StartClaim makes a code for the hotel's approved number.
func (g *Store) StartClaim(ctx context.Context, secret string, hotel int64, name, role, ip string) (Started, error) {
	var out Started
	if name, role = clean(name, 100), clean(role, 80); len(name) < 3 || role == "" {
		return out, problem("give your full name and your role at the hotel")
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return out, err
	}
	out.Code = fmt.Sprintf("%06d", n)
	if out.Token, err = random(32); err != nil {
		return out, err
	}
	now := g.Now()
	ago := func(d time.Duration) string { return now.Add(-d).UTC().Format(time.RFC3339) }
	err = g.tx(ctx, false, func(tx *sql.Tx) error {
		var state string
		err := tx.QueryRow(`SELECT name,phone,claim_state FROM hotels WHERE id=? AND `+live, hotel).Scan(&out.HotelName, &out.Phone, &state)
		if err != nil {
			return missing(err)
		}
		if state != "unclaimed" && state != "pending" || !Mobile(out.Phone) {
			return problem("this hotel can't be claimed online. Please contact us")
		}
		var total, byIP, byPhone, recent, byHotel int
		if err := tx.QueryRow(`SELECT count(*),count(CASE WHEN ip=? THEN 1 END),count(CASE WHEN phone=? THEN 1 END),count(CASE WHEN phone=? AND created_at>? THEN 1 END),count(CASE WHEN hotel_id=? THEN 1 END) FROM claims WHERE created_at>?`,
			ip, out.Phone, out.Phone, ago(time.Minute), hotel, ago(24*time.Hour)).Scan(&total, &byIP, &byPhone, &recent, &byHotel); err != nil {
			return err
		}
		if recent > 0 {
			return problem("please wait a minute before asking for another code")
		}
		if total >= 200 || byIP >= 5 || byPhone >= 3 || byHotel >= 3 {
			return problem("too many codes were asked for today. Try again tomorrow, or contact us")
		}
		// A new code ends any older one for this hotel.
		if _, err := tx.Exec(`UPDATE claims SET code_hash='' WHERE hotel_id=? AND status='code'`, hotel); err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO claims(hotel_id,phone,name,role,token_hash,status,code_expires,ip,created_at) VALUES(?,?,?,?,?,'code',?,?,?)`,
			hotel, out.Phone, name, role, tokenHash(out.Token), now.Add(codeLife).UTC().Format(time.RFC3339), ip, g.ts())
		if err != nil {
			return err
		}
		out.Claim, _ = res.LastInsertId()
		if _, err := tx.Exec(`UPDATE claims SET code_hash=? WHERE id=?`, g.codeHash(secret, out.Claim, hotel, out.Phone, out.Code), out.Claim); err != nil {
			return err
		}
		return g.log(tx, "claimant", "claim_code_sent", hotel, "to "+Masked(out.Phone))
	})
	out.MaskedTo = Masked(out.Phone)
	return out, err
}

// Mine is a claim as its claimant sees it.
type Mine struct {
	ID, Hotel                                      int64
	HotelName, Status, Reason, MaskedTo, CreatedAt string
	Files                                          int
}

// MyClaim finds a claim by the browser's token.
func (g *Store) MyClaim(ctx context.Context, token string) (Mine, error) {
	var m Mine
	var phone string
	err := g.DB.QueryRowContext(ctx, `SELECT c.id,c.hotel_id,h.name,c.status,c.reason,c.phone,c.created_at,(SELECT count(*) FROM evidence WHERE claim_id=c.id) FROM claims c JOIN hotels h ON h.id=c.hotel_id WHERE c.token_hash=? AND c.created_at>?`,
		tokenHash(token), g.Now().Add(-claimLife).UTC().Format(time.RFC3339)).Scan(&m.ID, &m.Hotel, &m.HotelName, &m.Status, &m.Reason, &phone, &m.CreatedAt, &m.Files)
	m.MaskedTo = Masked(phone)
	return m, missing(err)
}

// Verify checks the code. A right one makes the claim pending: not approved.
func (g *Store) Verify(ctx context.Context, secret, token, code string) error {
	const stale = Problem("this code has expired or was tried too many times. Ask for a new one")
	wrong := false
	err := g.tx(ctx, true, func(tx *sql.Tx) error {
		var id, hotel int64
		var phone, hash, now string
		err := tx.QueryRow(`SELECT id,hotel_id,phone,code_hash FROM claims WHERE token_hash=? AND status='code' AND tries<5 AND code_expires>?`, tokenHash(token), g.ts()).Scan(&id, &hotel, &phone, &hash)
		if errors.Is(err, sql.ErrNoRows) || err == nil && hash == "" {
			return stale
		}
		if err != nil {
			return err
		}
		// The number may have been changed or withdrawn since the SMS.
		if err := tx.QueryRow(`SELECT phone FROM hotels WHERE id=? AND claim_state IN ('unclaimed','pending') AND `+live, hotel).Scan(&now); err != nil || now != phone {
			return stale
		}
		if !hmac.Equal([]byte(hash), []byte(g.codeHash(secret, id, hotel, phone, code))) {
			wrong = true
			_, err := tx.Exec(`UPDATE claims SET tries=tries+1 WHERE id=?`, id)
			return err
		}
		if err := one(tx.Exec(`UPDATE claims SET status='pending',code_hash='',verified_at=? WHERE id=? AND status='code'`, g.ts(), id)); err != nil {
			return stale
		}
		if _, err := tx.Exec(`UPDATE hotels SET claim_state='pending' WHERE id=?`, hotel); err != nil {
			return err
		}
		return g.log(tx, "claimant", "claim_phone_proved", hotel, "claim "+fmt.Sprint(id))
	})
	if err == nil && wrong {
		return problem("that code isn't right. Check the SMS and type the 6 numbers again")
	}
	return err
}

// AddEvidence keeps a document privately. Only admins can open it.
func (g *Store) AddEvidence(ctx context.Context, token, name string, data []byte) error {
	mime := http.DetectContentType(data)
	ext := map[string]string{"application/pdf": ".pdf", "image/jpeg": ".jpg", "image/png": ".png"}[mime]
	if ext == "" || len(data) > 5<<20 {
		return problem("send a PDF, JPG or PNG of up to 5 MB")
	}
	m, err := g.MyClaim(ctx, token)
	if err != nil {
		return err
	}
	if m.Status != "pending" || m.Files >= 5 {
		return problem("no more documents can be added to this claim")
	}
	file, err := random(16)
	if err != nil {
		return err
	}
	file += ext
	path := filepath.Join(g.Dir, "evidence", file)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	err = g.tx(ctx, false, func(tx *sql.Tx) error {
		if err := one(tx.Exec(`INSERT INTO evidence(claim_id,file,name,mime,bytes,created_at) SELECT ?,?,?,?,?,? WHERE (SELECT count(*) FROM evidence WHERE claim_id=?)<5`, m.ID, file, clean(filepath.Base(name), 120), mime, len(data), g.ts(), m.ID)); err != nil {
			return err
		}
		return g.log(tx, "claimant", "claim_document", m.Hotel, file)
	})
	if err != nil {
		os.Remove(path)
	}
	return err
}

// Decision is a super admin's answer to a claim.
type Decision struct {
	Evidence, Callback, Reason string
}

// ApproveClaim makes the claimant the one owner of this one hotel. The
// database itself refuses a second owner, whoever asks and whenever.
func (g *Store) ApproveClaim(ctx context.Context, who string, id int64, d Decision) (phone, hotelName string, hotel int64, err error) {
	d = Decision{clean(d.Evidence, 600), clean(d.Callback, 600), ""}
	if len(d.Evidence) < 10 || len(d.Callback) < 10 {
		return "", "", 0, problem("write which document you saw, and who you spoke to when you called the hotel back yourself")
	}
	err = g.tx(ctx, true, func(tx *sql.Tx) error {
		var onFile string
		if err := tx.QueryRow(`SELECT c.hotel_id,c.phone,h.name,h.phone FROM claims c JOIN hotels h ON h.id=c.hotel_id WHERE c.id=? AND c.status='pending'`, id).Scan(&hotel, &phone, &hotelName, &onFile); err != nil {
			return missing(err)
		}
		if phone != onFile {
			return problem("the hotel's approved number has changed since this claim. Ask them to claim again")
		}
		var others, files int
		if err := tx.QueryRow(`SELECT (SELECT count(*) FROM claims WHERE hotel_id=?1 AND id!=?2 AND status='pending'),(SELECT count(*) FROM evidence WHERE claim_id=?2)`, hotel, id).Scan(&others, &files); err != nil {
			return err
		}
		if others > 0 {
			return problem("ownership is disputed: %d other claims are waiting for this hotel. Reject the wrong ones first", others)
		}
		if files == 0 {
			return problem("no document has been sent for this claim yet")
		}
		if _, err := tx.Exec(`UPDATE claims SET status='approved',evidence_note=?,callback_note=?,decided_by=?,decided_at=? WHERE id=? AND status='pending'`, d.Evidence, d.Callback, who, g.ts(), id); err != nil {
			return problem("this hotel already has an owner")
		}
		if err := one(tx.Exec(`UPDATE hotels SET claim_state='approved',locked=1 WHERE id=? AND claim_state='pending' AND tenant_id IS NULL`, hotel)); err != nil {
			return problem("this hotel already has an owner")
		}
		return g.log(tx, who, "claim_approved", hotel, fmt.Sprintf("claim %d. %s | %s", id, d.Evidence, d.Callback))
	})
	return phone, hotelName, hotel, err
}

// RejectClaim ends a claim that is waiting.
func (g *Store) RejectClaim(ctx context.Context, who string, id int64, reason string) error {
	if reason = clean(reason, 400); len(reason) < 5 {
		return problem("write why the claim is rejected")
	}
	return g.tx(ctx, true, func(tx *sql.Tx) error {
		var hotel int64
		if err := tx.QueryRow(`SELECT hotel_id FROM claims WHERE id=? AND status='pending'`, id).Scan(&hotel); err != nil {
			return missing(err)
		}
		if _, err := tx.Exec(`UPDATE claims SET status='rejected',reason=?,decided_by=?,decided_at=? WHERE id=?`, reason, who, g.ts(), id); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE hotels SET claim_state='unclaimed' WHERE id=? AND claim_state='pending' AND NOT EXISTS(SELECT 1 FROM claims WHERE hotel_id=hotels.id AND status='pending')`, hotel); err != nil {
			return err
		}
		return g.log(tx, who, "claim_rejected", hotel, fmt.Sprintf("claim %d. %s", id, reason))
	})
}

// SuspendClaim stops an owner (on) or gives the hotel back to them (off). It
// returns the registered hotel, if any, whose booking must follow.
func (g *Store) SuspendClaim(ctx context.Context, who string, id int64, on bool, reason string) (tenant int64, err error) {
	if reason = clean(reason, 400); len(reason) < 5 {
		return 0, problem("write the reason")
	}
	from, to := "approved", "suspended"
	if !on {
		from, to = to, from
	}
	err = g.tx(ctx, true, func(tx *sql.Tx) error {
		var hotel int64
		if err := tx.QueryRow(`SELECT c.hotel_id,coalesce(h.tenant_id,0) FROM claims c JOIN hotels h ON h.id=c.hotel_id WHERE c.id=? AND c.status=?`, id, from).Scan(&hotel, &tenant); err != nil {
			return missing(err)
		}
		if _, err := tx.Exec(`UPDATE claims SET status=?,reason=? WHERE id=?`, to, reason, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE hotels SET claim_state=? WHERE id=?`, to, hotel); err != nil {
			return err
		}
		return g.log(tx, who, "claim_"+to, hotel, fmt.Sprintf("claim %d. %s", id, reason))
	})
	return tenant, err
}

// Link joins a hotel whose claim was approved to the hotel its owner
// registered. The phone must be the claim's phone.
func (g *Store) Link(ctx context.Context, who string, hotel, tenant int64, ownerPhone string) error {
	return g.tx(ctx, true, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM claims WHERE hotel_id=? AND status='approved' AND phone=?`, hotel, ownerPhone).Scan(&n); err != nil {
			return err
		}
		if n != 1 {
			return problem("the registered owner's phone isn't the one this claim was approved for")
		}
		res, err := tx.Exec(`UPDATE hotels SET tenant_id=? WHERE id=? AND tenant_id IS NULL`, tenant, hotel)
		if err != nil {
			return problem("that registered hotel is already joined to another record")
		}
		if err := one(res, nil); err != nil {
			return err
		}
		return g.log(tx, who, "linked", hotel, fmt.Sprintf("registered hotel %d", tenant))
	})
}

// Waiting finds approved hotels, not yet registered, for a phone.
func (g *Store) Waiting(ctx context.Context, phone string) (ids []int64, err error) {
	rows, err := g.DB.QueryContext(ctx, `SELECT h.id FROM hotels h JOIN claims c ON c.hotel_id=h.id WHERE c.status='approved' AND c.phone=? AND h.tenant_id IS NULL`, phone)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Same finds a guide hotel with this name in this state that has no owner, so
// a new registration can be checked by a person first.
func (g *Store) Same(ctx context.Context, name, state string) (id int64, err error) {
	rows, err := g.DB.QueryContext(ctx, `SELECT id,name FROM hotels WHERE state=? AND tenant_id IS NULL AND lifecycle!='archived'`, State(state))
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var n int64
		var other string
		if err := rows.Scan(&n, &other); err != nil {
			return 0, err
		}
		if Key(name) == Key(other) || len(loose(name)) >= 4 && loose(name) == loose(other) {
			return n, nil
		}
	}
	return 0, rows.Err()
}
