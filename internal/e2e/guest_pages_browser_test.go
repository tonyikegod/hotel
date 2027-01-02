//go:build uicheck

package e2e

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hms/internal/cloud"
	"hms/internal/guide"
	"hms/internal/guide/made"
)

// TestGuestPagesBrowser looks at every public page and every part of the
// owner's dashboard at seven sizes, light and dark (T249). HMS_SHOTS=folder
// keeps the pictures, HMS_AXE=axe.min.js adds the accessibility rules and
// HMS_SLOW_ROUNDS=5 times the pages on a slow phone.
func TestGuestPagesBrowser(t *testing.T) {
	t.Setenv("HMS_DIRECTORY", "1")
	dir := t.TempDir()
	g, err := guide.Open(filepath.Join(dir, "guide")) // filled before the server starts, as on a real one
	if err != nil {
		t.Fatal(err)
	}
	if err := made.Fill(g.DB, 11, 8000, guide.Key, nil); err != nil {
		t.Fatal(err)
	}
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	ts, _ := startCloudWith(t, dir, func(*cloud.Config) {})
	for _, slug := range []string{"garden", "lagoon"} {
		owner, staff, _ := cloudHotel(t, ts, slug)
		staff.must("POST", "/api/v1/taxes", map[string]any{"name": "VAT", "rate_bp": 750, "applies_to": "rooms", "active": true})
		owner.must("POST", "/owner/api/page", map[string]any{"description": "A quiet place near the market, with a garden and a small restaurant.", "amenities": "Free WiFi\nSwimming pool\nCar park\n24hrs light\nRestaurant"})
		uploadPhoto(t, owner, "kind=cover", phonePhoto(100, 100, false))
		suite := staff.must("POST", "/api/v1/room-types", map[string]any{"name": "Family Suite", "rate_kobo": 7500000, "sell_online": true, "capacity": 4})
		staff.must("POST", "/api/v1/rooms", map[string]any{"number": "202", "room_type_id": suite["id"], "active": true})
	}
	in, out := stayIn(4)
	eventually(t, "both hotels and the directory in search", func() bool {
		return strings.Count(getPage(t, ts.URL+"/find?check_in="+in+"&check_out="+out), `<article class="stay"`) == 2 && strings.Contains(getPage(t, ts.URL+"/find?q=hotels+in+Ikeja"), "/directory/hotel/")
	})
	args := []string{"../../tools/uicheck/guest_pages.py", ts.URL, in, out}
	if dir := os.Getenv("HMS_SHOTS"); dir != "" {
		args = append(args, dir)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 9*time.Minute)
	defer cancel()
	output, err := exec.CommandContext(ctx, "python3", args...).CombinedOutput()
	t.Logf("%s", output)
	if err != nil {
		t.Fatal("browser check:", err)
	}
}
