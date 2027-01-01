package e2e

import (
	"net/http"
	"strings"
	"testing"
)

func TestStaffPOSReceiptPDFAndVerification(t *testing.T) {
	for _, mode := range []string{"cloud", "edge"} {
		t.Run(mode, func(t *testing.T) {
			ts, _ := startCloud(t)
			slug := "receipt-" + mode
			code := signup(t, ts.URL, slug, mode)
			var staff *client
			if mode == "edge" {
				pc := startEdge(t, t.TempDir(), ts.URL, code)
				staff = staffLogin(t, pc.http.URL, "admin", "admin-password")
			} else {
				staff = staffLogin(t, ts.URL+"/h/"+slug+"/staff", "admin", "owner-password")
			}
			outlet := staff.must("POST", "/api/v1/outlets", map[string]any{"name": "Restaurant", "active": true})
			menu := staff.must("POST", "/api/v1/menu", map[string]any{"outlet_id": outlet["id"], "name": "Coffee", "price_kobo": 250000, "active": true})
			order := staff.must("POST", "/api/v1/orders", map[string]any{"outlet_id": outlet["id"], "label": "Private table"})
			ref := order["ref"].(string)
			path := "/api/v1/orders/" + ref
			staff.must("POST", path+"/items", map[string]any{"menu_item_id": menu["id"], "qty": 2})
			staff.must("POST", path+"/pay", map[string]string{"method": "cash"})
			for _, paper := range []string{"58", "80", "A4"} {
				res, body := send(t, "POST", staff.base+path+"/receipt.pdf?paper="+paper, "", staff.token, "", []byte("{}"))
				if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "application/pdf" || !strings.HasPrefix(body, "%PDF-") || res.Header.Get("Cache-Control") != "no-store" {
					t.Fatalf("paper %s: %d %v", paper, res.StatusCode, res.Header)
				}
				link := res.Header.Get("X-Receipt-Verification")
				if link == "" {
					t.Fatal("missing verification link")
				}
				eventually(t, "issued receipt available on VPS", func() bool {
					check, page := send(t, "GET", link, "", "", "", nil)
					return check.StatusCode == http.StatusOK && strings.Contains(page, "Issued record found") && strings.Contains(page, "5,000") && !strings.Contains(page, "Private table")
				})
				forged, _ := send(t, "GET", link+"A", "", "", "", nil)
				if forged.StatusCode != http.StatusNotFound {
					t.Fatal("tampered code accepted")
				}
			}
			after := staff.must("GET", path, nil)
			if after["status"] != "paid" || after["total_kobo"] != float64(500000) {
				t.Fatal("receipt issuance changed order")
			}
		})
	}
}
