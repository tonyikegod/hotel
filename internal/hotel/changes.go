package hotel

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// replicated lists the tables (and columns) that the VPS keeps a copy of.
// Staff passwords and local settings are deliberately not in this list.
var replicated = map[string][]string{
	"room_blocks":     {"id", "room_id", "feed_id", "uid", "channel", "check_in", "check_out", "updated_at"},
	"room_notes":      {"id", "room_id", "note", "author", "created_at"},
	"register_prints": {"id", "code", "kind", "night", "date_from", "date_to", "guests", "bookings", "fingerprint", "prepared_by", "created_at"},
	"parking":         {"id", "plate", "vehicle", "booking_id", "visitor", "logged_by", "created_at"},
	"parking_exits":   {"id", "parking_id", "logged_by", "created_at"},
	"room_types":      {"id", "name", "description", "capacity", "rate_kobo", "weekend_rate_kobo", "sell_online", "bed", "features", "updated_at"},
	"seasons":         {"id", "name", "start_date", "end_date", "room_type_id", "rate_kobo", "adjust_pct", "active", "updated_at"},
	"taxes":           {"id", "name", "rate_bp", "applies_to", "in_bar_prices", "active", "effective_from", "effective_to", "updated_at"},
	"rooms":           {"id", "number", "room_type_id", "active", "hk_status", "hk_note", "dnd", "updated_at"},
	"guests": {"id", "name", "phone", "email", "id_type", "id_number", "nationality", "address", "company",
		"notes", "phone_key", "merged_into", "updated_at"},
	"bookings": {"id", "ref", "room_id", "guest_id", "check_in", "check_out", "status", "source",
		"hold_expires_at", "total_kobo", "request_id", "payment_ref", "cancel_reason", "purpose", "arriving_from",
		"going_to", "vehicle_plate", "adults", "children", "checked_in_at", "checked_out_at", "group_id", "cancel_fee_kobo",
		"arrived_at", "created_at", "updated_at"},
	"booking_groups": {"id", "ref", "name", "company", "contact_name", "contact_phone", "contact_email", "notes",
		"guest_id", "created_at", "updated_at"},
	"folio_lines": {"id", "booking_id", "kind", "description", "amount_kobo", "method", "reference",
		"staff_id", "staff_name", "voided", "void_reason", "created_at", "updated_at", "shift_id", "void_late"},
	"audit_log": {"id", "staff_id", "staff_name", "action", "subject", "details", "created_at"},
	"invoices": {"id", "number", "year", "seq", "booking_id", "bill_to", "snapshot", "total_kobo", "balance_kobo",
		"status", "paid_at", "void_reason", "staff_name", "created_at", "updated_at"},
	"hotel_profile": {"id", "address", "phone", "email", "website", "logo", "check_in_time", "checkout_time",
		"late_fee_kobo", "late_fee_pct", "registration_required", "invoice_header", "invoice_footer", "receipt_width",
		"cancel_free_hours", "cancel_keep", "updated_at"},
	"day_closes":    {"id", "date", "closed_by", "automatic", "totals", "no_shows", "not_arrived", "overstays", "created_at"},
	"booking_rooms": {"id", "booking_id", "room_id", "from_date", "to_date", "dropped", "created_at", "updated_at"},
	"stay_changes": {"from_date", "id", "booking_id", "old_room_id", "new_room_id", "old_check_in", "old_check_out", "new_check_in",
		"new_check_out", "old_total_kobo", "new_total_kobo", "pricing", "reason", "staff_id", "staff_name", "created_at"},
	"departments":         {"id", "name", "updated_at"},
	"stock_requests":      {"id", "item_id", "department_id", "units", "status", "requested_by", "handled_by", "created_at", "updated_at"},
	"stock_journal":       {"id", "item_id", "department_id", "units", "kind", "note", "ref", "staff_name", "created_at"},
	"stock_openings":      {"id", "date", "after_id", "status", "note", "total_kobo", "created_by", "created_name", "approved_name", "end_reason", "created_at", "updated_at"},
	"stock_opening_lines": {"id", "opening_id", "item_id", "units", "kobo"},
	"stock_costs":         {"id", "journal_id", "kobo", "source", "note", "staff_name", "undone", "created_at", "updated_at"},
	"stock_policies":      {"id", "status", "parts", "bought", "created_by", "created_name", "approved_name", "created_at", "updated_at"},
	"share_rules":         {"id", "from_date", "status", "spread", "note", "created_by", "created_name", "approved_name", "created_at", "updated_at"},
	"share_rule_lines":    {"id", "rule_id", "account", "centre", "bp"},
	"payroll_lines":       {"id", "journal_id", "month", "centre", "people", "gross_kobo", "paye_kobo", "pension_kobo", "nhf_kobo", "advance_kobo", "employer_kobo"},
	"outlets":             {"id", "department_id", "name", "active", "updated_at"},
	"stock_items":         {"id", "category", "name", "unit", "on_hand", "reorder_level", "cost_kobo", "active", "updated_at"},
	"stock_moves":         {"id", "stock_item_id", "kind", "qty", "on_hand_after", "note", "ref", "staff_name", "created_at"},
	"menu_items": {"id", "recipe", "outlet_id", "name", "category", "category_id", "price_kobo", "kitchen", "stock_item_id", "stock_qty",
		"shop", "active", "updated_at"},
	"orders": {"id", "room_service", "ref", "outlet_id", "label", "status", "total_kobo", "method", "booking_id", "staff_id",
		"staff_name", "created_at", "closed_at", "updated_at", "table_id", "held", "held_label", "subtotal_kobo",
		"discount_kobo", "discount_bp", "discount_reason", "discount_by", "charged_kobo"},
	"menu_categories":   {"id", "outlet_id", "name", "sort", "active", "updated_at"},
	"restaurant_tables": {"id", "outlet_id", "name", "seats", "active", "updated_at"},
	"order_payments":    {"id", "order_id", "method", "amount_kobo", "staff_id", "staff_name", "created_at", "shift_id"},
	"shifts": {"id", "staff_id", "staff_name", "opened_at", "float_kobo", "closed_at", "closed_by", "cash_in_kobo", "cash_out_kobo",
		"pos_kobo", "transfer_kobo", "other_kobo", "expected_cash_kobo", "counted_cash_kobo", "counted_pos_kobo", "counted_transfer_kobo",
		"note", "updated_at", "exact", "review", "review_note", "review_name", "review_at"},
	"order_lines": {"id", "ingredients", "department_id", "started_at", "ready_at", "served_at", "dispatched_at", "runner", "delivered_at", "order_id", "menu_item_id", "name", "qty", "price_kobo", "note", "kitchen_status",
		"voided", "created_at", "updated_at"},
	// local_key is deliberately missing: device keys stay at the hotel.
	"power_devices": {"id", "name", "room_id", "device_id", "ip", "version", "switch_dp", "auto", "state",
		"last_error", "last_seen", "updated_at", "fail_count", "health", "tamper_ack", "kind", "override_until", "override_on", "must_stay_on"},
	"room_energy":     {"id", "room_id", "device_id", "day", "kwh", "watts", "volts", "amps", "updated_at"},
	"power_settings":  {"id", "checkout_off", "auto_correct", "off_after_min", "cleaning_min", "price_kobo", "many_since", "updated_at"},
	"power_schedules": {"id", "device_id", "on_at", "off_at", "enabled", "last_fired", "updated_at"},
	// Power incidents and cleaning allowances (T31): the VPS needs them for
	// the owner's reports.
	"power_incidents":  {"id", "kind", "device_id", "room_id", "details", "opened_at", "resolved_at", "resolved_by", "note", "updated_at"},
	"power_allowances": {"id", "room_id", "started_at", "ends_at", "started_by", "ended_at", "updated_at"},
	// Append-only: things the VPS may send alerts about (T28).
	"events": {"id", "kind", "subject", "details", "created_at"},
	"expenses": {"id", "date", "category", "description", "amount_kobo", "method", "paid_by", "receipt_ref", "voided",
		"void_reason", "staff_id", "staff_name", "created_at", "updated_at"},
	"ledger_accounts": {"id", "key", "name", "code", "type", "active", "custom", "updated_at"},
	"ledger_settings": {"id", "year_month", "two_people", "updated_at"},
	"journals": {"id", "number", "date", "kind", "memo", "status", "total_kobo", "reversal_of", "reversed_by", "note",
		"created_by", "created_name", "posted_by", "posted_name", "created_at", "posted_at", "updated_at", "source"},
	"journal_lines": {"id", "journal_id", "account", "kobo", "memo"},
	"ledger_closes": {"id", "from_date", "to_date", "days", "balances", "guests", "profit_kobo", "note", "closed_name",
		"reopened", "reopen_reason", "reopened_name", "created_at", "updated_at"},
	"bank_statements": {"id", "account", "from_date", "to_date", "opening_kobo", "closing_kobo", "digest", "file_name", "status", "books_kobo",
		"waiting_kobo", "undo_reason", "created_name", "agreed_name", "agreed_at", "created_at", "updated_at"},
	"bank_lines":     {"id", "statement_id", "n", "date", "reference", "details", "kobo"},
	"bank_matches":   {"id", "line_id", "source", "kobo", "made_name", "undone", "created_at", "updated_at"},
	"ledger_parties": {"id", "kind", "name", "phone", "email", "address", "tax_no", "control", "terms_days", "limit_kobo", "note", "active", "created_at", "updated_at"},
	"party_docs": {"id", "party_id", "number", "kind", "status", "date", "due_date", "kobo", "held_kobo", "account", "their_ref", "memo", "booking_id",
		"expense_id", "disputed", "created_by", "created_name", "approved_by", "approved_name", "approved_at", "end_reason", "end_name", "request_id", "created_at", "updated_at", "order_id", "match_note"},
	"party_allocs": {"id", "from_doc", "to_doc", "kobo", "undone", "made_name", "created_at", "updated_at"},
	"purchase_orders": {"id", "party_id", "number", "status", "account", "memo", "wanted_on", "created_by", "created_name", "approved_name", "approved_at",
		"end_reason", "end_name", "request_id", "created_at", "updated_at"},
	"purchase_lines":    {"id", "order_id", "stock_item_id", "name", "unit", "qty", "price_kobo"},
	"purchase_receipts": {"id", "line_id", "qty", "note", "staff_name", "created_at"},
	"ledger_assets": {"id", "name", "account", "dep_account", "cost_kobo", "end_kobo", "before_kobo", "months", "first_month", "bought_on", "place", "serial",
		"note", "dropped", "created_name", "created_at", "updated_at"},
	"ledger_asset_months": {"id", "asset_id", "journal_id", "month", "kobo"},
	"ledger_budgets":      {"id", "year", "version", "status", "note", "created_by", "created_name", "approved_name", "created_at", "updated_at"},
	"ledger_budget_lines": {"id", "budget_id", "account", "month", "kobo"},
	"accounting_exports": {"id", "from_date", "to_date", "format", "detail", "date_style", "correction", "journals", "total_kobo",
		"snapshot", "staff_name", "undone", "undo_reason", "created_at", "updated_at"},
	"hk_tasks": {"id", "date", "room_id", "staff_id", "staff_name", "status", "assigned_by", "started_at", "done_at", "note",
		"inspected_at", "inspected_by", "inspect_note", "sent_back", "created_at", "updated_at"},
	"amenity_standards": {"id", "room_type_id", "stock_item_id", "qty", "updated_at"},
	"hk_supplies":       {"id", "task_id", "room_id", "staff_id", "staff_name", "stock_item_id", "qty", "unit_cost_kobo", "created_at"},
	"maintenance_requests": {"id", "room_id", "area", "title", "details", "priority", "status", "out_of_order", "reported_by",
		"assigned_staff_id", "assigned_to", "assigned_at", "started_at", "done_at", "done_by", "resolution", "cost_kobo",
		"created_at", "updated_at"},
}

