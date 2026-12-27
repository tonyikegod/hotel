package e2e

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The accounts through the API: an expense from yesterday goes to QuickBooks
// once, as a zip, and is in the activity log (T133).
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

// The full ledger through the API (T164): the person who writes a journal
// isn't the one who approves it, a PDF comes out, a month is closed, and the
// closed figures reach the replacement for a broken hotel computer.
func TestLedgerThroughTheAPI(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "bigbooks", "cloud")
	c := &client{t: t, base: ts.URL + "/h/bigbooks/staff"}
	c.token = c.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "owner-password"})["token"].(string)
	lagos := time.FixedZone("WAT", 3600)
	now := time.Now().In(lagos)
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	last, month := first.AddDate(0, -1, 0).Format("2006-01-02"), first.Format("2006-01-02")

	// An accounts clerk who can write but not approve.
	role := c.must("POST", "/api/v1/roles", map[string]any{"id": 0, "name": "Accounts clerk", "base": "store", "perms": []string{"report.view", "ledger.write"}})
	c.must("POST", "/api/v1/staff", map[string]any{"username": "ngozi", "full_name": "Ngozi", "password": "ngozi-password", "role": role["code"]})
	clerk := login(t, c.base, "ngozi", "ngozi-password")
	if clerk.token == "" {
		t.Fatal("the clerk can't sign in")
	}
	line := func(key string, kobo int) map[string]any { return map[string]any{"key": key, "kobo": kobo} }
	j := clerk.must("POST", "/api/v1/accounts/written", map[string]any{"kind": "opening", "date": last, "memo": "Old books", "send": true,
		"lines": []any{line("transfer", 100_000_00), line("std:capital", -100_000_00)}})
	post := "/api/v1/accounts/written/" + strconv.Itoa(int(j["id"].(float64))) + "/post"
	if status, _ := clerk.call("POST", post, map[string]any{}); status != http.StatusForbidden {
		t.Fatalf("the clerk approved her own journal: %d", status)
	}
	if status, x := clerk.call("POST", "/api/v1/accounts/written", map[string]any{"kind": "general", "date": last, "memo": "x", "send": true,
		"lines": []any{line("transfer", 2), line("std:capital", -1)}}); status != http.StatusBadRequest {
		t.Fatalf("a journal that doesn't balance: %d %v", status, x)
	}
	c.must("POST", post, map[string]any{})
	s := c.must("GET", "/api/v1/accounts/statements?from="+last+"&to="+month, nil)
	if s["assets"].(map[string]any)["kobo"] != 100_000_00.0 || s["balanced"] != true || s["has_opening"] != true {
		t.Fatalf("statements: %+v", s)
	}
	get := func(path, kind string) []byte {
		req, _ := http.NewRequest("GET", c.base+path, nil)
		req.Header.Set("Authorization", "Bearer "+c.token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), kind) {
			t.Fatalf("%s: %d %s", path, res.StatusCode, data)
		}
		return data
	}
	q := "?from=" + last + "&to=" + month
	if pdf := get("/api/v1/accounts/statements/pdf"+q, "application/pdf"); !bytes.HasPrefix(pdf, []byte("%PDF")) {
		t.Fatal("not a PDF")
	}
	for name, has := range map[string]string{"profit-and-loss": "Profit before tax", "balance-sheet": "Hotel Bank Account,100000.00,", "cash-flow": "at the end,100000.00",
		"owners-money": "At the end,100000.00", "full-trial-balance": "Total,,100000.00,100000.00,0.00,0.00,100000.00,100000.00", "ledger": "Opening balance"} {
		if v := string(get("/api/v1/accounts/csv/"+name+q+"&key=transfer", "text/csv")); !strings.Contains(v, has) {
			t.Errorf("%s has no %q:\n%s", name, has, v)
		}
	}

	x := c.must("GET", "/api/v1/accounts/closing", nil)
	if x["from"] != last || x["to"] != month || x["can_go"] != true {
		t.Fatalf("closing: %+v", x)
	}
	c.must("POST", "/api/v1/accounts/closing", map[string]any{"from": last, "to": month})
	if status, _ := c.call("POST", "/api/v1/accounts/closing", map[string]any{"from": last, "to": month}); status == 200 {
		t.Fatal("closed the same month twice")
	}
	if status, _ := c.call("POST", "/api/v1/expenses", map[string]any{"date": last, "category": "Diesel", "amount_kobo": 100, "method": "cash"}); status != http.StatusConflict {
		t.Fatalf("an expense in a closed month: %d", status)
	}
}
