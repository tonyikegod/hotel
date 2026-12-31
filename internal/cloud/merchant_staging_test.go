package cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestMerchantCandidateCipherIsolation(t *testing.T) {
	root := strings.Repeat("a", 40)
	other := strings.Repeat("b", 40)
	secret := "sk_live_example_only_not_real"
	sealed, err := sealMerchantCandidate(root, 1, "version-one", secret)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte(secret)) {
		t.Fatal("key stored in plaintext")
	}
	if got, err := openMerchantCandidate([]string{other, root}, 1, "version-one", sealed); err != nil || got != secret {
		t.Fatal("key rotation lookup failed")
	}
	for _, test := range []struct {
		tenant int64
		token  string
		roots  []string
	}{
		{2, "version-one", []string{root}},
		{1, "version-two", []string{root}},
		{1, "version-one", []string{other}},
	} {
		if _, err := openMerchantCandidate(test.roots, test.tenant, test.token, sealed); err == nil {
			t.Fatal("wrong tenant, version or key accepted")
		}
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := openMerchantCandidate([]string{root}, 1, "version-one", sealed); err == nil {
		t.Fatal("tampered credential accepted")
	}
}

func TestMerchantStagingPreservesLegacyPayments(t *testing.T) {
	ctx := context.Background()
	c, err := openControl(filepath.Join(t.TempDir(), "control.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	tenant, err := c.CreateTenant(ctx, SignupInput{Name: "Harbour", Slug: "harbour", Email: "harbour@example.com", Password: "owner-password", Mode: "cloud"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := c.CreateTenant(ctx, SignupInput{Name: "Garden", Slug: "garden", Email: "garden@example.com", Password: "owner-password", Mode: "cloud"})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetPayments(ctx, tenant.ID, true, "ACCT_legacy"); err != nil {
		t.Fatal(err)
	}
	p := Payment{TenantID: tenant.ID, BookingRef: "BK-1", Reference: "HMS-merchant-test", AmountKobo: 2000, Subaccount: "ACCT_legacy"}
	if err := c.CreatePayment(ctx, p); err != nil {
		t.Fatal(err)
	}
	root := strings.Repeat("a", 40)
	first, err := c.stageMerchantCandidate(ctx, root, tenant.ID, "sk_live_fake_candidate_one")
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.stageMerchantCandidate(ctx, root, tenant.ID, "sk_live_fake_candidate_two")
	if err != nil || first.Token == second.Token {
		t.Fatal("new version was not staged", err)
	}
	var state string
	var size int
	if err := c.db.QueryRowContext(ctx, `SELECT state,length(ciphertext) FROM hotel_merchant_candidates WHERE token=?`, first.Token).Scan(&state, &size); err != nil || state != "superseded" || size != 0 {
		t.Fatal("superseded candidate not retired", err)
	}
	status, err := c.merchantCandidateStatus(ctx, other.ID)
	if err != nil || status.State != "not_configured" || status.Token != "" {
		t.Fatal("another hotel sees candidate", err)
	}
	status, err = c.merchantCandidateStatus(ctx, tenant.ID)
	if err != nil || status != second {
		t.Fatal("wrong candidate", err)
	}
	raw, err := json.Marshal(status)
	if err != nil || bytes.Contains(raw, []byte("sk_live_")) {
		t.Fatal("secret exposed")
	}
	cur, err := c.TenantByID(ctx, tenant.ID)
	if err != nil || !cur.PayOnline || cur.PaystackSubaccount != "ACCT_legacy" {
		t.Fatal("staging changed legacy configuration", err)
	}
	persisted, err := c.PaymentByReference(ctx, p.Reference)
	if err != nil || persisted.Subaccount != p.Subaccount || persisted.AmountKobo != p.AmountKobo || persisted.Status != "pending" {
		t.Fatal("staging changed pending booking", err)
	}
}
