package cloud

import (
	"net/http"
	"strconv"
	"strings"
)

// The console's plain lists: a page at a time, searched by the server (T88).

type plainList struct{ area, cols, from, where, order, find string }

var plainLists = map[string]plainList{
	"tasks": {"support", `k.id,k.tenant_id hotel,t.name,k.subject,k.priority,k.due,k.author,k.created_at created,coalesce(k.closed_at,'') closed,coalesce(k.closed_by,'') "by"`,
		`support_tasks k JOIN tenants t ON t.id=k.tenant_id`, `k.closed_at IS NULL`, `k.priority='urgent' DESC,k.due,k.id`, `t.name||' '||k.subject||' '||k.author`},
	"tasks_closed": {"support", `k.id,k.tenant_id hotel,t.name,k.subject,k.priority,k.due,k.author,k.created_at created,coalesce(k.closed_at,'') closed,coalesce(k.closed_by,'') "by"`,
		`support_tasks k JOIN tenants t ON t.id=k.tenant_id`, `k.closed_at IS NOT NULL`, `k.closed_at DESC,k.id DESC`, `t.name||' '||k.subject||' '||k.author`},
	"guesthelp": {"support", `r.id,r.code,r.booking_ref ref,r.about,r.status,r.due_at due,r.created_at at,t.name`, `guest_help r JOIN tenants t ON t.id=r.tenant_id`,
		`r.platform=1 AND r.status IN ('waiting_hotel','looking','waiting_guest')`, `r.status='waiting_guest',r.due_at,r.id`, `t.name||' '||r.code||' '||r.booking_ref`},
	"guesthelp_done": {"support", `r.id,r.code,r.booking_ref ref,r.about,r.status,r.due_at due,r.created_at at,t.name`, `guest_help r JOIN tenants t ON t.id=r.tenant_id`,
		`r.platform=1 AND r.status IN ('resolved','closed')`, `r.updated_at DESC,r.id DESC`, `t.name||' '||r.code||' '||r.booking_ref`},
	"enquiries":      {"support", `id,created_at at,kind,slug,details text,done_at done,done_by "by",note`, `enquiries`, `done_at=''`, `id DESC`, `kind||' '||slug||' '||details`},
	"enquiries_done": {"support", `id,created_at at,kind,slug,details text,done_at done,done_by "by",note`, `enquiries`, `done_at!=''`, `id DESC`, `kind||' '||slug||' '||details`},
	"reviews": {"support", `v.id,v.tenant_id hotel,t.name,t.slug,v.rating,coalesce(v.comment,'') comment,coalesce(v.reply,'') reply,v.submitted_at at`, `stay_reviews v JOIN tenants t ON t.id=v.tenant_id`,
		`v.removed=0 AND v.rating IS NOT NULL`, `v.submitted_at DESC,v.id DESC`, `t.name||' '||coalesce(v.comment,'')`},
	"reviews_reported": {"support", `v.id,v.tenant_id hotel,t.name,t.slug,v.rating,v.comment,v.reply,x.created_at at,x.why,x.words,x.from_hotel,x.times,(SELECT count(*) FROM review_reports k WHERE k.review_id=v.id AND k.decided='kept') kept`,
		`review_reports x JOIN stay_reviews v ON v.id=x.review_id JOIN tenants t ON t.id=v.tenant_id`, `x.decided='' AND v.removed=0`, `x.id`, `t.name||' '||v.comment||' '||x.words`},
	"reviews_removed": {"support", `v.id,v.tenant_id hotel,t.name,t.slug,v.rating,v.comment,coalesce(p.words,'') words,coalesce(p.created_at,v.submitted_at) at,p.id IS NOT NULL AND p.decided='' asked,coalesce(p.decided,'') decided`,
		`stay_reviews v JOIN tenants t ON t.id=v.tenant_id LEFT JOIN review_appeals p ON p.review_id=v.id`, `v.removed=1 AND v.rating IS NOT NULL`, `(p.id IS NOT NULL AND p.decided='') DESC,v.id DESC`, `t.name||' '||v.comment||' '||coalesce(p.words,'')`},
	"audit": {"all", `a.id,a.admin_email,a.action,a.tenant_id,coalesce(t.name,'') tenant_name,a.details,a.created_at`, `admin_audit a LEFT JOIN tenants t ON t.id=a.tenant_id`,
		`1`, `a.id DESC`, `a.admin_email||' '||a.action||' '||replace(a.action,'_',' ')||' '||coalesce(t.name,'')||' '||a.details`},
	"jobs": {"support", `a.id,a.tenant_id hotel,t.name hotel_name,a.title,a.role,a.state,a.town,a.details,a.phone,a.open,a.closes_on,a.created_at at,(SELECT count(*) FROM job_applications p WHERE p.job_id=a.id) apps`, `job_ads a JOIN tenants t ON t.id=a.tenant_id`,
		`a.removed_by=''`, `a.id DESC`, `t.name||' '||a.title||' '||a.town||' '||a.state||' '||a.details`},
	"job_people": {"support", `p.id,p.name,p.phone,p.email,p.role,p.state,p.town,p.details,p.expires_on,p.updated_at at`, `job_seekers p`,
		`p.removed_by='' AND p.name!=''`, `p.updated_at DESC`, `p.name||' '||p.phone||' '||p.email||' '||p.town||' '||p.state||' '||p.details`},
	"feature": {"marketing", `f.id,f.tenant_id hotel,t.name,f.state,f.source,f.starts_at,f.ends_at,f.status,f.amount_kobo`, `featured f JOIN tenants t ON t.id=f.tenant_id`, `1`, `f.id DESC`, `t.name||' '||f.state`},
}

func (s *Server) adminPlainList(w http.ResponseWriter, r *http.Request, a Admin) {
	l, ok := plainLists[r.PathValue("what")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if !a.may(l.area) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "your account can't do this"})
		return
	}
	q := r.URL.Query()
	where, v := find(l.where, l.find, vals{}, q.Get("q"))
	if id, _ := strconv.ParseInt(q.Get("hotel"), 10, 64); id > 0 && strings.HasPrefix(r.PathValue("what"), "tasks") {
		where, v = where+` AND k.tenant_id=@hotel`, v.with("hotel", id)
	}
	page, size := paging(q, 25)
	res, err := s.pageRows(r.Context(), l.cols, l.from, where, l.order, v, page, size)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// answerEnquiry writes down what was done about a message, demo request or
// report, once.
func (s *Server) answerEnquiry(w http.ResponseWriter, r *http.Request, a Admin) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in struct{ Note string }
	if err := readJSON(w, r, &in, 4<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	note := strings.TrimSpace(in.Note)
	if len(note) < 5 || len(note) > 300 {
		s.writeErr(w, bad("write what you did, so the next person knows"))
		return
	}
	res, err := s.control.db.ExecContext(r.Context(), `UPDATE enquiries SET done_at=?,done_by=?,note=? WHERE id=? AND done_at=''`, stamp(s.now()), a.Email, note, id)
	if err == nil {
		if n, _ := res.RowsAffected(); n == 0 {
			err = bad("somebody has already dealt with this one")
		}
	}
	if err == nil {
		err = s.control.RecordAdmin(r.Context(), a, "enquiry_done", 0, strconv.FormatInt(id, 10)+": "+note)
	}
	s.done(w, err)
}
