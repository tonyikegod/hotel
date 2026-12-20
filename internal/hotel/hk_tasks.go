package hotel

// Housekeeping tasks, inspection and supplies (BACKLOG T18).
//
// Each hotel day a supervisor assigns rooms to housekeepers. A housekeeper
// sees "my rooms", starts a room, and marks it done with the supplies they
// actually put in it, which come out of stock. Someone else (a supervisor)
// then inspects it: it passes, or goes back to be cleaned again.
//
// The room's hk_status follows the task, so the room board, the front desk
// and the booking screens keep working as before:
//
//	task:  to_clean  ->  cleaning  ->  done   ->  inspected
//	room:  dirty         cleaning      clean      inspected

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// HKTask is one room to clean on one day.
type HKTask struct {
	DND         bool       `json:"dnd"`
	ID          int64      `json:"id"`
	Date        string     `json:"date"`
	RoomID      int64      `json:"room_id"`
	RoomNumber  string     `json:"room_number"`
	RoomTypeID  int64      `json:"room_type_id"`
	RoomType    string     `json:"room_type"`
	RoomStatus  string     `json:"room_status"` // the room's hk_status now
	Guest       string     `json:"guest"`       // in house: "in" (stay-over), "out" (leaves today) or ""
	StaffID     int64      `json:"staff_id"`
	StaffName   string     `json:"staff_name"`
	Status      string     `json:"status"`
	AssignedBy  string     `json:"assigned_by"`
	StartedAt   string     `json:"started_at,omitempty"`
	DoneAt      string     `json:"done_at,omitempty"`
	Note        string     `json:"note,omitempty"`
	InspectedAt string     `json:"inspected_at,omitempty"`
	InspectedBy string     `json:"inspected_by,omitempty"`
	InspectNote string     `json:"inspect_note,omitempty"`
	SentBack    int        `json:"sent_back"`
	Supplies    []HKSupply `json:"supplies"`
}

// HKSupply is a quantity of one stock item: in a standard, or used in a room.
type HKSupply struct {
	StockItemID int64   `json:"stock_item_id"`
	Name        string  `json:"name,omitempty"`
	Unit        string  `json:"unit,omitempty"`
	Qty         float64 `json:"qty"`
}

// Amenities is the standard set of supplies for one room type.
type Amenities struct {
	RoomTypeID int64      `json:"room_type_id"`
	RoomType   string     `json:"room_type"`
	Items      []HKSupply `json:"items"`
}

var (
	errTaskNotYours = &Error{"not_yours", "this room is assigned to someone else"}
	errOwnInspect   = &Error{"own_room", "someone other than the cleaner must inspect the room"}
)

// hkDays limits how far ahead rooms can be assigned.
const hkDays = 7

