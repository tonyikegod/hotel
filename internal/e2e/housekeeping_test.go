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

// T18 through the staff API on a real hotel PC: who may assign, start,
// finish and inspect, "my rooms", supplies off stock, the supply report,
// and the jobs reaching the VPS copy.
func TestHousekeepingTasksAPI(t *testing.T) {
	data := t.TempDir()
	cloudSrv, _, _ := startCloudAt(t, data, "")
	code := signup(t, cloudSrv.URL, "palmview", "edge")
	pc := startEdge(t, t.TempDir(), cloudSrv.URL, code)
	admin := login(t, pc.http.URL, "admin", "admin-password")

	rt := admin.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000})
	var roomIDs []any
	for _, n := range []string{"101", "102"} {
		roomIDs = append(roomIDs, admin.must("POST", "/api/v1/rooms", map[string]any{"number": n, "room_type_id": rt["id"], "active": true})["id"])
	}
	staff := map[string]float64{}
	for user, role := range map[string]string{"bisi": "housekeeping", "chika": "housekeeping", "amaka": "frontdesk"} {
		admin.must("POST", "/api/v1/staff", map[string]any{"username": user, "full_name": user, "password": "pass-" + user + "-12", "role": role})
	}
	for _, s := range admin.callList(t, "/api/v1/hk/staff") {
		p := s.(map[string]any)
		staff[p["name"].(string)] = p["id"].(float64)
	}
	bisi := login(t, pc.http.URL, "bisi", "pass-bisi-12")
	chika := login(t, pc.http.URL, "chika", "pass-chika-12")
	amaka := login(t, pc.http.URL, "amaka", "pass-amaka-12")

	soap := admin.must("POST", "/api/v1/stock", map[string]any{"name": "Soap", "unit": "pcs", "cost_kobo": 20000, "active": true})
	admin.must("POST", fmt.Sprintf("/api/v1/stock/%v/move", soap["id"]), map[string]any{"kind": "receive", "qty": 40})
	if st, _ := amaka.call("POST", "/api/v1/hk/amenities", map[string]any{"room_type_id": rt["id"], "items": []any{}}); st != http.StatusForbidden {
		t.Fatalf("front desk set the standard: %d", st)
	}
	admin.must("POST", "/api/v1/hk/amenities", map[string]any{"room_type_id": rt["id"],
		"items": []any{map[string]any{"stock_item_id": soap["id"], "qty": 2}}})

	// Housekeepers can't assign; the front desk can.
	if st, _ := bisi.call("POST", "/api/v1/hk/assign", map[string]any{"room_ids": roomIDs, "staff_id": staff["bisi"]}); st != http.StatusForbidden {
		t.Fatalf("housekeeper assigned rooms: %d", st)
	}
	amaka.mustList(t, "POST", "/api/v1/hk/assign", map[string]any{"room_ids": roomIDs[:1], "staff_id": staff["bisi"]})
	amaka.mustList(t, "POST", "/api/v1/hk/assign", map[string]any{"room_ids": roomIDs[1:], "staff_id": staff["chika"]})

	// My rooms: each housekeeper sees only their own, whatever they ask for.
	mine := bisi.callList(t, fmt.Sprintf("/api/v1/hk/tasks?staff_id=%v", staff["chika"]))
	if len(mine) != 1 || mine[0].(map[string]any)["room_number"] != "101" {
		t.Fatalf("Bisi's rooms: %v", mine)
	}
	if all := amaka.callList(t, "/api/v1/hk/tasks"); len(all) != 2 {
		t.Fatalf("supervisor sees %d rooms", len(all))
	}
	task := fmt.Sprint(mine[0].(map[string]any)["id"])

	if st, _ := chika.call("POST", "/api/v1/hk/tasks/"+task+"/start", nil); st != http.StatusForbidden {
		t.Fatalf("Chika started Bisi's room: %d", st)
	}
	bisi.must("POST", "/api/v1/hk/tasks/"+task+"/start", nil)
	done := bisi.must("POST", "/api/v1/hk/tasks/"+task+"/done", map[string]any{
		"supplies": []any{map[string]any{"stock_item_id": soap["id"], "qty": 2}}, "note": "Towel torn"})
	if done["status"] != "done" {
		t.Fatalf("done: %v", done)
	}
	if st := admin.must("GET", fmt.Sprintf("/api/v1/stock/%v/moves", soap["id"]), nil); st == nil {
		t.Fatal("no stock moves")
	}

	// Inspection: not by housekeepers (not even by marking the room by hand).
	if st, _ := chika.call("POST", "/api/v1/hk/tasks/"+task+"/inspect", map[string]any{"pass": true}); st != http.StatusForbidden {
		t.Fatalf("housekeeper inspected: %d", st)
	}
	if st, _ := bisi.call("POST", fmt.Sprintf("/api/v1/rooms/%v/housekeeping", roomIDs[0]), map[string]any{"status": "inspected"}); st != http.StatusForbidden {
		t.Fatalf("housekeeper marked a room inspected by hand: %d", st)
	}
	bisi.must("POST", fmt.Sprintf("/api/v1/rooms/%v/housekeeping", roomIDs[1]), map[string]any{"status": "cleaning"})
	if st, body := amaka.call("POST", "/api/v1/hk/tasks/"+task+"/inspect", map[string]any{"pass": false}); st != http.StatusBadRequest {
		t.Fatalf("sent back with no reason: %d %v", st, body)
	}
	insp := amaka.must("POST", "/api/v1/hk/tasks/"+task+"/inspect", map[string]any{"pass": true, "note": "Good"})
	if insp["status"] != "inspected" || insp["inspected_by"] != "amaka" {
		t.Fatalf("inspected: %v", insp)
	}
	board := admin.callList(t, "/api/v1/board")
	if board[0].(map[string]any)["hk_status"] != "inspected" || board[1].(map[string]any)["hk_status"] != "cleaning" {
		t.Fatalf("board: %v", board)
	}

	// The supply report: front desk yes, housekeepers no.
	if st, _ := bisi.call("GET", "/api/v1/reports/supplies", nil); st != http.StatusForbidden {
		t.Fatalf("housekeeper read the supply report: %d", st)
	}
	rep := amaka.must("GET", "/api/v1/reports/supplies?by=staff", nil)
	if rep["total_kobo"] != float64(40000) || len(rep["lines"].([]any)) != 1 {
		t.Fatalf("report: %v", rep)
	}
	audit := admin.callList(t, "/api/v1/audit")
	found := map[string]bool{}
	for _, e := range audit {
		found[e.(map[string]any)["action"].(string)] = true
	}
	if !found["hk_assigned"] || !found["hk_inspected"] || !found["amenities_set"] {
		t.Fatalf("activity log: %v", found)
	}

	// The jobs and supplies reach the VPS copy.
	eventually(t, "changes uploaded", func() bool {
		st := admin.must("GET", "/api/v1/status", nil)
		return st["online"] == true && st["changes_waiting_upload"] == float64(0)
	})
	files, _ := filepath.Glob(filepath.Join(data, "tenants", "*.db"))
	if len(files) != 1 {
		t.Fatalf("VPS copies: %v", files)
	}
	vps, err := hotel.Open(files[0])
	if err != nil {
		t.Fatal(err)
	}
	defer vps.Close()
	ctx := context.Background()
	a, _ := pc.srv.Hotel.ListHKTasks(ctx, "", 0)
	b, _ := vps.ListHKTasks(ctx, a[0].Date, 0)
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("VPS copy differs:\n%+v\n%+v", a, b)
	}
}

// mustList calls an endpoint that answers with a list.
func (c *client) mustList(t *testing.T, method, path string, body any) []any {
	t.Helper()
	status, out := c.call(method, path, body)
	if status != http.StatusOK {
		t.Fatalf("%s %s: %d %v", method, path, status, out)
	}
	var list []any
	if err := jsonUnmarshal(out["raw"].(string), &list); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return list
}
