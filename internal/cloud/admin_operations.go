package cloud

import (
	"database/sql"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type taskRow struct {
	ID, Hotel                                           int64
	Subject, Priority, Due, Author, Created, Closed, By string
}
type paymentRow struct {
	Hotel, Amount                       int64
	Reference, Booking, Status, Updated string
}

func (s *Server) adminTasks(w http.ResponseWriter, r *http.Request, a Admin) {
	ctx := r.Context()
	if r.Method == "POST" {
		var in struct {
			ID, Hotel                      int64
			Subject, Priority, Due, Action string
		}
		if e := readJSON(w, r, &in, 4096); e != nil {
			s.writeErr(w, e)
			return
		}
		tx, e := s.control.db.BeginTx(ctx, nil)
		if e != nil {
			s.writeErr(w, e)
			return
		}
		defer tx.Rollback()
		var res sql.Result
		now := stamp(s.now())
		switch in.Action {
		case "create":
			in.Subject = strings.TrimSpace(in.Subject)
			_, err := time.Parse("2006-01-02", in.Due)
			if err != nil || len(in.Subject) < 2 || len(in.Subject) > 220 || (in.Priority != "normal" && in.Priority != "urgent") {
				s.writeErr(w, bad("choose a priority, due date and short task"))
				return
			}
			res, e = tx.Exec(`INSERT INTO support_tasks(tenant_id,subject,priority,due,author,created_at) SELECT id,?,?,?,?,? FROM tenants WHERE id=?`, in.Subject, in.Priority, in.Due, a.Email, now, in.Hotel)
			if e == nil {
				in.ID, e = res.LastInsertId()
			}
		case "close", "reopen":
			if in.Action == "close" {
				res, e = tx.Exec("UPDATE support_tasks SET closed_at=?,closed_by=? WHERE id=? AND tenant_id=? AND closed_at IS NULL", now, a.Email, in.ID, in.Hotel)
			} else {
				res, e = tx.Exec("UPDATE support_tasks SET closed_at=NULL,closed_by=NULL WHERE id=? AND tenant_id=? AND closed_at IS NOT NULL", in.ID, in.Hotel)
			}
		default:
			s.writeErr(w, bad("invalid task action"))
			return
		}
		if e != nil {
			s.writeErr(w, e)
			return
		}
		if n, _ := res.RowsAffected(); n != 1 {
			s.writeErr(w, bad("refresh and check this task"))
			return
		}
		_, e = tx.Exec("INSERT INTO admin_audit(admin_id,admin_email,tenant_id,action,details,created_at) VALUES(?,?,?,?,?,?)", a.ID, a.Email, in.Hotel, "task_"+in.Action, strconv.FormatInt(in.ID, 10), now)
		if e == nil {
			e = tx.Commit()
		}
		if e != nil {
			s.writeErr(w, e)
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	closed := r.URL.Query().Get("closed") == "1"
	rows, e := s.control.db.QueryContext(ctx, `SELECT id,tenant_id,subject,priority,due,author,created_at,coalesce(closed_at,''),coalesce(closed_by,'') FROM support_tasks WHERE (closed_at IS NOT NULL)=? AND (?=0 OR id<?) ORDER BY id DESC LIMIT 100`, closed, before, before)
	if e != nil {
		s.writeErr(w, e)
		return
	}
	defer rows.Close()
	out := []taskRow{}
	for rows.Next() {
		var t taskRow
		if e := rows.Scan(&t.ID, &t.Hotel, &t.Subject, &t.Priority, &t.Due, &t.Author, &t.Created, &t.Closed, &t.By); e != nil {
			s.writeErr(w, e)
			return
		}
		out = append(out, t)
	}
	if e = rows.Err(); e != nil {
		s.writeErr(w, e)
		return
	}
	writeJSON(w, 200, out)
}
