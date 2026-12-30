package hotel

// Maintenance requests (BACKLOG T19).
//
// Anyone can report a fault, in a room or somewhere else, with a priority.
// A manager gives it to someone (a member of staff, or someone from outside
// such as a plumber); it moves to in progress and done, with an optional
// cost. A fault can take its room out of order, so it isn't sold; the room
// comes back, as dirty so it is cleaned after the work, when the last such
// request for it is done or cancelled.

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"sort"
	"strings"
	"time"
)

// Maintenance is one fault and what was done about it.
type Maintenance struct {
	ID              int64  `json:"id"`
	RoomID          *int64 `json:"room_id"`
	RoomNumber      string `json:"room_number,omitempty"`
	Area            string `json:"area,omitempty"`
	Title           string `json:"title"`
	Details         string `json:"details,omitempty"`
	Priority        string `json:"priority"`
	Status          string `json:"status"`
	OutOfOrder      bool   `json:"out_of_order"`
	ReportedBy      string `json:"reported_by"`
	AssignedStaffID int64  `json:"assigned_staff_id"`
	AssignedTo      string `json:"assigned_to,omitempty"`
	AssignedAt      string `json:"assigned_at,omitempty"`
	StartedAt       string `json:"started_at,omitempty"`
	DoneAt          string `json:"done_at,omitempty"`
	DoneBy          string `json:"done_by,omitempty"`
	Resolution      string `json:"resolution,omitempty"`
	CostKobo        int64  `json:"cost_kobo"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
}

// Place is where the fault is: "Room 101" or the area.
func (m Maintenance) Place() string {
	if m.RoomNumber != "" {
		return "Room " + m.RoomNumber
	}
	return m.Area
}

// FaultReport is what someone reports.
type FaultReport struct {
	RoomID     int64  `json:"room_id"`
	Area       string `json:"area"`
	Title      string `json:"title"`
	Details    string `json:"details"`
	Priority   string `json:"priority"`
	OutOfOrder bool   `json:"out_of_order"`
}

var priorities = map[string]int{"urgent": 0, "high": 1, "normal": 2, "low": 3}

// maxRepairKobo caps a cost typed in by mistake (₦100 million).
const maxRepairKobo = 100_000_000_00

var errNotAssignee = &Error{"not_yours", "this job is given to someone else"}

// ReportFault records a new fault.
func (h *Hotel) ReportFault(ctx context.Context, f FaultReport, by Actor) (Maintenance, error) {
	f.Title, f.Area, f.Details = strings.TrimSpace(f.Title), strings.TrimSpace(f.Area), strings.TrimSpace(f.Details)
	if f.Priority == "" {
		f.Priority = "normal"
	}
	switch {
	case f.Title == "":
		return Maintenance{}, invalid("say what is wrong")
	case len(f.Title) > 120 || len(f.Details) > 1000 || len(f.Area) > 60:
		return Maintenance{}, invalid("the description is too long")
	case f.RoomID == 0 && f.Area == "":
		return Maintenance{}, invalid("choose a room, or say where the fault is")
	case f.RoomID == 0 && f.OutOfOrder:
		return Maintenance{}, invalid("only a room can be put out of order")
	}
	if _, ok := priorities[f.Priority]; !ok {
		return Maintenance{}, invalid("priority must be low, normal, high or urgent")
	}
	var id int64
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		var room any
		if f.RoomID != 0 {
			var active bool
			err := tx.QueryRow(`SELECT active FROM rooms WHERE id = ?`, f.RoomID).Scan(&active)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && !active) {
				return invalid("unknown room")
			}
			if err != nil {
				return err
			}
			room, f.Area = f.RoomID, ""
		}
		res, err := tx.Exec(`INSERT INTO maintenance_requests (room_id, area, title, details, priority, reported_by, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, room, f.Area, f.Title, f.Details, f.Priority, by.Name, ts(now), ts(now))
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		if err := logChange(tx, now, "maintenance_requests", id); err != nil {
			return err
		}
		place := f.Area
		if f.RoomID != 0 {
			if err := tx.QueryRow(`SELECT 'Room ' || number FROM rooms WHERE id = ?`, f.RoomID).Scan(&place); err != nil {
				return err
			}
		}
		if err := h.notify(tx, now, NoteFault, "Fault ("+f.Priority+"): "+place, f.Title+". Reported by "+by.Name+".",
			"#/maintenance", ""); err != nil {
			return err
		}
		if f.OutOfOrder {
			return h.faultOutOfOrder(tx, now, id, true)
		}
		return nil
	})
	if err != nil {
		return Maintenance{}, err
	}
	return h.Fault(ctx, id)
}

