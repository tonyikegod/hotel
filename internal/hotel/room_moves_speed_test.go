package hotel

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"
)

// HMS_MEASURE=1 times what asks for free rooms, with 60 rooms and about
// 20,000 stays, 200 of which change room.
func TestMeasureFreeRooms(t *testing.T) {
	if os.Getenv("HMS_MEASURE") == "" {
		t.Skip("set HMS_MEASURE=1 to measure")
	}
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	var numbers []string
	for i := range 60 {
		numbers = append(numbers, fmt.Sprint(101+i))
	}
	seed(t, h, numbers...)
	do := func(q string) {
		if _, err := h.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	do(`INSERT INTO guests(id,name,updated_at) VALUES(1,'Ada','')`)
	do(`WITH RECURSIVE k(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM k WHERE i<19999) INSERT INTO bookings(ref,room_id,guest_id,check_in,check_out,status,source,total_kobo,created_at,updated_at)
		SELECT 'S'||i,i%60+1,1,date('2024-01-01','+'||(i/60*3)||' days'),date('2024-01-01','+'||(i/60*3+3)||' days'),
		CASE WHEN date('2024-01-01','+'||(i/60*3+3)||' days')<'2026-12-01' THEN 'checked_out' ELSE 'confirmed' END,'desk',100,'','' FROM k`)
	if _, err := h.db.Exec(`SELECT 1 FROM stay_rooms`); err == nil {
		do(`INSERT INTO booking_rooms(booking_id,room_id,from_date,to_date,created_at,updated_at) SELECT id,room_id,check_in,check_out,'','' FROM bookings WHERE id%100=0`)
	}
	for name, f := range map[string]func() error{
		"desk list":    func() error { _, err := h.FreeRooms(ctx, "2026-12-20", "2026-12-23"); return err },
		"online dates": func() error { _, err := h.Availability(ctx, "2026-12-20", "2026-12-23", true); return err },
		"calendar":     func() error { _, err := h.Calendar(ctx, "2026-12-01", 30); return err },
		"for search":   func() error { _, err := h.OpenNights(ctx); return err },
		"room board":   func() error { _, err := h.RoomBoard(ctx); return err },
	} {
		began := time.Now()
		for range 50 {
			if err := f(); err != nil {
				t.Fatal(err)
			}
		}
		fmt.Printf("%-13s %6.2f ms\n", name, float64(time.Since(began).Microseconds())/50000)
	}
}
