package e2e

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"hms/internal/edge"
)

// The calendar shows guest names, so only the front desk and admins see it.
func TestCalendarAPI(t *testing.T) {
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
	today := admin.must("GET", "/api/v1/me", nil)["today"].(string)
	b := admin.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": today,
		"check_out": addDate(t, today, 2), "guest": map[string]any{"name": "Ngozi Eze", "phone": "08031112222"}})

	cal := admin.must("GET", "/api/v1/calendar", nil) // default: from today, 14 days
	stays := cal["stays"].([]any)
	if cal["from"] != today || cal["days"].(float64) != 14 || len(stays) != 1 || stays[0].(map[string]any)["ref"] != b["ref"] {
		t.Fatalf("calendar: %v", cal)
	}
	if status, _ := admin.call("GET", "/api/v1/calendar?from="+today+"&days=100", nil); status != http.StatusBadRequest {
		t.Fatalf("100 days: %d", status)
	}
	admin.must("POST", "/api/v1/staff", map[string]any{"username": "joy", "password": "joy-password", "role": "housekeeping"})
	joy := &client{t: t, base: web.URL}
	joy.token = joy.must("POST", "/api/v1/auth/login", map[string]string{"username": "joy", "password": "joy-password"})["token"].(string)
	if status, _ := joy.call("GET", "/api/v1/calendar", nil); status != http.StatusForbidden {
		t.Fatalf("housekeeping saw the calendar: %d", status)
	}
}

func addDate(t *testing.T, d string, n int) string {
	t.Helper()
	x, err := time.Parse("2006-01-02", d)
	if err != nil {
		t.Fatal(err)
	}
	return x.AddDate(0, 0, n).Format("2006-01-02")
}
