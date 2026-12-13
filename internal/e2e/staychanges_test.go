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

func TestStayChangesOverAPI(t *testing.T) {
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
	rt := admin.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000})
	r1 := admin.must("POST", "/api/v1/rooms", map[string]any{"number": "101", "room_type_id": rt["id"], "active": true})
	r2 := admin.must("POST", "/api/v1/rooms", map[string]any{"number": "102", "room_type_id": rt["id"], "active": true})
	today := admin.must("GET", "/api/v1/me", nil)["today"].(string)
	b := admin.must("POST", "/api/v1/bookings", map[string]any{"room_id": r1["id"], "check_in": today, "check_out": addDate(t, today, 2),
		"guest": map[string]any{"name": "Ngozi Eze", "phone": "08031112222"}, "check_in_now": true})
	ref := b["ref"].(string)
	path := "/api/v1/bookings/" + ref

	// Free rooms for a change include the booking's own room.
	free := admin.callList(t, "/api/v1/free-rooms?check_in="+today+"&check_out="+addDate(t, today, 3)+"&except="+ref)
	if len(free) != 2 {
		t.Fatalf("free rooms ignoring the booking itself: %v", free)
	}
	// Preview, then save: extend by a night and move to 102.
	pv := admin.must("POST", path+"/change", map[string]any{"check_out": addDate(t, today, 3), "room_id": r2["id"], "preview": true})
	if pv["new_total_kobo"].(float64) != 7500000 || pv["new_room"] != "102" {
		t.Fatalf("preview: %v", pv)
	}
	if f := admin.must("GET", path, nil); len(f["changes"].([]any)) != 0 {
		t.Fatal("preview saved a change")
	}
	admin.must("POST", path+"/change", map[string]any{"check_out": addDate(t, today, 3), "room_id": r2["id"], "reason": "AC broken"})
	f := admin.must("GET", path, nil)
	if f["room_kobo"].(float64) != 7500000 || len(f["changes"].([]any)) != 1 || f["booking"].(map[string]any)["room_number"] != "102" {
		t.Fatalf("after change: %v", f)
	}

	// Late check-out needs a fee set by an admin first.
	if status, out := admin.call("POST", path+"/late-checkout", nil); status != http.StatusBadRequest {
		t.Fatalf("late check-out without a fee: %d %v", status, out)
	}
	admin.must("POST", "/api/v1/settings/checkout", map[string]any{"checkout_time": "12:00", "late_fee_kobo": 1000000})
	if f = admin.must("POST", path+"/late-checkout", nil); f["charges_kobo"].(float64) != 1000000 {
		t.Fatalf("late fee: %v", f)
	}
	if status, _ := admin.call("POST", path+"/late-checkout", nil); status != http.StatusConflict {
		t.Fatal("late fee added twice")
	}

	// Housekeeping cannot change stays or check-out rules.
	admin.must("POST", "/api/v1/staff", map[string]any{"username": "joy", "password": "joy-password", "role": "housekeeping"})
	joy := &client{t: t, base: web.URL}
	joy.token = joy.must("POST", "/api/v1/auth/login", map[string]string{"username": "joy", "password": "joy-password"})["token"].(string)
	for _, p := range []string{path + "/change", path + "/late-checkout", "/api/v1/settings/checkout"} {
		if status, _ := joy.call("POST", p, map[string]any{}); status != http.StatusForbidden {
			t.Fatalf("housekeeping %s: %d", p, status)
		}
	}
	// The activity log says what changed and why.
	_, raw := admin.call("GET", "/api/v1/audit", nil)
	if txt := jsonText(raw); !strings.Contains(txt, "stay_changed") || !strings.Contains(txt, "room 101 → 102") ||
		!strings.Contains(txt, "AC broken") || !strings.Contains(txt, "late_checkout") {
		t.Fatalf("activity log: %s", txt)
	}
}

// callList is call for endpoints that answer with a JSON array.
func (c *client) callList(t *testing.T, path string) []any {
	t.Helper()
	_, out := c.call("GET", path, nil)
	var list []any
	if raw, ok := out["raw"].(string); ok {
		if err := jsonUnmarshal(raw, &list); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	return list
}

func jsonUnmarshal(s string, v any) error { return json.Unmarshal([]byte(s), v) }
