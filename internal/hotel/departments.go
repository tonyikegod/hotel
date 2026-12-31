package hotel

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"strings"
	"time"
)

// Journal quantities are thousandths. A transfer has two equal and opposite
// postings, and never changes stock_items.on_hand (the whole hotel).
func units(q float64) int64 { return int64(math.Round(q * 1000)) }
func departmentLeft(tx *sql.Tx, d, i int64) (float64, error) {
	var n int64
	err := tx.QueryRow(`SELECT CASE WHEN ?=1 THEN CAST(round(on_hand*1000) AS INTEGER)-COALESCE((SELECT SUM(units) FROM stock_journal WHERE item_id=s.id AND department_id<>1),0)
ELSE COALESCE((SELECT SUM(units) FROM stock_journal WHERE item_id=s.id AND department_id=?),0) END FROM stock_items s WHERE id=?`, d, d, i).Scan(&n)
	return float64(n) / 1000, err
}
func postUnits(tx *sql.Tx, now time.Time, d, i, n int64, k, note, ref string, by Actor) (int64, error) {
	r, e := tx.Exec(`INSERT INTO stock_journal(department_id,item_id,units,kind,note,ref,staff_name,created_at) VALUES(?,?,?,?,?,?,?,?)`, d, i, n, k, note, ref, by.Name, ts(now))
	if e != nil {
		return 0, e
	}
	id, _ := r.LastInsertId()
	return id, logChange(tx, now, "stock_journal", id)
}
func (h *Hotel) departmentMove(tx *sql.Tx, now time.Time, d, i int64, q float64, k, note, ref string, by Actor) error {
	_, err := h.departmentMoved(tx, now, d, i, q, k, note, ref, by)
	return err
}

// departmentMoved is departmentMove, and which movement it wrote.
func (h *Hotel) departmentMoved(tx *sql.Tx, now time.Time, d, i int64, q float64, k, note, ref string, by Actor) (int64, error) {
	n := units(q)
	id, err := postUnits(tx, now, d, i, n, k, note, ref, by)
	if err != nil {
		return 0, err
	}
	if k == "waste" {
		k = "issue"
		note = "Waste: " + note
	}
	return id, h.moveStock(tx, now, i, float64(n)/1000, k, note, ref, by)
}

type Ingredient struct {
	Item int64   `json:"item"`
	Qty  float64 `json:"qty"`
}

func recipe(tx *sql.Tx, ingredients []Ingredient, primary *int64) (string, error) {
	seen := map[int64]bool{}
	if primary != nil {
		seen[*primary] = true
	}
	if len(ingredients) > 60 {
		return "", invalid("up to 60 ingredients")
	}
	for _, p := range ingredients {
		var n int
		if seen[p.Item] || p.Qty <= 0 || p.Qty > 100000 || round3(p.Qty) != p.Qty || tx.QueryRow("SELECT 1 FROM stock_items WHERE active=1 AND id=?", p.Item).Scan(&n) != nil {
			return "", invalid("choose each ingredient once and enter a positive amount with up to three decimals")
		}
		seen[p.Item] = true
	}
	b, e := json.Marshal(ingredients)
	return string(b), e
}

type StockAction struct {
	Kind    string  `json:"kind"`
	Name    string  `json:"name"`
	Item    int64   `json:"item"`
	From    int64   `json:"from"`
	To      int64   `json:"to"`
	Outlet  int64   `json:"outlet"`
	Request int64   `json:"request"`
	Qty     float64 `json:"qty"`
	Note    string  `json:"note"`
}

