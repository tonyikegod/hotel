// Command bighotel fills a hotel database with three years of busy history,
// for speed tests only (T61). It never runs in production and is not part of
// the hms program.
//
// It uses the real hotel functions (bookings, check-in and out, bills, bar
// and restaurant orders, stock, shifts, the Activity log), moving the
// hotel's clock forward one day at a time, so the data looks like a real
// hotel's: 120 rooms, about 50,000 bookings, 200,000 bill lines, 100,000
// orders (their dishes cooked and served), 30,000 guests, 300 stock items with two years of moves, 50,000
// Activity log lines and 30 staff.
//
//	go run -tags devsqlite ./tools/bighotel -out /dev/shm/big/hotel.db
//	hms edge -data /dev/shm/big -listen :9090      # staff: admin / admin-password
//
// Writing to /dev/shm (memory) makes it take minutes instead of an hour,
// because the hotel database waits for the disk on every save (rule 4).
// Copy the folder elsewhere afterwards if you want to keep it.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"os"
	"path/filepath"
	"time"

	"hms/internal/hotel"
)

func main() {
	out := flag.String("out", "/dev/shm/big/hotel.db", "the hotel database to create (must not exist)")
	days := flag.Int("days", 3*365, "days of history, ending yesterday")
	rooms := flag.Int("rooms", 120, "rooms")
	perDay := flag.Int("bookings", 46, "bookings that arrive each day")
	orders := flag.Int("orders", 91, "bar and restaurant orders each day")
	guests := flag.Int("guests", 30000, "different guests")
	seed := flag.Int64("seed", 1, "random seed, so two runs make the same hotel")
	flag.Parse()
	if _, err := os.Stat(*out); err == nil {
		log.Fatalf("%s already exists; bighotel only makes a new hotel", *out)
	}
	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		log.Fatal(err)
	}
	h, err := hotel.Open(*out)
	if err != nil {
		log.Fatal(err)
	}
	defer h.Close()
	lagos, _ := time.LoadLocation("Africa/Lagos")
	h.Location = lagos
	var clock time.Time
	h.Now = func() time.Time { return clock }
	rnd := rand.New(rand.NewSource(*seed))
	ctx := context.Background()
	must := func(err error) {
		if err != nil {
			log.Fatal(err)
		}
	}
	today := time.Now().In(lagos)
	first := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, lagos).AddDate(0, 0, -*days)
	at := func(day time.Time, hour, min int) {
		clock = day.Add(time.Duration(hour)*time.Hour + time.Duration(min)*time.Minute)
	}
	at(first.AddDate(0, 0, -1), 9, 0)

	// ---- the hotel ----
	types := []hotel.RoomType{
		{Name: "Standard", Capacity: 2, RateKobo: 2500000, WeekendRateKobo: 2800000},
		{Name: "Deluxe", Capacity: 2, RateKobo: 3800000, WeekendRateKobo: 4200000},
		{Name: "Suite", Capacity: 4, RateKobo: 6500000},
	}
	for i := range types {
		types[i].SellOnline = true
		types[i], err = h.SaveRoomType(ctx, types[i])
		must(err)
	}
	var roomIDs []int64
	var roomRate []int64
	for i := 0; i < *rooms; i++ {
		t := types[0]
		switch {
		case i%10 == 9:
			t = types[2]
		case i%10 >= 6:
			t = types[1]
		}
		r, err := h.SaveRoom(ctx, hotel.Room{Number: fmt.Sprintf("%d%02d", 1+i/30, 1+i%30), RoomTypeID: t.ID, Active: true})
		must(err)
		roomIDs = append(roomIDs, r.ID)
		roomRate = append(roomRate, t.RateKobo)
	}
	roles := []string{"admin", "frontdesk", "frontdesk", "frontdesk", "frontdesk", "housekeeping", "housekeeping", "housekeeping", "housekeeping",
		"housekeeping", "housekeeping", "pos", "pos", "pos", "pos", "pos", "pos", "kitchen", "kitchen", "kitchen", "store", "store",
		"frontdesk", "pos", "housekeeping", "kitchen", "pos", "frontdesk", "housekeeping", "pos"}
	var staff []hotel.Actor
	for i, role := range roles {
		name := fmt.Sprintf("staff%02d", i+1)
		if i == 0 {
			name = "admin"
		}
		pw := "password-" + name
		if i == 0 {
			pw = "admin-password"
		}
		id, err := h.CreateStaff(ctx, name, pw, role)
		must(err)
		staff = append(staff, hotel.Actor{ID: id, Name: name})
	}
	desk := func() hotel.Actor { return staff[[]int{0, 1, 2, 3, 4, 22, 27}[rnd.Intn(7)]] }
	waiter := func() hotel.Actor { return staff[[]int{11, 12, 13, 14, 15, 16, 23, 26, 29}[rnd.Intn(9)]] }

	bar, err := h.SaveOutlet(ctx, hotel.Outlet{Name: "Bar", Active: true})
	must(err)
	rest, err := h.SaveOutlet(ctx, hotel.Outlet{Name: "Restaurant", Active: true})
	must(err)
	var menu []hotel.MenuItem
	for i, n := range []string{"Jollof rice", "Fried rice", "Pepper soup", "Suya", "Egusi and pounded yam", "Grilled fish", "Chicken and chips",
		"Ofada rice", "Asun", "Moi moi", "Plantain", "Club sandwich", "Pancakes", "Omelette", "Fruit salad"} {
		m, err := h.SaveMenuItem(ctx, hotel.MenuItem{OutletID: rest.ID, Name: n, Category: "Food", PriceKobo: int64(250000 + 50000*(i%8)), Kitchen: true, Active: true})
		must(err)
		menu = append(menu, m)
	}
	for i, n := range []string{"Chapman", "Star lager", "Gulder", "Guinness", "Coke", "Fanta", "Water", "Malt", "Red wine (glass)", "Hennessy (shot)",
		"Zobo", "Orange juice", "Coffee", "Tea", "Smirnoff Ice"} {
		m, err := h.SaveMenuItem(ctx, hotel.MenuItem{OutletID: bar.ID, Name: n, Category: "Drinks", PriceKobo: int64(50000 + 40000*(i%7)), Active: true})
		must(err)
		menu = append(menu, m)
	}
	for i := 1; i <= 20; i++ {
		_, err := h.SaveTable(ctx, hotel.Table{OutletID: rest.ID, Name: fmt.Sprintf("T%d", i), Seats: 4, Active: true})
		must(err)
	}
	var stock []int64
	for i := 0; i < 300; i++ {
		it, err := h.SaveStockItem(ctx, hotel.StockItem{Name: fmt.Sprintf("%s %d", []string{"Rice (bag)", "Tomato paste", "Soap", "Towel", "Toilet roll",
			"Star lager (crate)", "Vegetable oil", "Detergent", "Bulb", "Bedsheet"}[i%10], i/10+1), Unit: "unit", Category: []string{"Kitchen", "Housekeeping", "Bar"}[i%3],
			ReorderLevel: 5, CostKobo: int64(100000 + 5000*(i%40)), Active: true})
		must(err)
		stock = append(stock, it.ID)
	}

	// ---- guests: the first 30,000 bookings are new guests, then a mix ----
	type gst struct {
		id    int64
		name  string
		phone string
	}
	var known []gst
	first1 := []string{"Ada", "Chinedu", "Fatima", "Tunde", "Ngozi", "Emeka", "Aisha", "Segun", "Kemi", "Ibrahim", "Bisi", "Olu", "Zainab", "Uche", "Funmi", "Musa", "Halima", "Kunle", "Amaka", "Yusuf"}
	last1 := []string{"Obi", "Okafor", "Bello", "Adeyemi", "Eze", "Abubakar", "Okonkwo", "Adebayo", "Nwosu", "Lawal", "Balogun", "Usman", "Okeke", "Ogunleye", "Danjuma"}

	// ---- three years, one day at a time ----
	busyUntil := make([]string, len(roomIDs)) // the day each room is free again
	type stay struct {
		ref  string
		room int
		out  string
	}
	inHouse := map[string][]stay{} // check-out day → stays leaving that day
	var current []stay             // checked in today, for charging bar orders to rooms
	var totalBookings, totalOrders, totalLines, totalAudit, totalMoves int
	start := time.Now()
	for d := 0; d < *days; d++ {
		day := first.AddDate(0, 0, d)
		ds := day.Format("2006-01-02")

		// 07:00–11:00: guests leaving today pay what they owe and check out.
		for i, st := range inHouse[ds] {
			at(day, 7, i%240/60)
			f, err := h.Folio(ctx, st.ref)
			must(err)
			if f.BalanceKobo > 0 {
				_, err = h.AddFolioLine(ctx, st.ref, hotel.FolioLine{Kind: "payment", AmountKobo: f.BalanceKobo, Method: []string{"cash", "pos", "transfer"}[rnd.Intn(3)]}, desk())
				must(err)
				totalLines++
			}
			_, err = h.CheckOut(ctx, st.ref, false)
			must(err)
		}
		delete(inHouse, ds)

		// 08:00: the day's cash shifts open.
		at(day, 8, 0)
		var shifts []int64
		var shiftBy []hotel.Actor
		for _, who := range []hotel.Actor{staff[1], staff[11], staff[12]} {
			s, err := h.OpenShift(ctx, 2000000, who)
			if err == nil {
				shifts = append(shifts, s.ID)
				shiftBy = append(shiftBy, who)
			}
		}

		// 12:00–18:00: today's guests book (walk-ins and reservations made
		// that day, to keep the generator simple) and check in.
		current = current[:0]
		for b := 0; b < *perDay+rnd.Intn(7)-3; b++ {
			at(day, 12 + b*6 / *perDay, b%60)
			nights := 1 + rnd.Intn(3)
			out := day.AddDate(0, 0, nights).Format("2006-01-02")
			room := -1
			for try := 0; try < 6 && room < 0; try++ {
				i := rnd.Intn(len(roomIDs))
				if busyUntil[i] <= ds {
					room = i
				}
			}
			for i := 0; room < 0 && i < len(roomIDs); i++ {
				if busyUntil[i] <= ds {
					room = i
				}
			}
			if room < 0 {
				break // full tonight
			}
			req := hotel.DeskBooking{RoomID: roomIDs[room], CheckIn: ds, CheckOut: out, CheckInNow: false, By: desk(),
				DepositKobo: roomRate[room] * int64(nights) / 2, DepositMethod: []string{"cash", "pos", "transfer"}[rnd.Intn(3)]}
			if len(known) < *guests {
				g := gst{name: first1[rnd.Intn(len(first1))] + " " + last1[rnd.Intn(len(last1))], phone: fmt.Sprintf("+23480%08d", len(known)+1)}
				req.Guest = hotel.Guest{Name: g.name, Phone: g.phone}
				bk, err := h.CreateDeskBooking(ctx, req)
				must(err)
				g.id = bk.GuestID
				known = append(known, g)
				req.CheckIn = bk.Ref // reuse the field to carry the ref below
			} else {
				g := known[rnd.Intn(len(known))]
				req.GuestID, req.Guest = g.id, hotel.Guest{Name: g.name, Phone: g.phone}
				bk, err := h.CreateDeskBooking(ctx, req)
				must(err)
				req.CheckIn = bk.Ref
			}
			ref := req.CheckIn
			totalBookings++
			totalLines++ // the deposit
			busyUntil[room] = out
			if rnd.Intn(25) == 0 { // about 4% never come
				_, err := h.NoShow(ctx, ref)
				must(err)
				busyUntil[room] = ds
				continue
			}
			_, err = h.CheckIn(ctx, ref)
			must(err)
			st := stay{ref: ref, room: room, out: out}
			inHouse[out] = append(inHouse[out], st)
			current = append(current, st)
			// One or two extra charges on most bills: laundry, minibar, extra bed.
			for c := 0; c < 1+rnd.Intn(2); c++ {
				_, err = h.AddFolioLine(ctx, ref, hotel.FolioLine{Kind: "charge", Description: []string{"Laundry", "Minibar", "Extra bed", "Airport pickup"}[rnd.Intn(4)],
					AmountKobo: int64(300000 + 100000*rnd.Intn(10))}, desk())
				must(err)
				totalLines++
			}
		}

		// 10:00–23:00: bar and restaurant orders; one in five charged to a room.
		for o := 0; o < *orders+rnd.Intn(11)-5; o++ {
			at(day, 10 + o*13 / *orders, o%60)
			outlet := bar.ID
			if o%2 == 0 {
				outlet = rest.ID
			}
			who := waiter()
			ord, err := h.OpenOrder(ctx, outlet, "", who)
			must(err)
			for k := 0; k < 1+rnd.Intn(3); k++ {
				m := menu[rnd.Intn(len(menu))]
				if m.OutletID != outlet {
					continue
				}
				ord, err = h.AddToOrder(ctx, ord.Ref, m.ID, 1+rnd.Intn(2), "", who)
				must(err)
			}
			if len(ord.Lines) == 0 {
				m := menu[0]
				if outlet == bar.ID {
					m = menu[len(menu)-1]
				}
				ord, err = h.AddToOrder(ctx, ord.Ref, m.ID, 1, "", who)
				must(err)
			}
			// The kitchen cooks and serves each dish (the last day's stay on the board).
			if d < *days-1 {
				for _, l := range ord.Lines {
					if l.KitchenStatus != "new" {
						continue
					}
					for k, st := range []string{"preparing", "ready", "served"} {
						clock = clock.Add(time.Duration(4+k*6+rnd.Intn(6)) * time.Minute)
						must(h.SetKitchenStatus(ctx, l.ID, st))
					}
				}
			}
			if len(current) > 0 && rnd.Intn(5) == 0 {
				_, err = h.ChargeOrderToRoom(ctx, ord.Ref, current[rnd.Intn(len(current))].ref, who)
				totalLines++
			} else {
				_, err = h.PayOrder(ctx, ord.Ref, []string{"cash", "pos", "transfer"}[rnd.Intn(3)], who)
			}
			must(err)
			totalOrders++
		}

		// Stock moves for the last two years: deliveries and issues.
		if d >= *days-730 {
			for m := 0; m < 20; m++ {
				at(day, 9+m/3, m)
				item := stock[rnd.Intn(len(stock))]
				if m%3 == 0 {
					_, err = h.MoveStock(ctx, item, "receive", float64(10+rnd.Intn(20)), "Delivery", staff[20])
				} else {
					_, err = h.MoveStock(ctx, item, "issue", 1, []string{"Bar", "Kitchen", "Housekeeping"}[rnd.Intn(3)], staff[21])
					if hotel.CodeOf(err) == "invalid" || hotel.CodeOf(err) == "out_of_stock" {
						err = nil
					}
				}
				must(err)
				totalMoves++
			}
		}

		// The Activity log: about 46 entries a day (sign-ins, edits, prints).
		for a := 0; a < 46; a++ {
			at(day, 7+a/4, a)
			who := staff[rnd.Intn(len(staff))]
			must(h.Audit(ctx, who, []string{"login", "booking.print", "guest.update", "price.change", "room.dnd", "stock.count"}[rnd.Intn(6)],
				fmt.Sprintf("item %d", rnd.Intn(1000)), ""))
			totalAudit++
		}

		// 23:30: the day's cash shifts close, counted right.
		at(day, 23, 30)
		for i, id := range shifts {
			s, err := h.GetShift(ctx, id, false)
			must(err)
			_, err = h.CloseShift(ctx, id, hotel.ShiftClose{CountedCashKobo: s.ExpectedCashKobo}, shiftBy[i])
			must(err)
		}
		if d%30 == 0 {
			log.Printf("%s: %d bookings, %d orders, %d bill lines, %d audit lines, %d stock moves, %s so far",
				ds, totalBookings, totalOrders, totalLines, totalAudit, totalMoves, time.Since(start).Round(time.Second))
		}
	}
	log.Printf("done: %d rooms, %d guests, %d bookings, %d orders, %d bill lines (and order lines), %d Activity log lines, %d stock moves, 30 staff, in %s",
		len(roomIDs), len(known), totalBookings, totalOrders, totalLines, totalAudit, totalMoves, time.Since(start).Round(time.Second))
	log.Printf("guests still in the hotel tonight: %d; open the hotel with: hms edge -data %s (admin / admin-password)", len(current), filepath.Dir(*out))
}
