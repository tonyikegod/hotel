//go:build uicheck

package e2e

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"hms/internal/cloud"
)

// TestGuestBrowser starts an isolated, disposable hotel. It never takes a
// server URL from the environment or sends a booking to a running hotel.
func TestGuestBrowser(t *testing.T) {
	fake := newFakePaystack(t)
	ts, _ := startCloudWith(t, t.TempDir(), func(c *cloud.Config) {
		c.Paystack = &cloud.Paystack{Secret: "sk_test_platform", BaseURL: fake.srv.URL}
	})
	owner, staff, _ := cloudHotel(t, ts, "garden")
	owner.must("POST", "/owner/api/settings", map[string]any{"pay_online": true, "paystack_subaccount": "ACCT_garden"})
	rt := staff.must("POST", "/api/v1/room-types", map[string]any{"name": "Family Suite", "rate_kobo": 7500000, "sell_online": true, "capacity": 4})
	staff.must("POST", "/api/v1/rooms", map[string]any{"number": "202", "room_type_id": rt["id"], "active": true})
	uploadPhoto(t, owner, "kind=cover", phonePhoto(100, 100, false))
	eventually(t, "test hotel in the directory", func() bool {
		return strings.Contains(getPage(t, ts.URL+"/find?q=garden&min=40000&max=45000"), "/h/garden/?from=directory")
	})
	in, out := stayIn(4)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "python3", "../../tools/uicheck/guest_checkout.py", ts.URL, in, out)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("browser check: %v\n%s", err, output)
	}
}

// TestSeveralRoomsBrowser books several rooms at once (T160).
// HMS_SHOTS=folder keeps the pictures.
func TestSeveralRoomsBrowser(t *testing.T) {
	fake := newFakePaystack(t)
	ts, _ := startCloudWith(t, t.TempDir(), func(c *cloud.Config) {
		c.Paystack = &cloud.Paystack{Secret: "sk_test_platform", BaseURL: fake.srv.URL}
	})
	owner, staff, _ := cloudHotel(t, ts, "garden")
	owner.must("POST", "/owner/api/settings", map[string]any{"pay_online": true, "paystack_subaccount": "ACCT_garden"})
	rt := staff.must("POST", "/api/v1/room-types", map[string]any{"name": "Family Suite", "rate_kobo": 7500000, "sell_online": true, "capacity": 4})
	staff.must("POST", "/api/v1/rooms", map[string]any{"number": "202", "room_type_id": rt["id"], "active": true})
	staff.must("POST", "/api/v1/taxes", map[string]any{"name": "VAT", "rate_bp": 750, "applies_to": "rooms", "active": true})
	types := staff.callList(t, "/api/v1/room-types")
	for i, x := range types {
		m := x.(map[string]any)
		m["bed"], m["features"], m["weekend_rate_kobo"] = []string{"queen", "king"}[i%2], []string{"ac", "wifi", "tv"}, m["rate_kobo"].(float64)+500000
		staff.must("POST", "/api/v1/room-types", m)
		uploadPhoto(t, owner, "kind=room&room_type_id="+fmt.Sprint(m["id"]), phonePhoto(100, 100, false))
	}
	in, out := stayIn(4)
	args := []string{"../../tools/uicheck/several_rooms.py", ts.URL, in, out}
	if dir := os.Getenv("HMS_SHOTS"); dir != "" {
		args = append(args, dir)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	if output, err := exec.CommandContext(ctx, "python3", args...).CombinedOutput(); err != nil {
		t.Fatalf("browser check: %v\n%s", err, output)
	}
}

// TestFreeRoomsBrowser searches by dates (T162): one hotel is free, one full.
func TestFreeRoomsBrowser(t *testing.T) {
	ts, _ := startCloudWith(t, t.TempDir(), func(*cloud.Config) {})
	in, out := stayIn(4)
	for _, slug := range []string{"garden", "palms", "lagoon"} {
		owner, staff, rt := cloudHotel(t, ts, slug)
		staff.must("POST", "/api/v1/taxes", map[string]any{"name": "VAT", "rate_bp": 750, "applies_to": "rooms", "active": true})
		owner.must("POST", "/owner/api/page", map[string]any{"description": "A quiet place.", "amenities": map[string]string{"garden": "Free WiFi\nSwimming pool\nCar park\n24hrs light", "palms": "24hrs light", "lagoon": "Restaurant\nFree wifi"}[slug]})
		uploadPhoto(t, owner, "kind=cover", phonePhoto(100, 100, false))
		if slug == "lagoon" {
			continue
		}
		if slug == "garden" {
			suite := staff.must("POST", "/api/v1/room-types", map[string]any{"name": "Family Suite", "rate_kobo": 7500000, "sell_online": true, "capacity": 4})
			staff.must("POST", "/api/v1/rooms", map[string]any{"number": "202", "room_type_id": suite["id"], "active": true})
			continue
		}
		(&client{t: t, base: ts.URL + "/h/" + slug}).must("POST", "/api/book", map[string]any{"room_type_id": rt["id"], "check_in": in, "check_out": out,
			"guest": map[string]string{"name": "Example Guest", "phone": "08030000000"}})
	}
	// All three, with their prices, taxes and facilities: the list is made every
	// two seconds, and two hotels of the three are enough for "one free, one full".
	eventually(t, "the three hotels in search, with who is free", func() bool {
		p := getPage(t, ts.URL+"/find?check_in="+in+"&check_out="+out+"&adults=2")
		pool := getPage(t, ts.URL+"/find?check_in="+in+"&check_out="+out+"&adults=2&has=pool")
		food := getPage(t, ts.URL+"/find?check_in="+in+"&check_out="+out+"&adults=2&has=restaurant")
		const card = `<article class="stay"`
		return strings.Count(p, card) == 3 && strings.Count(p, "Sold out on your dates") == 1 && strings.Count(p, "Available on your dates") == 2 &&
			strings.Count(p, `stay-cost"><strong>₦96,750`) == 2 && strings.Count(pool, card) == 1 && strings.Count(food, card) == 1
	})
	args := []string{"../../tools/uicheck/free_rooms.py", ts.URL, in, out}
	if dir := os.Getenv("HMS_SHOTS"); dir != "" {
		args = append(args, dir)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	if output, err := exec.CommandContext(ctx, "python3", args...).CombinedOutput(); err != nil {
		t.Fatalf("browser check: %v\n%s", err, output)
	}
}
