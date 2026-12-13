package hotel

import (
	"context"
	"testing"
	"time"
)

func TestKitchenRun(t *testing.T) {
	ctx := context.Background()
	h, c, out, by := posSetup(t)
	seed(t, h, "101")
	rooms, _ := h.ListRooms(ctx)
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: h.Today(), CheckOut: addDays(h.Today(), 1), Guest: guest, CheckInNow: true})
	if err != nil {
		t.Fatal(err)
	}
	m, err := h.SaveMenuItem(ctx, MenuItem{OutletID: out.ID, Name: "Rice", Kitchen: true, Active: true, PriceKobo: 200000})
	if err != nil {
		t.Fatal(err)
	}
	for _, room := range []bool{false, true} {
		o, _ := h.OpenOrder(ctx, out.ID, "Table", by)
		o = add(t, h, o.Ref, m, 2)
		id := o.Lines[0].ID
		if room {
			o, err = h.ChargeForService(ctx, o.Ref, b.Ref, by, true)
			if err != nil || !o.RoomService {
				t.Fatal(o, err)
			}
			f, _ := h.Folio(ctx, b.Ref)
			if f.ChargesKobo != 400000 || f.Lines[0].Reference != o.Ref {
				t.Fatal(f)
			}
		}
		for _, step := range []string{"preparing", "ready", "recall", "ready"} {
			c.advance(time.Minute)
			if err := h.SetKitchenStatus(ctx, id, step); err != nil {
				t.Fatal(err)
			}
		}
		if room {
			if h.SetKitchenStatus(ctx, id, "served") == nil || h.RunDish(ctx, id, "delivered", by) == nil {
				t.Fatal("skipped dispatch")
			}
			for _, step := range []string{"dispatched", "delivered", "delivered"} {
				if err := h.RunDish(ctx, id, step, by); err != nil {
					t.Fatal(err)
				}
			}
			o, _ = h.GetOrder(ctx, o.Ref)
			l := o.Lines[0]
			if l.Runner != by.Name || l.DeliveredAt == "" || l.DispatchedAt == "" || l.StartedAt == "" || l.ServedAt == "" {
				t.Fatal(l)
			}
		} else {
			for _, step := range []string{"served", "undo", "served"} {
				if err := h.SetKitchenStatus(ctx, id, step); err != nil {
					t.Fatal(err)
				}
			}
			recent, err := h.RecentServed(ctx)
			if err != nil || len(recent) != 1 {
				t.Fatal(recent, err)
			}
		}
	}
	stats, e := h.KitchenReport(ctx, h.Today())
	if e != nil || len(stats) != 1 || stats[0].Hour != "10:00" || stats[0].Seconds != 240 || stats[0].Count != 4 {
		t.Fatal(stats, e)
	}
}