// faultOutOfOrder takes a request's room out of order (on) or gives it back
// (off). The room comes back only when no other open request keeps it out,
// and only if it is still out of order, as dirty: it needs cleaning after
// the work.
func (h *Hotel) faultOutOfOrder(tx *sql.Tx, now time.Time, id int64, on bool) error {
	var roomID sql.NullInt64
	var title string
	var was bool
	if err := tx.QueryRow(`SELECT room_id, title, out_of_order FROM maintenance_requests WHERE id = ?`, id).
		Scan(&roomID, &title, &was); err != nil {
		return err
	}
	if !roomID.Valid || was == on {
		return nil
	}
	if _, err := tx.Exec(`UPDATE maintenance_requests SET out_of_order = ?, updated_at = ? WHERE id = ?`, on, ts(now), id); err != nil {
		return err
	}
	if err := logChange(tx, now, "maintenance_requests", id); err != nil {
		return err
	}
	var number, hk string
	if err := tx.QueryRow(`SELECT number, hk_status FROM rooms WHERE id = ?`, roomID.Int64).Scan(&number, &hk); err != nil {
		return err
	}
	if on {
		if hk == "out_of_order" {
			return nil
		}
		note := "Maintenance: " + title
		if len(note) > 200 {
			note = note[:200]
		}
		if _, err := tx.Exec(`UPDATE rooms SET hk_status = 'out_of_order', hk_note = ?, updated_at = ? WHERE id = ?`,
			note, ts(now), roomID.Int64); err != nil {
			return err
		}
		if err := logChange(tx, now, "rooms", roomID.Int64); err != nil {
			return err
		}
		return h.event(tx, now, EventOutOfOrder, "Room "+number, note)
	}
	var others int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM maintenance_requests WHERE room_id = ? AND id != ? AND out_of_order = 1
		AND status IN ('open', 'assigned', 'in_progress')`, roomID.Int64, id).Scan(&others); err != nil {
		return err
	}
	if others > 0 || hk != "out_of_order" {
		return nil
	}
	if _, err := tx.Exec(`UPDATE rooms SET hk_status = 'dirty', hk_note = '', updated_at = ? WHERE id = ?`, ts(now), roomID.Int64); err != nil {
		return err
	}
	return logChange(tx, now, "rooms", roomID.Int64)
}

// faultFor loads an active request inside a write.
func (h *Hotel) faultFor(tx *sql.Tx, id int64) (status string, assignee int64, err error) {
	err = tx.QueryRow(`SELECT status, assigned_staff_id FROM maintenance_requests WHERE id = ?`, id).Scan(&status, &assignee)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, ErrNotFound
	}
	if err == nil && (status == "done" || status == "cancelled") {
		err = invalid("this request is already %s", status)
	}
	return status, assignee, err
}

// AssignFault gives a request to a member of staff (staffID), or to someone
// from outside by name (staffID 0).
func (h *Hotel) AssignFault(ctx context.Context, id, staffID int64, name string, by Actor) (Maintenance, error) {
	name = strings.TrimSpace(name)
	if staffID == 0 && name == "" {
		return Maintenance{}, invalid("choose who will fix it, or type their name")
	}
	if len(name) > 80 {
		return Maintenance{}, invalid("the name is too long")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		status, _, err := h.faultFor(tx, id)
		if err != nil {
			return err
		}
		if staffID != 0 {
			var user, full string
			var active bool
			err := tx.QueryRow(`SELECT username, full_name, active FROM staff WHERE id = ?`, staffID).Scan(&user, &full, &active)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && !active) {
				return invalid("choose an active member of staff")
			}
			if err != nil {
				return err
			}
			name = Staff{Username: user, FullName: full}.Display()
		}
		if status == "open" {
			status = "assigned"
		}
		if _, err := tx.Exec(`UPDATE maintenance_requests SET status = ?, assigned_staff_id = ?, assigned_to = ?, assigned_at = ?,
			updated_at = ? WHERE id = ?`, status, staffID, name, ts(now), ts(now), id); err != nil {
			return err
		}
		if err := logChange(tx, now, "maintenance_requests", id); err != nil {
			return err
		}
		m, err := faultTx(tx, id)
		if err != nil {
			return err
		}
		return h.notifyStaff(tx, now, staffID, NoteFaultJob, "A job for you: "+m.place, m.title+" ("+m.priority+"). Given by "+by.Name+".",
			"#/maintenance")
	})
	if err != nil {
		return Maintenance{}, err
	}
	return h.Fault(ctx, id)
}

// StartFault marks a request as being worked on. Staff who aren't managers
// can start only jobs given to them, or nobody's (which they then take).
func (h *Hotel) StartFault(ctx context.Context, id int64, by Actor, manager bool) (Maintenance, error) {
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		status, assignee, err := h.faultFor(tx, id)
		if err != nil {
			return err
		}
		if status == "in_progress" {
			return invalid("this request is already in progress")
		}
		if !manager && assignee != 0 && assignee != by.ID {
			return errNotAssignee
		}
		take := ""
		if assignee == 0 && !manager {
			take = `, assigned_staff_id = ?, assigned_to = ?, assigned_at = ?`
		}
		args := []any{ts(now), ts(now)}
		if take != "" {
			args = append(args, by.ID, by.Name, ts(now))
		}
		args = append(args, id)
		if _, err := tx.Exec(`UPDATE maintenance_requests SET status = 'in_progress', started_at = ?, updated_at = ?`+take+
			` WHERE id = ?`, args...); err != nil {
			return err
		}
		return logChange(tx, now, "maintenance_requests", id)
	})
	if err != nil {
		return Maintenance{}, err
	}
	return h.Fault(ctx, id)
}

// FinishFault closes a request with what was done and what it cost. If it
// kept its room out of order, the room comes back to be cleaned.
func (h *Hotel) FinishFault(ctx context.Context, id int64, resolution string, costKobo int64, by Actor, manager bool) (Maintenance, error) {
	resolution = strings.TrimSpace(resolution)
	switch {
	case resolution == "":
		return Maintenance{}, invalid("say what was done")
	case len(resolution) > 500:
		return Maintenance{}, invalid("the description is too long")
	case costKobo < 0 || costKobo > maxRepairKobo:
		return Maintenance{}, invalid("the cost must be between ₦0 and ₦100,000,000")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		_, assignee, err := h.faultFor(tx, id)
		if err != nil {
			return err
		}
		if !manager && assignee != by.ID {
			return errNotAssignee
		}
		if _, err := tx.Exec(`UPDATE maintenance_requests SET status = 'done', done_at = ?, done_by = ?, resolution = ?, cost_kobo = ?,
			started_at = CASE WHEN started_at = '' THEN ? ELSE started_at END, updated_at = ? WHERE id = ?`,
			ts(now), by.Name, resolution, costKobo, ts(now), ts(now), id); err != nil {
			return err
		}
		if err := logChange(tx, now, "maintenance_requests", id); err != nil {
			return err
		}
		m, err := faultTx(tx, id)
		if err != nil {
			return err
		}
		if err := h.notify(tx, now, NoteFaultFixed, "Fixed: "+m.place, m.title+": "+resolution+" ("+by.Name+").",
			"#/maintenance", ""); err != nil {
			return err
		}
		return h.faultOutOfOrder(tx, now, id, false)
	})
	if err != nil {
		return Maintenance{}, err
	}
	return h.Fault(ctx, id)
}

// faultTx reads a request's place, title and priority inside a write.
func faultTx(tx *sql.Tx, id int64) (m struct{ place, title, priority string }, err error) {
	err = tx.QueryRow(`SELECT COALESCE('Room ' || r.number, m.area), m.title, m.priority FROM maintenance_requests m
		LEFT JOIN rooms r ON r.id = m.room_id WHERE m.id = ?`, id).Scan(&m.place, &m.title, &m.priority)
	return m, err
}

// CancelFault closes a request that won't be done (reported twice, say).
func (h *Hotel) CancelFault(ctx context.Context, id int64, reason string, by Actor) (Maintenance, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 300 {
		return Maintenance{}, invalid("give a short reason for cancelling")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		if _, _, err := h.faultFor(tx, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE maintenance_requests SET status = 'cancelled', done_at = ?, done_by = ?, resolution = ?,
			updated_at = ? WHERE id = ?`, ts(now), by.Name, reason, ts(now), id); err != nil {
			return err
		}
		if err := logChange(tx, now, "maintenance_requests", id); err != nil {
			return err
		}
		return h.faultOutOfOrder(tx, now, id, false)
	})
	if err != nil {
		return Maintenance{}, err
	}
	return h.Fault(ctx, id)
}