// AssignRooms gives rooms to a housekeeper for a hotel day (staffID 0 takes
// them off whoever had them). A room already started can't be moved to
// someone else: the cleaner finishes it.
func (h *Hotel) AssignRooms(ctx context.Context, date string, roomIDs []int64, staffID int64, by Actor) ([]HKTask, error) {
	today := h.Today()
	if date == "" {
		date = today
	}
	d, err := time.Parse("2006-01-02", date)
	if err != nil {
		return nil, invalid("date must look like 2026-12-13")
	}
	if t, _ := time.Parse("2006-01-02", today); date < today || d.After(t.AddDate(0, 0, hkDays)) {
		return nil, invalid("rooms can be assigned for today and the next %d days", hkDays)
	}
	if len(roomIDs) == 0 || len(roomIDs) > 500 {
		return nil, invalid("choose the rooms to assign")
	}
	var numbers []string // for the housekeeper's notification
	err = h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		staffName := ""
		if staffID != 0 {
			var active bool
			var user, full string
			err := tx.QueryRow(`SELECT username, full_name, active FROM staff WHERE id = ?`, staffID).Scan(&user, &full, &active)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && !active) {
				return invalid("choose an active member of staff")
			}
			if err != nil {
				return err
			}
			staffName = Staff{Username: user, FullName: full}.Display()
		}
		for _, roomID := range roomIDs {
			if staffID != 0 && date == today {
				if err := mayClean(tx, roomID); err != nil {
					return err
				}
			}
			var number, hk string
			var active bool
			err := tx.QueryRow(`SELECT number, hk_status, active FROM rooms WHERE id = ?`, roomID).Scan(&number, &hk, &active)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && !active) {
				return invalid("unknown room")
			}
			if err != nil {
				return err
			}
			var id int64
			var status, current string
			err = tx.QueryRow(`SELECT id, status, staff_name FROM hk_tasks WHERE date = ? AND room_id = ?`, date, roomID).
				Scan(&id, &status, &current)
			switch {
			case errors.Is(err, sql.ErrNoRows):
				res, err := tx.Exec(`INSERT INTO hk_tasks (date, room_id, staff_id, staff_name, assigned_by, created_at, updated_at)
					VALUES (?, ?, ?, ?, ?, ?, ?)`, date, roomID, staffID, staffName, by.Name, ts(now), ts(now))
				if err != nil {
					return err
				}
				id, _ = res.LastInsertId()
			case err != nil:
				return err
			case status != "to_clean":
				return invalid("room %s is already %s by %s", number, hkTaskWords[status], current)
			default:
				if _, err := tx.Exec(`UPDATE hk_tasks SET staff_id = ?, staff_name = ?, assigned_by = ?, updated_at = ? WHERE id = ?`,
					staffID, staffName, by.Name, ts(now), id); err != nil {
					return err
				}
			}
			if err := logChange(tx, now, "hk_tasks", id); err != nil {
				return err
			}
			// A room given out for cleaning today needs cleaning.
			if date == today && (hk == "clean" || hk == "inspected") {
				if err := h.setRoomHK(tx, now, roomID, "dirty"); err != nil {
					return err
				}
			}
			numbers = append(numbers, number)
		}
		when := "today"
		if date != today {
			when = noteDate(date)
		}
		return h.notifyStaff(tx, now, staffID, NoteRoomsGiven, "Rooms to clean "+when,
			by.Name+" gave you "+plural(len(numbers), "room", "rooms")+": "+strings.Join(numbers, ", ")+".", "#/hk")
	})
	if err != nil {
		return nil, err
	}
	return h.hkTasksWhere(ctx, `t.date = ? AND t.room_id IN (`+idList(roomIDs)+`)`, date)
}

var hkTaskWords = map[string]string{"to_clean": "waiting", "cleaning": "being cleaned", "done": "cleaned", "inspected": "inspected"}

// setRoomHK moves a room's hk_status, leaving rooms out of order alone.
func (h *Hotel) setRoomHK(tx *sql.Tx, now time.Time, roomID int64, status string) error {
	var was string
	if err := tx.QueryRow(`SELECT hk_status FROM rooms WHERE id = ?`, roomID).Scan(&was); err != nil {
		return err
	}
	res, err := tx.Exec(`UPDATE rooms SET hk_status = ?, updated_at = ? WHERE id = ? AND hk_status != 'out_of_order'`,
		status, ts(now), roomID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	if err := logChange(tx, now, "rooms", roomID); err != nil {
		return err
	}
	if notReady(was) && !notReady(status) {
		return h.tellRoomReady(tx, now, roomID)
	}
	return nil
}

// hkTaskFor loads a task inside a write and checks who may work on it. A
// housekeeper (supervisor false) may work only on their own rooms, and may
// take a room nobody has been given yet.
func (h *Hotel) hkTaskFor(tx *sql.Tx, id int64, by Actor, supervisor bool) (t HKTask, err error) {
	err = tx.QueryRow(`SELECT t.id, t.date, t.room_id, r.number, r.hk_status, t.staff_id, t.staff_name, t.status
		FROM hk_tasks t JOIN rooms r ON r.id = t.room_id WHERE t.id = ?`, id).
		Scan(&t.ID, &t.Date, &t.RoomID, &t.RoomNumber, &t.RoomStatus, &t.StaffID, &t.StaffName, &t.Status)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, err
	}
	if !supervisor && t.StaffID != 0 && t.StaffID != by.ID {
		return t, errTaskNotYours
	}
	return t, mayClean(tx, t.RoomID)
}

