package staffapi

import (
	"net/http"
	"strconv"
	"time"

	"hms/internal/auth"
	"hms/internal/hotel"
)

// token issues a 14-hour login token tied to the person's current version.
func (a *API) token(st hotel.Staff) string {
	return a.o.Signer.Sign(auth.Claims{Kind: "staff", TenantID: a.o.TenantID, UserID: st.ID, Role: st.Role,
		Version: st.TokenVersion}, 14*time.Hour)
}

// changePassword replaces the caller's own password. Every other session
// ends; this one continues with the new token in the reply.
func (a *API) changePassword(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	updated, err := a.o.Hotel.ChangeOwnPassword(r.Context(), st.ID, req.Current, req.New)
	if err != nil {
		a.fail(w, err)
		return
	}
	a.record(r, st, "password_changed", st.Username, "")
	writeJSON(w, http.StatusOK, map[string]any{"token": a.token(updated), "staff": updated})
}

func (a *API) signOutEverywhere(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	if err := a.o.Hotel.SignOutEverywhere(r.Context(), st.ID); err != nil {
		a.fail(w, err)
		return
	}
	a.record(r, st, "signed_out_everywhere", st.Username, "")
	writeJSON(w, http.StatusOK, map[string]string{"status": "signed out"})
}

func (a *API) unlockStaff(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if !a.manage(w, r, st, "unlock staff "+r.PathValue("id"),
		func(by hotel.Staff) error { return a.o.Hotel.CheckSenior(r.Context(), by, id, true) },
		func() error { return a.o.Hotel.UnlockStaff(r.Context(), id) }) {
		return
	}
	a.record(r, st, "login_unlocked", "staff "+r.PathValue("id"), "")
	a.ok(w, map[string]any{"id": id}, nil)
}

func (a *API) signOutStaff(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if !a.manage(w, r, st, "sign out staff "+r.PathValue("id"),
		func(by hotel.Staff) error { return a.o.Hotel.CheckSenior(r.Context(), by, id, true) },
		func() error { return a.o.Hotel.SignOutEverywhere(r.Context(), id) }) {
		return
	}
	a.record(r, st, "signed_out_everywhere", "staff "+r.PathValue("id"), "by "+st.Username)
	a.ok(w, map[string]any{"id": id}, nil)
}
