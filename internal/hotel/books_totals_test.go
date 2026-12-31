package hotel

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"math/rand/v2"
	"testing"
	"time"
)

// Adding up a day's sales in the database gives the same kobo, account by
// account, day by day and guest by guest, as reading every order: with odd
// prices, discounts, split and missing payments, orders on a guest's bill,
// taxes that start and stop, and days that begin at midnight here.
func TestSaleTotalsMatchEveryOrder(t *testing.T) {
	for _, zone := range []string{"Africa/Lagos", "Asia/Kolkata", "Europe/London"} { // half hours, summer time
		t.Run(zone, func(t *testing.T) {
			ctx := context.Background()
			c := &clock{time.Date(2026, 6, 30, 9, 0, 0, 0, time.UTC)}
			h := newTestHotel(t, c)
			loc, err := time.LoadLocation(zone)
			if err != nil {
				t.Skip(err)
			}
			h.Location = loc
			seed(t, h, "101", "102", "103")
			var outlets []int64
			for _, name := range []string{"Bar", "Kitchen"} {
				o, err := h.SaveOutlet(ctx, Outlet{Name: name, Active: true})
				if err != nil {
					t.Fatal(err)
				}
				outlets = append(outlets, o.ID)
			}
			rng := rand.New(rand.NewPCG(194, 1))
			start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
			err = h.write(ctx, func(tx *sql.Tx) error {
				run := func(query string, args ...any) int64 {
					res, err := tx.Exec(query, args...)
					if err != nil {
						t.Fatal(query, err)
					}
					id, _ := res.LastInsertId()
					return id
				}
				for _, x := range [][]any{{"VAT", 750, "all", "2026-01-01", ""}, {"Levy", 333, "all", "2026-03-20", "2026-05-02"}, {"Rooms", 500, "rooms", "2026-01-01", ""}} {
					run(`INSERT INTO taxes (name, rate_bp, applies_to, in_bar_prices, active, effective_from, effective_to, updated_at) VALUES (?, ?, ?, 1, 1, ?, ?, '')`, x...)
				}
				guest := run(`INSERT INTO guests (name, phone, updated_at) VALUES ('Guest', '', '')`)
				var stays []int64
				for i := range 30 {
					in := start.AddDate(0, 0, rng.IntN(110)).Format(dateLayout)
					stays = append(stays, run(`INSERT INTO bookings (ref, room_id, guest_id, check_in, check_out, status, source, total_kobo, created_at, updated_at)
						VALUES (?, ?, ?, ?, ?, 'checked_out', 'desk', 1000001, ?, ?)`, fmt.Sprint("T", i), 1+i%3, guest, in, addDays(in, 3), in, in))
				}
				for i := range 1500 {
					at := ts(start.Add(time.Duration(rng.IntN(115*24*3600)) * time.Second))
					total := int64(rng.IntN(40)) * 12_345
					subtotal := total
					switch rng.IntN(6) {
					case 0:
						subtotal += int64(rng.IntN(9999))
					case 1:
						subtotal = 0 // orders from before discounts
					}
					var charged int64
					var stay any
					status := "paid"
					switch rng.IntN(5) {
					case 0:
						charged, status, stay = total, "charged", stays[rng.IntN(len(stays))]
					case 1:
						charged, stay = total/3, stays[rng.IntN(len(stays))]
					case 2:
						stay = stays[rng.IntN(len(stays))]
					}
					if rng.IntN(20) == 0 {
						status = "void"
					}
					id := run(`INSERT INTO orders (ref, outlet_id, booking_id, status, subtotal_kobo, total_kobo, charged_kobo, method, created_at, closed_at, updated_at)
						VALUES (?, ?, ?, ?, ?, ?, ?, '', ?, ?, ?)`, fmt.Sprint("ORD-", i), outlets[rng.IntN(2)], stay, status, subtotal, total, charged, at, at, at)
					left := total - charged
					for _, m := range []string{"cash", "pos", "transfer"} {
						part := left
						if m != "transfer" {
							part = rng.Int64N(left + 1)
						} else if rng.IntN(8) == 0 {
							continue // some of the payment was never recorded
						}
						if left -= part; part > 0 {
							run(`INSERT INTO order_payments (order_id, method, amount_kobo, created_at) VALUES (?, ?, ?, ?)`, id, m, part, at)
						}
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			guests := func(list []JournalEntry) map[string]int64 {
				p := position{map[string]int64{}, map[string]int64{}}
				for _, e := range list {
					for _, l := range e.Lines {
						p.add(l)
					}
				}
				return p.guests
			}
			sales := 0
			for range 15 {
				from := start.AddDate(0, 0, rng.IntN(100)).Format(dateLayout)
				to := addDays(from, 1+rng.IntN(60))
				if want, got := barTaxOrderByOrder(t, h, from, to), barTaxQuick(t, h, from, to); !maps.Equal(want, got) {
					t.Fatalf("%s to %s: tax in bar prices is %v, order by order %v", from, to, got, want)
				}
				every, err := h.books(h.db, from, to)
				if err != nil {
					t.Fatal(err)
				}
				quick, err := h.totals(h.db, from, to)
				if err != nil {
					t.Fatal(err)
				}
				sales += len(every) - len(quick)
				if !sameNets(netsOf(every), netsOf(quick)) {
					t.Fatalf("%s to %s: the day totals differ", from, to)
				}
				if !maps.Equal(guests(every), guests(quick)) {
					t.Fatalf("%s to %s: what guests owe differs", from, to)
				}
			}
			if sales < 500 {
				t.Fatal("the totals read as many entries as the full journal", sales)
			}
		})
	}
}

type barLine struct{ sales, tax int64 }

func barTaxQuick(t *testing.T, h *Hotel, from, to string) map[string]barLine {
	t.Helper()
	fromUTC, _ := h.dayBoundsUTC(from)
	toUTC, _ := h.dayBoundsUTC(to)
	list, _, err := h.barTaxes(context.Background(), fromUTC, toUTC)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]barLine{}
	for _, x := range list {
		out[x.Name] = barLine{x.SalesKobo, x.AmountKobo}
	}
	return out
}

// barTaxOrderByOrder is the same answer the long way: VAT is always there,
// the levy only between its two dates.
func barTaxOrderByOrder(t *testing.T, h *Hotel, from, to string) map[string]barLine {
	t.Helper()
	fromUTC, _ := h.dayBoundsUTC(from)
	toUTC, _ := h.dayBoundsUTC(to)
	rows, err := h.db.Query(`SELECT o.closed_at, o.total_kobo, o.charged_kobo, COALESCE(b.check_in, '') FROM orders o LEFT JOIN bookings b ON b.id = o.booking_id
		WHERE o.status IN ('paid', 'charged') AND o.closed_at >= ? AND o.closed_at < ?`, fromUTC, toUTC)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plain, both int64
	for rows.Next() {
		var at, checkIn string
		var total, charged int64
		if err := rows.Scan(&at, &total, &charged, &checkIn); err != nil {
			t.Fatal(err)
		}
		add := func(day string, kobo int64) {
			if day >= "2026-03-20" && day < "2026-05-02" {
				both += kobo
			} else {
				plain += kobo
			}
		}
		day := h.localDate(at)
		add(day, total-charged)
		if checkIn != "" {
			day = checkIn
		}
		add(day, charged)
	}
	half := func(a, b int64) int64 { return (2*a + b) / (2 * b) }
	out := map[string]barLine{}
	if plain+both > 0 {
		out["VAT"] = barLine{plain + both, half(plain*750, 10750) + half(both*750, 11083)}
	}
	if both > 0 {
		out["Levy"] = barLine{both, half(both*333, 11083)}
	}
	return out
}
