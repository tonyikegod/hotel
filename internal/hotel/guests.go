package hotel

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// phoneKey reduces a phone number to its last 10 digits, so 0803 123 4567,
// +2348031234567 and 234-803-123-4567 all match the same guest.
func phoneKey(phone string) string {
	var b strings.Builder
	for _, c := range phone {
		if c >= '0' && c <= '9' {
			b.WriteRune(c)
		}
	}
	d := b.String()
	if len(d) > 10 {
		d = d[len(d)-10:]
	}
	return d
}

// searchDigits turns part of a phone number as the desk types it into the
// stored form: "0803 12" and "+234 803 12" both become "80312".
func searchDigits(q string) string {
	var b strings.Builder
	for _, c := range q {
		if c >= '0' && c <= '9' {
			b.WriteRune(c)
		}
	}
	d := b.String()
	switch {
	case len(d) >= 10:
		return d[len(d)-10:]
	case strings.HasPrefix(d, "234"):
		return d[3:]
	case strings.HasPrefix(d, "0"):
		return d[1:]
	}
	return d
}

// GuestSummary is one guest in a list or search, with their history.
type GuestSummary struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Phone    string `json:"phone"`
	Email    string `json:"email"`
	IDType   string `json:"id_type"`
	IDNumber string `json:"id_number"`
	Company  string `json:"company"`
	Notes    string `json:"notes"`
	Stays    int    `json:"stays"`     // booked, in-house or departed stays
	LastStay string `json:"last_stay"` // latest arrival date
	PaidKobo int64  `json:"paid_kobo"` // payments less refunds, all stays
}

// GuestProfile is a guest's details, notes and every stay.
type GuestProfile struct {
	GuestSummary
	Details    GuestDetails   `json:"details"`
	Bookings   []Booking      `json:"bookings"`
	Duplicates []GuestSummary `json:"duplicates"` // other guests with the same phone
}

const stayStatuses = `('confirmed', 'checked_in', 'checked_out')`

const guestSummarySelect = `SELECT g.id, g.name, g.phone, g.email, g.id_type, g.id_number, g.company, g.notes,
	(SELECT COUNT(*) FROM bookings b WHERE b.guest_id = g.id AND b.status IN ` + stayStatuses + `),
	(SELECT COALESCE(MAX(b.check_in), '') FROM bookings b WHERE b.guest_id = g.id AND b.status IN ` + stayStatuses + `) AS last_stay,
	(SELECT COALESCE(SUM(CASE WHEN f.kind = 'payment' THEN f.amount_kobo WHEN f.kind = 'refund' THEN -f.amount_kobo ELSE 0 END), 0)
	   FROM folio_lines f JOIN bookings b ON b.id = f.booking_id WHERE b.guest_id = g.id AND f.voided = 0)
	FROM guests g`

