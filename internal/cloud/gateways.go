package cloud

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// This write-only form is never embedded into a Tenant, session or audit entry.
type merchant struct {
	Provider string `json:"provider"`
	Secret   string `json:"secret"`
	Public   string `json:"public"`
	Account  string `json:"account"`
}

func (m merchant) valid() bool {
	for _, v := range []string{m.Secret, m.Public, m.Account} {
		if len(v) > 512 || strings.ContainsAny(v, " \t\r\n") {
			return false
		}
	}
	if len(m.Secret) < 12 {
		return false
	}
	switch m.Provider {
	case "paystack", "kora":
		return strings.HasPrefix(m.Secret, "sk_live_")
	case "flutterwave":
		return strings.HasPrefix(m.Secret, "FLWSECK-") && !strings.Contains(m.Secret, "TEST")
	case "opay", "monnify":
		return m.Account != "" && m.Public != ""
	}
	return false
}

func merchantAAD(id int64, provider string) []byte {
	return []byte(fmt.Sprintf("hotel-checkout/v1/%d/%s", id, provider))
}
func sealMerchant(secret string, id int64, m merchant) ([]byte, error) {
	box, e := providerCipher(secret)
	if e != nil {
		return nil, e
	}
	nonce := make([]byte, box.NonceSize())
	if _, e = rand.Read(nonce); e != nil {
		return nil, e
	}
	b, e := json.Marshal(m)
	if e != nil {
		return nil, e
	}
	return box.Seal(nonce, nonce, b, merchantAAD(id, m.Provider)), nil
}
func (s *Server) openMerchant(id int64, name string, b []byte) (merchant, error) {
	return decryptMerchant(id, name, b, append([]string{s.cfg.Secret}, s.cfg.PreviousSecrets...))
}
func decryptMerchant(id int64, name string, b []byte, keys []string) (merchant, error) {
	for _, key := range keys {
		if key == "" {
			continue
		}
		box, e := providerCipher(key)
		if e != nil || len(b) < box.NonceSize() {
			continue
		}
		n := box.NonceSize()
		raw, e := box.Open(nil, b[:n], b[n:], merchantAAD(id, name))
		var m merchant
		if e == nil && json.Unmarshal(raw, &m) == nil && m.Provider == name {
			return m, nil
		}
	}
	return merchant{}, errors.New("hotel payment settings unavailable")
}

func (s *Server) activeProvider(ctx context.Context, id int64) string {
	var name string
	s.control.db.QueryRowContext(ctx, "SELECT provider FROM hotel_gateways WHERE tenant_id=? AND active=1", id).Scan(&name)
	return name
}

func (s *Server) ownerGateway(w http.ResponseWriter, r *http.Request, t Tenant) {
	var in struct {
		merchant
		Disable bool `json:"disable"`
	}
	if readJSON(w, r, &in, 4096) != nil {
		s.writeErr(w, bad("Check the payment settings"))
		return
	}
	if !in.Disable && (!in.valid() || s.cfg.Paystack.enabled() && in.Secret == s.cfg.Paystack.Secret) {
		s.writeErr(w, bad("Enter the hotel's own live merchant credentials"))
		return
	}
	if err := s.saveMerchant(r.Context(), t.ID, in.merchant, in.Disable); err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"enabled": !in.Disable})
}

func (s *Server) saveMerchant(ctx context.Context, id int64, m merchant, disable bool) error {
	tx, e := s.control.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, "UPDATE hotel_gateways SET active=0 WHERE tenant_id=? AND active=1", id); e != nil {
		return e
	}
	if !disable {
		b, err := sealMerchant(s.cfg.Secret, id, m)
		if err != nil {
			return err
		}
		if _, e = tx.ExecContext(ctx, "INSERT INTO hotel_gateways(tenant_id,provider,sealed,active,created_at) VALUES(?,?,?,1,?)", id, m.Provider, b, s.control.ts()); e != nil {
			return e
		}
	}
	if _, e = tx.ExecContext(ctx, "UPDATE tenants SET pay_online=? WHERE id=?", !disable, id); e != nil {
		return e
	}
	// Retain old credentials only for checkouts that can still settle.
	if _, e = tx.ExecContext(ctx, `UPDATE hotel_gateways SET sealed=X'' WHERE tenant_id=? AND active=0 AND NOT EXISTS
 (SELECT 1 FROM payments p WHERE p.gateway_id=hotel_gateways.id AND p.status IN ('pending','abandoned'))`, id); e != nil {
		return e
	}
	return tx.Commit()
}

