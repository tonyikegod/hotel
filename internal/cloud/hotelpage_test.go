package cloud

import (
	"context"
	"fmt"
	"testing"
)

// The banner shows the average of the hotel's reviews once there are three,
// leaving out removed reviews and other hotels' (T124).
func TestRatingLine(t *testing.T) {
	s, h, other := mediaServer(t)
	ctx := context.Background()
	add := func(tid int64, ref string, rating, removed int) {
		t.Helper()
		if _, err := s.control.db.Exec(`INSERT INTO stay_reviews(tenant_id,booking_ref,created_at,rating,submitted_at,removed) VALUES(?,?,?,?,?,?)`,
			tid, ref, "2026-12-01T10:00:00Z", rating, "2026-12-02T10:00:00Z", removed); err != nil {
			t.Fatal(err)
		}
	}
	add(h.ID, "A1", 5, 0)
	add(h.ID, "A2", 4, 0)
	add(h.ID, "A3", 1, 1) // removed
	add(other.ID, "B1", 1, 0)
	if got := s.ratingLine(ctx, h.ID); got != "" {
		t.Fatalf("two reviews should show no rating, got %q", got)
	}
	add(h.ID, "A4", 5, 0)
	if got, want := s.ratingLine(ctx, h.ID), fmt.Sprintf("%.1f · 3 reviews", 14.0/3); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestStars(t *testing.T) {
	for n, want := range map[int]string{4: "★★★★☆", 5: "★★★★★", 0: "☆☆☆☆☆", 9: "★★★★★"} {
		if got := stars(n); got != want {
			t.Errorf("stars(%d) = %q, want %q", n, got, want)
		}
	}
}