// StartHKTask marks a room as being cleaned.
func (h *Hotel) StartHKTask(ctx context.Context, taskID int64, by Actor, supervisor bool) (HKTask, error) {
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		t, err := h.hkTaskFor(tx, taskID, by, supervisor)
		if err != nil {
			return err
		}
		if t.Status != "to_clean" {
			return invalid("room %s is already %s", t.RoomNumber, hkTaskWords[t.Status])
		}
		if t.RoomStatus == "out_of_order" {
			return invalid("room %s is out of order", t.RoomNumber)
		}
		if t.Date != h.Today() {
			return invalid("this room is for %s, not today", t.Date)
		}
		staffID, staffName := t.StaffID, t.StaffName
		if staffID == 0 { // nobody had it: whoever starts it cleans it
			staffID, staffName = by.ID, by.Name
		}
		if _, err := tx.Exec(`UPDATE hk_tasks SET status = 'cleaning', staff_id = ?, staff_name = ?, started_at = ?, updated_at = ?
			WHERE id = ?`, staffID, staffName, ts(now), ts(now), t.ID); err != nil {
			return err
		}
		if err := logChange(tx, now, "hk_tasks", t.ID); err != nil {
			return err
		}
		return h.setRoomHK(tx, now, t.RoomID, "cleaning")
	})
	if err != nil {
		return HKTask{}, err
	}
	return h.HKTask(ctx, taskID)
}

