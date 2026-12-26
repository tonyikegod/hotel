package cloud

// The owner dashboard's Jobs tab (T137), and taking a post down in the
// admin console.

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"hms/internal/guide"
)

func (s *Server) jobOwnerRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /owner/api/jobs", s.ownerAuth(s.ownerJobs))
	m.HandleFunc("POST /owner/api/jobs", s.ownerAuth(s.ownerSaveJob))
	m.HandleFunc("POST /owner/api/jobs/{id}/close", s.ownerAuth(s.ownerCloseJob))
	m.HandleFunc("GET /owner/api/jobs/applications", s.ownerAuth(s.ownerJobApps))
	m.HandleFunc("POST /owner/api/jobs/applications/{id}/seen", s.ownerAuth(s.ownerJobAppSeen))
	m.HandleFunc("GET /owner/api/jobs/people", s.ownerAuth(s.ownerJobPeople))
	m.HandleFunc("POST /owner/api/jobs/people/{id}/report", s.ownerAuth(s.ownerReportPerson)) // T152
	m.HandleFunc("POST /owner/api/jobs/{id}/promote", s.ownerAuth(s.ownerPromoteJob))
}

// ownerJobs lists the hotel's adverts with how many applied, and what a new
// advert starts with.
func (s *Server) ownerJobs(w http.ResponseWriter, r *http.Request, t Tenant) {
	rows, err := s.control.db.QueryContext(r.Context(), `SELECT `+jobCols+`,(SELECT count(*) FROM job_applications p WHERE p.job_id=a.id),(SELECT count(*) FROM job_applications p WHERE p.job_id=a.id AND p.seen_at='')
 FROM job_ads a JOIN tenants t ON t.id=a.tenant_id WHERE a.tenant_id=? ORDER BY a.open DESC, a.id DESC LIMIT 100`, t.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	defer rows.Close()
	today := s.today()
	list := []map[string]any{}
	for rows.Next() {
		var a JobAd
		var slug string
		if err := rows.Scan(&a.ID, &a.TenantID, &a.Title, &a.Role, &a.Kind, &a.State, &a.Town, &a.Area, &a.PayMin, &a.PayMax, &a.Details, &a.Phone, &a.ClosesOn, &a.Open, &a.Removed, &a.Hold, &a.BoostedUntil, &a.CreatedAt, &a.UpdatedAt, &a.Hotel, &slug, &a.Apps, &a.NewApps); err != nil {
			s.writeErr(w, err)
			return
		}
		state := "open"
		switch {
		case a.Removed != "":
			state = "removed"
		case !a.Open:
			state = "closed"
		case a.Hold != "":
			state = "checking"
		case a.ClosesOn < today:
			state = "ended"
		}
		a.Phone, a.Promoted = localNumber(a.Phone), a.BoostedUntil > stamp(s.now())
		list = append(list, map[string]any{"job": a, "state": state, "url": s.cfg.PublicURL + a.URL(), "role_name": a.RoleName(), "kind_name": a.KindName(), "pay": a.Pay(), "where": a.Where()})
	}
	set, reasons := s.jobSettings(r.Context()), [][2]string{}
	for _, x := range jobReasons {
		reasons = append(reasons, [2]string{x.Key, x.Text})
	}
	var st, town, area string
	s.control.db.QueryRowContext(r.Context(), `SELECT state,city,area FROM tenants WHERE id=?`, t.ID).Scan(&st, &town, &area)
	writeJSON(w, http.StatusOK, map[string]any{"jobs": list, "roles": jobRoles, "kinds": jobKinds, "states": guide.States,
		"defaults": map[string]any{"state": st, "town": town, "area": area, "phone": localNumber(mobile(t.Phone))},
		"days":     jobDaysDefault, "max_days": jobDaysMax, "max_open": maxOpenJobs, "today": today, "offer": s.jobOffer(set), "paused": !set.Show || !set.Ads, "reasons": reasons})
}

func (s *Server) ownerSaveJob(w http.ResponseWriter, r *http.Request, t Tenant) {
	var in JobAd
	if err := readJSON(w, r, &in, 8<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	a, err := s.saveJob(r.Context(), t, in)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": a, "url": s.cfg.PublicURL + a.URL()})
}

func (s *Server) ownerCloseJob(w http.ResponseWriter, r *http.Request, t Tenant) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	res, err := s.control.db.ExecContext(r.Context(), `UPDATE job_ads SET open=0,updated_at=? WHERE id=? AND tenant_id=?`, stamp(s.now()), id, t.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such job"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"closed": true})
}

// ownerJobApps is who applied, newest first, a page at a time.
func (s *Server) ownerJobApps(w http.ResponseWriter, r *http.Request, t Tenant) {
	q := r.URL.Query()
	where, v := `p.tenant_id=@hotel`, vals{"hotel": t.ID}
	if job, _ := strconv.ParseInt(q.Get("job"), 10, 64); job > 0 {
		where, v = where+` AND p.job_id=@job`, v.with("job", job)
	}
	page, size := paging(q, 25)
	res, err := s.pageRows(r.Context(), `p.id,p.job_id,a.title,p.name,p.phone,p.town,p.note,p.seen_at seen,p.created_at at`, `job_applications p JOIN job_ads a ON a.id=p.job_id`, where, `p.id DESC`, v, page, size)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) ownerJobAppSeen(w http.ResponseWriter, r *http.Request, t Tenant) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	s.control.db.ExecContext(r.Context(), `UPDATE job_applications SET seen_at=? WHERE id=? AND tenant_id=? AND seen_at=''`, stamp(s.now()), id, t.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"seen": true})
}

