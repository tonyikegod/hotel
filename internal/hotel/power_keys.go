package hotel

import (
	"context"
	"database/sql"
)

// ImportPowerKeys rotates only the key for existing devices. New devices
// stay manual until an admin verifies the wiring, protocol and room.
func (h *Hotel) ImportPowerKeys(ctx context.Context, devices []PowerDevice, setting, login string) error {
	return h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		for _, d := range devices {
			if d.DeviceID == "" || len(d.LocalKey) != 16 || d.Name == "" {
				return invalid("invalid device")
			}
			_, err := tx.Exec(`INSERT INTO power_devices(name,room_id,device_id,local_key,ip,version,switch_dp,auto,kind,must_stay_on,updated_at)
 VALUES(?,?,?,?,?,?,?,0,?,?,?) ON CONFLICT(device_id) DO UPDATE SET local_key=excluded.local_key,updated_at=excluded.updated_at`,
				d.Name, nullable(d.RoomID), d.DeviceID, d.LocalKey, d.IP, d.Version, d.SwitchDP, guessKind(d.Name), mustStayOnByName(d.Name), ts(now))
			if err != nil {
				return err
			}
			var id int64
			if err := tx.QueryRow("SELECT id FROM power_devices WHERE device_id=?", d.DeviceID).Scan(&id); err != nil {
				return err
			}
			if err := logChange(tx, now, "power_devices", id); err != nil {
				return err
			}
		}
		return setMetaTx(tx, setting, login)
	})
}
