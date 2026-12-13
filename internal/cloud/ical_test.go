package cloud

import "testing"

func TestInvalidCalendar(t *testing.T) {
	for _, s := range []string{"", "BEGIN:VCALENDAR", "BEGIN:VCALENDAR\nBEGIN:VEVENT\nEND:VCALENDAR", "BEGIN:VCALENDAR\nBEGIN:VEVENT\nRRULE:FREQ=DAILY\nEND:VEVENT\nEND:VCALENDAR"} {
		if _, err := readCalendar(s); err == nil {
			t.Fatal("would clear blocks")
		}
	}
}
