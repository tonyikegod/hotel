package e2e

import (
	"testing"
)

func TestComputerStatus(t *testing.T) {
	ts, _ := startCloud(t)
	pc := startEdge(t, t.TempDir(), ts.URL, signup(t, ts.URL, "computer", "edge"))
	desk := staffLogin(t, pc.http.URL, "admin", "admin-password")
	eventually(t, "contact shown", func() bool {
		out := desk.must("GET", "/api/v1/computer", nil)
		return out["running"] == true && out["online_booking_live"] == true && out["last_contact"] != "" && out["free_bytes"] != nil && out["last_dir"] == nil
	})
}
