package importer

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"hms/internal/auth"
	"hms/internal/hotel"
)

// Login is a staff account created during import, with its first password.
type Login struct {
	Username string
	Name     string
	Role     string
	Password string
}

// Result says what was imported.
type Result struct {
	Counts   map[string]int
	Warnings []string
	Logins   []Login
}

type staffPlan struct {
	Username, Name, Role string
}

// ---- value helpers ----

func (r Row) s(cols ...string) string {
	for _, c := range cols {
		if v := r[c]; v != nil && strings.TrimSpace(*v) != "" {
			return strings.TrimSpace(*v)
		}
	}
	return ""
}

func (r Row) id(cols ...string) int64 {
	n, _ := strconv.ParseInt(r.s(cols...), 10, 64)
	return n
}

func (r Row) flag(def bool, cols ...string) bool {
	v := strings.ToLower(r.s(cols...))
	switch v {
	case "":
		return def
	case "0", "false", "no", "n", "inactive", "disabled":
		return false
	}
	return true
}

// money turns "12500.50" into 1250050 kobo without floating-point error.
func money(s string) int64 {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", "")
	if s == "" {
		return 0
	}
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimLeft(s, "+-")
	whole, frac, _ := strings.Cut(s, ".")
	w, _ := strconv.ParseInt(whole, 10, 64)
	frac += "000"
	k, _ := strconv.ParseInt(frac[:2], 10, 64)
	if frac[2] >= '5' {
		k++
	}
	v := w*100 + k
	if neg {
		v = -v
	}
	return v
}

func qty(s string) float64 {
	f, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return f
}

func date(s string) string {
	if len(s) >= 10 {
		if _, err := time.Parse("2006-01-02", s[:10]); err == nil {
			return s[:10]
		}
	}
	return ""
}

var lagos = func() *time.Location {
	if l, err := time.LoadLocation("Africa/Lagos"); err == nil {
		return l
	}
	return time.UTC
}()

// stamp turns a MySQL DATETIME (hotel local time) into RFC 3339 UTC.
func stamp(s string) string {
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02"} {
		if len(s) >= len(layout) {
			if t, err := time.ParseInLocation(layout, s[:len(layout)], lagos); err == nil {
				return t.UTC().Format(time.RFC3339)
			}
		}
	}
	return ""
}

func (d *Dump) rows(names ...string) []Row {
	for _, n := range names {
		if t := d.Tables[n]; t != nil {
			return t.Rows
		}
	}
	return nil
}

// ---- mapping ----

func hkStatus(s string) string {
	s = strings.ToLower(s)
	switch {
	case strings.Contains(s, "maint"), strings.Contains(s, "order"), strings.Contains(s, "service"), strings.Contains(s, "block"):
		return "out_of_order"
	case strings.Contains(s, "dirty"), s == "cleaning", s == "needs_cleaning":
		return "dirty"
	case strings.Contains(s, "inspect"):
		return "inspected"
	}
	return "clean"
}

func bookingStatus(s string) (string, bool) {
	switch strings.ToLower(strings.ReplaceAll(s, " ", "_")) {
	case "pending", "reserved", "confirmed", "booked", "guaranteed", "tentative", "":
		return "confirmed", true
	case "checked_in", "in_house", "checkedin", "occupied":
		return "checked_in", true
	case "checked_out", "checkedout", "completed", "departed":
		return "checked_out", true
	case "cancelled", "canceled", "void":
		return "cancelled", true
	case "no_show", "noshow":
		return "no_show", true
	}
	return "confirmed", false
}

func method(s string) string {
	s = strings.ToLower(s)
	switch {
	case s == "cash":
		return "cash"
	case strings.Contains(s, "paystack"), strings.Contains(s, "online"), strings.Contains(s, "flutter"):
		return "paystack"
	case strings.Contains(s, "transfer"), strings.Contains(s, "bank"):
		return "transfer"
	case strings.Contains(s, "pos"), strings.Contains(s, "card"):
		return "pos"
	}
	return "other"
}