// replicatedOrder lists the tables parents-first, for full snapshots.
var replicatedOrder = []string{"room_types", "seasons", "taxes", "rooms", "guests", "booking_groups", "bookings", "booking_rooms", "stay_changes", "invoices", "folio_lines", "audit_log",
	"departments", "outlets", "stock_items", "stock_requests", "stock_journal", "stock_moves", "menu_categories", "menu_items", "restaurant_tables", "orders", "order_lines", "order_payments", "power_devices", "room_energy", "power_incidents", "power_allowances", "power_settings", "power_schedules", "day_closes", "hotel_profile", "events", "expenses", "shifts", "ledger_accounts", "accounting_exports", "ledger_settings", "journals", "journal_lines", "ledger_closes", "bank_statements", "bank_lines", "bank_matches",
	"ledger_parties", "party_docs", "party_allocs", "purchase_orders", "purchase_lines", "purchase_receipts",
	"ledger_assets", "ledger_asset_months", "ledger_budgets", "ledger_budget_lines",
	"stock_openings", "stock_opening_lines", "stock_costs", "stock_policies", "share_rules", "share_rule_lines", "payroll_lines",
	"hk_tasks", "amenity_standards", "hk_supplies", "maintenance_requests", "room_notes", "parking", "parking_exits", "room_blocks", "register_prints"}

