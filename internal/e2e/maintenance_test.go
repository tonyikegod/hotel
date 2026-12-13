package e2e

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"reflect"
	"testing"

	"hms/internal/hotel"
)

// T19 through the staff API on a real hotel PC: anyone reports, the front
// desk gives the job out, the person given it does it, the room goes out of
// order and comes back, costs stay with managers, and it reaches the VPS.
func TestMaintenanceAPI(t *testing.T) {
	data := t.TempDir()
	cloudSrv, _, _ := startCloudAt(t, data, "")
	code := signup(t, cloudSrv.URL, "palmview", "edge")
	pc := startEdge(t, t.TempDir(), cloudSrv.URL, code)
	admin := login(t, pc.http.URL, "admin", "admin-password")
	rt := admin.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000, "sell_online": true})
	room := admin.must("POST", "/api/v1/rooms", map[string]any{"number": "101", "room_type_id": rt["id"], "active": true})
	for user, role := range map[string]string{"bisi": "housekeeping", "tunde": "pos", "musa": "store", "amaka": "frontdesk"} {
		admin.must("POST", "/api/v1/staff", map[string]any{"username": user, "full_name": user, "password": "pass-" + user + "-12", "role": role})
	}
	bisi := login(t, pc.http.URL, "bisi", "pass-bisi-12")
	tunde := login(t, pc.http.URL, "tunde", "pass-tunde-12")
	musa := login(t, pc.http.URL, "musa", "pass-musa-12")
	amaka := login(t, pc.http.URL, "amaka", "pass-amaka-12")
	staff := map[string]any{}
	for _, s := range amaka.callList(t, "/api/v1/hk/staff") {
		p := s.(map[string]any)
		staff[p["name"].(string)] = p["id"]
	}

	// The barman can report (rooms are listed for him) but not close a room.
	places := tunde.must("GET", "/api/v1/maintenance/places", nil)
	if rs := places["rooms"].([]any); len(rs) != 1 || rs[0].(map[string]any)["number"] != "101" {
		t.Fatalf("places: %v", places)
	}
	if st, _ := tunde.call("POST", "/api/v1/maintenance", map[string]any{"room_id": room["id"], "title": "Door lock stuck", "out_of_order": true}); st != http.StatusForbidden {
		t.Fatalf("barman closed a room: %d", st)
	}
	tunde.must("POST", "/api/v1/maintenance", map[string]any{"area": "Bar", "title": "Fridge not cold", "priority": "high"})
	if a := tunde.must("GET", "/api/v1/maintenance/places", nil)["areas"].([]any); len(a) != 1 || a[0] != "Bar" {
		t.Fatalf("areas: %v", a)
	}

	// Housekeeping reports a leak and takes 101 out of order: it stops selling online.
	f := bisi.must("POST", "/api/v1/maintenance", map[string]any{"room_id": room["id"], "title": "Pipe leaking", "priority": "urgent", "out_of_order": true})
	id := fmt.Sprint(f["id"])
	if f["out_of_order"] != true || f["status"] != "open" {
		t.Fatalf("reported: %v", f)
	}
	if b := admin.callList(t, "/api/v1/board"); b[0].(map[string]any)["hk_status"] != "out_of_order" {
		t.Fatalf("board: %v", b[0])
	}

	// Only managers give jobs out; then only Musa (or a manager) works on it.
	if st, _ := bisi.call("POST", "/api/v1/maintenance/"+id+"/assign", map[string]any{"staff_id": staff["musa"]}); st != http.StatusForbidden {
		t.Fatalf("housekeeper gave out a job: %d", st)
	}
	amaka.must("POST", "/api/v1/maintenance/"+id+"/assign", map[string]any{"staff_id": staff["musa"]})
	if st, _ := tunde.call("POST", "/api/v1/maintenance/"+id+"/start", nil); st != http.StatusForbidden {
		t.Fatalf("barman started Musa's job: %d", st)
	}
	musa.must("POST", "/api/v1/maintenance/"+id+"/start", nil)
	if st, _ := musa.call("POST", "/api/v1/maintenance/"+id+"/cancel", map[string]any{"reason": "x"}); st != http.StatusForbidden {
		t.Fatalf("storekeeper cancelled: %d", st)
	}
	done := musa.must("POST", "/api/v1/maintenance/"+id+"/done", map[string]any{"resolution": "New seal", "cost_kobo": 850000})
	if done["status"] != "done" || done["cost_kobo"] != float64(0) { // the cost is saved but not shown to him
		t.Fatalf("done: %v", done)
	}
	closed := amaka.callList(t, "/api/v1/maintenance?show=closed")
	if len(closed) != 1 || closed[0].(map[string]any)["cost_kobo"] != float64(850000) {
		t.Fatalf("manager's view: %v", closed)
	}
	if b := admin.callList(t, "/api/v1/board"); b[0].(map[string]any)["hk_status"] != "dirty" {
		t.Fatalf("room after the repair: %v", b[0])
	}

	// The report: managers only.
	if st, _ := bisi.call("GET", "/api/v1/reports/maintenance", nil); st != http.StatusForbidden {
		t.Fatalf("housekeeper read the report: %d", st)
	}
	rep := amaka.must("GET", "/api/v1/reports/maintenance", nil)
	if rep["reported"] != float64(2) || rep["done"] != float64(1) || rep["still_open"] != float64(1) || rep["cost_kobo"] != float64(850000) {
		t.Fatalf("report: %v", rep)
	}
	found := map[string]bool{}
	for _, e := range admin.callList(t, "/api/v1/audit") {
		found[e.(map[string]any)["action"].(string)] = true
	}
	if !found["fault_reported"] || !found["fault_assigned"] || !found["fault_done"] {
		t.Fatalf("activity log: %v", found)
	}

	// On the VPS copy.
	eventually(t, "changes uploaded", func() bool {
		st := admin.must("GET", "/api/v1/status", nil)
		return st["online"] == true && st["changes_waiting_upload"] == float64(0)
	})
	files, _ := filepath.Glob(filepath.Join(data, "tenants", "*.db"))
	vps, err := hotel.Open(files[0])
	if err != nil {
		t.Fatal(err)
	}
	defer vps.Close()
	ctx := context.Background()
	a, _ := pc.srv.Hotel.ListFaults(ctx, "closed", 0)
	b, _ := vps.ListFaults(ctx, "closed", 0)
	if !reflect.DeepEqual(a, b) || len(a) != 1 {
		t.Fatalf("VPS copy differs:\n%+v\n%+v", a, b)
	}
}
