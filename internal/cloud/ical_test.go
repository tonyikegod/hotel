package cloud

import (
	"hms/internal/auth"
	"strconv"
	"strings"
	"testing"
)

func calendarSnapshot(body string) string {
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\n" + body + "END:VCALENDAR\r\n"
}

func calendarEvent(uid, extra string) string {
	return "BEGIN:VEVENT\r\nUID:" + uid + "\r\nDTSTART;VALUE=DATE:20270103\r\nDTEND;VALUE=DATE:20270105\r\n" + extra + "END:VEVENT\r\n"
}

func TestInvalidCalendar(t *testing.T) {
	for _, s := range []string{"", "BEGIN:VCALENDAR", "BEGIN:VCALENDAR\nBEGIN:VEVENT\nEND:VCALENDAR", "BEGIN:VCALENDAR\nBEGIN:VEVENT\nRRULE:FREQ=DAILY\nEND:VEVENT\nEND:VCALENDAR"} {
		if _, err := readCalendar(s); err == nil {
			t.Fatal("would clear blocks")
		}
	}
}

func TestCalendarRejectsIncompleteOrAmbiguousSnapshots(t *testing.T) {
	// A scheduling message or incomplete event is never the whole feed.
	tests := []struct {
		name string
		data string
	}{
		{"cancel message", calendarSnapshot("METHOD:CANCEL\r\nBEGIN:VEVENT\r\nUID:one\r\nSTATUS:CANCELLED\r\nEND:VEVENT\r\n")},
		{"request message", calendarSnapshot("METHOD:REQUEST\r\n" + calendarEvent("one", ""))},
		{"two methods", calendarSnapshot("METHOD:PUBLISH\r\nMETHOD:CANCEL\r\n" + calendarEvent("one", ""))},
		{"method inside an event", calendarSnapshot(calendarEvent("one", "METHOD:PUBLISH\r\n"))},
		{"time zone cut short", calendarSnapshot("BEGIN:VTIMEZONE\r\nTZID:Africa/Lagos\r\n")},
		{"empty without version", "BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n"},
		{"wrong version", "BEGIN:VCALENDAR\r\nVERSION:1.0\r\nEND:VCALENDAR\r\n"},
		{"duplicate version", calendarSnapshot("VERSION:2.0\r\n")},
		{"cancel without uid or dates", calendarSnapshot("BEGIN:VEVENT\r\nSTATUS:CANCELLED\r\nEND:VEVENT\r\n")},
		{"cancel missing dates", calendarSnapshot("BEGIN:VEVENT\r\nUID:one\r\nSTATUS:CANCELLED\r\nEND:VEVENT\r\n")},
		{"duplicate uid across active and cancelled", calendarSnapshot(calendarEvent("one", "") + calendarEvent("one", "STATUS:CANCELLED\r\n"))},
		{"duplicate active uid", calendarSnapshot(calendarEvent("one", "") + calendarEvent("one", ""))},
		{"duplicate uid within event", calendarSnapshot(calendarEvent("one", "UID:two\r\n"))},
		{"duplicate start", calendarSnapshot(calendarEvent("one", "dtstart;value=date:20270104\r\n"))},
		{"duplicate end", calendarSnapshot(calendarEvent("one", "DTEND;VALUE=DATE:20270106\r\n"))},
		{"status outside event", calendarSnapshot("STATUS:CANCELLED\r\n")},
		{"contradictory status", calendarSnapshot(calendarEvent("one", "STATUS:CANCELLED\r\nSTATUS:CONFIRMED\r\n"))},
		{"unknown status", calendarSnapshot(calendarEvent("one", "STATUS:UNKNOWN\r\n"))},
		{"recurrence", calendarSnapshot(calendarEvent("one", "RRULE:FREQ=DAILY\r\n"))},
		{"legacy recurrence exclusion", calendarSnapshot(calendarEvent("one", "EXRULE:FREQ=DAILY\r\n"))},
		{"duration conflicts with end", calendarSnapshot(calendarEvent("one", "DURATION:P2D\r\n"))},
		{"unknown transparency", calendarSnapshot(calendarEvent("one", "TRANSP:MAYBE\r\n"))},
		{"timezone on date", calendarSnapshot(strings.Replace(calendarEvent("one", ""), "VALUE=DATE", "TZID=UTC", 1))},
		{"timestamp", calendarSnapshot(strings.Replace(calendarEvent("one", ""), "20270103", "20270103T150000Z", 1))},
		{"zero nights", calendarSnapshot(strings.Replace(calendarEvent("one", ""), "20270105", "20270103", 1))},
		{"truncated event", calendarSnapshot("BEGIN:VEVENT\r\nUID:one\r\n")},
		{"oversized snapshot", calendarSnapshot("X-TEST:" + strings.Repeat("a", 1<<20) + "\r\n")},
		{"second calendar", calendarSnapshot("") + calendarSnapshot("")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			events, err := readCalendar(tc.data)
			if err == nil || len(events) != 0 {
				t.Fatalf("invalid snapshot accepted: %v, %v", events, err)
			}
		})
	}
}