func staffRole(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "admin"), strings.Contains(n, "owner"), strings.Contains(n, "manager"), strings.Contains(n, "director"):
		return "admin"
	case strings.Contains(n, "house"), strings.Contains(n, "clean"), strings.Contains(n, "laundry"):
		return "housekeeping"
	case strings.Contains(n, "kitchen"), strings.Contains(n, "chef"), strings.Contains(n, "cook"):
		return "kitchen"
	case strings.Contains(n, "store"), strings.Contains(n, "inventory"), strings.Contains(n, "stock"):
		return "store"
	case strings.Contains(n, "bar"), strings.Contains(n, "waiter"), strings.Contains(n, "cashier"), strings.Contains(n, "pos"), strings.Contains(n, "restaurant"):
		return "pos"
	}
	return "frontdesk"
}

// Plan maps the old tables to HMS without writing anything.
func Plan(d *Dump) (hotel.ImportData, []staffPlan, []string) {
	var data hotel.ImportData
	var warn []string
	warnf := func(f string, a ...any) { warn = append(warn, fmt.Sprintf(f, a...)) }

	types := map[int64]bool{}
	for _, r := range d.rows("room_types") {
		t := hotel.RoomType{ID: r.id("id"), Name: r.s("name", "title"), Description: r.s("description"),
			RateKobo: money(r.s("base_price", "price", "rate", "rack_rate")), Capacity: int(r.id("max_occupancy", "capacity", "max_guests")),
			SellOnline: r.flag(true, "is_active", "active")}
		if t.ID == 0 || t.Name == "" {
			continue
		}
		if t.Capacity <= 0 {
			t.Capacity = 2
		}
		types[t.ID] = true
		data.RoomTypes = append(data.RoomTypes, t)
	}

	rooms := map[int64]bool{}
	numbers := map[string]bool{}
	for _, r := range d.rows("rooms") {
		rm := hotel.Room{ID: r.id("id"), Number: r.s("room_number", "number", "name"), RoomTypeID: r.id("room_type_id", "type_id"),
			Active: r.flag(true, "is_active", "active"), HKStatus: hkStatus(r.s("status", "housekeeping_status", "room_status"))}
		switch {
		case rm.ID == 0 || rm.Number == "":
			continue
		case !types[rm.RoomTypeID]:
			warnf("room %s skipped: its room type %d is missing", rm.Number, rm.RoomTypeID)
			continue
		case numbers[rm.Number]:
			rm.Number = fmt.Sprintf("%s-%d", rm.Number, rm.ID)
			warnf("duplicate room number renamed to %s", rm.Number)
		}
		numbers[rm.Number] = true
		rooms[rm.ID] = true
		data.Rooms = append(data.Rooms, rm)
	}

	guests := map[int64]bool{}
	guestAt := map[int64]int{} // guest ID -> index in data.Guests
	var maxGuest int64
	for _, r := range d.rows("guests") {
		g := hotel.ImportGuest{ID: r.id("id"), Guest: hotel.Guest{
			Name:  strings.TrimSpace(r.s("first_name") + " " + r.s("last_name")),
			Phone: r.s("phone", "phone_number", "mobile"), Email: r.s("email")},
			Details: tidyGuest(hotel.GuestDetails{
				IDType:      idType(r.s("id_type", "guest_id_type", "identification_type")),
				IDNumber:    r.s("id_number", "guest_id_number", "identification_number"),
				Nationality: r.s("nationality", "guest_nationality", "country"),
				Address:     r.s("address", "guest_address", "home_address"),
				Company:     r.s("company", "company_name", "organization", "organisation")})}
		if g.Name == "" {
			g.Name = r.s("full_name", "name")
		}
		if g.ID == 0 {
			continue
		}
		if g.Name == "" {
			g.Name = fmt.Sprintf("Guest %d", g.ID)
		}
		guests[g.ID] = true
		maxGuest = max(maxGuest, g.ID)
		guestAt[g.ID] = len(data.Guests)
		data.Guests = append(data.Guests, g)
	}
	unknownGuest := int64(0)

	bookings := map[int64]bool{}
	bookingAt := map[int64]int{} // booking ID -> index in data.Bookings
	refs := map[string]bool{}
	oddStatus := map[string]int{}
	for _, r := range d.rows("bookings", "reservations") {
		b := hotel.ImportBooking{ID: r.id("id"), Ref: r.s("booking_ref", "reference", "ref", "booking_code", "confirmation_code"),
			RoomID: r.id("room_id"), GuestID: r.id("guest_id"),
			CheckIn: date(r.s("check_in", "check_in_date", "arrival_date")), CheckOut: date(r.s("check_out", "check_out_date", "departure_date")),
			TotalKobo: money(r.s("total_amount", "total", "amount")), CreatedAt: stamp(r.s("created_at")),
			Stay: tidyStay(hotel.StayDetails{
				Purpose:      r.s("purpose_of_visit", "purpose", "visit_purpose"),
				ArrivingFrom: r.s("arriving_from", "coming_from", "arrival_from"),
				GoingTo:      r.s("going_to", "next_destination", "destination"),
				VehiclePlate: r.s("car_plate", "vehicle_plate", "plate_number", "vehicle_number"),
				Adults:       int(r.id("adults", "num_adults")), Children: int(r.id("children", "num_children"))})}
		if b.ID == 0 {
			continue
		}
		if !rooms[b.RoomID] {
			warnf("booking %d (%s) skipped: no room assigned", b.ID, b.Ref)
			continue
		}
		if b.CheckIn == "" {
			warnf("booking %d skipped: no check-in date", b.ID)
			continue
		}
		if b.CheckOut <= b.CheckIn {
			in, _ := time.Parse("2006-01-02", b.CheckIn)
			b.CheckOut = in.AddDate(0, 0, 1).Format("2006-01-02")
			warnf("booking %d had no valid check-out; set to %s", b.ID, b.CheckOut)
		}
		var ok bool
		if b.Status, ok = bookingStatus(r.s("status")); !ok {
			oddStatus[r.s("status")]++
		}
		b.Source = "desk"
		if src := strings.ToLower(r.s("source", "channel")); strings.Contains(src, "online") || strings.Contains(src, "web") {
			b.Source = "online"
		}
		if b.Ref == "" || refs[b.Ref] {
			b.Ref = fmt.Sprintf("BK-OLD%d", b.ID)
		}
		refs[b.Ref] = true
		if !guests[b.GuestID] {
			if unknownGuest == 0 {
				unknownGuest = maxGuest + 1
				data.Guests = append(data.Guests, hotel.ImportGuest{ID: unknownGuest, Guest: hotel.Guest{Name: "Unknown guest (imported)"}})
			}
			b.GuestID = unknownGuest
		}
		if b.TotalKobo < 0 {
			b.TotalKobo = 0
		}
		// The old system sometimes kept the ID on the booking only.
		if i, ok := guestAt[b.GuestID]; ok && data.Guests[i].Details.IDNumber == "" {
			if num := r.s("id_number"); num != "" {
				data.Guests[i].Details.IDNumber = num
				data.Guests[i].Details.IDType = idType(r.s("id_type"))
				data.Guests[i].Details = tidyGuest(data.Guests[i].Details)
			}
		}
		bookings[b.ID] = true
		bookingAt[b.ID] = len(data.Bookings)
		data.Bookings = append(data.Bookings, b)
	}
	// Car plates from the old parking register.
	for _, r := range d.rows("parking_registry") {
		if i, ok := bookingAt[r.id("booking_id")]; ok && data.Bookings[i].Stay.VehiclePlate == "" {
			data.Bookings[i].Stay = tidyStay(hotel.StayDetails{
				Purpose: data.Bookings[i].Stay.Purpose, ArrivingFrom: data.Bookings[i].Stay.ArrivingFrom,
				GoingTo: data.Bookings[i].Stay.GoingTo, VehiclePlate: r.s("plate_number", "plate"),
				Adults: data.Bookings[i].Stay.Adults, Children: data.Bookings[i].Stay.Children})
		}
	}
	for s, n := range oddStatus {
		warnf("%d booking(s) had status %q; imported as confirmed", n, s)
	}

	skippedPay := 0
	for _, r := range d.rows("payments") {
		bid := r.id("booking_id")
		amount := money(r.s("amount"))
		st := strings.ToLower(r.s("status"))
		ok := st == "" || st == "completed" || st == "success" || st == "successful" || st == "paid" || st == "verified" || st == "confirmed"
		if !bookings[bid] || amount <= 0 || !ok {
			if bid != 0 && bookings[bid] && !ok {
				skippedPay++
			}
			continue
		}
		m := method(r.s("method", "payment_method"))
		data.Lines = append(data.Lines, hotel.ImportLine{BookingID: bid, Kind: "payment", AmountKobo: amount, Method: m,
			Description: "Payment (" + m + ", imported)", Reference: r.s("reference", "transaction_ref"), CreatedAt: stamp(r.s("created_at"))})
	}
	if skippedPay > 0 {
		warnf("%d payment(s) were not completed (pending/failed/refunded) and were not imported", skippedPay)
	}

	for _, r := range d.rows("folio_items") {
		bid := r.id("booking_id")
		amount := money(r.s("amount"))
		if amount == 0 {
			amount = money(r.s("unit_price")) * max(r.id("quantity"), 1)
		}
		src := strings.ToLower(r.s("source_type", "type"))
		if !bookings[bid] || amount <= 0 || strings.Contains(src, "room") || strings.Contains(src, "accommodation") {
			continue // the room charge is already the booking total
		}
		desc := r.s("description")
		if desc == "" {
			desc = src
		}
		credit := strings.ToLower(r.s("debit_credit")) == "credit"
		switch {
		case credit && strings.Contains(src, "discount"):
			data.Lines = append(data.Lines, hotel.ImportLine{BookingID: bid, Kind: "discount", Description: desc, AmountKobo: amount, CreatedAt: stamp(r.s("created_at"))})
		case credit:
			// Credits are payments, which come from the payments table.
		default:
			data.Lines = append(data.Lines, hotel.ImportLine{BookingID: bid, Kind: "charge", Description: desc, AmountKobo: amount, CreatedAt: stamp(r.s("created_at"))})
		}
	}

	stockNames := map[string]bool{}
	for _, r := range d.rows("inventory_items") {
		it := hotel.StockItem{ID: r.id("id"), Name: r.s("name"), Unit: r.s("unit", "selling_unit"), OnHand: qty(r.s("quantity", "qty")),
			ReorderLevel: qty(r.s("min_quantity", "reorder_level")), CostKobo: money(r.s("cost_per_unit", "cost_price")),
			Active: r.flag(true, "is_active", "active")}
		if it.ID == 0 || it.Name == "" {
			continue
		}
		if it.Unit == "" {
			it.Unit = "pcs"
		}
		if stockNames[strings.ToLower(it.Name)] {
			it.Name = fmt.Sprintf("%s (%d)", it.Name, it.ID)
		}
		stockNames[strings.ToLower(it.Name)] = true
		data.Stock = append(data.Stock, it)
	}

	cats := map[int64]string{}
	for _, r := range d.rows("pos_categories", "menu_categories") {
		cats[r.id("id")] = r.s("name")
	}
	outletIDs := map[string]int64{}
	outlet := func(name string) int64 {
		if id, ok := outletIDs[name]; ok {
			return id
		}
		id := int64(len(outletIDs) + 1)
		outletIDs[name] = id
		data.Outlets = append(data.Outlets, hotel.Outlet{ID: id, Name: name, Active: true})
		return id
	}
	for _, r := range d.rows("pos_menu_items", "menu_items") {
		area := strings.ToLower(r.s("production_area", "station"))
		name := "Restaurant"
		if strings.Contains(area, "bar") {
			name = "Bar"
		}
		m := hotel.MenuItem{ID: r.id("id"), OutletID: outlet(name), Name: r.s("name"), Category: cats[r.id("category_id")],
			PriceKobo: money(r.s("price", "selling_price")), Kitchen: r.flag(area == "kitchen" || area == "grill", "is_prepared"),
			StockQty: 1, Active: r.flag(true, "is_available", "is_active")}
		if m.ID == 0 || m.Name == "" {
			continue
		}
		data.Menu = append(data.Menu, m)
	}

	roles := map[int64]string{}
	for _, r := range d.rows("roles") {
		roles[r.id("id")] = r.s("name", "slug")
	}
	var staff []staffPlan
	for _, r := range d.rows("users", "staff") {
		u := strings.ToLower(r.s("username", "email"))
		if u == "" || !r.flag(true, "is_active", "active") || strings.EqualFold(r.s("status"), "inactive") {
			continue
		}
		if i := strings.Index(u, "@"); i > 0 {
			u = u[:i]
		}
		u = strings.NewReplacer(" ", ".", "/", "", "\\", "").Replace(u)
		roleName := roles[r.id("role_id")]
		if roleName == "" {
			roleName = r.s("role")
		}
		staff = append(staff, staffPlan{Username: u, Name: strings.TrimSpace(r.s("first_name") + " " + r.s("last_name")), Role: staffRole(roleName)})
	}
	sort.Slice(staff, func(i, j int) bool { return staff[i].Username < staff[j].Username })
	return data, staff, warn
}

