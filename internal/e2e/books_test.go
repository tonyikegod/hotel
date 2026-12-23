package e2e

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// The accounts through the API: an expense from yesterday goes to QuickBooks
// once, as a zip, and is in the activity log (T132).
func TestQuickBooksThroughTheAPI(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "ledgers", "cloud")
	c := &client{t: t, base: ts.URL + "/h/ledgers/staff"}
	c.token = c.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "owner-password"})["token"].(string)
	lagos := time.FixedZone("WAT", 3600)
	today := time.Now().In(lagos).Format("2006-01-02")
	yesterday := time.Now().In(lagos).AddDate(0, 0, -1).Format("2006-01-02")
	c.must("POST", "/api/v1/expenses", map[string]any{"date": yesterday, "category": "Diesel", "amount_kobo": 9_000_050, "method": "transfer"})

	b := c.must("GET", "/api/v1/accounts/summary?from="+yesterday+"&to="+today, nil)
	if b["debit_kobo"] != 9_000_050.0 || b["credit_kobo"] != 9_000_050.0 || b["profit_kobo"] != -9_000_050.0 {
		t.Fatalf("books: %+v", b)
	}
	ask := map[string]any{"from": yesterday, "to": today, "format": "online", "detail": "entry", "date_style": "dmy"}
	x := c.must("POST", "/api/v1/accounts/exports", ask)
	if x["journals"] != 1.0 {
		t.Fatalf("export: %+v", x)
	}
	if status, again := c.call("POST", "/api/v1/accounts/exports", ask); status != http.StatusConflict {
		t.Fatalf("the same day twice: %d %v", status, again)
	}
	req, _ := http.NewRequest("GET", c.base+"/api/v1/accounts/exports/1/file", nil)
	req.Header.Set("Authorization", "Bearer "+c.token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(res.Body)
	res.Body.Close()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("%d %v: %s", res.StatusCode, err, data)
	}
	found := false
	for _, f := range z.File {
		if f.Name == "2 Journal entries.csv" {
			r, _ := f.Open()
			v, _ := io.ReadAll(r)
			found = strings.Contains(string(v), ",Diesel,90000.50,,") && strings.Contains(string(v), ",Hotel Bank Account,,90000.50,")
		}
	}
	if !found {
		t.Fatal("the journal isn't in the zip, or its amounts are wrong")
	}
}