// ownerJobPeople is people looking for work, with their phones: only a
// registered hotel sees those.
func (s *Server) ownerJobPeople(w http.ResponseWriter, r *http.Request, t Tenant) {
	q := r.URL.Query()
	_, where, v := seekerFilter(q)
	n, _ := strconv.Atoi(q.Get("page"))
	if n < 1 {
		n = 1
	}
	list, total, err := s.seekers(r.Context(), where, v, n, true)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	for i := range list {
		list[i].Phone = localNumber(list[i].Phone)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list, "total": total, "page": n, "size": jobsPerPage})
}

// newJobApps is how many applications the owner hasn't opened, for the
// count beside Jobs in the menu.
func (s *Server) newJobApps(ctx context.Context, tenant int64) int {
	var n int
	s.control.db.QueryRowContext(ctx, `SELECT count(*) FROM job_applications WHERE tenant_id=? AND seen_at=''`, tenant).Scan(&n)
	return n
}

// ---- admin console ----

// adminRemoveJobPost takes down an advert or a job seeker's post, with the
// reason. A post taken down stays down: posting again from the same phone
// doesn't bring it back.
func (s *Server) adminRemoveJobPost(w http.ResponseWriter, r *http.Request, a Admin) {
	var in struct {
		Kind   string
		ID     int64
		Reason string
	}
	if err := readJSON(w, r, &in, 4<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if len(in.Reason) < 5 || len(in.Reason) > 300 {
		s.writeErr(w, bad("write why it is taken down"))
		return
	}
	table, what := "job_ads", "job advert"
	if in.Kind == "person" {
		table, what = "job_seekers", "job seeker's post"
	}
	res, err := s.control.db.ExecContext(r.Context(), `UPDATE `+table+` SET removed_reason=?,removed_by=?,updated_at=? WHERE id=? AND removed_by=''`, in.Reason, a.Email, stamp(s.now()), in.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "it was already taken down"})
		return
	}
	kind := "ad"
	if table == "job_seekers" {
		kind = "person"
	}
	s.control.db.ExecContext(r.Context(), `UPDATE job_reports SET status='removed',decided_by=?,decided_at=? WHERE kind=? AND post_id=? AND status='open'`, a.Email, stamp(s.now()), kind, in.ID)
	var tenant int64
	if table == "job_ads" {
		s.control.db.QueryRowContext(r.Context(), `SELECT tenant_id FROM job_ads WHERE id=?`, in.ID).Scan(&tenant)
	}
	s.control.RecordAdmin(r.Context(), a, "job_post_removed", tenant, what+" "+strconv.FormatInt(in.ID, 10)+": "+in.Reason)
	writeJSON(w, http.StatusOK, map[string]bool{"removed": true})
}
