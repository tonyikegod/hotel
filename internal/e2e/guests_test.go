package e2e

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hms/internal/edge"
)

func TestGuestProfilesOverAPI(t *testing.T) {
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
	login := func(user, role string) *client {
		admin.must("POST", "/api/v1/staff", map[string]any{"username": user, "password": "pass-" + user, "role": role})
		c := &client{t: t, base: web.URL}
		c.token = c.must("POST", "/api/v1/auth/login", map[string]string{"username": user, "password": "pass-" + user})["token"].(string)
		return c
	}
	desk, bar := login("amaka", "frontdesk"), login("emeka", "pos")
	rt := admin.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000})
	r1 := admin.must("POST", "/api/v1/rooms", map[string]any{"number": "101", "room_type_id": rt["id"], "active": true})
	r2 := admin.must("POST", "/api/v1/rooms", map[string]any{"number": "102", "room_type_id": rt["id"], "active": true})
	today := admin.must("GET", "/api/v1/me", nil)["today"].(string)

	// First stay, then a second stay where the desk didn't spot her and made a
	// new record with the same phone number written differently.
	desk.must("POST", "/api/v1/bookings", map[string]any{"room_id": r1["id"], "check_in": today, "check_out": addDate(t, today, 1),
		"guest":        map[string]any{"name": "Ngozi Eze", "phone": "0803 111 2222"},
		"registration": map[string]any{"id_type": "nin", "id_number": "12345678901"}})
	dup := desk.must("POST", "/api/v1/bookings", map[string]any{"room_id": r2["id"], "check_in": addDate(t, today, 3), "check_out": addDate(t, today, 4),
		"guest": map[string]any{"name": "Mrs N. Eze", "phone": "+2348031112222"}})

	hits := desk.callList(t, "/api/v1/guests?q="+"0803111")
	if len(hits) != 2 {
		t.Fatalf("search by phone found %d guests: %v", len(hits), hits)
	}
	var keepID, dupID float64
	for _, h := range hits {
		g := h.(map[string]any)
		if g["name"] == "Ngozi Eze" {
			keepID = g["id"].(float64)
		} else {
			dupID = g["id"].(float64)
		}
	}
	keep := strconvF(keepID)
	p := desk.must("GET", "/api/v1/guests/"+keep, nil)
	if len(p["duplicates"].([]any)) != 1 || p["details"].(map[string]any)["id_number"] != "12345678901" {
		t.Fatalf("profile: %v", p)
	}

	// A third stay booked on her profile carries her ID over.
	b3 := desk.must("POST", "/api/v1/bookings", map[string]any{"room_id": r1["id"], "check_in": addDate(t, today, 7), "check_out": addDate(t, today, 8),
		"guest_id": keepID, "guest": map[string]any{"name": "Ngozi Eze", "phone": "08031112222", "email": "ngozi@example.com"}})
	reg := desk.must("GET", "/api/v1/bookings/"+b3["ref"].(string)+"/registration", nil)
	if reg["id_number"] != "12345678901" {
		t.Fatalf("returning guest lost her ID: %v", reg)
	}

	// Edits are audited without the ID number; bar staff can't see profiles.
	desk.must("POST", "/api/v1/guests/"+keep, map[string]any{"name": "Ngozi Eze", "phone": "08031112222", "email": "ngozi@example.com",
		"notes": "Prefers a quiet room", "details": map[string]any{"id_type": "nin", "id_number": "12345678901", "nationality": "Nigerian"}})
	if status, _ := bar.call("GET", "/api/v1/guests?q=ngozi", nil); status != http.StatusForbidden {
		t.Fatalf("bar staff searched guests: %d", status)
	}
	if status, _ := desk.call("POST", "/api/v1/guests/"+keep+"/merge", map[string]any{"from_id": dupID}); status != http.StatusForbidden {
		t.Fatalf("front desk merged guests: %d", status)
	}

	merged := admin.must("POST", "/api/v1/guests/"+keep+"/merge", map[string]any{"from_id": dupID})
	if merged["stays"].(float64) != 3 || len(merged["duplicates"].([]any)) != 0 || merged["notes"] != "Prefers a quiet room" {
		t.Fatalf("after merge: %v", merged)
	}
	if f := desk.must("GET", "/api/v1/bookings/"+dup["ref"].(string), nil); f["booking"].(map[string]any)["guest_id"].(float64) != keepID {
		t.Fatalf("merged booking still on the old guest: %v", f["booking"])
	}
	// The old record's link opens the guest it was merged into.
	if old := desk.must("GET", "/api/v1/guests/"+strconvF(dupID), nil); old["id"].(float64) != keepID {
		t.Fatalf("old record opened %v", old["id"])
	}
	if hits := desk.callList(t, "/api/v1/guests?q=eze"); len(hits) != 1 {
		t.Fatalf("merged record still listed: %v", hits)
	}

	audit := jsonText(admin.callList(t, "/api/v1/audit?limit=50"))
	if !strings.Contains(audit, "guest_updated") || !strings.Contains(audit, "guests_merged") {
		t.Fatalf("audit log: %s", audit)
	}
	if strings.Contains(audit, "12345678901") {
		t.Fatal("the guest's ID number was written to the audit log")
	}
}