// Change is one entry of the change log.
type Change struct {
	Seq       int64           `json:"seq"`
	Entity    string          `json:"entity"`
	EntityID  int64           `json:"entity_id"`
	Op        string          `json:"op"`
	Data      json.RawMessage `json:"data"`
	CreatedAt string          `json:"created_at"`
}

// logChange snapshots a row into the change log, inside the same transaction
// as the change itself, so the log can never miss or invent a change.
func logChange(tx *sql.Tx, now time.Time, table string, id int64) error {
	cols, ok := replicated[table]
	if !ok {
		return fmt.Errorf("table %s is not replicated", table)
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	q := "SELECT " + strings.Join(cols, ", ") + " FROM " + table + " WHERE id = ?"
	if err := tx.QueryRow(q, id).Scan(ptrs...); err != nil {
		return fmt.Errorf("snapshot %s %d: %w", table, id, err)
	}
	row := make(map[string]any, len(cols))
	for i, c := range cols {
		v := vals[i]
		if b, ok := v.([]byte); ok {
			v = string(b)
		}
		row[c] = v
	}
	data, err := json.Marshal(row)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO changes (entity, entity_id, op, data, created_at) VALUES (?, ?, 'upsert', ?, ?)`,
		table, id, string(data), ts(now))
	return err
}

// ChangesAfter returns up to limit changes with seq > after, oldest first.
func (h *Hotel) ChangesAfter(ctx context.Context, after int64, limit int) ([]Change, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT seq, entity, entity_id, op, data, created_at
		FROM changes WHERE seq > ? ORDER BY seq LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Change
	for rows.Next() {
		var c Change
		var data string
		if err := rows.Scan(&c.Seq, &c.Entity, &c.EntityID, &c.Op, &data, &c.CreatedAt); err != nil {
			return nil, err
		}
		c.Data = json.RawMessage(data)
		out = append(out, c)
	}
	return out, rows.Err()
}

// LastChangeSeq is the newest change-log position. After a restore the log
// is empty but continues from the restored position (kept in sqlite_sequence).
func (h *Hotel) LastChangeSeq(ctx context.Context) (int64, error) {
	var seq int64
	err := h.db.QueryRowContext(ctx, `SELECT MAX(
		COALESCE((SELECT MAX(seq) FROM changes), 0),
		COALESCE((SELECT seq FROM sqlite_sequence WHERE name = 'changes'), 0))`).Scan(&seq)
	return seq, err
}

// Snapshot exports every replicated row (parents first) and the change-log
// position they represent. Used to rebuild a hotel server from the VPS copy.
func (h *Hotel) Snapshot(ctx context.Context) ([]Change, int64, error) {
	h.mu.Lock() // a consistent picture: no batch is applied half-way through
	defer h.mu.Unlock()
	tx, err := h.reading(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	last, err := replicaPosition(ctx, tx)
	if err != nil {
		return nil, 0, err
	}
	var out []Change
	for _, table := range replicatedOrder {
		cols := replicated[table]
		rows, err := tx.Query("SELECT " + strings.Join(cols, ", ") + " FROM " + table + " ORDER BY id")
		if err != nil {
			return nil, 0, err
		}
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				rows.Close()
				return nil, 0, err
			}
			row := make(map[string]any, len(cols))
			var id int64
			for i, c := range cols {
				val := vals[i]
				if b, ok := val.([]byte); ok {
					val = string(b)
				}
				if c == "id" {
					id, _ = val.(int64)
				}
				row[c] = val
			}
			data, _ := json.Marshal(row)
			out = append(out, Change{Entity: table, EntityID: id, Op: "upsert", Data: data})
		}
		rows.Close()
	}
	return out, last, nil
}

// Restore loads a snapshot into an empty hotel database and continues the
// change log from the snapshot's position, so the VPS copy stays in step.
func (h *Hotel) Restore(ctx context.Context, rows []Change, lastSeq int64) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRow(usedQuery).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return invalid("this computer already has hotel data; restore into a new, empty data folder")
	}
	for _, c := range rows {
		if err := applyOne(tx, c); err != nil {
			return fmt.Errorf("restore %s %d: %w", c.Entity, c.EntityID, err)
		}
	}
	if _, err := tx.Exec(`DELETE FROM sqlite_sequence WHERE name = 'changes'`); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO sqlite_sequence (name, seq) VALUES ('changes', ?)`, lastSeq); err != nil {
		return err
	}
	if err := setMetaTx(tx, "restored_at_seq", strconv.FormatInt(lastSeq, 10)); err != nil {
		return err
	}
	return tx.Commit()
}

