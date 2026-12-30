//go:build uicheck

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hms/internal/cloud"
	"hms/internal/store"
)

// TestGuestTrustBrowser walks through what guests and staff see of T192 to
// T195 at eleven sizes, with a keyboard and with JavaScript off. HMS_AXE is
// the path of axe.min.js, for the accessibility rules a program can check.
func TestGuestTrustBrowser(t *testing.T) {
	box, dir := newSMSBox(t), t.TempDir()
	if _, _, err := cloud.CreateAdminAccount(context.Background(), dir, adminEmail, adminPassword); err != nil {
		t.Fatal(err)
	}
	ts, _ := startCloudWith(t, dir, func(c *cloud.Config) {
		c.SMS = &cloud.Termii{APIKey: "TK", Sender: "ghms", Channel: "dnd", BaseURL: box.srv.URL}
		c.ReviewAppeals = true
	})
	owner, staff, rt := cloudHotel(t, ts, "garden")
	other, _, _ := cloudHotel(t, ts, "lagoon")
	for _, o := range []*client{owner, other} {
		o.must("POST", "/owner/api/page", map[string]any{"description": "A quiet place.", "amenities": "Free WiFi\nSwimming pool\nCar park"})
		uploadPhoto(t, o, "kind=cover", phonePhoto(100, 100, false))
	}
	for code, answer := range map[string]string{"power": "yes", "breakfast": "paid", "lift": "no", "step_free": "yes", "pool": "no"} {
		owner.must("POST", "/owner/api/facts", map[string]any{"code": code, "answer": answer, "note": "Ask at the front desk for the times"})
	}
	owner.must("POST", "/owner/api/questions", map[string]any{"question": "Can I hold a small naming ceremony in the garden on a Saturday?", "answer": "Yes, for up to forty people. Please call us two weeks before."})
	ref, page := helpStay(t, box, ts.URL, owner, "garden", rt, "req-1", "Oluwatobiloba Adebayo-Okonkwo")
	for i, words := range []string{"Can I come at 9am?\nMy bus arrives early.", strings.Repeat("Areallylongword", 30)} {
		if postHelp(t, ts.URL+page+"/help", url.Values{"about": {"arrival"}, "words": {words}, "once": {fmt.Sprint("guest-ask-", i)}}) != http.StatusSeeOther {
			t.Fatal("asking")
		}
	}
	staff.must("POST", "/api/v1/staff", map[string]any{"username": "desk", "full_name": "Ngozi Eze", "password": "desk-password", "role": "frontdesk"})
	db, err := store.Open(filepath.Join(dir, "control.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for i := range 24 {
		if _, err := db.Exec(`INSERT INTO stay_reviews(tenant_id,booking_ref,created_at,rating,comment,submitted_at,clean,staff,stayed) VALUES(1,?,'x',?,?,?,4,5,'2026-12')`, fmt.Sprint("R", i), 1+i%5,
			"The light stayed on all night. Hot water in the morning. Staff were polite", time.Now().UTC().Add(-time.Duration(i)*time.Hour).Format(time.RFC3339)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO stay_reviews(tenant_id,booking_ref,created_at,rating,comment,submitted_at,removed) VALUES(1,?,'x',1,'Bad','2026-12-01T00:00:00Z',1)`, ref); err != nil {
		t.Fatal(err)
	}
	in, out := stayIn(4)
	eventually(t, "both hotels in search", func() bool {
		return strings.Count(getPage(t, ts.URL+"/find?check_in="+in+"&check_out="+out), `name="h"`) == 2
	})
	cmd := exec.CommandContext(t.Context(), "python3", "../../tools/uicheck/guest_trust.py", ts.URL, page, in, out, os.Getenv("HMS_SHOTS"))
	output, err := cmd.CombinedOutput()
	t.Logf("%s", output)
	if err != nil {
		t.Fatal("browser check:", err)
	}
}
