package cloud

// Passwords from the owner's dashboard (T130).
//
// The owner changes their own password here, without the reset by code.
// And for a hotel with no hotel computer, whose staff logins live on the
// VPS, the owner can set a new password for any staff login, including the
// hotel's admin: so a manager who forgot theirs is never locked out for good.
// The new one is temporary: the person must choose their own at next login.
// A hotel computer keeps its staff passwords at the hotel (they never come
// to the VPS), so there an admin does it on the hotel computer.

import (
	"net/http"
	"strconv"
	"time"

	"hms/internal/auth"
	"hms/internal/hotel"
)

// ownerClaims are the signed-in owner's, for handlers that need who it is.
func (s *Server) ownerClaims(r *http.Request) (auth.Claims, bool) {
	c, err := s.signer.Verify(auth.BearerToken(r.Header.Get("Authorization")))
	return c, err == nil && c.Kind == "owner"
}

// ownerCheckOwn checks the signed-in owner's own password.
func (s *Server) ownerCheckOwn(r *http.Request, password string) (auth.Claims, error) {
	c, ok := s.ownerClaims(r)
	if !ok {
		return c, hotel.ErrNotFound
	}
	if !s.limiter.allow("login|" + s.clientIP(r)) {
		return c, bad("too many attempts: wait a minute and try again")
	}
	var hash string
	if err := s.control.db.QueryRowContext(r.Context(), `SELECT pass_hash FROM owners WHERE id=? AND tenant_id=?`, c.UserID, c.TenantID).Scan(&hash); err != nil {
		return c, err
	}
	if !auth.CheckPassword(hash, password) {
		return c, bad("your current password is wrong")
	}
	return c, nil
}

// ownerChangePassword: POST {current, new}. Every other session ends; the
// answer carries a new token for this one.
func (s *Server) ownerChangePassword(w http.ResponseWriter, r *http.Request, t Tenant) {
	var in struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if err := readJSON(w, r, &in, 2<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	c, err := s.ownerCheckOwn(r, in.Current)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if in.New == in.Current {
		s.writeErr(w, bad("choose a password different from the current one"))
		return
	}
	hash, err := auth.HashPassword(in.New)
	if err != nil {
		s.writeErr(w, bad("%s", err.Error()))
		return
	}
	var version int64
	if err := s.control.db.QueryRowContext(r.Context(), `UPDATE owners SET pass_hash=?,version=version+1 WHERE id=? AND tenant_id=? RETURNING version`,
		hash, c.UserID, c.TenantID).Scan(&version); err != nil {
		s.writeErr(w, err)
		return
	}
	token := s.signer.Sign(auth.Claims{Kind: "owner", TenantID: c.TenantID, UserID: c.UserID, Version: version}, 12*time.Hour)
	writeJSON(w, http.StatusOK, map[string]any{"token": token})
}

// ownerStaffList: the hotel's staff logins, for setting a password. Only a
// hotel with no hotel computer has them here.
func (s *Server) ownerStaffList(w http.ResponseWriter, r *http.Request, t Tenant) {
	if t.Mode != "cloud" {
		writeJSON(w, http.StatusOK, map[string]any{"here": false, "staff": []hotel.Staff{}})
		return
	}
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	list, err := h.ListStaff(r.Context())
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"here": true, "staff": list})
}

// ownerStaffPassword: POST {password, mine}: a temporary password for one
// staff login, confirmed with the owner's own password. It unlocks the login
// and ends its sessions; the person chooses their own at next login.
func (s *Server) ownerStaffPassword(w http.ResponseWriter, r *http.Request, t Tenant) {
	var in struct {
		Password string `json:"password"`
		Mine     string `json:"mine"`
	}
	if err := readJSON(w, r, &in, 2<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	if t.Mode != "cloud" {
		s.writeErr(w, bad("staff passwords are kept on the hotel computer: an admin sets them there, under Staff"))
		return
	}
	if _, err := s.ownerCheckOwn(r, in.Mine); err != nil {
		s.writeErr(w, err)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	st, err := h.GetStaff(r.Context(), id)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if err := h.UpdateStaff(r.Context(), st, in.Password); err != nil {
		s.writeErr(w, err)
		return
	}
	h.UnlockStaff(r.Context(), id)
	h.Audit(r.Context(), hotel.Actor{Name: "owner"}, "staff_password_set", st.Username, "set by the owner from the dashboard")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": st.Username})
}