// Run imports a dump into an empty hotel. Staff get new passwords because
// old password hashes cannot be carried over.
func Run(ctx context.Context, h *hotel.Hotel, d *Dump, dryRun bool) (Result, error) {
	data, staff, warn := Plan(d)
	res := Result{Warnings: warn, Counts: map[string]int{
		"room_types": len(data.RoomTypes), "rooms": len(data.Rooms), "guests": len(data.Guests), "bookings": len(data.Bookings),
		"bill lines": len(data.Lines), "stock_items": len(data.Stock), "menu_items": len(data.Menu), "staff": len(staff)}}
	if dryRun {
		return res, nil
	}
	if _, err := h.Import(ctx, data, hotel.Actor{Name: "import"}); err != nil {
		return res, err
	}
	for _, s := range staff {
		pw := auth.RandomToken(9)
		id, err := h.CreateStaffNamed(ctx, s.Username, s.Name, pw, s.Role)
		if err == nil {
			// The printed password is handed over on paper: replace it at first login.
			err = h.RequirePasswordChange(ctx, id)
		}
		if err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("staff %s not imported: %v", s.Username, err))
			continue
		}
		res.Logins = append(res.Logins, Login{Username: s.Username, Name: s.Name, Role: s.Role, Password: pw})
	}
	h.Audit(ctx, hotel.Actor{Name: "import"}, "imported", "old system",
		fmt.Sprintf("%d rooms, %d guests, %d bookings, %d bill lines, %d stock items, %d menu items",
			len(data.Rooms), len(data.Guests), len(data.Bookings), len(data.Lines), len(data.Stock), len(data.Menu)))
	return res, nil
}