func (s *Server) gateway(ctx context.Context, p *Payment) (merchant, error) {
	var b []byte
	var err error
	if p.GatewayID == 0 {
		err = s.control.db.QueryRowContext(ctx, "SELECT id,provider,sealed FROM hotel_gateways WHERE tenant_id=? AND active=1", p.TenantID).Scan(&p.GatewayID, &p.Provider, &b)
	} else {
		err = s.control.db.QueryRowContext(ctx, "SELECT sealed FROM hotel_gateways WHERE tenant_id=? AND id=? AND provider=?", p.TenantID, p.GatewayID, p.Provider).Scan(&b)
	}
	if err != nil {
		return merchant{}, err
	}
	return s.openMerchant(p.TenantID, p.Provider, b)
}

// Return pages and background recovery use the same check. No redirect or
// client-supplied amount is sufficient to mark a room paid.
func (s *Server) verifyGuest(ctx context.Context, p Payment) bool {
	if p.Status != "pending" && p.Status != "abandoned" {
		return true
	}
	var ok bool
	if p.GatewayID == 0 {
		// Only bookings created before migration 0018 have a NULL gateway.
		if s.cfg.Paystack.enabled() {
			ok = s.cfg.Paystack.matches(ctx, p)
		}
	} else if m, e := s.gateway(ctx, &p); e == nil {
		ok = s.checkCharge(ctx, m, p)
	}
	if !ok {
		return false
	}
	changed, e := s.control.MarkPaid(ctx, p.Reference)
	if e != nil {
		return false
	}
	if changed {
		p.Status = "paid"
		s.deliver(ctx, p)
	}
	return true
}

// Recover guests who close checkout before returning. Bound each batch and
// persist the next check so slow providers cannot stall delivery to hotels.
func (s *Server) reconcileGuests(ctx context.Context) {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		now := s.now()
		list, e := s.control.payments(ctx, `status IN ('pending','abandoned') AND created_at>=? AND verify_after<=? ORDER BY verify_after,id LIMIT 40`, stamp(now.Add(-48*time.Hour)), stamp(now))
		if e != nil {
			continue
		}
		for _, p := range list {
			delay := time.Minute
			if p.CreatedAt < stamp(now.Add(-20*time.Minute)) {
				delay = 30 * time.Minute
			}
			if _, e = s.control.db.ExecContext(ctx, "UPDATE payments SET verify_after=? WHERE reference=?", stamp(now.Add(delay)), p.Reference); e != nil {
				continue
			}
			s.verifyGuest(ctx, p)
		}
	}
}

func (s *Server) ownerRecheck(w http.ResponseWriter, r *http.Request, t Tenant) {
	p, e := s.control.PaymentByReference(r.Context(), r.PathValue("ref"))
	if e != nil || p.TenantID != t.ID {
		http.NotFound(w, r)
		return
	}
	if !s.verifyGuest(r.Context(), p) {
		s.writeErr(w, bad("Payment has not been confirmed by your provider"))
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// Rewrap active and in-flight keys before HMS_SECRET_PREVIOUS is retired.
func (s *Server) rotateMerchants() error {
	if len(s.cfg.PreviousSecrets) == 0 || strings.Join(s.cfg.PreviousSecrets, "") == "" {
		return nil
	}
	tx, e := s.control.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	rows, e := tx.Query("SELECT id,tenant_id,provider,sealed FROM hotel_gateways WHERE length(sealed)>0")
	if e != nil {
		return e
	}
	defer rows.Close()
	changed := map[int64][]byte{}
	for rows.Next() {
		var id, tenant int64
		var name string
		var b []byte
		if e = rows.Scan(&id, &tenant, &name, &b); e != nil {
			return e
		}
		if _, e = decryptMerchant(tenant, name, b, []string{s.cfg.Secret}); e == nil {
			continue
		}
		m, err := decryptMerchant(tenant, name, b, s.cfg.PreviousSecrets)
		if err != nil {
			return err
		}
		changed[id], e = sealMerchant(s.cfg.Secret, tenant, m)
		if e != nil {
			return e
		}
	}
	if e = rows.Err(); e != nil {
		return e
	}
	for id, b := range changed {
		if _, e = tx.Exec("UPDATE hotel_gateways SET sealed=? WHERE id=?", b, id); e != nil {
			return e
		}
	}
	return tx.Commit()
}

func (s *Server) retireMerchants(ctx context.Context) error {
	_, err := s.control.db.ExecContext(ctx, `UPDATE hotel_gateways SET sealed=X'' WHERE active=0 AND length(sealed)>0 AND NOT EXISTS
 (SELECT 1 FROM payments p WHERE p.gateway_id=hotel_gateways.id AND p.status IN ('pending','abandoned') AND p.created_at>=?)`, stamp(s.now().Add(-48*time.Hour)))
	return err
}
