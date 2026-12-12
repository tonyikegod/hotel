package staffapi

import (
	"context"
	"net/http"

	"hms/internal/hotel"
)

// Backups is the hotel PC's backup: its status, and "Back up now" into the
// nightly folder (folder "") or another folder such as a USB drive.
type Backups interface {
	BackupStatus(ctx context.Context) any
	BackupNow(ctx context.Context, folder string) (any, error)
}

// backupStatus tells the screen whether this server makes its own backups.
// On the VPS (cloud-only hotels) the platform backs every hotel up, so the
// Setup card is hidden.
func (a *API) backupStatus(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	if a.o.Backups == nil {
		writeJSON(w, http.StatusOK, map[string]any{"available": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": true, "status": a.o.Backups.BackupStatus(r.Context())})
}

func (a *API) backupNow(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	if a.o.Backups == nil {
		a.fail(w, &hotel.Error{Code: "invalid", Msg: "backups of this hotel are made by the platform"})
		return
	}
	var req struct {
		Folder string `json:"folder"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	res, err := a.o.Backups.BackupNow(r.Context(), req.Folder)
	where := req.Folder
	if where == "" {
		where = "nightly folder"
	}
	if err == nil {
		a.record(r, st, "backup_made", where, "")
	}
	a.ok(w, res, err)
}