// idType maps the old system's ID document names to the new ones.
func idType(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	switch {
	case s == "":
		return ""
	// Most specific first: "international passport" contains "national".
	case strings.Contains(s, "passport"):
		return "passport"
	case strings.Contains(s, "driv"):
		return "drivers_licence"
	case strings.Contains(s, "vot"), strings.Contains(s, "pvc"):
		return "voters_card"
	case strings.Contains(s, "nin"), strings.Contains(s, "national"):
		return "nin"
	}
	return "other"
}

// cut squeezes spaces and shortens s to at most n characters.
func cut(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// tidyGuest keeps imported details within the limits the desk works with.
func tidyGuest(g hotel.GuestDetails) hotel.GuestDetails {
	g.IDNumber = strings.ToUpper(cut(g.IDNumber, 40))
	if g.IDNumber != "" && g.IDType == "" {
		g.IDType = "other"
	}
	g.Nationality, g.Address, g.Company = cut(g.Nationality, 60), cut(g.Address, 300), cut(g.Company, 120)
	return g
}

func tidyStay(s hotel.StayDetails) hotel.StayDetails {
	s.Purpose, s.ArrivingFrom, s.GoingTo = cut(s.Purpose, 120), cut(s.ArrivingFrom, 120), cut(s.GoingTo, 120)
	s.VehiclePlate = strings.ToUpper(cut(s.VehiclePlate, 20))
	s.Adults, s.Children = min(max(s.Adults, 1), 20), min(max(s.Children, 0), 20)
	return s
}
