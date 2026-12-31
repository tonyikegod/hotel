package hotel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Invoice is a numbered copy of a bill. Its snapshot never changes; if the
// bill changes afterwards, void it and make a new one (rule 8).
type Invoice struct {
	ID          int64            `json:"id"`
	Number      string           `json:"number"`
	BookingRef  string           `json:"booking_ref"`
	GuestName   string           `json:"guest_name"`
	BillTo      string           `json:"bill_to"`
	TotalKobo   int64            `json:"total_kobo"`
	BalanceKobo int64            `json:"balance_kobo"`
	Status      string           `json:"status"` // unpaid | paid | void
	PaidAt      string           `json:"paid_at,omitempty"`
	VoidReason  string           `json:"void_reason,omitempty"`
	StaffName   string           `json:"staff_name"`
	CreatedAt   string           `json:"created_at"`
	Snapshot    *InvoiceSnapshot `json:"snapshot,omitempty"`
}

// InvoiceSnapshot is everything printed on the invoice, as it was.
type InvoiceSnapshot struct {
	Hotel    string `json:"hotel"`
	Header   string `json:"header"` // address, phone, tax number…
	Footer   string `json:"footer"` // bank details, thanks…
	IssuedOn string `json:"issued_on"`
	Folio    Folio  `json:"folio"`
}

// InvoiceSettings are printed on invoices and receipts. They are part of the
// hotel profile (T25).
type InvoiceSettings struct {
	Header       string `json:"header"`
	Footer       string `json:"footer"`
	ReceiptWidth int    `json:"receipt_width"` // paper width in mm: 58 or 80
}

func (h *Hotel) GetInvoiceSettings(ctx context.Context) (InvoiceSettings, error) {
	var s InvoiceSettings
	err := h.db.QueryRowContext(ctx, `SELECT invoice_header, invoice_footer, receipt_width FROM hotel_profile WHERE id = 1`).
		Scan(&s.Header, &s.Footer, &s.ReceiptWidth)
	return s, err
}

func (h *Hotel) SetInvoiceSettings(ctx context.Context, s InvoiceSettings) (InvoiceSettings, error) {
	s.Header, s.Footer = strings.TrimSpace(s.Header), strings.TrimSpace(s.Footer)
	if len(s.Header) > 500 || len(s.Footer) > 500 {
		return s, invalid("keep the invoice header and footer under 500 characters each")
	}
	if s.ReceiptWidth != 58 && s.ReceiptWidth != 80 {
		return s, invalid("receipt paper must be 58 or 80 mm wide")
	}
	return s, h.updateProfile(ctx, "invoice_header = ?, invoice_footer = ?, receipt_width = ?", s.Header, s.Footer, s.ReceiptWidth)
}