func (h *Hotel) StockAction(ctx context.Context, a StockAction, by Actor) error {
	return h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		if e := h.dayOpen(tx, now); e != nil {
			return e
		}
		valid := func(id int64) bool {
			var n int
			return tx.QueryRow("SELECT 1 FROM departments WHERE id=?", id).Scan(&n) == nil
		}
		n := units(a.Qty)
		a.Note = strings.TrimSpace(a.Note)
		switch a.Kind {
		case "create":
			name := strings.TrimSpace(a.Name)
			if len(name) == 0 || len(name) > 60 {
				return invalid("enter a department name")
			}
			r, e := tx.Exec("INSERT INTO departments(name,updated_at) VALUES(?,?)", name, ts(now))
			if e != nil {
				return invalid("choose another department name")
			}
			id, _ := r.LastInsertId()
			return logChange(tx, now, "departments", id)
		case "assign":
			if !valid(a.To) {
				return invalid("choose a department")
			}
			r, e := tx.Exec("UPDATE outlets SET department_id=?,updated_at=? WHERE id=?", a.To, ts(now), a.Outlet)
			if e != nil {
				return e
			}
			if count, _ := r.RowsAffected(); count != 1 {
				return ErrNotFound
			}
			return logChange(tx, now, "outlets", a.Outlet)
		case "approve", "cancel", "dispatch":
			var status string
			if e := tx.QueryRow("SELECT item_id,department_id,units,status FROM stock_requests WHERE id=?", a.Request).Scan(&a.Item, &a.To, &n, &status); e != nil {
				return ErrNotFound
			}
			next := map[string]string{"approve": "approved", "cancel": "cancelled", "dispatch": "issued"}[a.Kind]
			if status == next {
				return nil
			}
			if !(status == "requested" && a.Kind != "dispatch" || status == "approved" && a.Kind != "approve") {
				return invalid("this request has already changed")
			}
			if _, e := tx.Exec("UPDATE stock_requests SET status=?,handled_by=?,updated_at=? WHERE id=?", next, by.Name, ts(now), a.Request); e != nil {
				return e
			}
			if e := logChange(tx, now, "stock_requests", a.Request); e != nil {
				return e
			}
			if a.Kind != "dispatch" {
				return nil
			}
			a.From = 1
		default:
			if a.Qty < 0 || a.Qty > 1000000000 || a.Qty != round3(a.Qty) || n == 0 && a.Kind != "count" {
				return invalid("enter a quantity with up to three decimals")
			}
		}
		var one int
		if tx.QueryRow("SELECT 1 FROM stock_items WHERE id=?", a.Item).Scan(&one) != nil {
			return invalid("choose an item")
		}
		if a.Kind == "request" {
			if a.To == 1 || !valid(a.To) {
				return invalid("choose the requesting department")
			}
			r, e := tx.Exec("INSERT INTO stock_requests(item_id,department_id,units,status,requested_by,created_at,updated_at) VALUES(?,?,?,'requested',?,?,?)", a.Item, a.To, n, by.Name, ts(now), ts(now))
			if e != nil {
				return e
			}
			id, _ := r.LastInsertId()
			return logChange(tx, now, "stock_requests", id)
		}
		if !valid(a.From) {
			return invalid("choose a source")
		}
		left, e := departmentLeft(tx, a.From, a.Item)
		if e != nil {
			return e
		}
		if a.Kind == "count" {
			return h.departmentMove(tx, now, a.From, a.Item, a.Qty-left, "count", a.Note, "", by)
		}
		if n > units(left) {
			return invalid("insufficient department stock")
		}
		if a.Kind == "waste" {
			if a.Note == "" {
				return invalid("say why the stock was wasted")
			}
			return h.departmentMove(tx, now, a.From, a.Item, -a.Qty, "waste", a.Note, "", by)
		}
		if (a.Kind != "transfer" && a.Kind != "dispatch") || a.From == a.To || !valid(a.To) {
			return invalid("choose a different destination")
		}
		if _, e := postUnits(tx, now, a.From, a.Item, -n, a.Kind, a.Note, "", by); e != nil {
			return e
		}
		_, e = postUnits(tx, now, a.To, a.Item, n, a.Kind, a.Note, "", by)
		return e
	})
}

type Department struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}
type Requisition struct {
	ID, Item, Department int64
	Qty                  float64
	Status, By, Handler  string
}
type DepartmentView struct {
	Departments []Department
	Requests    []Requisition
	Balances    map[int64]map[int64]float64
	Used        map[int64]map[int64]float64
	Outlets     map[int64]int64
}