func scanGuestSummaries(rows *sql.Rows) ([]GuestSummary, error) {
	defer rows.Close()
	out := []GuestSummary{}
	for rows.Next() {
		var g GuestSummary
		if err := rows.Scan(&g.ID, &g.Name, &g.Phone, &g.Email, &g.IDType, &g.IDNumber, &g.Company, &g.Notes,
			&g.Stays, &g.LastStay, &g.PaidKobo); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// SearchGuests finds guests by name, phone (any format), email or ID number.
// With no search text it lists the most recent guests.
func (h *Hotel) SearchGuests(ctx context.Context, q string, limit int) ([]GuestSummary, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	where, args := guestMatch(q)
	rows, err := h.db.QueryContext(ctx, guestSummarySelect+" WHERE "+where+
		" ORDER BY last_stay DESC, g.id DESC LIMIT ?", append(args, limit)...)
	if err != nil {
		return nil, err
	}
	return scanGuestSummaries(rows)
}

// GuestsPage is SearchGuests a page at a time, reaching every guest (T105).
func (h *Hotel) GuestsPage(ctx context.Context, q string, page, size int) (Paged[GuestSummary], error) {
	where, args := guestMatch(q)
	// First only the ids in order: what each guest paid is added up for the
	// guests on the page, not for everyone who ever stayed.
	ids, err := onePage(ctx, h.db, `SELECT g.id, (SELECT COALESCE(MAX(b.check_in), '') FROM bookings b
		WHERE b.guest_id = g.id AND b.status IN `+stayStatuses+`) AS last_stay`, `FROM guests g`, where, `last_stay DESC, g.id DESC`, args, page, size,
		func(rows *sql.Rows) (id int64, err error) {
			var last string
			return id, rows.Scan(&id, &last)
		})
	out := Paged[GuestSummary]{Items: []GuestSummary{}, Total: ids.Total, Page: ids.Page, Size: ids.Size}
	if err != nil || len(ids.Items) == 0 {
		return out, err
	}
	rows, err := h.db.QueryContext(ctx, guestSummarySelect+` WHERE g.id IN (`+idList(ids.Items)+`) ORDER BY last_stay DESC, g.id DESC`)
	if err != nil {
		return out, err
	}
	out.Items, err = scanGuestSummaries(rows)
	return out, err
}

// GuestStays is every stay of a guest, newest first, a page at a time.
func (h *Hotel) GuestStays(ctx context.Context, id int64, page, size int) (Paged[Booking], error) {
	i := strings.Index(bookingSelect, "FROM bookings b")
	return onePage(ctx, h.db, bookingSelect[:i], bookingSelect[i:], `b.guest_id = ?`, `b.check_in DESC, b.id DESC`, []any{id}, page, size,
		func(rows *sql.Rows) (Booking, error) { return scanBooking(rows) })
}

// guestMatch is the condition of a guest search, and its values.
func guestMatch(q string) (string, []any) {
	q = strings.TrimSpace(q)
	where, args := "g.merged_into = 0", []any{}
	if q != "" {
		like := "%" + strings.NewReplacer("%", "", "_", "").Replace(q) + "%"
		conds := []string{"g.name LIKE ?", "g.email LIKE ?", "g.id_number = ?", "g.company LIKE ?"}
		args = append(args, like, like, strings.ToUpper(q), like)
		if k := searchDigits(q); len(k) >= 3 {
			conds, args = append(conds, "g.phone_key LIKE ?"), append(args, "%"+k+"%")
		}
		where += " AND (" + strings.Join(conds, " OR ") + ")"
	}
	return where, args
}

// GuestProfile returns a guest's details, every stay and possible duplicates.
// A guest that was merged leads to the guest it was merged into.
func (h *Hotel) GuestProfile(ctx context.Context, id int64) (GuestProfile, error) {
	var merged int64
	if err := h.db.QueryRowContext(ctx, `SELECT merged_into FROM guests WHERE id = ?`, id).Scan(&merged); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return GuestProfile{}, ErrNotFound
		}
		return GuestProfile{}, err
	}
	if merged != 0 {
		return h.GuestProfile(ctx, merged)
	}
	rows, err := h.db.QueryContext(ctx, guestSummarySelect+" WHERE g.id = ?", id)
	if err != nil {
		return GuestProfile{}, err
	}
	list, err := scanGuestSummaries(rows)
	if err != nil {
		return GuestProfile{}, err
	}
	p := GuestProfile{GuestSummary: list[0], Bookings: []Booking{}, Duplicates: []GuestSummary{}}
	var key string
	if err := h.db.QueryRowContext(ctx, `SELECT id_type, id_number, nationality, address, company, phone_key FROM guests WHERE id = ?`, id).
		Scan(&p.Details.IDType, &p.Details.IDNumber, &p.Details.Nationality, &p.Details.Address, &p.Details.Company, &key); err != nil {
		return p, err
	}
	brows, err := h.db.QueryContext(ctx, bookingSelect+` WHERE b.guest_id = ? ORDER BY b.check_in DESC LIMIT 200`, id)
	if err != nil {
		return p, err
	}
	defer brows.Close()
	for brows.Next() {
		b, err := scanBooking(brows)
		if err != nil {
			return p, err
		}
		p.Bookings = append(p.Bookings, b)
	}
	if err := brows.Err(); err != nil {
		return p, err
	}
	if key != "" {
		drows, err := h.db.QueryContext(ctx, guestSummarySelect+` WHERE g.merged_into = 0 AND g.phone_key = ? AND g.id != ?
			ORDER BY g.id LIMIT 20`, key, id)
		if err != nil {
			return p, err
		}
		if p.Duplicates, err = scanGuestSummaries(drows); err != nil {
			return p, err
		}
	}
	return p, nil
}

// UpdateGuest changes a guest's name, contacts, identity and notes.
func (h *Hotel) UpdateGuest(ctx context.Context, id int64, g Guest, d GuestDetails, notes string) error {
	g, err := validGuest(g)
	if err != nil {
		return err
	}
	reg, err := validRegistration(Registration{GuestDetails: d})
	if err != nil {
		return err
	}
	notes = strings.TrimSpace(notes)
	if len(notes) > 1000 {
		return invalid("keep notes under 1,000 characters")
	}
	d = reg.GuestDetails
	return h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		res, err := tx.Exec(`UPDATE guests SET name = ?, phone = ?, email = ?, phone_key = ?, id_type = ?, id_number = ?,
			nationality = ?, address = ?, company = ?, notes = ?, updated_at = ? WHERE id = ? AND merged_into = 0`,
			g.Name, g.Phone, g.Email, phoneKey(g.Phone), d.IDType, d.IDNumber, d.Nationality, d.Address, d.Company,
			notes, ts(now), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return logChange(tx, now, "guests", id)
	})
}

