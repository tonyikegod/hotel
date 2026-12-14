package e2e

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hms/internal/edge"
)

// T64: the front desk tries to check in a guest whose booking starts
// tomorrow. The staff app gets a clear refusal it can show (not "something
// went wrong"), and moving the arrival to today makes it work.
func TestCheckInBeforeArrivalSaysWhatToDo(t *testing.T) {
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
	desk := staffLogin(t, web.URL, "admin", "admin-password")
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000})
	room := desk.must("POST", "/api/v1/rooms", map[string]any{"number": "101", "room_type_id": rt["id"], "active": true})
	tomorrow := addDate(t, lagosToday(), 1)
	b := desk.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": tomorrow,
		"check_out": addDate(t, lagosToday(), 2), "guest": map[string]any{"name": "Ngozi Eze", "phone": "08031112222"}})
	ref := b["ref"].(string)

	status, out := desk.call("POST", "/api/v1/bookings/"+ref+"/check-in", map[string]any{})
	if status != http.StatusConflict || out["code"] != "too_early" || !strings.Contains(out["error"].(string), "change the arrival date to today") {
		t.Fatalf("early check-in: %d %v", status, out)
	}
	desk.must("POST", "/api/v1/bookings/"+ref+"/change", map[string]any{"check_in": lagosToday()})
	desk.must("POST", "/api/v1/bookings/"+ref+"/check-in", map[string]any{})
}