// ReplicaSeq is the last change this replica has applied.
func (h *Hotel) ReplicaSeq(ctx context.Context) (int64, error) {
	v, err := h.Meta(ctx, "replica_seq")
	if err != nil || v == "" {
		return 0, err
	}
	return strconv.ParseInt(v, 10, 64)
}

// ApplyChanges applies a batch from the hotel server to this replica. It is
// idempotent: changes at or below the stored position are skipped, so a
// batch that is sent twice (for example after a dropped connection) is safe.
func (h *Hotel) ApplyChanges(ctx context.Context, changes []Change) (int64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	last, err := replicaPosition(ctx, tx)
	if err != nil {
		return 0, err
	}
	before := last
	for _, c := range changes {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if c.Seq <= 0 {
			return 0, invalid("invalid change position")
		}
		if c.Seq <= last {
			continue
		}
		// Compaction only removes already acknowledged history.
		if c.Seq != last+1 {
			return 0, invalid("missing change before the next replica position")
		}
		if err := applyOne(tx, c); err != nil {
			return 0, fmt.Errorf("change %d (%s %d): %w", c.Seq, c.Entity, c.EntityID, err)
		}
		last = c.Seq
	}
	if last == before {
		return last, nil
	}
	if err := setMetaTx(tx, "replica_seq", strconv.FormatInt(last, 10)); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if h.OnChange != nil {
		h.OnChange()
	}
	return last, nil
}

