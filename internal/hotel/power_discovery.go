package hotel

import (
	"context"
	"database/sql"
	"strings"
	"unicode"
)

// MatchPowerRoom suggests one unambiguous room. The admin confirms it before saving.
func MatchPowerRoom(rooms []Room, name string) *int64 {
	var match *int64
	for _, token := range strings.FieldsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }) {
		for _, r := range rooms {
			if r.Active && strings.EqualFold(r.Number, token) {
				if match != nil && *match != r.ID {
					return nil
				}
				match = &r.ID
			}
		}
	}
	return match
}

// RefreshPowerIP updates only the address, provided no admin edits intervened.
func (h *Hotel) RefreshPowerIP(ctx context.Context, old PowerDevice, ip string) error {
	if !ipRe.MatchString(ip) {
		return invalid("invalid IP")
	}
	return h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		res, err := tx.Exec(`UPDATE power_devices SET ip=?,updated_at=? WHERE id=? AND device_id=? AND ip=? AND local_key=? AND version=?`, ip, ts(now), old.ID, old.DeviceID, old.IP, old.LocalKey, old.Version)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return logChange(tx, now, "power_devices", old.ID)
	})
}