// FinishHKTask marks a room as cleaned and records the supplies put in it,
// taking them out of stock. A room still waiting can be finished straight
// away (phones are not always to hand when a housekeeper starts).
func (h *Hotel) FinishHKTask(ctx context.Context, taskID int64, used []HKSupply, note string, by Actor, supervisor bool) (HKTask, error) {
	note = strings.TrimSpace(note)
	if len(note) > 300 {
		return HKTask{}, invalid("the note is too long")
	}
	// Add up repeats of the same item, so the stock moves stay tidy.
	qty := map[int64]float64{}
	var order []int64
	for _, u := range used {
		if u.Qty < 0 || math.IsNaN(u.Qty) || math.IsInf(u.Qty, 0) || u.Qty > 1000 {
			return HKTask{}, invalid("supply quantities must be between 0 and 1000")
		}
		if u.Qty == 0 {
			continue
		}
		if _, seen := qty[u.StockItemID]; !seen {
			order = append(order, u.StockItemID)
		}
		qty[u.StockItemID] = round3(qty[u.StockItemID] + u.Qty)
	}
	if len(order) > 50 {
		return HKTask{}, invalid("too many different supplies")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		t, err := h.hkTaskFor(tx, taskID, by, supervisor)
		if err != nil {
			return err
		}
		if t.Status != "to_clean" && t.Status != "cleaning" {
			return invalid("room %s is already %s", t.RoomNumber, hkTaskWords[t.Status])
		}
		if t.Date != h.Today() {
			return invalid("this room is for %s, not today", t.Date)
		}
		staffID, staffName := t.StaffID, t.StaffName
		if staffID == 0 {
			staffID, staffName = by.ID, by.Name
		}
		for _, itemID := range order {
			var cost int64
			var active bool
			err := tx.QueryRow(`SELECT cost_kobo, active FROM stock_items WHERE id = ?`, itemID).Scan(&cost, &active)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && !active) {
				return invalid("unknown stock item")
			}
			if err != nil {
				return err
			}
			res, err := tx.Exec(`INSERT INTO hk_supplies (task_id, room_id, staff_id, staff_name, stock_item_id, qty, unit_cost_kobo, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, t.ID, t.RoomID, staffID, staffName, itemID, qty[itemID], cost, ts(now))
			if err != nil {
				return err
			}
			id, _ := res.LastInsertId()
			if err := logChange(tx, now, "hk_supplies", id); err != nil {
				return err
			}
			if err := h.departmentMove(tx, now, 4, itemID, -qty[itemID], "issue", "Housekeeping, room "+t.RoomNumber,
				"HK-"+strconv.FormatInt(t.ID, 10), Actor{ID: staffID, Name: staffName}); err != nil {
				return err
			}
		}
		started := "CASE WHEN started_at = '' THEN ? ELSE started_at END"
		if _, err := tx.Exec(`UPDATE hk_tasks SET status = 'done', staff_id = ?, staff_name = ?, started_at = `+started+`,
			done_at = ?, note = ?, updated_at = ? WHERE id = ?`, staffID, staffName, ts(now), ts(now), note, ts(now), t.ID); err != nil {
			return err
		}
		if err := logChange(tx, now, "hk_tasks", t.ID); err != nil {
			return err
		}
		if err := h.notify(tx, now, NoteRoomCleaned, "Room "+t.RoomNumber+" cleaned", "By "+staffName+". Ready to inspect.",
			"#/hk", ""); err != nil {
			return err
		}
		return h.setRoomHK(tx, now, t.RoomID, "clean")
	})
	if err != nil {
		return HKTask{}, err
	}
	return h.HKTask(ctx, taskID)
}

// InspectHKTask records a supervisor's check of a cleaned room. If it passes,
// the room is inspected (ready to sell); if not, it goes back to be cleaned
// again, with the reason. The cleaner can't inspect their own room.
func (h *Hotel) InspectHKTask(ctx context.Context, taskID int64, pass bool, note string, by Actor) (HKTask, error) {
	note = strings.TrimSpace(note)
	if len(note) > 300 {
		return HKTask{}, invalid("the note is too long")
	}
	if !pass && note == "" {
		return HKTask{}, invalid("say what needs doing again")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		t, err := h.hkTaskFor(tx, taskID, by, true)
		if err != nil {
			return err
		}
		if t.Status != "done" {
			return invalid("room %s is %s, not ready to inspect", t.RoomNumber, hkTaskWords[t.Status])
		}
		if t.StaffID == by.ID {
			return errOwnInspect
		}
		if pass {
			_, err = tx.Exec(`UPDATE hk_tasks SET status = 'inspected', inspected_at = ?, inspected_by = ?, inspect_note = ?,
				updated_at = ? WHERE id = ?`, ts(now), by.Name, note, ts(now), t.ID)
		} else {
			_, err = tx.Exec(`UPDATE hk_tasks SET status = 'to_clean', started_at = '', done_at = '', inspected_at = ?,
				inspected_by = ?, inspect_note = ?, sent_back = sent_back + 1, updated_at = ? WHERE id = ?`,
				ts(now), by.Name, note, ts(now), t.ID)
		}
		if err != nil {
			return err
		}
		if err := logChange(tx, now, "hk_tasks", t.ID); err != nil {
			return err
		}
		room := "inspected"
		if !pass {
			room = "dirty"
			if err := h.notifyStaff(tx, now, t.StaffID, NoteSentBack, "Room "+t.RoomNumber+" sent back", by.Name+": "+note, "#/hk"); err != nil {
				return err
			}
		}
		return h.setRoomHK(tx, now, t.RoomID, room)
	})
	if err != nil {
		return HKTask{}, err
	}
	return h.HKTask(ctx, taskID)
}

// HKTask returns one task.
func (h *Hotel) HKTask(ctx context.Context, id int64) (HKTask, error) {
	list, err := h.hkTasksWhere(ctx, `t.id = ?`, id)
	if err != nil {
		return HKTask{}, err
	}
	if len(list) == 0 {
		return HKTask{}, ErrNotFound
	}
	return list[0], nil
}

// ListHKTasks lists a day's tasks, in room order; staffID > 0 lists only
// that person's rooms.
func (h *Hotel) ListHKTasks(ctx context.Context, date string, staffID int64) ([]HKTask, error) {
	if date == "" {
		date = h.Today()
	}
	if staffID > 0 {
		return h.hkTasksWhere(ctx, `t.date = ? AND t.staff_id = ?`, date, staffID)
	}
	return h.hkTasksWhere(ctx, `t.date = ?`, date)
}

func (h *Hotel) hkTasksWhere(ctx context.Context, where string, args ...any) ([]HKTask, error) {
	today := h.Today()
	rows, err := h.db.QueryContext(ctx, `SELECT t.id, t.date, t.room_id, r.number, r.room_type_id, rt.name, r.hk_status,r.dnd,
		COALESCE((SELECT CASE WHEN b.check_out <= ? THEN 'out' ELSE 'in' END FROM bookings b
			WHERE b.room_id = r.id AND b.status = 'checked_in' LIMIT 1), ''),
		t.staff_id, t.staff_name, t.status, t.assigned_by, t.started_at, t.done_at, t.note,
		t.inspected_at, t.inspected_by, t.inspect_note, t.sent_back
		FROM hk_tasks t JOIN rooms r ON r.id = t.room_id JOIN room_types rt ON rt.id = r.room_type_id
		WHERE `+where+` ORDER BY r.number LIMIT 500`, append([]any{today}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HKTask{}
	byID := map[int64]int{}
	for rows.Next() {
		var t HKTask
		if err := rows.Scan(&t.ID, &t.Date, &t.RoomID, &t.RoomNumber, &t.RoomTypeID, &t.RoomType, &t.RoomStatus, &t.DND, &t.Guest,
			&t.StaffID, &t.StaffName, &t.Status, &t.AssignedBy, &t.StartedAt, &t.DoneAt, &t.Note,
			&t.InspectedAt, &t.InspectedBy, &t.InspectNote, &t.SentBack); err != nil {
			return nil, err
		}
		t.Supplies = []HKSupply{}
		byID[t.ID] = len(out)
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	ids := make([]int64, 0, len(out))
	for _, t := range out {
		ids = append(ids, t.ID)
	}
	srows, err := h.db.QueryContext(ctx, `SELECT s.task_id, s.stock_item_id, i.name, i.unit, s.qty FROM hk_supplies s
		JOIN stock_items i ON i.id = s.stock_item_id WHERE s.task_id IN (`+idList(ids)+`) ORDER BY s.id`)
	if err != nil {
		return nil, err
	}
	defer srows.Close()
	for srows.Next() {
		var taskID int64
		var s HKSupply
		if err := srows.Scan(&taskID, &s.StockItemID, &s.Name, &s.Unit, &s.Qty); err != nil {
			return nil, err
		}
		t := &out[byID[taskID]]
		t.Supplies = append(t.Supplies, s)
	}
	return out, srows.Err()
}

// idList writes ids for an IN (...) list. They are numbers, so this is safe.
func idList(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ",")
}

// ListAmenities lists every room type's standard supplies (empty ones too).
func (h *Hotel) ListAmenities(ctx context.Context) ([]Amenities, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT rt.id, rt.name, COALESCE(a.stock_item_id, 0), COALESCE(i.name, ''),
		COALESCE(i.unit, ''), COALESCE(a.qty, 0)
		FROM room_types rt LEFT JOIN amenity_standards a ON a.room_type_id = rt.id
		LEFT JOIN stock_items i ON i.id = a.stock_item_id ORDER BY rt.name, i.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Amenities{}
	for rows.Next() {
		var a Amenities
		var s HKSupply
		if err := rows.Scan(&a.RoomTypeID, &a.RoomType, &s.StockItemID, &s.Name, &s.Unit, &s.Qty); err != nil {
			return nil, err
		}
		if n := len(out); n == 0 || out[n-1].RoomTypeID != a.RoomTypeID {
			a.Items = []HKSupply{}
			out = append(out, a)
		}
		if s.StockItemID != 0 {
			last := &out[len(out)-1]
			last.Items = append(last.Items, s)
		}
	}
	return out, rows.Err()
}

// SetAmenities replaces a room type's standard supplies.
func (h *Hotel) SetAmenities(ctx context.Context, roomTypeID int64, items []HKSupply, by Actor) error {
	want := map[int64]float64{}
	for _, it := range items {
		if it.Qty <= 0 || it.Qty > 1000 || math.IsNaN(it.Qty) {
			return invalid("each quantity must be more than 0 and at most 1000")
		}
		if _, dup := want[it.StockItemID]; dup {
			return invalid("each item can be listed once")
		}
		want[it.StockItemID] = round3(it.Qty)
	}
	if len(want) > 50 {
		return invalid("too many items")
	}
	return h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		var typeName string
		if err := tx.QueryRow(`SELECT name FROM room_types WHERE id = ?`, roomTypeID).Scan(&typeName); errors.Is(err, sql.ErrNoRows) {
			return invalid("unknown room type")
		} else if err != nil {
			return err
		}
		have := map[int64]int64{} // stock item -> row id
		rows, err := tx.Query(`SELECT id, stock_item_id FROM amenity_standards WHERE room_type_id = ?`, roomTypeID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id, item int64
			if err := rows.Scan(&id, &item); err != nil {
				rows.Close()
				return err
			}
			have[item] = id
		}
		rows.Close()
		var names []string
		for item, qty := range want {
			var name string
			var active bool
			err := tx.QueryRow(`SELECT name, active FROM stock_items WHERE id = ?`, item).Scan(&name, &active)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && !active) {
				return invalid("unknown stock item")
			}
			if err != nil {
				return err
			}
			names = append(names, trimNum(qty)+" "+name)
			id, ok := have[item]
			if ok {
				_, err = tx.Exec(`UPDATE amenity_standards SET qty = ?, updated_at = ? WHERE id = ?`, qty, ts(now), id)
			} else {
				var res sql.Result
				res, err = tx.Exec(`INSERT INTO amenity_standards (room_type_id, stock_item_id, qty, updated_at) VALUES (?, ?, ?, ?)`,
					roomTypeID, item, qty, ts(now))
				if err == nil {
					id, _ = res.LastInsertId()
				}
			}
			if err != nil {
				return err
			}
			if err := logChange(tx, now, "amenity_standards", id); err != nil {
				return err
			}
		}
		for item, id := range have {
			if _, keep := want[item]; keep {
				continue
			}
			if _, err := tx.Exec(`DELETE FROM amenity_standards WHERE id = ?`, id); err != nil {
				return err
			}
			if err := logDelete(tx, now, "amenity_standards", id); err != nil {
				return err
			}
		}
		sort.Strings(names)
		details := strings.Join(names, ", ")
		if details == "" {
			details = "none"
		}
		return h.auditTx(tx, now, by, "amenities_set", typeName, details)
	})
}

// SupplyLine is one line of the supply report.
type SupplyLine struct {
	Key      string  `json:"key"` // room number or housekeeper
	Item     string  `json:"item"`
	Unit     string  `json:"unit"`
	Qty      float64 `json:"qty"`
	CostKobo int64   `json:"cost_kobo"`
}

// SupplyReport adds up supplies used on hotel days in [from, to), by room
// ("room") or by housekeeper ("staff"), with their cost when used.
type SupplyReport struct {
	From      string       `json:"from"`
	To        string       `json:"to"`
	By        string       `json:"by"`
	Lines     []SupplyLine `json:"lines"`
	Rooms     int          `json:"rooms"` // rooms cleaned (done or inspected)
	TotalKobo int64        `json:"total_kobo"`
}

func (h *Hotel) SupplyReport(ctx context.Context, from, to, by string) (SupplyReport, error) {
	rep := SupplyReport{From: from, To: to, By: by, Lines: []SupplyLine{}}
	key := ""
	switch by {
	case "room":
		key = "r.number"
	case "staff":
		key = "s.staff_name"
	default:
		return rep, invalid("by must be room or staff")
	}
	rows, err := h.db.QueryContext(ctx, `SELECT `+key+`, i.name, i.unit, SUM(s.qty), SUM(s.qty * s.unit_cost_kobo)
		FROM hk_supplies s JOIN hk_tasks t ON t.id = s.task_id JOIN rooms r ON r.id = s.room_id
		JOIN stock_items i ON i.id = s.stock_item_id
		WHERE t.date >= ? AND t.date < ? GROUP BY 1, i.id ORDER BY 1, i.name LIMIT 2000`, from, to)
	if err != nil {
		return rep, err
	}
	defer rows.Close()
	for rows.Next() {
		var l SupplyLine
		var cost float64
		if err := rows.Scan(&l.Key, &l.Item, &l.Unit, &l.Qty, &cost); err != nil {
			return rep, err
		}
		l.Qty = round3(l.Qty)
		l.CostKobo = int64(math.Round(cost))
		rep.TotalKobo += l.CostKobo
		rep.Lines = append(rep.Lines, l)
	}
	if err := rows.Err(); err != nil {
		return rep, err
	}
	err = h.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM hk_tasks WHERE date >= ? AND date < ? AND status IN ('done', 'inspected')`,
		from, to).Scan(&rep.Rooms)
	return rep, err
}