// Never confuse a damaged checkpoint with a new hotel.
func replicaPosition(ctx context.Context, tx *sql.Tx) (int64, error) {
	var v string
	err := tx.QueryRowContext(ctx, "SELECT value FROM meta WHERE key='replica_seq'").Scan(&v)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	seq, err := strconv.ParseInt(v, 10, 64)
	if err != nil || seq < 0 {
		return 0, invalid("invalid replica checkpoint")
	}
	return seq, nil
}

func applyOne(tx *sql.Tx, c Change) error {
	allowed, ok := replicated[c.Entity]
	if !ok {
		return fmt.Errorf("unknown entity %q", c.Entity)
	}
	switch c.Op {
	case "delete":
		_, err := tx.Exec("DELETE FROM "+c.Entity+" WHERE id = ?", c.EntityID)
		return err
	case "upsert":
	default:
		return fmt.Errorf("unknown op %q", c.Op)
	}

	dec := json.NewDecoder(strings.NewReader(string(c.Data)))
	dec.UseNumber()
	var row map[string]any
	if err := dec.Decode(&row); err != nil {
		return err
	}
	var cols, marks, sets []string
	var args []any
	for _, col := range allowed { // whitelist: only known columns are written
		v, present := row[col]
		if !present {
			continue
		}
		if n, ok := v.(json.Number); ok {
			if i, err := n.Int64(); err == nil {
				v = i
			} else if f, err := n.Float64(); err == nil {
				v = f
			} else {
				return fmt.Errorf("bad number in %s", col)
			}
		}
		switch v.(type) {
		case nil, string, int64, float64, bool:
		default:
			return fmt.Errorf("unsupported value in %s", col)
		}
		cols = append(cols, col)
		marks = append(marks, "?")
		if col != "id" {
			sets = append(sets, col+" = excluded."+col)
		}
		args = append(args, v)
	}
	if row["id"] == nil {
		return fmt.Errorf("row has no id")
	}
	q := "INSERT INTO " + c.Entity + " (" + strings.Join(cols, ", ") + ") VALUES (" +
		strings.Join(marks, ", ") + ") ON CONFLICT(id) DO UPDATE SET " + strings.Join(sets, ", ")
	_, err := tx.Exec(q, args...)
	return err
}