// SetFaultOutOfOrder takes the room of an open request out of order, or
// gives it back while the work goes on (a dripping tap needn't close a room).
func (h *Hotel) SetFaultOutOfOrder(ctx context.Context, id int64, on bool) (Maintenance, error) {
	err := h.write(ctx, func(tx *sql.Tx) error {
		if _, _, err := h.faultFor(tx, id); err != nil {
			return err
		}
		var room sql.NullInt64
		if err := tx.QueryRow(`SELECT room_id FROM maintenance_requests WHERE id = ?`, id).Scan(&room); err != nil {
			return err
		}
		if !room.Valid {
			return invalid("only a room can be put out of order")
		}
		return h.faultOutOfOrder(tx, h.now(), id, on)
	})
	if err != nil {
		return Maintenance{}, err
	}
	return h.Fault(ctx, id)
}

const faultSelect = `SELECT m.id, m.room_id, COALESCE(r.number, ''), m.area, m.title, m.details, m.priority, m.status,
	m.out_of_order, m.reported_by, m.assigned_staff_id, m.assigned_to, m.assigned_at, m.started_at, m.done_at, m.done_by,
	m.resolution, m.cost_kobo, m.created_at, m.updated_at
	FROM maintenance_requests m LEFT JOIN rooms r ON r.id = m.room_id`

