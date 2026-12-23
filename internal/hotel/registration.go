package hotel

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"
)

// GuestDetails are the identity fields kept on the guest record.
type GuestDetails struct {
	IDType      string `json:"id_type"` // nin | passport | drivers_licence | voters_card | other
	IDNumber    string `json:"id_number"`
	Nationality string `json:"nationality"`
	Address     string `json:"address"`
	Company     string `json:"company"`
}

// StayDetails are kept on the booking, because they change from stay to stay.
type StayDetails struct {
	Purpose      string `json:"purpose"`
	ArrivingFrom string `json:"arriving_from"`
	GoingTo      string `json:"going_to"`
	VehiclePlate string `json:"vehicle_plate"`
	Adults       int    `json:"adults"`
	Children     int    `json:"children"`
}

// Registration is what the guest fills in on the registration card. It is
// personal data: it is never part of Booking, so it only reaches staff who
// ask for it on purpose, and never goes into SMS, email or Telegram.
type Registration struct {
	GuestDetails
	StayDetails
}

// IDTypes are the identity documents the desk can record.
var IDTypes = map[string]string{
	"nin":             "NIN",
	"passport":        "International passport",
	"drivers_licence": "Driver's licence",
	"voters_card":     "Voter's card",
	"other":           "Other",
}

// RegField is a registration field the hotel can make compulsory.
type RegField struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// RegistrationFields can be made compulsory before check-in, in display order.
var RegistrationFields = []RegField{
	{"id_type", "ID type"},
	{"id_number", "ID number"},
	{"nationality", "Nationality"},
	{"address", "Home address"},
	{"company", "Company"},
	{"purpose", "Purpose of visit"},
	{"arriving_from", "Arriving from"},
	{"going_to", "Going to"},
	{"vehicle_plate", "Vehicle plate"},
}

func fieldLabel(key string) string {
	for _, f := range RegistrationFields {
		if f.Key == key {
			return f.Label
		}
	}
	return key
}

func (r Registration) value(key string) string {
	switch key {
	case "id_type":
		return r.IDType
	case "id_number":
		return r.IDNumber
	case "nationality":
		return r.Nationality
	case "address":
		return r.Address
	case "company":
		return r.Company
	case "purpose":
		return r.Purpose
	case "arriving_from":
		return r.ArrivingFrom
	case "going_to":
		return r.GoingTo
	case "vehicle_plate":
		return r.VehiclePlate
	}
	return ""
}

// Missing lists the labels of required fields that are still empty.
func (r Registration) Missing(required []string) []string {
	var out []string
	for _, k := range required {
		if strings.TrimSpace(r.value(k)) == "" {
			out = append(out, fieldLabel(k))
		}
	}
	return out
}

func clean(s string, max int, label string) (string, error) {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > max {
		return s, invalid("%s is too long (at most %d characters)", label, max)
	}
	return s, nil
}

// validRegistration tidies the fields and checks their limits.
func validRegistration(r Registration) (Registration, error) {
	var err error
	r.IDType = strings.ToLower(strings.TrimSpace(r.IDType))
	if _, ok := IDTypes[r.IDType]; r.IDType != "" && !ok {
		return r, invalid("ID type must be NIN, passport, driver's licence, voter's card or other")
	}
	fields := []struct {
		p     *string
		max   int
		label string
	}{
		{&r.IDNumber, 40, "ID number"}, {&r.Nationality, 60, "nationality"}, {&r.Address, 300, "address"},
		{&r.Company, 120, "company"}, {&r.Purpose, 120, "purpose of visit"}, {&r.ArrivingFrom, 120, "arriving from"},
		{&r.GoingTo, 120, "going to"}, {&r.VehiclePlate, 20, "vehicle plate"},
	}
	for _, f := range fields {
		if *f.p, err = clean(*f.p, f.max, f.label); err != nil {
			return r, err
		}
	}
	r.IDNumber = strings.ToUpper(r.IDNumber)
	r.VehiclePlate = strings.ToUpper(r.VehiclePlate)
	if r.IDNumber != "" && r.IDType == "" {
		return r, invalid("choose the ID type for the ID number")
	}
	if r.Adults == 0 {
		r.Adults = 1
	}
	if r.Adults < 1 || r.Adults > 20 || r.Children < 0 || r.Children > 20 {
		return r, invalid("adults must be 1 to 20 and children 0 to 20")
	}
	return r, nil
}

// RequiredRegistration returns the fields the desk must fill in before a
// guest can be checked in. Kept in the hotel profile; none by default.
func (h *Hotel) RequiredRegistration(ctx context.Context) ([]string, error) {
	var v string
	if err := h.db.QueryRowContext(ctx, `SELECT registration_required FROM hotel_profile WHERE id = 1`).Scan(&v); err != nil || v == "" {
		return nil, err
	}
	return strings.Split(v, ","), nil
}

