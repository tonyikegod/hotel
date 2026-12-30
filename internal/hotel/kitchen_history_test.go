package hotel

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// kitchenHistory fills a hotel with old, finished orders (T135).
func kitchenHistory(t testing.TB, h *Hotel, outlet, dish int64, orders int) {
	t.Helper()
	old := ts(h.now().AddDate(0, 0, -30))
	if _, err := h.db.Exec(`WITH RECURSIVE k(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM k WHERE i<?1)
		INSERT INTO orders(id,ref,outlet_id,status,total_kobo,staff_id,staff_name,created_at,closed_at,updated_at)
		SELECT 100000+i,'OLD-'||i,?2,'paid',100,1,'x',?3,?3,?3 FROM k`, orders, outlet, old); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(`WITH RECURSIVE k(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM k WHERE i<?1)
		INSERT INTO order_lines(id,order_id,menu_item_id,name,qty,price_kobo,kitchen_status,served_at,ready_at,created_at,updated_at)
		SELECT 1000000+i,100000+(i+2)/3,?2,'Rice',1,100,'served',?3,?3,?3,?3 FROM k`, orders*3, dish, old); err != nil {
		t.Fatal(err)
	}
}

func TestMeasureKitchen(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("HMS_KITCHEN_ORDERS"))
	if n == 0 {
		t.Skip("set HMS_KITCHEN_ORDERS to measure")
	}
	h, _, bar, by := posSetup(t)
	dish := item(t, h, bar.ID, "Jollof", 100)
	_ = by
	kitchenHistory(t, h, bar.ID, dish.ID, n)
	h.db.Exec(`ANALYZE`)
	for name, f := range map[string]func() (int, error){
		"board":   func() (int, error) { l, e := h.KitchenTickets(context.Background()); return len(l), e },
		"service": func() (int, error) { l, e := h.ServiceBoard(context.Background(), 1); return len(l), e },
		"served":  func() (int, error) { l, e := h.RecentServed(context.Background()); return len(l), e },
	} {
		began := time.Now()
		var got int
		for range 20 {
			var err error
			if got, err = f(); err != nil {
				t.Fatal(err)
			}
		}
		fmt.Printf("%-8s %6.2f ms, %d orders\n", name, float64(time.Since(began).Microseconds())/20000, got)
	}
}

// Years of finished orders must not slow the boards down or push an old
// ticket that nobody finished off them (T135).
func TestKitchenBoardsWithLongHistory(t *testing.T) {
	ctx := context.Background()
	h, c, bar, by := posSetup(t)
	dish, err := h.SaveMenuItem(ctx, MenuItem{OutletID: bar.ID, Name: "Jollof", PriceKobo: 100, Active: true, Kitchen: true})
	if err != nil {
		t.Fatal(err)
	}
	order := func(label string) Order {
		t.Helper()
		o, err := h.OpenOrder(ctx, bar.ID, label, by)
		if err != nil {
			t.Fatal(err)
		}
		return add(t, h, o.Ref, dish, 1)
	}
	forgotten := order("forgotten")
	kitchenHistory(t, h, bar.ID, dish.ID, 3000)
	h.db.Exec(`ANALYZE`)
	c.advance(48 * time.Hour)
	fresh := order("fresh")
	refs := func(l []Order, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		s := ""
		for _, o := range l {
			s += o.Label + " "
		}
		return s
	}
	if got := refs(h.KitchenTickets(ctx)); got != "forgotten fresh " {
		t.Fatalf("board: %q", got)
	}
	line := fresh.Lines[0].ID
	if err := h.SetKitchenStatus(ctx, line, "ready"); err != nil {
		t.Fatal(err)
	}
	if got := refs(h.ServiceBoard(ctx, 999)); got != "fresh " {
		t.Fatalf("ready for any waiter: %q", got)
	}
	if got := refs(h.ServiceBoard(ctx, by.ID)); got != "forgotten fresh " {
		t.Fatalf("the waiter's own open orders too: %q", got)
	}
	if err := h.SetKitchenStatus(ctx, line, "served"); err != nil {
		t.Fatal(err)
	}
	if got := refs(h.RecentServed(ctx)); got != "fresh " {
		t.Fatalf("served lately: %q", got)
	}
	if got := refs(h.KitchenTickets(ctx)); got != "forgotten " {
		t.Fatalf("board after serving: %q", got)
	}
	_ = forgotten
	// None of them may read every order or dish.
	for name, q := range map[string]string{
		"board":  `SELECT l.order_id FROM ` + workingDishes,
		"served": `SELECT order_id FROM order_lines INDEXED BY order_lines_kitchen WHERE kitchen_status='served' AND served_at>='2026' AND voided=0`,
		"open":   `SELECT id FROM orders INDEXED BY orders_open_staff WHERE status='open' AND staff_id=1`,
	} {
		rows, err := h.db.Query(`EXPLAIN QUERY PLAN ` + q)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var a, b, c int
			var d string
			rows.Scan(&a, &b, &c, &d)
			if strings.HasPrefix(d, "SCAN") && !strings.Contains(d, "order_lines_working") { // that one holds only unfinished dishes
				t.Errorf("%s reads everything: %s", name, d)
			}
		}
		rows.Close()
	}
}