func scanFault(rows *sql.Rows) (m Maintenance, err error) {
	var room sql.NullInt64
	err = rows.Scan(&m.ID, &room, &m.RoomNumber, &m.Area, &m.Title, &m.Details, &m.Priority, &m.Status, &m.OutOfOrder,
		&m.ReportedBy, &m.AssignedStaffID, &m.AssignedTo, &m.AssignedAt, &m.StartedAt, &m.DoneAt, &m.DoneBy,
		&m.Resolution, &m.CostKobo, &m.CreatedAt, &m.UpdatedAt)
	if room.Valid {
		m.RoomID = &room.Int64
	}
	return m, err
}

func (h *Hotel) faultsWhere(ctx context.Context, where, order string, args ...any) ([]Maintenance, error) {
	rows, err := h.db.QueryContext(ctx, faultSelect+" WHERE "+where+" ORDER BY "+order+" LIMIT 500", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Maintenance{}
	for rows.Next() {
		m, err := scanFault(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Fault returns one request.
func (h *Hotel) Fault(ctx context.Context, id int64) (Maintenance, error) {
	list, err := h.faultsWhere(ctx, "m.id = ?", "m.id", id)
	if err != nil {
		return Maintenance{}, err
	}
	if len(list) == 0 {
		return Maintenance{}, ErrNotFound
	}
	return list[0], nil
}

const activeFaults = "m.status IN ('open', 'assigned', 'in_progress')"

// ListFaults lists requests still to fix ("active", most urgent first), the
// most recent finished ones ("closed"), or one room's history (roomID > 0).
func (h *Hotel) ListFaults(ctx context.Context, which string, roomID int64) ([]Maintenance, error) {
	where, order, args, err := faultList(which, roomID)
	if err != nil {
		return nil, err
	}
	return h.faultsWhere(ctx, where, order, args...)
}

// FaultsPage is ListFaults a page at a time, with no cap (T105).
func (h *Hotel) FaultsPage(ctx context.Context, which string, roomID int64, page, size int) (Paged[Maintenance], error) {
	where, order, args, err := faultList(which, roomID)
	if err != nil {
		return Paged[Maintenance]{}, err
	}
	i := strings.Index(faultSelect, "FROM maintenance_requests m")
	return onePage(ctx, h.db, faultSelect[:i], faultSelect[i:], where, order, args, page, size, scanFault)
}

func faultList(which string, roomID int64) (where, order string, args []any, err error) {
	switch {
	case roomID > 0:
		return "m.room_id = ?", "m.id DESC", []any{roomID}, nil
	case which == "" || which == "active":
		return activeFaults, `CASE m.priority WHEN 'urgent' THEN 0 WHEN 'high' THEN 1 WHEN 'normal' THEN 2 ELSE 3 END, m.id`, nil, nil
	case which == "closed":
		return "m.status IN ('done', 'cancelled')", "m.done_at DESC, m.id DESC", nil, nil
	}
	return "", "", nil, invalid("show must be active or closed")
}

// maintenanceDetailLimit caps only the report detail preview, not its totals.
const maintenanceDetailLimit = 500

// MaintenanceReport sums up requests reported on hotel days in [from, to).
type MaintenanceReport struct {
	From      string `json:"from"`
	To        string `json:"to"`
	Reported  int    `json:"reported"`
	Done      int    `json:"done"`
	Cancelled int    `json:"cancelled"`
	StillOpen int    `json:"still_open"`
	CostKobo  int64  `json:"cost_kobo"`
	// AvgHoursToFix: from report to done, for those done.
	AvgHoursToFix float64            `json:"avg_hours_to_fix"`
	ByPriority    map[string]int     `json:"by_priority"`
	ByPlace       []MaintenancePlace `json:"by_place"`
	Requests      []Maintenance      `json:"requests"`
	// RequestsTruncated indicates that Requests is a preview, while totals cover the full interval.
	RequestsTruncated bool `json:"requests_truncated"`
}

// MaintenancePlace is one room or area in the report.
type MaintenancePlace struct {
	Place    string `json:"place"`
	Count    int    `json:"count"`
	CostKobo int64  `json:"cost_kobo"`
}

func (h *Hotel) MaintenanceReport(ctx context.Context, from, to string) (MaintenanceReport, error) {
	rep := MaintenanceReport{From: from, To: to, ByPriority: map[string]int{}, ByPlace: []MaintenancePlace{}}
	if _, err := time.Parse(dateLayout, from); err != nil {
		return rep, invalid("from must be a date")
	}
	if _, err := time.Parse(dateLayout, to); err != nil || to <= from {
		return rep, invalid("to must be a date after from")
	}
	start, _ := h.dayBoundsUTC(from)
	end, _ := h.dayBoundsUTC(to)
	// The ordinary fault list is capped. Reports must count the entire
	// interval, but retain only a bounded preview of individual requests.
	// One result set keeps the preview and totals on the same read snapshot.
	rows, err := h.db.QueryContext(ctx, faultSelect+" WHERE m.created_at >= ? AND m.created_at < ? ORDER BY m.id", start, end)
	if err != nil {
		return rep, err
	}
	defer rows.Close()
	rep.Requests = []Maintenance{}
	places := map[string]*MaintenancePlace{}
	var hours float64
	for rows.Next() {
		m, err := scanFault(rows)
		if err != nil {
			return rep, err
		}
		if len(rep.Requests) < maintenanceDetailLimit {
			rep.Requests = append(rep.Requests, m)
		} else {
			rep.RequestsTruncated = true
		}
		rep.Reported++
		rep.ByPriority[m.Priority]++
		p := places[m.Place()]
		if p == nil {
			p = &MaintenancePlace{Place: m.Place()}
			places[m.Place()] = p
		}
		p.Count++
		switch m.Status {
		case "done":
			rep.Done++
			rep.CostKobo += m.CostKobo
			p.CostKobo += m.CostKobo
			a, _ := time.Parse(time.RFC3339, m.CreatedAt)
			b, _ := time.Parse(time.RFC3339, m.DoneAt)
			hours += b.Sub(a).Hours()
		case "cancelled":
			rep.Cancelled++
		default:
			rep.StillOpen++
		}
	}
	if err := rows.Err(); err != nil {
		return rep, err
	}
	if rep.Done > 0 {
		rep.AvgHoursToFix = math.Round(hours/float64(rep.Done)*10) / 10
	}
	for _, p := range places {
		rep.ByPlace = append(rep.ByPlace, *p)
	}
	sort.Slice(rep.ByPlace, func(i, j int) bool {
		a, b := rep.ByPlace[i], rep.ByPlace[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return a.Place < b.Place
	})
	return rep, nil
}

// FaultAreas lists the places other than rooms used in recent requests, for
// the report form to suggest.
func (h *Hotel) FaultAreas(ctx context.Context) ([]string, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT area FROM maintenance_requests WHERE area != ''
		GROUP BY area ORDER BY MAX(id) DESC LIMIT 30`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
