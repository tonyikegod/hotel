package staffapi

import (
	"net/http"
	"strconv"
	"strings"

	"hms/internal/hotel"
)

// Roles, permissions, per-person permissions, supervisor PINs and approval
// limits (T15).
func (a *API) roleRoutes(m *routeMux) {
	m.HandleFunc("GET /api/v1/permissions", a.with(hotel.PermStaffManage, a.listPermissions))
	m.HandleFunc("GET /api/v1/roles", a.with(hotel.PermStaffManage, a.listRoles))
	m.HandleFunc("POST /api/v1/roles", a.with(hotel.PermStaffManage, a.saveRole))
	m.HandleFunc("DELETE /api/v1/roles/{id}", a.with(hotel.PermStaffManage, a.deleteRole))
	m.HandleFunc("POST /api/v1/staff/{id}/permissions", a.with(hotel.PermStaffManage, a.staffPermissions))
	m.HandleFunc("POST /api/v1/staff/{id}/clear-pin", a.with(hotel.PermStaffManage, a.clearPIN))
	m.HandleFunc("POST /api/v1/auth/pin", a.with(hotel.PermApprove, a.setPIN))
	m.HandleFunc("GET /api/v1/settings/approvals", a.with(hotel.PermSettingsView, a.approvalSettings))
	m.HandleFunc("POST /api/v1/settings/approvals", a.with(hotel.PermSettingsManage, a.saveApprovalSettings))
}

func (a *API) listPermissions(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	defaults := map[string][]hotel.Perm{}
	for _, b := range hotel.BuiltinRoles {
		list := []hotel.Perm{}
		for p := range hotel.DefaultPerms(b.Code) {
			list = append(list, p)
		}
		defaults[b.Code] = list
	}
	writeJSON(w, http.StatusOK, map[string]any{"permissions": hotel.Permissions, "defaults": defaults})
}

func (a *API) listRoles(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.ListRoles(r.Context())
	a.ok(w, list, err)
}

func permText(list []hotel.Perm) string {
	if len(list) == 0 {
		return "none"
	}
	s := make([]string, len(list))
	for i, p := range list {
		s[i] = string(p)
	}
	return strings.Join(s, " ")
}

func (a *API) saveRole(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req hotel.Role
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	var role hotel.Role
	if !a.manage(w, r, st, "role "+req.Name+" "+permText(req.Perms),
		func(by hotel.Staff) error { return a.o.Hotel.CheckRoleChange(r.Context(), by, req) },
		func() (err error) {
			role, err = a.o.Hotel.SaveRole(r.Context(), hotel.Role{ID: req.ID, Name: req.Name, Base: req.Base, Perms: req.Perms})
			return err
		}) {
		return
	}
	a.record(r, st, "role_saved", role.Name, "based on "+role.Base+"; added: "+permText(role.Added)+"; taken away: "+permText(role.Removed))
	a.ok(w, role, nil)
}

func (a *API) deleteRole(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	id := pathID(r, "id")
	var role hotel.Role
	if !a.manage(w, r, st, "delete role "+r.PathValue("id"),
		func(by hotel.Staff) error { return a.o.Hotel.CheckRoleDelete(r.Context(), by, id) },
		func() (err error) { role, err = a.o.Hotel.DeleteRole(r.Context(), id); return err }) {
		return
	}
	a.record(r, st, "role_deleted", role.Name, "")
	a.ok(w, map[string]bool{"deleted": true}, nil)
}

// staffPermissions sets one person's permissions; null puts them back to
// their role's.
func (a *API) staffPermissions(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Perms *[]hotel.Perm `json:"perms"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	var perms []hotel.Perm
	if req.Perms != nil {
		perms = *req.Perms
		if perms == nil {
			perms = []hotel.Perm{}
		}
	}
	id := pathID(r, "id")
	var s hotel.Staff
	if !a.manage(w, r, st, "permissions of staff "+r.PathValue("id")+": "+permText(perms),
		func(by hotel.Staff) error { return a.o.Hotel.CheckStaffPerms(r.Context(), by, id, perms) },
		func() (err error) { s, err = a.o.Hotel.SetStaffPerms(r.Context(), id, perms); return err }) {
		return
	}
	a.record(r, st, "staff_permissions", s.Username, "added: "+permText(s.Added)+"; taken away: "+permText(s.Removed))
	a.ok(w, s, nil)
}

func (a *API) clearPIN(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	id := pathID(r, "id")
	if !a.manage(w, r, st, "clear PIN of staff "+strconv.FormatInt(id, 10),
		func(by hotel.Staff) error { return a.o.Hotel.CheckSenior(r.Context(), by, id, false) },
		func() error { return a.o.Hotel.ClearPIN(r.Context(), id) }) {
		return
	}
	a.record(r, st, "pin_cleared", "staff "+strconv.FormatInt(id, 10), "")
	a.ok(w, map[string]bool{"cleared": true}, nil)
}

// setPIN sets the caller's own supervisor PIN. The PIN is never logged.
func (a *API) setPIN(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Password string `json:"password"`
		PIN      string `json:"pin"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	err := a.o.Hotel.SetPIN(r.Context(), st.ID, req.Password, req.PIN)
	if err == nil {
		a.record(r, st, "pin_set", st.Username, "")
	}
	a.ok(w, map[string]bool{"saved": err == nil}, err)
}

func (a *API) approvalSettings(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	s, err := a.o.Hotel.ApprovalSettings(r.Context())
	a.ok(w, s, err)
}

func (a *API) saveApprovalSettings(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req hotel.ApprovalSettings
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	err := a.o.Hotel.SetApprovalSettings(r.Context(), req)
	if err == nil {
		text := func(v *int64) string {
			if v == nil {
				return "never"
			}
			return "over ₦" + strconv.FormatInt(*v/100, 10)
		}
		a.record(r, st, "approval_limits", "settings", "voids: "+text(req.VoidLimitKobo)+"; discounts and refunds: "+text(req.DiscountLimitKobo))
	}
	a.ok(w, req, err)
}
