package e2e

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestHotelDownloads(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "sunplace", "cloud")
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "sunplace@example.com", "password": "owner-password"})["token"].(string)
	staff := &client{t: t, base: ts.URL + "/h/sunplace/staff"}
	staff.token = staff.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "owner-password"})["token"].(string)
	staff.must("POST", "/api/v1/room-types", map[string]any{"name": "=test", "rate_kobo": 3500000, "capacity": 2})
	for path, c := range map[string]*client{"/api/v1/export.zip": staff, "/owner/api/export.zip": owner} {
		req, _ := http.NewRequest("GET", c.base+path, nil)
		req.Header.Set("Authorization", "Bearer "+c.token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatalf("%s %d %v", path, res.StatusCode, err)
		}
		seen := map[string]bool{}
		for _, f := range z.File {
			r, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			v, err := io.ReadAll(r)
			r.Close()
			if err != nil {
				t.Fatal(err)
			}
			seen[f.Name] = true
			if strings.Contains(f.Name, "staff") || bytes.Contains(v, []byte("password_hash")) || bytes.Contains(v, []byte("local_key")) || bytes.Contains(v, []byte("owner-password")) {
				t.Fatalf("private data in %s", f.Name)
			}
			if f.Name == "room_types.csv" && !bytes.Contains(v, []byte("'=test")) {
				t.Fatalf("unsafe text: %s", v)
			}
			if c == staff && f.Name == "audit_log.csv" && !bytes.Contains(v, []byte("data_export")) {
				t.Fatal("missing audit")
			}
		}
		for _, name := range []string{"guests", "bookings", "folio_lines", "payments", "orders", "order_payments", "shifts", "departments", "stock_requests", "stock_journal", "room_energy", "stock_moves", "expenses", "maintenance_requests", "hk_tasks", "audit_log"} {
			if !seen[name+".csv"] {
				t.Fatal(name)
			}
		}
	}
}
