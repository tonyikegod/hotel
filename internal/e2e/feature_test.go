package e2e

import (
	"context"
	"hms/internal/cloud"
	"strings"
	"testing"
	"time"
)

func TestFeaturedWithoutPlatformCharge(t *testing.T) {
	data := t.TempDir()
	if _, _, e := cloud.CreateAdminAccount(context.Background(), data, adminEmail, adminPassword); e != nil {
		t.Fatal(e)
	}
	fake := newFakePaystack(t)
	ts, _, _ := startCloudAt(t, data, fake.srv.URL)
	a := adminLogin(t, ts.URL)
	a.must("POST", "/admin/api/featured", map[string]any{"action": "settings", "slots": 1})
	var owners []*client
	for _, slug := range []string{"alpha", "beta"} {
		signup(t, ts.URL, slug, "cloud")
		o := ownerLogin(t, ts.URL, slug)
		owners = append(owners, o)
		staff := staffLogin(t, ts.URL+"/h/"+slug+"/staff", "admin", "owner-password")
		rt := staff.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000, "sell_online": true})
		staff.must("POST", "/api/v1/rooms", map[string]any{"number": "101", "room_type_id": rt["id"], "active": true})
		uploadPhoto(t, o, "kind=cover", phonePhoto(100, 100, false))
	}
	for _, o := range owners {
		eventually(t, "listing", func() bool { return o.must("GET", "/owner/api/featured", nil)["Ready"] == true })
		if status, _ := o.call("POST", "/owner/api/featured", map[string]any{"days": 7, "amount": 100000}); status != 400 {
			t.Fatal("paid placement enabled", status)
		}
	}
	now := time.Now()
	a.must("POST", "/admin/api/featured", map[string]any{"action": "grant", "slug": "alpha", "start": now.AddDate(0, 0, -1).Format("2006-01-02"), "end": now.AddDate(0, 0, 7).Format("2006-01-02")})
	eventually(t, "featured", func() bool {
		return strings.Contains(getPage(t, ts.URL+"/api/nearby?lat=6.60&lng=3.40"), `"label":"Featured"`)
	})
	for _, path := range []string{"/", "/for-hotels", "/hotels/Lagos/Lagos", "/find?check_in=2030-01-01"} {
		body := getPage(t, ts.URL+path)
		if !strings.Contains(body, "Hotel alpha") || !strings.Contains(body, "Featured") || !strings.Contains(body, "</html>") || len(body) > 50000 {
			t.Fatal(path, len(body))
		}
	}
}
