package cloud

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// Staging never changes payment routing. A future verified merchant version
// must be bound to a checkout before any provider request is attempted.
type merchantCandidate struct {
	Token     string `json:"version"`
	Provider  string `json:"provider"`
	State     string `json:"state"`
	CreatedAt string `json:"created_at"`
}

var errMerchantUnavailable = errors.New("merchant credentials unavailable")

func validMerchantSecret(secret string) bool {
	if len(secret) < 20 || len(secret) > 512 || !strings.HasPrefix(secret, "sk_live_") {
		return false
	}
	for _, c := range secret {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func merchantCipher(root string) (cipher.AEAD, error) {
	if len(root) < 32 {
		return nil, errMerchantUnavailable
	}
	// Separate this key from session signing and other encrypted settings.
	kdf := hmac.New(sha256.New, []byte(root))
	kdf.Write([]byte("ghms/hotel-merchant/v1"))
	block, err := aes.NewCipher(kdf.Sum(nil))
	if err != nil {
		return nil, errMerchantUnavailable
	}
	return cipher.NewGCM(block)
}

func merchantAssociatedData(tenantID int64, token string) []byte {
	return []byte(fmt.Sprintf("ghms/hotel-merchant/v1/%d/paystack/%s", tenantID, token))
}

func sealMerchantCandidate(root string, tenantID int64, token, secret string) ([]byte, error) {
	box, err := merchantCipher(root)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, box.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, errMerchantUnavailable
	}
	return box.Seal(nonce, nonce, []byte(secret), merchantAssociatedData(tenantID, token)), nil
}

func openMerchantCandidate(roots []string, tenantID int64, token string, sealed []byte) (string, error) {
	for _, root := range roots {
		box, err := merchantCipher(root)
		if err != nil || len(sealed) < box.NonceSize()+box.Overhead() {
			continue
		}
		n := box.NonceSize()
		raw, err := box.Open(nil, sealed[:n], sealed[n:], merchantAssociatedData(tenantID, token))
		if err == nil && validMerchantSecret(string(raw)) {
			return string(raw), nil
		}
	}
	return "", errMerchantUnavailable
}

// stageMerchantCandidate stores only a syntax-checked Paystack credential.
// Superseded candidates have never been used to charge a guest, and their
// ciphertext is removed. Their version metadata is retained for history.
func (c *Control) stageMerchantCandidate(ctx context.Context, root string, tenantID int64, secret string) (merchantCandidate, error) {
	if tenantID <= 0 || !validMerchantSecret(secret) {
		return merchantCandidate{}, bad("enter the hotel's own live Paystack key")
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return merchantCandidate{}, errMerchantUnavailable
	}
	token := hex.EncodeToString(random[:])
	sealed, err := sealMerchantCandidate(root, tenantID, token, secret)
	if err != nil {
		return merchantCandidate{}, err
	}
	item := merchantCandidate{Token: token, Provider: "paystack", State: "staged", CreatedAt: c.ts()}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return merchantCandidate{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE hotel_merchant_candidates SET state='superseded',ciphertext=X'' WHERE tenant_id=? AND state='staged'`, tenantID); err != nil {
		return merchantCandidate{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO hotel_merchant_candidates(token,tenant_id,provider,ciphertext,state,created_at) VALUES(?,?,?,?,?,?)`,
		item.Token, tenantID, item.Provider, sealed, item.State, item.CreatedAt); err != nil {
		return merchantCandidate{}, err
	}
	if err := tx.Commit(); err != nil {
		return merchantCandidate{}, err
	}
	return item, nil
}

func (c *Control) merchantCandidateStatus(ctx context.Context, tenantID int64) (merchantCandidate, error) {
	var item merchantCandidate
	err := c.db.QueryRowContext(ctx, `SELECT token,provider,state,created_at FROM hotel_merchant_candidates WHERE tenant_id=? AND state='staged'`, tenantID).
		Scan(&item.Token, &item.Provider, &item.State, &item.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return merchantCandidate{State: "not_configured"}, nil
	}
	return item, err
}

// ownerMerchantCandidate is deliberately unavailable unless staging is
// explicitly enabled for a test server. Even then it cannot activate routing.
func (s *Server) ownerMerchantCandidate(w http.ResponseWriter, r *http.Request, t Tenant) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.cfg.AllowMerchantStaging {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodGet {
		item, err := s.control.merchantCandidateStatus(r.Context(), t.ID)
		if err != nil {
			http.Error(w, "merchant settings unavailable", http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, http.StatusOK, item)
		return
	}
	var req struct {
		Secret string `json:"secret"`
	}
	if err := readJSON(w, r, &req, 4<<10); err != nil || !validMerchantSecret(req.Secret) {
		s.writeErr(w, bad("enter the hotel's own live Paystack key"))
		return
	}
	if s.cfg.Paystack.enabled() && subtle.ConstantTimeCompare([]byte(s.cfg.Paystack.Secret), []byte(req.Secret)) == 1 {
		s.writeErr(w, bad("the platform's payment key cannot be used as a hotel key"))
		return
	}
	item, err := s.control.stageMerchantCandidate(r.Context(), s.cfg.Secret, t.ID, req.Secret)
	if err != nil {
		// Never include request or storage errors in public output or logs.
		http.Error(w, "merchant settings unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, item)
}
