package e2e

import "testing"

// T105: every long list answers a page with its total when asked for one,
// and the plain list, as before, when not.
func TestListsAnswerInPages(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "pages", "cloud")
	c := staffLogin(t, ts.URL+"/h/pages/staff", "admin", "owner-password")
	item := c.must("POST", "/api/v1/stock", map[string]any{"name": "Rice", "unit": "kg", "active": true})["id"]
	rt := c.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2000000})
	room := c.must("POST", "/api/v1/rooms", map[string]any{"number": "101", "room_type_id": rt["id"], "active": true})
	today := c.must("GET", "/api/v1/me", nil)["today"].(string)
	c.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": today, "check_out": addDate(t, today, 1),
		"guest": map[string]any{"name": "Yemi", "phone": "08039990000"}})
	guest := c.must("GET", "/api/v1/guests?page=1", nil)["items"].([]any)[0].(map[string]any)["id"]
	for path, total := range map[string]float64{
		"/guests?q=yemi&":                      1,
		"/guests/" + jsonText(guest) + "?":     1,
		"/groups?all=1&":                       0,
		"/invoices?":                           0,
		"/expenses?":                           0,
		"/shifts?":                             0,
		"/maintenance?show=closed&":            0,
		"/orders/closed?":                      0,
		"/stock/" + jsonText(item) + "/moves?": 0,
		"/day-close?":                          0,
		"/power/incidents?":                    0,
		"/parking?all=1&":                      0,
		"/departments?":                        0,
	} {
		pg := c.must("GET", "/api/v1"+path+"page=1&size=10", nil)
		if pg["total"] != total || pg["page"] != 1.0 || pg["size"] != 10.0 || pg["items"] == nil || len(pg["items"].([]any)) != int(total) {
			t.Errorf("%s: %v", path, pg)
		}
	}
}
