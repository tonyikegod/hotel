package hotel

import (
	"context"
	"strings"
	"testing"
	"time"
)

func powerSetup(t *testing.T) (*Hotel, *clock, PowerDevice, Room) {
	t.Helper()
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101")
	rooms, _ := h.ListRooms(ctx)
	room := rooms[0]
	d, err := h.SavePowerDevice(ctx, PowerDevice{Name: "Room 101 breaker", RoomID: &room.ID, DeviceID: "dev1",
		LocalKey: "0123456789abcdef", Auto: true})
	if err != nil {
		t.Fatal(err)
	}
	return h, c, d, room
}

func countEvents(t *testing.T, h *Hotel, kind string) int {
	t.Helper()
	ev, _ := h.EventsAfter(context.Background(), 0, 1000)
	n := 0
	for _, e := range ev {
		if e.Kind == kind {
			n++
		}
	}
	return n
}

func openIncidents(t *testing.T, h *Hotel, kind string) []PowerIncident {
	t.Helper()
	list, err := h.ListPowerIncidents(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []PowerIncident
	for _, i := range list {
		if i.Kind == kind && i.ResolvedAt == "" {
			out = append(out, i)
		}
	}
	return out
}

func TestDeviceUnreachableAfterThreeFailures(t *testing.T) {
	ctx := context.Background()
	h, _, d, _ := powerSetup(t)
	for i := 1; i <= 2; i++ {
		h.RecordPower(ctx, d.ID, "", "i/o timeout")
	}
	if len(openIncidents(t, h, "unreachable")) != 0 || countEvents(t, h, EventDeviceUnreachable) != 0 {
		t.Fatal("unreachable after only 2 failed checks")
	}
	h.RecordPower(ctx, d.ID, "", "i/o timeout")
	h.RecordPower(ctx, d.ID, "", "i/o timeout")
	open := openIncidents(t, h, "unreachable")
	if len(open) != 1 || countEvents(t, h, EventDeviceUnreachable) != 1 || !strings.Contains(open[0].Details, "3 checks in a row") {
		t.Fatalf("after 4 failures: %+v, %d alerts", open, countEvents(t, h, EventDeviceUnreachable))
	}
	if list, _ := h.ListPowerDevices(ctx); list[0].Health != "unreachable" {
		t.Fatalf("health %q", list[0].Health)
	}
	// It answers again: resolved, healthy, and the count starts over.
	h.RecordPower(ctx, d.ID, "on", "")
	if len(openIncidents(t, h, "unreachable")) != 0 {
		t.Fatal("not resolved when the device answered")
	}
	all, _ := h.ListPowerIncidents(ctx, 10)
	if all[0].ResolvedBy != "device answered again" {
		t.Fatalf("resolved by %q", all[0].ResolvedBy)
	}
	h.RecordPower(ctx, d.ID, "", "i/o timeout")
	if list, _ := h.ListPowerDevices(ctx); list[0].Health != "ok" || list[0].FailCount != 1 {
		t.Fatalf("after recovering: %+v", list[0])
	}
}

func TestTamperIncidentOpensOnceAndResolves(t *testing.T) {
	ctx := context.Background()
	h, _, d, room := powerSetup(t)
	staff := Actor{ID: 1, Name: "Ada"}

	// Opened once, alerted once, however often it is seen.
	for range 3 {
		h.RecordPower(ctx, d.ID, "on", "")
		h.OpenTamper(ctx, d.ID, "on in an empty room")
	}
	if len(openIncidents(t, h, "tamper")) != 1 || countEvents(t, h, EventPowerTamper) != 1 {
		t.Fatalf("tamper: %d open, %d alerts", len(openIncidents(t, h, "tamper")), countEvents(t, h, EventPowerTamper))
	}
	// Resolved when the power is seen off.
	h.RecordPower(ctx, d.ID, "off", "")
	if len(openIncidents(t, h, "tamper")) != 0 {
		t.Fatal("not resolved when the power went off")
	}
	// On again: a new incident and a new alert.
	if opened, _ := h.OpenTamper(ctx, d.ID, "on again"); !opened || countEvents(t, h, EventPowerTamper) != 2 {
		t.Fatal("a new incident was not opened")
	}
	// A guest checks in: resolved.
	h.ResolveRoomTamper(ctx, room.ID, "guest checked in")
	if len(openIncidents(t, h, "tamper")) != 0 {
		t.Fatal("not resolved by check-in")
	}
	// Staff resolve one while the power stays on: no new one until it has
	// been seen off.
	h.OpenTamper(ctx, d.ID, "on")
	inc := openIncidents(t, h, "tamper")[0]
	if err := h.ResolvePowerIncident(ctx, inc.ID, staff, "maintenance, electrician working"); err != nil {
		t.Fatal(err)
	}
	if err := h.ResolvePowerIncident(ctx, inc.ID, staff, ""); err == nil {
		t.Fatal("resolved twice")
	}
	h.RecordPower(ctx, d.ID, "on", "")
	if opened, _ := h.OpenTamper(ctx, d.ID, "still on"); opened {
		t.Fatal("reopened while the power stayed on after staff resolved it")
	}
	h.RecordPower(ctx, d.ID, "off", "")
	if opened, _ := h.OpenTamper(ctx, d.ID, "on after being off"); !opened {
		t.Fatal("not reopened after the power went off and on")
	}
	if audit, _ := h.ListAudit(ctx, 50); !strings.Contains(auditText(audit), "power_incident_resolved") {
		t.Fatal("staff resolution not in the activity log")
	}
}

func auditText(list []AuditEntry) string {
	var b strings.Builder
	for _, e := range list {
		b.WriteString(e.Action + " " + e.Subject + " " + e.Details + "\n")
	}
	return b.String()
}

func TestCleaningAllowance(t *testing.T) {
	ctx := context.Background()
	h, c, d, room := powerSetup(t)
	hk := Actor{ID: 2, Name: "Bisi (housekeeping)"}
	// A tamper incident already open is resolved by starting cleaning.
	h.OpenTamper(ctx, d.ID, "on")
	a, err := h.StartCleaning(ctx, room.ID, hk, 30*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if a.EndsAt != "2026-12-12T10:30:00Z" || len(openIncidents(t, h, "tamper")) != 0 {
		t.Fatalf("allowance %+v", a)
	}
	if _, err := h.StartCleaning(ctx, room.ID, hk, 30*time.Minute); err == nil {
		t.Fatal("two allowances at once")
	}
	if rooms, _ := h.CleaningRooms(ctx); !rooms[room.ID] {
		t.Fatal("room not cleaning")
	}
	c.advance(31 * time.Minute)
	// Overdue but not yet switched off: still cleaning, so not tamper.
	if run, _ := h.RunningAllowances(ctx); len(run) != 1 {
		t.Fatal("an overdue allowance must stay listed until it is switched off")
	}
	if ended, _ := h.EndAllowance(ctx, a.ID); !ended {
		t.Fatal("not ended")
	}
	if rooms, _ := h.CleaningRooms(ctx); rooms[room.ID] {
		t.Fatal("room still cleaning after the allowance ended")
	}
	if ended, _ := h.EndAllowance(ctx, a.ID); ended {
		t.Fatal("ended twice")
	}
	// Not for a room with a guest in it.
	rooms, _ := h.ListRooms(ctx)
	b, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-13",
		Guest: Guest{Name: "Femi", Phone: "+2348000000000"}, CheckInNow: true})
	if _, err := h.StartCleaning(ctx, room.ID, hk, 30*time.Minute); err == nil {
		t.Fatalf("cleaning power for an occupied room (%s)", b.Ref)
	}
}
