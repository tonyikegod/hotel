package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hms/internal/edge"
)

// Guest ID numbers are personal data: only the front desk and admins may
// read them, the audit log never holds them, and check-in waits for the
// details the hotel requires.
func TestGuestRegistrationOverAPI(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv, err := edge.New(ctx, edge.Config{DataDir: t.TempDir(), AdminPassword: "admin-password"})
	if err != nil {
		t.Fatal(err)
	}
	srv.Start(ctx)
	web := httptest.NewServer(srv)
	defer web.Close()
	defer srv.Close()

	admin := &client{t: t, base: web.URL}
	admin.token = admin.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "admin-password"})["token"].(string)
	rt := admin.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2000000})
	room := admin.must("POST", "/api/v1/rooms", map[string]any{"number": "101", "room_type_id": rt["id"], "active": true})

	login := func(user, role string) *client {
		admin.must("POST", "/api/v1/staff", map[string]any{"username": user, "password": "pass-" + user, "role": role})
		c := &client{t: t, base: web.URL}
		c.token = c.must("POST", "/api/v1/auth/login", map[string]string{"username": user, "password": "pass-" + user})["token"].(string)
		return c
	}
	desk, maid, bar := login("amaka", "frontdesk"), login("joy", "housekeeping"), login("emeka", "pos")

	// Only an admin sets the rules.
	rules := map[string]any{"required": []string{"id_type", "id_number", "nationality"}}
	if status, _ := desk.call("POST", "/api/v1/settings/registration", rules); status != http.StatusForbidden {
		t.Fatalf("front desk changed the check-in rules: %d", status)
	}
	admin.must("POST", "/api/v1/settings/registration", rules)

	b := desk.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": lagosToday(),
		"check_out": addDate(t, lagosToday(), 2), "guest": map[string]any{"name": "Ngozi Eze", "phone": "08031112222"}})
	ref := b["ref"].(string)

	// Check-in is refused with a clear message until the details are in.
	status, out := desk.call("POST", "/api/v1/bookings/"+ref+"/check-in", map[string]any{})
	if status != http.StatusConflict || out["code"] != "registration_incomplete" ||
		!strings.Contains(out["error"].(string), "ID type, ID number, Nationality") {
		t.Fatalf("check-in without details: %d %v", status, out)
	}
	desk.must("POST", "/api/v1/bookings/"+ref+"/registration", map[string]any{"id_type": "nin", "id_number": "12345678901",
		"nationality": "Nigerian", "address": "5 Marina Road, Lagos", "adults": 2})
	reg := desk.must("GET", "/api/v1/bookings/"+ref+"/registration", nil)
	if reg["id_number"] != "12345678901" || reg["adults"].(float64) != 2 {
		t.Fatalf("registration read back: %v", reg)
	}

	// Housekeeping and bar staff cannot read ID numbers or the register.
	for _, c := range []*client{maid, bar} {
		for _, path := range []string{"/api/v1/bookings/" + ref + "/registration", "/api/v1/register?from=2030-01-01&to=2030-01-31"} {
			if status, _ := c.call("GET", path, nil); status != http.StatusForbidden {
				t.Fatalf("%s got %d for %s", c.token[:8], status, path)
			}
		}
	}
	// The booking itself never carries the ID number.
	folio := desk.must("GET", "/api/v1/bookings/"+ref, nil)
	if strings.Contains(jsonText(folio), "12345678901") {
		t.Fatalf("booking JSON leaks the ID number: %v", folio)
	}
	// The activity log, which is copied to the VPS, records who saved the
	// details but never the ID number itself.
	_, logRaw := admin.call("GET", "/api/v1/audit", nil)
	if txt := jsonText(logRaw); !strings.Contains(txt, "registration_saved") || strings.Contains(txt, "12345678901") {
		t.Fatalf("activity log: %s", txt)
	}
	// With the details in, check-in goes through.
	desk.must("POST", "/api/v1/bookings/"+ref+"/check-in", map[string]any{})
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