func TestCalendarBoundsIncludeCancelledEvents(t *testing.T) {
	var body strings.Builder
	for i := 0; i < 2001; i++ {
		body.WriteString(calendarEvent(strconv.Itoa(i), "STATUS:CANCELLED\r\n"))
	}
	if _, err := readCalendar(calendarSnapshot(body.String())); err == nil {
		t.Fatal("too many cancelled events accepted")
	}
}

func TestCalendarCompleteSnapshotCompatibility(t *testing.T) {
	t.Run("valid empty snapshot", func(t *testing.T) {
		events, err := readCalendar(calendarSnapshot(""))
		if err != nil || len(events) != 0 {
			t.Fatalf("complete empty export: %v, %v", events, err)
		}
	})
	t.Run("mixed case and folded uid", func(t *testing.T) {
		body := "begin:vevent\r\nuid:Case\r\n Sensitive\r\ndtstart;value=date:20270103\r\ndtend;value=date:20270105\r\nstatus:confirmed\r\ntransp:opaque\r\nend:vevent\r\n"
		events, err := readCalendar(calendarSnapshot(body))
		if err != nil || len(events) != 1 || events[0].UID != auth.HashToken("CaseSensitive") || events[0].Start != "2027-01-03" || events[0].End != "2027-01-05" {
			t.Fatalf("folded event: %v, %v", events, err)
		}
	})
	t.Run("valid cancellations keep other reservations", func(t *testing.T) {
		events, err := readCalendar(calendarSnapshot(calendarEvent("one", "STATUS:CANCELLED\r\n") + calendarEvent("two", "STATUS:TENTATIVE\r\n")))
		if err != nil || len(events) != 1 || events[0].UID != auth.HashToken("two") {
			t.Fatalf("complete snapshot: %v, %v", events, err)
		}
	})
	// What Google Calendar sends for a calendar's address: the whole calendar,
	// marked PUBLISH, with time zone rules and whole days shown as free.
	t.Run("ordinary export marked PUBLISH", func(t *testing.T) {
		zone := "BEGIN:VTIMEZONE\r\nTZID:Africa/Lagos\r\nBEGIN:STANDARD\r\nDTSTART:19700101T000000\r\nTZOFFSETFROM:+0100\r\nTZOFFSETTO:+0100\r\nEND:STANDARD\r\nEND:VTIMEZONE\r\n"
		events, err := readCalendar(calendarSnapshot("PRODID:-//Google Inc//Google Calendar 70.9054//EN\r\nCALSCALE:GREGORIAN\r\nMETHOD:PUBLISH\r\nX-WR-TIMEZONE:Africa/Lagos\r\n" + zone + calendarEvent("one", "STATUS:CONFIRMED\r\nTRANSP:TRANSPARENT\r\n")))
		if err != nil || len(events) != 1 || events[0].Start != "2027-01-03" || events[0].End != "2027-01-05" {
			t.Fatalf("whole calendar refused: %v, %v", events, err)
		}
	})
	t.Run("date-only legacy", func(t *testing.T) {
		events, err := readCalendar(calendarSnapshot(strings.ReplaceAll(calendarEvent("one", ""), ";VALUE=DATE", "")))
		if err != nil || len(events) != 1 {
			t.Fatalf("legacy: %v, %v", events, err)
		}
	})
}
