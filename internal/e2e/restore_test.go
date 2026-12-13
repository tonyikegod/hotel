package e2e

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"hms/internal/edge"
)

func TestReplaceDeadHotelPC(t *testing.T) {
	ts, _ := startCloud(t)
	code := signup(t, ts.URL, "harbourview", "edge")
	oldPC := startEdge(t, t.TempDir(), ts.URL, code)

	// A working day on the old PC: rooms, a guest with a bill, a bar sale
	// charged to the room, and stock.
	desk := &client{t: t, base: oldPC.http.URL}
	desk.token = desk.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "admin-password"})["token"].(string)
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000, "sell_online": true})
	room := desk.must("POST", "/api/v1/rooms", map[string]any{"number": "12", "room_type_id": rt["id"], "active": true})
	today := time.Now().Format("2006-01-02")
	b := desk.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": today,
		"check_out": time.Now().AddDate(0, 0, 2).Format("2006-01-02"), "guest": map[string]string{"name": "Ifeoma Nwankwo", "phone": "+2348011112222"},
		"check_in_now": true, "deposit_kobo": 1000000, "deposit_method": "cash"})
	beer := desk.must("POST", "/api/v1/stock", map[string]any{"name": "Star lager", "unit": "bottle", "reorder_level": 6, "active": true})
	desk.must("POST", "/api/v1/stock/"+jsonID(beer)+"/move", map[string]any{"kind": "receive", "qty": 24, "note": "Delivery"})
	bar := desk.must("POST", "/api/v1/outlets", map[string]any{"name": "Bar", "active": true})
	star := desk.must("POST", "/api/v1/menu", map[string]any{"outlet_id": bar["id"], "name": "Star", "price_kobo": 150000,
		"stock_item_id": beer["id"], "stock_qty": 1, "active": true})
	o := desk.must("POST", "/api/v1/orders", map[string]any{"outlet_id": bar["id"], "label": "Pool"})
	desk.must("POST", "/api/v1/orders/"+o["ref"].(string)+"/items", map[string]any{"menu_item_id": star["id"], "qty": 3})
	desk.must("POST", "/api/v1/orders/"+o["ref"].(string)+"/charge", map[string]any{"booking_ref": b["ref"]})
	before := desk.must("GET", "/api/v1/bookings/"+b["ref"].(string), nil)

	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "harbourview@example.com", "password": "owner-password"})["token"].(string)
	eventually(t, "VPS copy up to date", func() bool {
		st := desk.must("GET", "/api/v1/status", nil)
		return st["changes_waiting_upload"] == float64(0) && st["online"] == true
	})

	ack, err := oldPC.srv.Hotel.LastChangeSeq(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if n, e := oldPC.srv.Hotel.CompactChanges(context.Background(), ack); e != nil || n != 0 {
		t.Fatalf("recent changes removed: %d %v", n, e)
	}
	// The old PC dies.
	oldPC.stop()

	// Restoring needs an empty folder.
	newCode := owner.must("POST", "/owner/api/pairing-code", nil)["code"].(string)
	usedDir := t.TempDir()
	busy := startEdge(t, usedDir, "", "")
	bc := &client{t: t, base: busy.http.URL}
	bc.token = bc.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "admin-password"})["token"].(string)
	bc.must("POST", "/api/v1/room-types", map[string]any{"name": "Junk", "rate_kobo": 1})
	busy.stop()
	if _, err := edge.New(context.Background(), edge.Config{DataDir: usedDir, CloudURL: ts.URL, PairCode: newCode, Restore: true,
		PollWait: pollWait}); err == nil || !strings.Contains(err.Error(), "empty data folder") {
		t.Fatalf("restore into a used folder should fail, got %v", err)
	}

	// New PC, new code, restored from the VPS copy.
	newCode = owner.must("POST", "/owner/api/pairing-code", nil)["code"].(string)
	ctx, cancel := context.WithCancel(context.Background())
	newSrv, err := edge.New(ctx, edge.Config{DataDir: t.TempDir(), CloudURL: ts.URL, PairCode: newCode, Restore: true,
		AdminPassword: "new-admin-pass", PollWait: pollWait, Client: &http.Client{Timeout: 5 * time.Second}})
	if err != nil {
		t.Fatal(err)
	}
	newSrv.Start(ctx)
	newHTTP := httptest.NewServer(newSrv)
	t.Cleanup(func() { cancel(); newHTTP.Close(); newSrv.Close() })

	nd := &client{t: t, base: newHTTP.URL}
	nd.token = nd.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "new-admin-pass"})["token"].(string)
	after := nd.must("GET", "/api/v1/bookings/"+b["ref"].(string), nil)
	if after["balance_kobo"] != before["balance_kobo"] || len(after["lines"].([]any)) != len(before["lines"].([]any)) {
		t.Fatalf("bill not restored:\nbefore %v\nafter  %v", before, after)
	}
	stock := nd.must("GET", "/api/v1/stock", nil)["raw"].(string)
	if !strings.Contains(stock, `"on_hand":21`) {
		t.Fatalf("stock not restored: %s", stock)
	}

	// Work continues on the new PC and reaches the VPS (no "cloud ahead" error).
	nd.must("POST", "/api/v1/bookings/"+b["ref"].(string)+"/folio", map[string]any{"kind": "payment", "method": "pos", "amount_kobo": 1000})
	eventually(t, "new PC syncing", func() bool {
		st := nd.must("GET", "/api/v1/status", nil)
		return st["online"] == true && st["link_error"] == "" && st["changes_waiting_upload"] == float64(0)
	})
	_, list := owner.call("GET", "/owner/api/report", nil)
	if list["payments"].(map[string]any)["pos"] != float64(1000) {
		t.Fatalf("payment made on new PC not in owner report: %v", list["payments"])
	}
}

func jsonID(m map[string]any) string { return strconvF(m["id"].(float64)) }

func strconvF(f float64) string { return strconv.FormatFloat(f, 'f', 0, 64) }
