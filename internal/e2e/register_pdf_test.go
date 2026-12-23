package e2e

import (
	"os"
	"strings"
	"testing"
)

// T131: the daily register for the Police and the DSS as a PDF: the guests
// lodged on a night, with their details, made by the hotel's own server.
func TestDailyRegisterPDF(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "lodge", "cloud")
	base := ts.URL + "/h/lodge/staff"
	admin := staffLogin(t, base, "admin", "owner-password")
	today := admin.must("GET", "/api/v1/me", nil)["today"].(string)
	rt := admin.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000, "capacity": 2})
	guests := []map[string]any{
		{"name": "Kemi Adeyemi", "phone": "08031112222"},
		{"name": "John Okafor", "phone": "08031113333"},
		{"name": "Aisha Bello", "phone": "08031114444"},
	}
	for i, g := range guests {
		room := admin.must("POST", "/api/v1/rooms", map[string]any{"number": []string{"101", "102", "205"}[i], "room_type_id": rt["id"], "active": true})
		ref := admin.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": today, "check_out": addDate(t, today, 2),
			"check_in_now": true, "guest": g})["ref"].(string)
		if i < 2 {
			admin.must("POST", "/api/v1/bookings/"+ref+"/registration", map[string]any{"id_type": "nin", "id_number": "1234567890" + string(rune('1'+i)),
				"nationality": "Nigerian", "address": "12 Ogui Road, Enugu", "purpose": "Business", "arriving_from": "Lagos", "going_to": "Abuja",
				"vehicle_plate": "ENU 123 AB", "adults": 1})
		}
	}
	res, body := send(t, "GET", base+"/api/v1/register.pdf?night="+today, "", admin.token, "", nil)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "application/pdf" || !strings.HasPrefix(body, "%PDF-1.4") {
		t.Fatalf("register: %d %s %.40q", res.StatusCode, res.Header.Get("Content-Type"), body)
	}
	if cd := res.Header.Get("Content-Disposition"); !strings.Contains(cd, `filename="Guest register Hotel lodge `+today+`.pdf"`) {
		t.Fatalf("file name: %s", cd)
	}
	// The register, Appendix A and B fit on 2 pages for three guests.
	if !strings.Contains(body, "/Count 2") && !strings.Contains(body, "/Count 3") {
		t.Fatalf("pages: %s", body[strings.Index(body, "/Count"):][:12])
	}
	// T132: the code on the paper checks out at the hotel's address; a code
	// that was never printed doesn't.
	code := res.Header.Get("X-Register-Code")
	page := getPage(t, ts.URL+"/h/lodge/v/"+code)
	for _, want := range []string{"This register is genuine", "Hotel lodge", "3 guests, 3 bookings", code, "Prepared by"} {
		if !strings.Contains(page, want) {
			t.Errorf("check page lacks %q", want)
		}
	}
	if strings.Contains(page, "Kemi") || strings.Contains(page, "12345678901") {
		t.Error("the check page must not show guests' details")
	}
	if res, body := send(t, "GET", ts.URL+"/h/lodge/v/ABCDEFGHJK", "", "", "", nil); res.StatusCode != 404 || !strings.Contains(body, "can't find this register") {
		t.Fatalf("an unknown code: %d", res.StatusCode)
	}
	if p := os.Getenv("HMS_REGISTER_PDF"); p != "" { // to look at it
		os.WriteFile(p, []byte(body), 0o644)
	}
	// Arrivals between two dates, and nobody without the permission.
	if res, _ := send(t, "GET", base+"/api/v1/register.pdf?from="+today+"&to="+today, "", admin.token, "", nil); res.StatusCode != 200 {
		t.Fatalf("arrivals: %d", res.StatusCode)
	}
	if res, _ := send(t, "GET", base+"/api/v1/register.pdf?night=2026-13-40", "", admin.token, "", nil); res.StatusCode != 400 {
		t.Fatalf("a bad date: %d", res.StatusCode)
	}
	if code, _ := (&client{t: t, base: base}).call("GET", "/api/v1/register.pdf", nil); code != 401 {
		t.Fatalf("signed out: %d", code)
	}
}
