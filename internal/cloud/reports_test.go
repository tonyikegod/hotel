package cloud

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hms/internal/hotel"
)

func TestReportWindow(t *testing.T) {
	loc := lagos()
	cases := map[string][2]string{
		"2026-12-14 07:00": {"2026-12-14", "2026-12-07"}, // Monday: the week just ended
		"2026-12-20 23:59": {"2026-12-20", "2026-12-07"}, // Sunday: still that week
		"2026-12-21 00:00": {"2026-12-21", "2026-12-14"}, // next Monday
	}
	for at, want := range cases {
		now, _ := time.ParseInLocation("2006-01-02 15:04", at, loc)
		if today, week := reportWindow(now); today != want[0] || week != want[1] {
			t.Errorf("%s: %s %s, want %v", at, today, week, want)
		}
	}
}

func TestReportChanges(t *testing.T) {
	cases := []struct {
		a, b      int64
		up        bool
		want      string
		good, bad bool
	}{
		{120, 100, true, "up 20%", true, false},
		{80, 100, true, "down 20%", false, true},
		{100, 100, true, "same", false, false},
		{50, 0, true, "none the week before", true, false},
		{1001, 1000, true, "up a little", true, false},
	}
	for _, c := range cases {
		got, good, bad := pctChange(c.a, c.b, c.up)
		if got != c.want || good != c.good || bad != c.bad {
			t.Errorf("pctChange(%d, %d) = %q %v %v", c.a, c.b, got, good, bad)
		}
	}
	// More cancellations is bad news.
	if got, good, bad := countChange(3, 1, false); got != "2 more" || good || !bad {
		t.Errorf("countChange: %q %v %v", got, good, bad)
	}
}

// Power incidents in the daily email: still open, or opened since the start
// of yesterday in Lagos time; older resolved ones are left out.
func TestReportPowerSection(t *testing.T) {
	ctx := context.Background()
	h, err := hotel.Open(filepath.Join(t.TempDir(), "hotel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	h.Now = func() time.Time { return now }
	rt, _ := h.SaveRoomType(ctx, hotel.RoomType{Name: "Standard", RateKobo: 25_000_00})
	room, _ := h.SaveRoom(ctx, hotel.Room{Number: "101", RoomTypeID: rt.ID, Active: true})
	dev, err := h.SavePowerDevice(ctx, hotel.PowerDevice{Name: "AC", RoomID: &room.ID, DeviceID: "dev1", IP: "10.0.0.5", LocalKey: "0123456789abcdef", Version: "3.3", Auto: true})
	if err != nil {
		t.Fatal(err)
	}
	for range hotel.UnreachableAfter {
		if err := h.RecordPower(ctx, dev.ID, "", "i/o timeout"); err != nil {
			t.Fatal(err)
		}
	}
	since := time.Date(2026, 12, 12, 0, 0, 0, 0, lagos()) // "yesterday" for a report on the 13th
	sec, err := powerSection(ctx, h, since)
	if err != nil {
		t.Fatal(err)
	}
	if len(sec.Rows) != 1 || sec.Rows[0][0] != "Room 101: AC" || sec.Rows[0][1] != "Not answering" || sec.Rows[0][3] != "Still open" {
		t.Fatalf("open incident: %+v", sec)
	}
	// It answers again (resolved), and three days later it is old news.
	if err := h.RecordPower(ctx, dev.ID, "on", ""); err != nil {
		t.Fatal(err)
	}
	if sec, _ = powerSection(ctx, h, since); len(sec.Rows) != 1 || !strings.HasPrefix(sec.Rows[0][3], "Resolved") {
		t.Fatalf("resolved yesterday: %+v", sec)
	}
	if sec, _ = powerSection(ctx, h, since.AddDate(0, 0, 3)); len(sec.Rows) != 0 || sec.Empty == "" {
		t.Fatalf("old resolved incident still listed: %+v", sec)
	}
	text, html, err := renderReport(reportView{Subject: "x", Hotel: "H", Title: "Daily report", Sections: []reportSection{sec}})
	if err != nil || !strings.Contains(text, "No power problems.") || !strings.Contains(html, "No power problems.") {
		t.Fatalf("empty section: %v\n%s", err, text)
	}
}

// Each email is claimed once per date; a claim given back after a failed
// send can be claimed again.
func TestReportClaims(t *testing.T) {
	ctx := context.Background()
	c, err := openControl(filepath.Join(t.TempDir(), "control.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	tn, err := c.CreateTenant(ctx, SignupInput{Name: "Harbour View", Slug: "harbourview", Phone: "+2348011111111",
		City: "Lagos", Email: "owner@example.com", Password: "owner-password", Mode: "cloud"})
	if err != nil {
		t.Fatal(err)
	}
	p, _ := c.ReportPrefs(ctx, tn.ID)
	if !p.DailyOn || !p.WeeklyOn || p.SendAt != "07:00" {
		t.Fatalf("defaults: %+v", p)
	}
	claim := func(kind, key string) bool {
		ok, err := c.ClaimReport(ctx, tn.ID, kind, key)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !claim("daily", "2026-12-13") || claim("daily", "2026-12-13") {
		t.Fatal("the same day was claimed twice")
	}
	if !claim("weekly", "2026-12-07") || !claim("daily", "2026-12-14") {
		t.Fatal("another day or the weekly digest could not be claimed")
	}
	c.UnclaimReport(ctx, tn.ID, "daily", "2026-12-14", "2026-12-13")
	if !claim("daily", "2026-12-14") {
		t.Fatal("a claim given back could not be claimed again")
	}
	// Saving settings keeps what was sent.
	if err := c.SetReportPrefs(ctx, tn.ID, ReportPrefs{DailyOn: false, WeeklyOn: true, SendAt: "18:30"}); err != nil {
		t.Fatal(err)
	}
	if p, _ = c.ReportPrefs(ctx, tn.ID); p.DailyOn || p.SendAt != "18:30" || p.LastDaily != "2026-12-14" || p.LastWeekly != "2026-12-07" {
		t.Fatalf("after saving: %+v", p)
	}
	if err := c.SetReportPrefs(ctx, tn.ID, ReportPrefs{SendAt: "25:00"}); err == nil {
		t.Fatal("25:00 accepted")
	}
}
