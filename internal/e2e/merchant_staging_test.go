package e2e

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hms/internal/cloud"
)

func TestDirectMerchantStagingOwnerBoundary(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		name := "disabled"
		if enabled {
			name = "enabled"
		}
		t.Run(name, func(t *testing.T) {
			ts := httptest.NewUnstartedServer(nil)
			ts.Start()
			const platformKey = "sk_live_fake_platform_only"
			s, err := cloud.New(cloud.Config{
				OTP: fakeCodes(t), DataDir: t.TempDir(), PublicURL: ts.URL,
				Secret: strings.Repeat("s", 40), AllowMerchantStaging: enabled,
				Paystack: &cloud.Paystack{Secret: platformKey},
			})
			if err != nil {
				ts.Close()
				t.Fatal(err)
			}
			ts.Config.Handler = s
			t.Cleanup(func() { ts.Close(); s.Close() })
			const path = "/owner/api/merchant-candidate"
			anonymous := &client{t: t, base: ts.URL}
			if status, _ := anonymous.call("GET", path, nil); status != http.StatusUnauthorized {
				t.Fatalf("anonymous GET: %d", status)
			}
			if status, _ := anonymous.call("POST", path, map[string]string{"secret": "sk_live_fake_candidate_only"}); status != http.StatusUnauthorized {
				t.Fatalf("anonymous POST: %d", status)
			}
			owner := func(slug string) *client {
				t.Helper()
				signup(t, ts.URL, slug, "cloud")
				c := &client{t: t, base: ts.URL}
				c.token = c.must("POST", "/owner/api/login", map[string]string{"email": slug + "@example.com", "password": "owner-password"})["token"].(string)
				return c
			}
			a := owner("merchant-alpha-" + name)
			if !enabled {
				if status, _ := a.call("GET", path, nil); status != http.StatusNotFound {
					t.Fatalf("disabled GET: %d", status)
				}
				if status, _ := a.call("POST", path, map[string]string{"secret": "sk_live_fake_candidate_only"}); status != http.StatusNotFound {
					t.Fatalf("disabled POST: %d", status)
				}
				return
			}
			b := owner("merchant-beta-" + name)
			if status, _ := a.call("POST", path, map[string]string{"secret": platformKey}); status != http.StatusBadRequest {
				t.Fatalf("platform key accepted: %d", status)
			}
			if status, _ := a.call("POST", path, map[string]string{"secret": "sk_test_fake_candidate_only"}); status != http.StatusBadRequest {
				t.Fatalf("test key accepted: %d", status)
			}
			const fakeKey = "sk_live_fake_candidate_only"
			staged := a.must("POST", path, map[string]string{"secret": fakeKey})
			if staged["state"] != "staged" || staged["version"] == "" {
				t.Fatalf("unexpected staging status: %v", staged)
			}
			aStatus := a.must("GET", path, nil)
			if aStatus["version"] != staged["version"] {
				t.Fatal("owner cannot see own version")
			}
			for _, response := range []map[string]any{staged, aStatus} {
				raw, _ := json.Marshal(response)
				if strings.Contains(string(raw), fakeKey) || strings.Contains(string(raw), "ciphertext") {
					t.Fatal("credential exposed in response")
				}
			}
			if other := b.must("GET", path+"?tenant_id=1", nil); other["state"] != "not_configured" || other["version"] != "" {
				t.Fatal("cross-tenant status leak")
			}
		})
	}
}
