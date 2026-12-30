package e2e

import (
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// A hotel PC and the platform are rarely the same version: the platform
// updates first, and may be put back. HMS_OTHER_BIN is an hms program of
// another version; it runs the hotel here, against this version's platform:
//
//	HMS_OTHER_BIN=/tmp/hms-old go test -run TestMixedVersions -v ./internal/e2e
//
// HMS_NEXT_BIN, if set, is the program it is restarted with on the same
// data: an update, or an older one after a rollback.
//
// To check the other direction, put this file in a checkout of the older
// version and give it the newer program.
func TestMixedVersions(t *testing.T) {
	other := os.Getenv("HMS_OTHER_BIN")
	if other == "" {
		t.Skip("set HMS_OTHER_BIN to an hms program of another version")
	}
	ts, _ := startCloud(t)
	code := signup(t, ts.URL, "mixed", "edge")
	data := t.TempDir()
	run := func(args ...string) (*client, func()) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := l.Addr().String()
		l.Close()
		log, err := os.Create(filepath.Join(t.TempDir(), "hotel.log"))
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(other, append([]string{"edge", "-data", data, "-listen", addr, "-cloud", ts.URL}, args...)...)
		cmd.Stdout, cmd.Stderr = log, log
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		stopped := false
		stop := func() {
			if !stopped {
				stopped = true
				cmd.Process.Kill()
				cmd.Wait()
				if t.Failed() {
					b, _ := os.ReadFile(log.Name())
					t.Logf("the hotel's log ends:\n%s", b[max(0, len(b)-1500):])
				}
			}
		}
		t.Cleanup(stop)
		desk := &client{t: t, base: "http://" + addr}
		eventually(t, "the hotel program answers", func() bool {
			resp, err := http.Get(desk.base + "/")
			if err != nil {
				return false
			}
			io.Copy(io.Discard, resp.Body)
			return resp.Body.Close() == nil
		})
		desk.token = desk.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "admin-password"})["token"].(string)
		return desk, stop
	}
	desk, stop := run("-pair", code, "-admin-password", "admin-password")
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Deluxe", "rate_kobo": 4500000, "capacity": 2, "sell_online": true})
	rooms := map[string]any{}
	for _, n := range []string{"201", "202"} {
		rooms[n] = desk.must("POST", "/api/v1/rooms", map[string]any{"number": n, "room_type_id": rt["id"], "active": true})["id"]
	}
	public := &client{t: t, base: ts.URL + "/h/mixed"}
	in, out := time.Now().AddDate(0, 0, 10).Format("2006-01-02"), time.Now().AddDate(0, 0, 12).Format("2006-01-02")
	free := func(n float64) func() bool {
		return func() bool {
			_, a := public.call("GET", "/api/availability?check_in="+in+"&check_out="+out, nil)
			opts, _ := a["options"].([]any)
			if n == 0 {
				return a["booking_open"] == true && (len(opts) == 0 || opts[0].(map[string]any)["free"] == 0.0)
			}
			return a["booking_open"] == true && len(opts) == 1 && opts[0].(map[string]any)["free"] == n
		}
	}
	eventually(t, "the platform knows both rooms", free(2))
	status, b := public.call("POST", "/api/book", map[string]any{"room_type_id": rt["id"], "check_in": in, "check_out": out,
		"guest": map[string]string{"name": "Guest One", "phone": "+2348022222222"}, "adults": 1})
	if status != http.StatusOK || b["status"] != "confirmed" {
		t.Fatalf("a booking online: %d %v", status, b)
	}
	ref := desk.must("POST", "/api/v1/bookings", map[string]any{"room_id": rooms["202"], "check_in": in, "check_out": out,
		"guest": map[string]any{"name": "Guest Two", "phone": "08033333333"}})["ref"].(string)
	eventually(t, "a booking at the desk stops selling online", free(0))
	desk.must("POST", "/api/v1/shifts", map[string]any{"float_kobo": 0})
	f := desk.must("POST", "/api/v1/bookings/"+ref+"/folio", map[string]any{"kind": "payment", "method": "cash", "amount_kobo": 2500000})
	if f["payments_kobo"] != 2500000.0 {
		t.Fatal(f)
	}
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "mixed@example.com", "password": "owner-password"})["token"].(string)
	seen := func(method string, amount float64) func() bool {
		return func() bool {
			today := time.Now().Format("2006-01-02")
			_, r := owner.call("GET", "/owner/api/report?from="+today+"&to="+time.Now().AddDate(0, 0, 1).Format("2006-01-02"), nil)
			p, _ := r["payments"].(map[string]any)
			return p[method] == amount
		}
	}
	eventually(t, "the owner sees the payment", seen("cash", 2500000))

	// The hotel PC restarts and goes on.
	stop()
	if next := os.Getenv("HMS_NEXT_BIN"); next != "" {
		other = next
	}
	desk, _ = run()
	desk.must("POST", "/api/v1/bookings/"+ref+"/folio", map[string]any{"kind": "payment", "method": "transfer", "amount_kobo": 1000000})
	eventually(t, "the owner sees the next payment", seen("transfer", 1000000))
}
