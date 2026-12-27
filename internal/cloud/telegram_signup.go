package cloud

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
)

func (s *Server) telegramSignupEnabled(ctx context.Context) bool {
	b := s.bot()
	if !b.enabled() || b.username == "" {
		return false
	}
	c := s.signupChecks(ctx)
	return c.SMS && c.TG
}

// Only the private sender's own Telegram contact reaches this point.
// The wizard created the request, enforced its limits and sent any required
// email. A contact never creates an account, resets a password or links one.
func (s *Server) telegramSignupCode(ctx context.Context, contact string) string {
	const missing = "No pending code for this number. Choose Telegram on the hotel registration screen, then send /code."
	phone := mobile(contact)
	if phone == "" || !s.telegramSignupEnabled(ctx) {
		return missing
	}
	tx, err := s.control.db.BeginTx(ctx, nil)
	if err != nil {
		return missing
	}
	defer tx.Rollback()
	var id string
	err = tx.QueryRow(`SELECT id FROM signups WHERE phone=? AND purpose='signup' AND via_telegram=1
 AND step='code' AND tenant_id IS NULL AND verified_at IS NULL AND code_tries<5
 AND code_hash='telegram-pending' AND code_expires_at>? ORDER BY created_at DESC LIMIT 1`, phone, stamp(s.now())).Scan(&id)
	if err != nil {
		return missing
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return missing
	}
	code := fmt.Sprintf("%06d", n)
	res, err := tx.Exec(`UPDATE signups SET code_hash=? WHERE id=? AND code_hash='telegram-pending'`, s.digest(id, code), id)
	if err != nil {
		return missing
	}
	if changed, _ := res.RowsAffected(); changed != 1 || tx.Commit() != nil {
		return missing
	}
	return Brand() + " registration code " + code + ". Enter it only on your own registration screen within ten minutes of requesting it. Never share it."
}
