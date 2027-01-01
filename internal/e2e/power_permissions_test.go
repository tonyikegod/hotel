package e2e

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"hms/internal/hotel"
	"hms/internal/tuya"
)

func TestPowerOverridePermissionRevokedOnExistingSession(t *testing.T) {
	ctx := context.Background()
	plug, err := tuya.StartFake("power-permission", "0123456789abcdef", "3.5")
	if err != nil {
		t.Fatal(err)
	}
	defer plug.Close()
	pc := startPowerPC(t, t.TempDir(), plug.Port)
	admin := login(t, pc.web.URL, "admin", "admin-password")
	d, err := pc.srv.Hotel.SavePowerDevice(ctx, hotel.PowerDevice{Name: "Test device", DeviceID: "power-permission", LocalKey: "0123456789abcdef", IP: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	staffID, err := pc.srv.Hotel.CreateStaff(ctx, "manager", "manager-password", "frontdesk")
	if err != nil {
		t.Fatal(err)
	}
	manager := login(t, pc.web.URL, "manager", "manager-password")
	path := fmt.Sprintf("/api/v1/power/%d/switch", d.ID)
	body := map[string]any{"on": true, "reason": "test override"}
	if status, _ := manager.call("POST", path, body); status != http.StatusForbidden {
		t.Fatalf("ungranted override: %d", status)
	}
	if plug.On("1") {
		t.Fatal("unauthorized device power changed")
	}
	st, err := pc.srv.Hotel.GetStaff(ctx, staffID)
	if err != nil {
		t.Fatal(err)
	}
	perms := append(st.Perms, hotel.PermPowerOverride)
	admin.must("POST", fmt.Sprintf("/api/v1/staff/%d/permissions", st.ID), map[string]any{"perms": perms})
	if status, _ := manager.call("POST", path, map[string]any{"on": true}); status != http.StatusBadRequest {
		t.Fatalf("reasonless override: %d", status)
	}
	manager.must("POST", path, body)
	if !plug.On("1") {
		t.Fatal("granted override did not power device")
	}
	audit := admin.must("GET", "/api/v1/audit", nil)["raw"].(string)
	if !strings.Contains(audit, "power_override") || !strings.Contains(audit, "test override") || !strings.Contains(audit, "manager") {
		t.Fatal("missing authenticated audit record")
	}
	admin.must("POST", fmt.Sprintf("/api/v1/staff/%d/permissions", st.ID), map[string]any{"perms": nil})
	for _, attempt := range []struct {
		path string
		body any
	}{
		{path, map[string]any{"on": false, "reason": "after revocation"}},
		{"/api/v1/power/bulk", map[string]any{"ids": []int64{d.ID}, "on": false, "reason": "after revocation"}},
		{"/api/v1/power/rooms/1/off", map[string]any{"reason": "after revocation"}},
	} {
		if status, _ := manager.call("POST", attempt.path, attempt.body); status != http.StatusForbidden {
			t.Fatalf("revoked override via %s: %d", attempt.path, status)
		}
	}
	if !plug.On("1") {
		t.Fatal("revoked session changed power")
	}
}
