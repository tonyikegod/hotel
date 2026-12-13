package e2e

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"hms/internal/edge"
)

func logoPNG() []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 900, 300))
	for y := 0; y < 300; y++ {
		for x := 300; x < 600; x++ {
			img.SetNRGBA(x, y, color.NRGBA{180, 30, 30, 255})
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}

// The hotel profile is set on the hotel PC, shows on the public page served
// by the VPS, and comes back on a replacement PC.
func TestHotelProfileReachesVPSAndRestore(t *testing.T) {
	ts, _ := startCloud(t)
	code := signup(t, ts.URL, "harbourview", "edge")
	oldPC := startEdge(t, t.TempDir(), ts.URL, code)
	desk := staffLogin(t, oldPC.http.URL, "admin", "admin-password")
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000, "sell_online": true})
	desk.must("POST", "/api/v1/rooms", map[string]any{"number": "12", "room_type_id": rt["id"], "active": true})

	desk.must("POST", "/api/v1/profile", map[string]any{"address": "14 Allen Avenue, Ikeja", "phone": "0803 555 1212",
		"email": "stay@harbourview.ng", "website": "https://harbourview.ng"})
	desk.must("POST", "/api/v1/settings/checkout", map[string]any{"check_in_time": "13:00", "checkout_time": "11:00", "late_fee_kobo": 0, "late_fee_pct": 50})
	desk.must("POST", "/api/v1/settings/invoice", map[string]any{"header": "TIN 0000", "footer": "Thank you", "receipt_width": 58})
	res, body := send(t, "POST", oldPC.http.URL+"/api/v1/profile/logo", "", desk.token, "", logoPNG())
	if res.StatusCode != http.StatusOK || !strings.Contains(body, `"logo":"data:image/png;base64,`) {
		t.Fatalf("logo upload: %d %.200s", res.StatusCode, body)
	}
	// Only admins change the profile; everyone can read it.
	desk.must("POST", "/api/v1/staff", map[string]any{"username": "bola", "password": "pass-bola", "role": "frontdesk"})
	fd := staffLogin(t, oldPC.http.URL, "bola", "pass-bola")
	if status, _ := fd.call("POST", "/api/v1/profile", map[string]any{"phone": "0"}); status != http.StatusForbidden {
		t.Fatalf("front desk changed the profile: %d", status)
	}
	if p := fd.must("GET", "/api/v1/profile", nil); p["phone"] != "0803 555 1212" {
		t.Fatalf("front desk reading the profile: %v", p)
	}
	if res, _ := send(t, "POST", oldPC.http.URL+"/api/v1/profile/logo", "", desk.token, "", []byte("not a picture")); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("a non-picture logo: %d", res.StatusCode)
	}
	eventually(t, "VPS copy up to date", func() bool {
		st := desk.must("GET", "/api/v1/status", nil)
		return st["changes_waiting_upload"] == float64(0) && st["online"] == true
	})

	// The public page, served by the VPS from its copy.
	_, page := send(t, "GET", ts.URL+"/h/harbourview/", "", "", "", nil)
	for _, want := range []string{"14 Allen Avenue, Ikeja", `href="tel:08035551212">0803 555 1212</a>`, "stay@harbourview.ng",
		"Check-in from 13:00 · check-out by 11:00", `<img class="logo" src="/h/harbourview/logo"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("public page lacks %q:\n%.1500s", want, page)
		}
	}
	if strings.Contains(page, "base64") {
		t.Fatal("the logo was put inside the page instead of linked")
	}
	res, logo := send(t, "GET", ts.URL+"/h/harbourview/logo", "", "", "", nil)
	img, err := png.Decode(strings.NewReader(logo))
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "image/png" || err != nil || img.Bounds().Dx() != 400 {
		t.Fatalf("logo: %d %s %v", res.StatusCode, res.Header.Get("Content-Type"), err)
	}
	req, _ := http.NewRequest("GET", ts.URL+"/h/harbourview/logo", nil)
	req.Header.Set("If-None-Match", res.Header.Get("ETag"))
	if again, err := http.DefaultClient.Do(req); err != nil || again.StatusCode != http.StatusNotModified {
		t.Fatalf("cached logo: %v %v", err, again)
	}

	// The old PC dies; a new one is started once without pairing (as the
	// installer might), then restored. Everything comes back.
	oldPC.stop()
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "harbourview@example.com", "password": "owner-password"})["token"].(string)
	dir := t.TempDir()
	startEdge(t, dir, "", "").stop()
	newCode := owner.must("POST", "/owner/api/pairing-code", nil)["code"].(string)
	ctx, cancel := context.WithCancel(context.Background())
	newSrv, err := edge.New(ctx, edge.Config{DataDir: dir, CloudURL: ts.URL, PairCode: newCode, Restore: true,
		PollWait: pollWait, Client: &http.Client{Timeout: 5 * time.Second}})
	if err != nil {
		t.Fatalf("restore after the PC was started once: %v", err)
	}
	newSrv.Start(ctx)
	newHTTP := httptest.NewServer(newSrv)
	t.Cleanup(func() { cancel(); newHTTP.Close(); newSrv.Close() })
	nd := staffLogin(t, newHTTP.URL, "admin", "admin-password")
	p := nd.must("GET", "/api/v1/profile", nil)
	co := p["checkout"].(map[string]any)
	inv := p["invoice"].(map[string]any)
	if p["address"] != "14 Allen Avenue, Ikeja" || !strings.HasPrefix(p["logo"].(string), "data:image/png") ||
		co["check_in_time"] != "13:00" || co["late_fee_pct"] != float64(50) || inv["receipt_width"] != float64(58) {
		t.Fatalf("restored profile: %v", jsonText(p))
	}
}