func (h *Hotel) Departments(ctx context.Context, from, to string) (DepartmentView, error) {
	v := DepartmentView{Balances: map[int64]map[int64]float64{}, Used: map[int64]map[int64]float64{}, Outlets: map[int64]int64{}, Requests: []Requisition{}}
	start, e := time.ParseInLocation(dateLayout, from, h.Location)
	end, err := time.ParseInLocation(dateLayout, to, h.Location)
	if e != nil || err != nil || end.Before(start) || daysBetween(from, to) > 366 {
		return v, invalid("choose up to one year")
	}
	tx, e := h.db.BeginTx(ctx, nil)
	if e != nil {
		return v, e
	}
	defer tx.Rollback()
	read := func(q string, scan func(*sql.Rows) error, args ...any) error {
		rows, e := tx.Query(q, args...)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			if e := scan(rows); e != nil {
				return e
			}
		}
		return rows.Err()
	}
	if e = read("SELECT id,name FROM departments ORDER BY id", func(r *sql.Rows) error {
		var d Department
		if e := r.Scan(&d.ID, &d.Name); e != nil {
			return e
		}
		v.Departments = append(v.Departments, d)
		v.Balances[d.ID] = map[int64]float64{}
		v.Used[d.ID] = map[int64]float64{}
		return nil
	}); e != nil {
		return v, e
	}
	if e = read("SELECT id,department_id FROM outlets", func(r *sql.Rows) error {
		var id, d int64
		if e := r.Scan(&id, &d); e != nil {
			return e
		}
		v.Outlets[id] = d
		return nil
	}); e != nil {
		return v, e
	}
	if e = read("SELECT id,on_hand FROM stock_items", func(r *sql.Rows) error {
		var id int64
		var q float64
		if e := r.Scan(&id, &q); e != nil {
			return e
		}
		v.Balances[1][id] = q
		return nil
	}); e != nil {
		return v, e
	}
	if e = read(`SELECT department_id,item_id,sum(units),sum(CASE WHEN kind IN ('sale','issue','waste','sale_void') AND created_at>=? AND created_at<? THEN -units ELSE 0 END)
FROM stock_journal GROUP BY department_id,item_id`, func(r *sql.Rows) error {
		var d, i, n, u int64
		if e := r.Scan(&d, &i, &n, &u); e != nil {
			return e
		}
		if d != 1 {
			v.Balances[d][i] = float64(n) / 1000
			v.Balances[1][i] = round3(v.Balances[1][i] - v.Balances[d][i])
		}
		v.Used[d][i] = float64(u) / 1000
		return nil
	}, ts(start), ts(end.AddDate(0, 0, 1))); e != nil {
		return v, e
	}
	e = read("SELECT id,item_id,department_id,units,status,requested_by,handled_by FROM stock_requests ORDER BY status IN ('requested','approved') DESC,id DESC LIMIT 200", func(r *sql.Rows) error {
		var a Requisition
		var n int64
		if e := r.Scan(&a.ID, &a.Item, &a.Department, &n, &a.Status, &a.By, &a.Handler); e != nil {
			return e
		}
		a.Qty = float64(n) / 1000
		v.Requests = append(v.Requests, a)
		return nil
	})
	return v, e
}

// StockRequestsPage is every stock request, those still to handle first and
// then the newest, a page at a time (T105).
func (h *Hotel) StockRequestsPage(ctx context.Context, page, size int) (Paged[Requisition], error) {
	return onePage(ctx, h.db, `SELECT id, item_id, department_id, units, status, requested_by, handled_by`, `FROM stock_requests`, `1 = 1`,
		`status IN ('requested', 'approved') DESC, id DESC`, nil, page, size, func(rows *sql.Rows) (r Requisition, err error) {
			var units int64
			err = rows.Scan(&r.ID, &r.Item, &r.Department, &units, &r.Status, &r.By, &r.Handler)
			r.Qty = float64(units) / 1000
			return r, err
		})
}

// StockCatalogue lets departments request supplies without seeing costs or usage.
func (h *Hotel) StockCatalogue(ctx context.Context) (map[string][]Department, error) {
	out := map[string][]Department{}
	for k, q := range map[string]string{"Departments": "SELECT id,name FROM departments WHERE id<>1 ORDER BY name", "Items": "SELECT id,name||' ('||unit||')' FROM stock_items WHERE active=1 ORDER BY name"} {
		rows, e := h.db.QueryContext(ctx, q)
		if e != nil {
			return nil, e
		}
		for rows.Next() {
			var d Department
			if e := rows.Scan(&d.ID, &d.Name); e != nil {
				rows.Close()
				return nil, e
			}
			out[k] = append(out[k], d)
		}
		rows.Close()
		if e := rows.Err(); e != nil {
			return nil, e
		}
	}
	return out, nil
}