// SetRequiredRegistration chooses which registration fields are compulsory.
func (h *Hotel) SetRequiredRegistration(ctx context.Context, fields []string) ([]string, error) {
	want := map[string]bool{}
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if fieldLabel(f) == f {
			return nil, invalid("unknown registration field %q", f)
		}
		want[f] = true
	}
	var out []string
	for _, f := range RegistrationFields { // keep display order
		if want[f.Key] {
			out = append(out, f.Key)
		}
	}
	return out, h.updateProfile(ctx, "registration_required = ?", strings.Join(out, ","))
}

func loadRegistration(q queryer, bookingID int64) (Registration, error) {
	var r Registration
	err := q.QueryRow(`SELECT g.id_type, g.id_number, g.nationality, g.address, g.company,
		b.purpose, b.arriving_from, b.going_to, b.vehicle_plate, b.adults, b.children
		FROM bookings b JOIN guests g ON g.id = b.guest_id WHERE b.id = ?`, bookingID).Scan(
		&r.IDType, &r.IDNumber, &r.Nationality, &r.Address, &r.Company,
		&r.Purpose, &r.ArrivingFrom, &r.GoingTo, &r.VehiclePlate, &r.Adults, &r.Children)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

func storeRegistration(tx *sql.Tx, now time.Time, bookingID, guestID int64, r Registration) error {
	if _, err := tx.Exec(`UPDATE guests SET id_type = ?, id_number = ?, nationality = ?, address = ?, company = ?,
		updated_at = ? WHERE id = ?`, r.IDType, r.IDNumber, r.Nationality, r.Address, r.Company, ts(now), guestID); err != nil {
		return err
	}
	if err := logChange(tx, now, "guests", guestID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE bookings SET purpose = ?, arriving_from = ?, going_to = ?, vehicle_plate = ?,
		adults = ?, children = ?, updated_at = ? WHERE id = ?`, r.Purpose, r.ArrivingFrom, r.GoingTo, r.VehiclePlate,
		r.Adults, r.Children, ts(now), bookingID); err != nil {
		return err
	}
	return logChange(tx, now, "bookings", bookingID)
}

// GetRegistration returns the registration details of a booking.
func (h *Hotel) GetRegistration(ctx context.Context, ref string) (Registration, error) {
	var id int64
	if err := h.db.QueryRowContext(ctx, `SELECT id FROM bookings WHERE ref = ?`, ref).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Registration{}, ErrNotFound
		}
		return Registration{}, err
	}
	return loadRegistration(h.db, id)
}

// SaveRegistration records the registration details of a booking. Identity
// fields are saved on the guest, so the next stay can reuse them.
func (h *Hotel) SaveRegistration(ctx context.Context, ref string, r Registration) (Registration, error) {
	r, err := validRegistration(r)
	if err != nil {
		return r, err
	}
	err = h.write(ctx, func(tx *sql.Tx) error {
		var id, guestID int64
		if err := tx.QueryRow(`SELECT id, guest_id FROM bookings WHERE ref = ?`, ref).Scan(&id, &guestID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		return storeRegistration(tx, h.now(), id, guestID, r)
	})
	return r, err
}

// checkRegistration refuses a check-in while required fields are empty.
func checkRegistration(r Registration, required []string) error {
	if missing := r.Missing(required); len(missing) > 0 {
		return &Error{"registration_incomplete", "Fill in before check-in: " + strings.Join(missing, ", ")}
	}
	return nil
}

// RegisterEntry is one line of the check-in register.
type RegisterEntry struct {
	Ref         string `json:"ref"`
	RoomNumber  string `json:"room_number"`
	GuestName   string `json:"guest_name"`
	Phone       string `json:"phone"`
	Email       string `json:"email"`
	CheckIn     string `json:"check_in"`
	CheckOut    string `json:"check_out"`
	CheckedInAt string `json:"checked_in_at,omitempty"` // UTC
	Status      string `json:"status"`
	Registration
}

// Register lists the guests who arrived between from and to (inclusive,
// hotel dates): the check-in register police and immigration ask for.
func (h *Hotel) Register(ctx context.Context, from, to string) ([]RegisterEntry, error) {
	f, err1 := time.Parse(dateLayout, from)
	t, err2 := time.Parse(dateLayout, to)
	if err1 != nil || err2 != nil {
		return nil, invalid("dates must look like 2026-01-31")
	}
	if t.Before(f) {
		return nil, invalid("the end date is before the start date")
	}
	if t.Sub(f) > 92*24*time.Hour {
		return nil, invalid("choose at most 3 months at a time")
	}
	rows, err := h.db.QueryContext(ctx, `SELECT b.ref, r.number, g.name, g.phone, g.email, b.check_in, b.check_out,
		b.checked_in_at, b.status, g.id_type, g.id_number, g.nationality, g.address, g.company,
		b.purpose, b.arriving_from, b.going_to, b.vehicle_plate, b.adults, b.children
		FROM bookings b JOIN rooms r ON r.id = b.room_id JOIN guests g ON g.id = b.guest_id
		WHERE b.status IN ('checked_in', 'checked_out') AND b.check_in >= ? AND b.check_in <= ?
		LIMIT 5000`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RegisterEntry{}
	for rows.Next() {
		var e RegisterEntry
		if err := rows.Scan(&e.Ref, &e.RoomNumber, &e.GuestName, &e.Phone, &e.Email, &e.CheckIn, &e.CheckOut,
			&e.CheckedInAt, &e.Status, &e.IDType, &e.IDNumber, &e.Nationality, &e.Address, &e.Company,
			&e.Purpose, &e.ArrivingFrom, &e.GoingTo, &e.VehiclePlate, &e.Adults, &e.Children); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	// Arrival order: by date, then the time they were checked in, then room.
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.CheckIn != b.CheckIn {
			return a.CheckIn < b.CheckIn
		}
		if a.CheckedInAt != b.CheckedInAt {
			return a.CheckedInAt < b.CheckedInAt
		}
		return naturalLess(a.RoomNumber, b.RoomNumber)
	})
	return out, rows.Err()
}

// LodgedOn lists the guests who stayed in the hotel on the night that
// starts on night (a hotel date): checked in by then and leaving after it.
// It is the daily list of lodgers the police and the DSS ask hotels for
// (T131). Ordered by room.
func (h *Hotel) LodgedOn(ctx context.Context, night string) ([]RegisterEntry, error) {
	if _, err := time.Parse(dateLayout, night); err != nil {
		return nil, invalid("dates must look like 2026-01-31")
	}
	rows, err := h.db.QueryContext(ctx, `SELECT b.ref, r.number, g.name, g.phone, g.email, b.check_in, b.check_out,
		b.checked_in_at, b.status, g.id_type, g.id_number, g.nationality, g.address, g.company,
		b.purpose, b.arriving_from, b.going_to, b.vehicle_plate, b.adults, b.children
		FROM bookings b JOIN rooms r ON r.id = b.room_id JOIN guests g ON g.id = b.guest_id
		WHERE b.status IN ('checked_in', 'checked_out') AND b.check_in <= ? AND b.check_out > ?
		LIMIT 5000`, night, night)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RegisterEntry{}
	for rows.Next() {
		var e RegisterEntry
		if err := rows.Scan(&e.Ref, &e.RoomNumber, &e.GuestName, &e.Phone, &e.Email, &e.CheckIn, &e.CheckOut,
			&e.CheckedInAt, &e.Status, &e.IDType, &e.IDNumber, &e.Nationality, &e.Address, &e.Company,
			&e.Purpose, &e.ArrivingFrom, &e.GoingTo, &e.VehiclePlate, &e.Adults, &e.Children); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool { return naturalLess(out[i].RoomNumber, out[j].RoomNumber) })
	return out, rows.Err()
}

// RoomsInUse is how many rooms the hotel sells (active rooms), for the
// register's summary.
func (h *Hotel) RoomsInUse(ctx context.Context) (int, error) {
	var n int
	err := h.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM rooms WHERE active = 1`).Scan(&n)
	return n, err
}

// RegisterPrint is the record of one guest register PDF (T132): enough to
// say a printed copy is genuine, and nothing about the guests themselves.
type RegisterPrint struct {
	Code        string `json:"code"`
	Kind        string `json:"kind"` // night | arrivals
	Night       string `json:"night"`
	From        string `json:"from"`
	To          string `json:"to"`
	Guests      int    `json:"guests"`
	Bookings    int    `json:"bookings"`
	Fingerprint string `json:"fingerprint"`
	PreparedBy  string `json:"prepared_by"`
	CreatedAt   string `json:"created_at"` // UTC
}

// RecordRegisterPrint keeps the record of a register PDF; it reaches the VPS
// with the hotel's other changes. CreatedAt is set here.
func (h *Hotel) RecordRegisterPrint(ctx context.Context, p RegisterPrint) (RegisterPrint, error) {
	now := h.now()
	p.CreatedAt = ts(now)
	err := h.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO register_prints(code,kind,night,date_from,date_to,guests,bookings,fingerprint,prepared_by,created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?)`, p.Code, p.Kind, p.Night, p.From, p.To, p.Guests, p.Bookings, p.Fingerprint, p.PreparedBy, p.CreatedAt)
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		return logChange(tx, now, "register_prints", id)
	})
	return p, err
}

// RegisterPrint finds a register PDF's record by the code on it.
func (h *Hotel) RegisterPrint(ctx context.Context, code string) (RegisterPrint, error) {
	var p RegisterPrint
	err := h.db.QueryRowContext(ctx, `SELECT code,kind,night,date_from,date_to,guests,bookings,fingerprint,prepared_by,created_at
		FROM register_prints WHERE code = ?`, code).Scan(&p.Code, &p.Kind, &p.Night, &p.From, &p.To, &p.Guests, &p.Bookings, &p.Fingerprint, &p.PreparedBy, &p.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// naturalLess orders room numbers so that "9" comes before "10".
func naturalLess(a, b string) bool {
	if len(a) != len(b) && isDigits(a) && isDigits(b) {
		return len(a) < len(b)
	}
	return a < b
}

func isDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}