// updateReturningGuest refreshes a returning guest's contacts when they book
// again, and their identity when the desk filled in registration details.
func updateReturningGuest(tx *sql.Tx, now time.Time, id int64, g Guest, d GuestDetails, withDetails bool) error {
	var merged int64
	if err := tx.QueryRow(`SELECT merged_into FROM guests WHERE id = ?`, id).Scan(&merged); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return invalid("that guest no longer exists; search again")
		}
		return err
	}
	if merged != 0 {
		return invalid("that guest was merged into another; search again")
	}
	if _, err := tx.Exec(`UPDATE guests SET name = ?, phone = CASE WHEN ? != '' THEN ? ELSE phone END,
		email = CASE WHEN ? != '' THEN ? ELSE email END, updated_at = ? WHERE id = ?`,
		g.Name, g.Phone, g.Phone, g.Email, g.Email, ts(now), id); err != nil {
		return err
	}
	if g.Phone != "" { // an empty phone box keeps the number on file, and its key
		if _, err := tx.Exec(`UPDATE guests SET phone_key = ? WHERE id = ?`, phoneKey(g.Phone), id); err != nil {
			return err
		}
	}
	if withDetails {
		if _, err := tx.Exec(`UPDATE guests SET id_type = ?, id_number = ?, nationality = ?, address = ?, company = ? WHERE id = ?`,
			d.IDType, d.IDNumber, d.Nationality, d.Address, d.Company, id); err != nil {
			return err
		}
	}
	return logChange(tx, now, "guests", id)
}

// MergeGuests moves every booking of fromID onto keepID, fills keepID's
// empty details from fromID, and marks fromID as merged. Nothing is deleted.
func (h *Hotel) MergeGuests(ctx context.Context, keepID, fromID int64) (int, error) {
	if keepID == fromID {
		return 0, invalid("choose two different guests")
	}
	moved := 0
	err := h.write(ctx, func(tx *sql.Tx) error {
		type row struct {
			merged int64
			f      [8]string // phone, email, id_type, id_number, nationality, address, company, notes
		}
		load := func(id int64) (row, error) {
			var r row
			err := tx.QueryRow(`SELECT merged_into, phone, email, id_type, id_number, nationality, address, company, notes
				FROM guests WHERE id = ?`, id).Scan(&r.merged, &r.f[0], &r.f[1], &r.f[2], &r.f[3], &r.f[4], &r.f[5], &r.f[6], &r.f[7])
			if errors.Is(err, sql.ErrNoRows) {
				return r, ErrNotFound
			}
			if err == nil && r.merged != 0 {
				err = invalid("guest %d was already merged into another guest", id)
			}
			return r, err
		}
		keep, err := load(keepID)
		if err != nil {
			return err
		}
		from, err := load(fromID)
		if err != nil {
			return err
		}
		now := h.now()
		ids, err := tx.Query(`SELECT id FROM bookings WHERE guest_id = ?`, fromID)
		if err != nil {
			return err
		}
		var bookings []int64
		for ids.Next() {
			var id int64
			if err := ids.Scan(&id); err != nil {
				ids.Close()
				return err
			}
			bookings = append(bookings, id)
		}
		ids.Close()
		for _, id := range bookings {
			if _, err := tx.Exec(`UPDATE bookings SET guest_id = ?, updated_at = ? WHERE id = ?`, keepID, ts(now), id); err != nil {
				return err
			}
			if err := logChange(tx, now, "bookings", id); err != nil {
				return err
			}
		}
		moved = len(bookings)
		// Keep what the kept guest has; fill the gaps from the other.
		for i := 0; i < 7; i++ {
			if keep.f[i] == "" {
				keep.f[i] = from.f[i]
			}
		}
		notes := keep.f[7]
		if from.f[7] != "" && from.f[7] != notes {
			notes = strings.TrimSpace(notes + "\n" + from.f[7])
		}
		if _, err := tx.Exec(`UPDATE guests SET phone = ?, email = ?, id_type = ?, id_number = ?, nationality = ?, address = ?,
			company = ?, notes = ?, phone_key = ?, updated_at = ? WHERE id = ?`, keep.f[0], keep.f[1], keep.f[2], keep.f[3],
			keep.f[4], keep.f[5], keep.f[6], notes, phoneKey(keep.f[0]), ts(now), keepID); err != nil {
			return err
		}
		if err := logChange(tx, now, "guests", keepID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE guests SET merged_into = ?, updated_at = ? WHERE id = ?`, keepID, ts(now), fromID); err != nil {
			return err
		}
		return logChange(tx, now, "guests", fromID)
	})
	return moved, err
}
