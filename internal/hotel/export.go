package hotel

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/csv"
	"fmt"
	"io"
	"strings"
)

// ExportData streams one consistent read to the response. Explicit tables
// and replication-safe columns exclude staff logins, hardware and settings.
func (h *Hotel) ExportData(ctx context.Context, w io.Writer, photos func(*zip.Writer) error) error {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	archive := zip.NewWriter(w)
	for _, table := range []string{"room_types", "rooms", "guests", "bookings", "booking_groups", "folio_lines", "invoices", "orders", "order_lines", "order_payments", "stock_items", "stock_moves", "departments", "stock_requests", "stock_journal", "room_energy", "outlets", "menu_items", "expenses", "shifts", "hk_tasks", "hk_supplies", "maintenance_requests", "audit_log", "day_closes", "room_notes", "parking", "parking_exits"} {
		cols := []string{}
		for _, col := range replicated[table] {
			if col != "request_id" {
				cols = append(cols, col)
			}
		}
		if err := exportRows(ctx, archive, tx, table, cols, ""); err != nil {
			return err
		}
	}
	if err := exportRows(ctx, archive, tx, "folio_lines", replicated["folio_lines"], " WHERE kind='payment'"); err != nil {
		return err
	}
	if err := tx.Rollback(); err != nil {
		return err
	}
	if photos != nil {
		if err := photos(archive); err != nil {
			return err
		}
	}
	return archive.Close()
}
func exportRows(ctx context.Context, z *zip.Writer, tx *sql.Tx, table string, cols []string, filter string) error {
	name := table
	if filter != "" {
		name = "payments"
	}
	f, err := z.Create(name + ".csv")
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+strings.Join(cols, ",")+" FROM "+table+filter+" ORDER BY id")
	if err != nil {
		return err
	}
	defer rows.Close()
	cw := csv.NewWriter(f)
	if err := cw.Write(cols); err != nil {
		return err
	}
	data := make([]any, len(cols))
	args := make([]any, len(cols))
	line := make([]string, len(cols))
	for i := range data {
		args[i] = &data[i]
	}
	for rows.Next() {
		if err := rows.Scan(args...); err != nil {
			return err
		}
		for i, v := range data {
			switch x := v.(type) {
			case nil:
				line[i] = ""
			case string:
				line[i] = sheetText(x)
			case []byte:
				line[i] = sheetText(string(x))
			default:
				line[i] = fmt.Sprint(x)
			}
		}
		if err := cw.Write(line); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	cw.Flush()
	return cw.Error()
}
func sheetText(s string) string {
	if t := strings.TrimSpace(s); t != "" && strings.ContainsAny(t[:1], "=+-@") {
		return "'" + s
	}
	return s
}
