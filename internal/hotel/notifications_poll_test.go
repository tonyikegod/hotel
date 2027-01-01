package hotel

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestNotificationPollKeepsFullUnreadCount(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	staffID, err := h.CreateStaffNamed(ctx, "desk", "Desk", "password-desk", "frontdesk")
	if err != nil {
		t.Fatal(err)
	}
	otherID, err := h.CreateStaffNamed(ctx, "store", "Store", "password-store", "store")
	if err != nil {
		t.Fatal(err)
	}
	st, err := h.GetStaff(ctx, staffID)
	if err != nil {
		t.Fatal(err)
	}
	other, err := h.GetStaff(ctx, otherID)
	if err != nil {
		t.Fatal(err)
	}
	var first, second, newest int64
	err = h.write(ctx, func(tx *sql.Tx) error {
		for i := 0; i < 1000; i++ {
			if err := h.notify(tx, h.now(), NoteFault, "Repair", "Role message", "#/maintenance", ""); err != nil {
				return err
			}
			if i == 0 {
				if err := tx.QueryRow(`SELECT MAX(id) FROM notifications`).Scan(&first); err != nil {
					return err
				}
			}
			if i == 1 {
				if err := tx.QueryRow(`SELECT MAX(id) FROM notifications`).Scan(&second); err != nil {
					return err
				}
			}
		}
		if err := h.notifyStaff(tx, h.now(), st.ID, NoteFaultJob, "Personal", "For desk", "#/maintenance"); err != nil {
			return err
		}
		if err := tx.QueryRow(`SELECT MAX(id) FROM notifications`).Scan(&newest); err != nil {
			return err
		}
		if err := h.notifyStaff(tx, h.now(), other.ID, NoteFaultJob, "Other", "Not for desk", "#/maintenance"); err != nil {
			return err
		}
		return h.notify(tx, h.now().AddDate(0, 0, -8), NoteFault, "Old", "Outside window", "#/maintenance", "")
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.MarkNotificationsRead(ctx, st, []int64{first}, 0); err != nil {
		t.Fatal(err)
	}
	if err := h.RemoveNotification(ctx, st, second); err != nil {
		t.Fatal(err)
	}
	for _, limit := range []int{30, 1, 0, -1, 2000} {
		got, err := h.StaffNotifications(ctx, st, limit)
		if err != nil {
			t.Fatal(err)
		}
		want := limit
		if want < 0 {
			want = 0
		}
		if want > 1000 {
			want = 1000
		}
		if got.Unread != 999 || len(got.Items) != want || got.Items == nil {
			t.Fatalf("limit %d: count=%d items=%d", limit, got.Unread, len(got.Items))
		}
		for i, n := range got.Items {
			if n.ID == second || n.ID > newest || (i > 0 && got.Items[i-1].ID <= n.ID) {
				t.Fatalf("unexpected item/order at %d: %+v", i, n)
			}
		}
		if want > 0 && got.Items[0].ID != newest {
			t.Fatalf("latest personal notification missing: %+v", got.Items[0])
		}
		if want == 1000 && (got.Items[999].ID != first || !got.Items[999].Read) {
			t.Fatalf("oldest read item missing: %+v", got.Items[999])
		}
	}
	got, err := h.StaffNotifications(ctx, other, 30)
	if err != nil || got.Unread != 1 || len(got.Items) != 1 || got.Items[0].Title != "Other" {
		t.Fatalf("other staff: %+v, %v", got, err)
	}
	c.advance(8 * 24 * time.Hour)
	got, err = h.StaffNotifications(ctx, st, 30)
	if err != nil || got.Unread != 0 || len(got.Items) != 0 || got.Items == nil {
		t.Fatalf("expired history: %+v, %v", got, err)
	}
}

// "Mark all as read" covers what the person had on the screen; one that came
// in meanwhile stays unread. Long text is cut between letters (T241).
func TestMarkAllLeavesWhatCameLater(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	id, err := h.CreateStaffNamed(ctx, "desk", "Desk", "password-desk", "frontdesk")
	if err != nil {
		t.Fatal(err)
	}
	st, _ := h.GetStaff(ctx, id)
	add := func(body string) {
		t.Helper()
		if err := h.write(ctx, func(tx *sql.Tx) error { return h.notify(tx, h.now(), NoteFault, "Repair", body, "", "") }); err != nil {
			t.Fatal(err)
		}
	}
	add("first")
	seen, _ := h.StaffNotifications(ctx, st, 30)
	add(strings.Repeat("a", 399) + "₦5,000") // the naira sign would be cut in half
	if err := h.MarkNotificationsRead(ctx, st, nil, seen.Items[0].ID); err != nil {
		t.Fatal(err)
	}
	got, _ := h.StaffNotifications(ctx, st, 30)
	if got.Unread != 1 || got.Items[0].Read || !got.Items[1].Read {
		t.Errorf("%d unread, %+v", got.Unread, got.Items)
	}
	if !utf8.ValidString(got.Items[0].Body) || len(got.Items[0].Body) != 399 {
		t.Errorf("cut inside a letter: %q", got.Items[0].Body[390:])
	}
}
