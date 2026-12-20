package e2e

import (
	"fmt"
	"os"
	"testing"
	"time"
)

// TestOwnerDemoServer is not a check: it starts a cloud server with the test
// fakes (no real SMS, payments or email), signs up the demo hotel "demo" and
// fills it through the staff API, so the owner dashboard can be opened in a
// browser (T96). It runs only when HMS_OWNER_DEMO names a file: the address
// and login are written there, and the server stops when the file is
// deleted or after 20 minutes. Nothing here is in the hms program itself, so
// there is no way round sign-in in production.
//
//	HMS_OWNER_DEMO=/tmp/owner-demo.txt go test -run TestOwnerDemoServer -timeout 30m ./internal/e2e/
func TestOwnerDemoServer(t *testing.T) {
	out := os.Getenv("HMS_OWNER_DEMO")
	if out == "" {
		t.Skip("set HMS_OWNER_DEMO to a file name to start the owner demo")
	}
	ts, _ := startCloud(t)
	signup(t, ts.URL, "demo", "cloud")
	base := ts.URL + "/h/demo/staff"
	admin := staffLogin(t, base, "admin", "owner-password")
	me := admin.must("GET", "/api/v1/me", nil)
	today := me["today"].(string)
	adminID := me["staff"].(map[string]any)["id"]
	_ = adminID
	std := admin.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000, "capacity": 2})
	exe := admin.must("POST", "/api/v1/room-types", map[string]any{"name": "Executive", "rate_kobo": 4500000, "capacity": 2})
	var rooms []any
	for i := range 10 {
		rt := std
		if i >= 7 {
			rt = exe
		}
		rooms = append(rooms, admin.must("POST", "/api/v1/rooms", map[string]any{"number": fmt.Sprint(101 + i), "room_type_id": rt["id"], "active": true})["id"])
	}
	admin.must("POST", "/api/v1/shifts", map[string]any{"float_kobo": 2000000})
	guests := []string{"Kemi Adebayo", "Tunde Bakare", "Ngozi Okafor", "Musa Ibrahim", "Ada Eze", "Femi Johnson"}
	for i, g := range guests {
		b := admin.must("POST", "/api/v1/bookings", map[string]any{"room_id": rooms[i+2], "check_in": today, "check_out": addDate(t, today, 1+i%3),
			"check_in_now": true, "guest": map[string]any{"name": g, "phone": fmt.Sprintf("0803111%04d", i)}})
		if paid := []int{2500000, 5000000, 0, 1000000, 9000000, 4500000}[i]; paid > 0 {
			admin.must("POST", "/api/v1/bookings/"+b["ref"].(string)+"/folio", map[string]any{"kind": "payment", "method": []string{"cash", "pos", "transfer"}[i%3],
				"amount_kobo": paid, "request_id": fmt.Sprintf("demo-%d", i)})
		}
	}
	admin.must("POST", "/api/v1/expenses", map[string]any{"date": today, "category": "Fuel", "description": "Diesel for the generator", "amount_kobo": 4500000, "method": "cash"})
	admin.must("POST", "/api/v1/expenses", map[string]any{"date": today, "category": "Supplies", "description": "Toiletries", "amount_kobo": 1250000, "method": "cash"})
	fault := admin.must("POST", "/api/v1/maintenance", map[string]any{"area": "Room 104", "title": "Air conditioner not cooling", "priority": "urgent"})
	_ = fault
	if err := os.WriteFile(out, []byte(fmt.Sprintf("url=%s/owner/\nlogin=demo@example.com\npassword=owner-password\nstaff=%s\n", ts.URL, base)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("owner demo at %s/owner/ (demo@example.com / owner-password)", ts.URL)
	for end := time.Now().Add(20 * time.Minute); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
		if _, err := os.Stat(out); err != nil {
			return
		}
	}
}