// CreateInvoice numbers and saves a snapshot of a booking's bill. Numbers
// come from the same transaction that saves the invoice, under the hotel's
// write lock, so two invoices made at once never share or skip a number.
func (h *Hotel) CreateInvoice(ctx context.Context, ref, billTo, hotelName string, by Actor) (Invoice, error) {
	billTo = strings.TrimSpace(billTo)
	if len(billTo) > 300 {
		return Invoice{}, invalid("keep 'bill to' under 300 characters")
	}
	settings, err := h.GetInvoiceSettings(ctx)
	if err != nil {
		return Invoice{}, err
	}
	var id int64
	err = h.write(ctx, func(tx *sql.Tx) error {
		// No other write can commit while we hold the lock, so this read is
		// exactly the bill being invoiced.
		f, err := h.Folio(ctx, ref)
		if err != nil {
			return err
		}
		if f.Booking.Status == "hold" {
			return &Error{"bad_state", "an online booking still waiting for payment cannot be invoiced"}
		}
		f.Lines = activeLines(f.Lines)
		now := h.now()
		local := now.In(h.Location)
		snap := InvoiceSnapshot{Hotel: hotelName, Header: settings.Header, Footer: settings.Footer,
			IssuedOn: local.Format(dateLayout), Folio: f}
		raw, err := json.Marshal(snap)
		if err != nil {
			return err
		}
		year := local.Year()
		var seq int
		if err := tx.QueryRow(`SELECT COALESCE(MAX(seq), 0) + 1 FROM invoices WHERE year = ?`, year).Scan(&seq); err != nil {
			return err
		}
		total := f.RoomKobo + f.ChargesKobo - f.DiscountsKobo + f.TaxKobo
		status := "unpaid"
		if f.BalanceKobo <= 0 {
			status = "paid"
		}
		res, err := tx.Exec(`INSERT INTO invoices (number, year, seq, booking_id, bill_to, snapshot, total_kobo, balance_kobo,
			status, paid_at, staff_name, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			fmt.Sprintf("INV-%d-%05d", year, seq), year, seq, f.Booking.ID, billTo, string(raw), total, f.BalanceKobo,
			status, map[bool]string{true: ts(now), false: ""}[status == "paid"], by.Name, ts(now), ts(now))
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		return logChange(tx, now, "invoices", id)
	})
	if err != nil {
		return Invoice{}, err
	}
	return h.invoiceBy(ctx, "i.id = ?", id, true)
}

func activeLines(lines []FolioLine) []FolioLine {
	out := []FolioLine{}
	for _, l := range lines {
		if !l.Voided {
			out = append(out, l)
		}
	}
	return out
}

const invoiceSelect = `SELECT i.id, i.number, b.ref, g.name, i.bill_to, i.total_kobo, i.balance_kobo, i.status,
	i.paid_at, i.void_reason, i.staff_name, i.created_at, i.snapshot
	FROM invoices i JOIN bookings b ON b.id = i.booking_id JOIN guests g ON g.id = b.guest_id`

func scanInvoice(row interface{ Scan(...any) error }, withSnapshot bool) (Invoice, error) {
	var inv Invoice
	var raw string
	err := row.Scan(&inv.ID, &inv.Number, &inv.BookingRef, &inv.GuestName, &inv.BillTo, &inv.TotalKobo,
		&inv.BalanceKobo, &inv.Status, &inv.PaidAt, &inv.VoidReason, &inv.StaffName, &inv.CreatedAt, &raw)
	if err == nil && withSnapshot {
		inv.Snapshot = &InvoiceSnapshot{}
		err = json.Unmarshal([]byte(raw), inv.Snapshot)
	}
	return inv, err
}

func (h *Hotel) invoiceBy(ctx context.Context, where string, arg any, withSnapshot bool) (Invoice, error) {
	inv, err := scanInvoice(h.db.QueryRowContext(ctx, invoiceSelect+" WHERE "+where, arg), withSnapshot)
	if errors.Is(err, sql.ErrNoRows) {
		return inv, ErrNotFound
	}
	return inv, err
}

// GetInvoice returns one invoice with its snapshot, for printing.
func (h *Hotel) GetInvoice(ctx context.Context, number string) (Invoice, error) {
	return h.invoiceBy(ctx, "i.number = ?", strings.ToUpper(strings.TrimSpace(number)), true)
}

// ListInvoices lists invoices made between two hotel dates (inclusive),
// newest first, optionally only one status or one booking.
func (h *Hotel) ListInvoices(ctx context.Context, from, to, status, bookingRef string) ([]Invoice, error) {
	where, args, err := h.invoiceWhere(from, to, status, bookingRef)
	if err != nil {
		return nil, err
	}
	rows, err := h.db.QueryContext(ctx, invoiceSelect+" WHERE "+where+" ORDER BY i.id DESC LIMIT 500", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Invoice{}
	for rows.Next() {
		inv, err := scanInvoice(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

// InvoicesPage is a page of those invoices with the whole list's totals, so
// the figures above the list don't change from page to page (T105).
type InvoicesPage struct {
	Paged[Invoice]
	Made       int   `json:"made"` // not counting void ones
	UnpaidKobo int64 `json:"unpaid_kobo"`
	PaidKobo   int64 `json:"paid_kobo"`
}

func (h *Hotel) InvoicesPage(ctx context.Context, from, to, status, bookingRef string, page, size int) (out InvoicesPage, err error) {
	where, args, err := h.invoiceWhere(from, to, status, bookingRef)
	if err != nil {
		return out, err
	}
	i := strings.Index(invoiceSelect, "FROM invoices i")
	if out.Paged, err = onePage(ctx, h.db, invoiceSelect[:i], invoiceSelect[i:], where, "i.id DESC", args, page, size,
		func(rows *sql.Rows) (Invoice, error) { return scanInvoice(rows, false) }); err != nil {
		return out, err
	}
	err = h.db.QueryRowContext(ctx, `SELECT COUNT(CASE WHEN i.status != 'void' THEN 1 END),
		COALESCE(SUM(CASE WHEN i.status = 'unpaid' THEN i.total_kobo END), 0),
		COALESCE(SUM(CASE WHEN i.status = 'paid' THEN i.total_kobo END), 0) `+invoiceSelect[i:]+` WHERE `+where, args...).
		Scan(&out.Made, &out.UnpaidKobo, &out.PaidKobo)
	return out, err
}

func (h *Hotel) invoiceWhere(from, to, status, bookingRef string) (string, []any, error) {
	where, args := []string{"1 = 1"}, []any{}
	if from != "" || to != "" {
		f, err1 := time.Parse(dateLayout, from)
		t, err2 := time.Parse(dateLayout, to)
		if err1 != nil || err2 != nil || t.Before(f) {
			return "", nil, invalid("choose a valid date range")
		}
		start, _ := h.dayBoundsUTC(from)
		_, end := h.dayBoundsUTC(to)
		where, args = append(where, "i.created_at >= ? AND i.created_at < ?"), append(args, start, end)
	}
	if status != "" {
		where, args = append(where, "i.status = ?"), append(args, status)
	}
	if bookingRef != "" {
		where, args = append(where, "b.ref = ?"), append(args, bookingRef)
	}
	return strings.Join(where, " AND "), args, nil
}

// SetInvoiceStatus marks an invoice paid or unpaid, or voids it with a
// reason. A void invoice keeps its number and can't change again.
func (h *Hotel) SetInvoiceStatus(ctx context.Context, number, status, reason string) (Invoice, error) {
	reason = strings.TrimSpace(reason)
	switch status {
	case "paid", "unpaid":
	case "void":
		if reason == "" {
			return Invoice{}, invalid("say why the invoice is being cancelled")
		}
	default:
		return Invoice{}, invalid("status must be paid, unpaid or void")
	}
	number = strings.ToUpper(strings.TrimSpace(number))
	err := h.write(ctx, func(tx *sql.Tx) error {
		var id int64
		var current string
		err := tx.QueryRow(`SELECT id, status FROM invoices WHERE number = ?`, number).Scan(&id, &current)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if current == "void" {
			return &Error{"bad_state", "invoice " + number + " was voided and cannot change"}
		}
		now := h.now()
		paidAt := ""
		if status == "paid" {
			paidAt = ts(now)
		}
		if _, err := tx.Exec(`UPDATE invoices SET status = ?, paid_at = ?, void_reason = ?, updated_at = ? WHERE id = ?`,
			status, paidAt, reason, ts(now), id); err != nil {
			return err
		}
		return logChange(tx, now, "invoices", id)
	})
	if err != nil {
		return Invoice{}, err
	}
	return h.GetInvoice(ctx, number)
}
