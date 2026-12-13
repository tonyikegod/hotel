package hotel

import (
	"context"
	"database/sql"
)

// ImportData is a whole hotel brought over from another system. IDs are kept,
// so links between rows stay the same.
type ImportData struct {
	RoomTypes []RoomType
	Rooms     []Room
	Guests    []ImportGuest
	Bookings  []ImportBooking
	Lines     []ImportLine
	Stock     []StockItem
	Outlets   []Outlet
	Menu      []MenuItem
}

type ImportGuest struct {
	ID int64
	Guest
	Details GuestDetails
}

type ImportBooking struct {
	ID        int64
	Ref       string
	RoomID    int64
	GuestID   int64
	CheckIn   string
	CheckOut  string
	Status    string
	Source    string
	TotalKobo int64
	Stay      StayDetails
	CreatedAt string // RFC 3339 UTC; empty = now
}

type ImportLine struct {
	BookingID   int64
	Kind        string
	Description string
	AmountKobo  int64
	Method      string
	Reference   string
	CreatedAt   string
}

// Import loads data into an empty hotel in one transaction. Every row also
// goes into the change log, so the VPS copy fills up once the hotel server
// is paired.
func (h *Hotel) Import(ctx context.Context, d ImportData, by Actor) (map[string]int, error) {
	counts := map[string]int{}
	err := h.write(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow(`SELECT (SELECT COUNT(*) FROM room_types) + (SELECT COUNT(*) FROM bookings)`).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return invalid("this hotel already has rooms or bookings; import into a new, empty data folder")
		}
		now := h.now()
		at := func(s string) string {
			if s == "" {
				return ts(now)
			}
			return s
		}
		exec := func(table string, id int64, q string, args ...any) error {
			if _, err := tx.Exec(q, args...); err != nil {
				return err
			}
			counts[table]++
			return logChange(tx, now, table, id)
		}
		for _, t := range d.RoomTypes {
			if err := exec("room_types", t.ID, `INSERT INTO room_types (id, name, description, capacity, rate_kobo, weekend_rate_kobo, sell_online, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, t.ID, t.Name, t.Description, t.Capacity, t.RateKobo, t.WeekendRateKobo, t.SellOnline, ts(now)); err != nil {
				return err
			}
		}
		for _, r := range d.Rooms {
			if err := exec("rooms", r.ID, `INSERT INTO rooms (id, number, room_type_id, active, hk_status, hk_note, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?)`, r.ID, r.Number, r.RoomTypeID, r.Active, r.HKStatus, r.HKNote, ts(now)); err != nil {
				return err
			}
		}
		for _, g := range d.Guests {
			d := g.Details
			if err := exec("guests", g.ID, `INSERT INTO guests (id, name, phone, email, id_type, id_number, nationality,
				address, company, phone_key, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				g.ID, g.Name, g.Phone, g.Email, d.IDType, d.IDNumber, d.Nationality, d.Address, d.Company, phoneKey(g.Phone), ts(now)); err != nil {
				return err
			}
		}
		for _, b := range d.Bookings {
			st := b.Stay
			if st.Adults < 1 {
				st.Adults = 1
			}
			if err := exec("bookings", b.ID, `INSERT INTO bookings (id, ref, room_id, guest_id, check_in, check_out, status, source,
				total_kobo, purpose, arriving_from, going_to, vehicle_plate, adults, children, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				b.ID, b.Ref, b.RoomID, b.GuestID, b.CheckIn, b.CheckOut, b.Status, b.Source, b.TotalKobo,
				st.Purpose, st.ArrivingFrom, st.GoingTo, st.VehiclePlate, st.Adults, st.Children, at(b.CreatedAt), ts(now)); err != nil {
				return err
			}
		}
		for _, l := range d.Lines {
			res, err := tx.Exec(`INSERT INTO folio_lines (booking_id, kind, description, amount_kobo, method, reference,
				staff_id, staff_name, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				l.BookingID, l.Kind, l.Description, l.AmountKobo, l.Method, l.Reference, by.ID, by.Name, at(l.CreatedAt), ts(now))
			if err != nil {
				return err
			}
			id, _ := res.LastInsertId()
			counts["folio_lines"]++
			if err := logChange(tx, now, "folio_lines", id); err != nil {
				return err
			}
		}
		for _, s := range d.Stock {
			if err := exec("stock_items", s.ID, `INSERT INTO stock_items (id, name, unit, on_hand, reorder_level, cost_kobo, active, updated_at)
				VALUES (?, ?, ?, 0, ?, ?, ?, ?)`, s.ID, s.Name, s.Unit, s.ReorderLevel, s.CostKobo, s.Active, ts(now)); err != nil {
				return err
			}
			if s.OnHand != 0 {
				if err := h.moveStock(tx, now, s.ID, s.OnHand, "count", "Opening balance from old system", "", by); err != nil {
					return err
				}
			}
		}
		for _, o := range d.Outlets {
			if err := exec("outlets", o.ID, `INSERT INTO outlets (id, name, active, updated_at) VALUES (?, ?, ?, ?)`,
				o.ID, o.Name, o.Active, ts(now)); err != nil {
				return err
			}
		}
		for _, m := range d.Menu {
			if err := exec("menu_items", m.ID, `INSERT INTO menu_items (id, outlet_id, name, category, price_kobo, kitchen,
				stock_item_id, stock_qty, active, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				m.ID, m.OutletID, m.Name, m.Category, m.PriceKobo, m.Kitchen, nullable(m.StockItemID), m.StockQty, m.Active, ts(now)); err != nil {
				return err
			}
		}
		return nil
	})
	return counts, err
}
