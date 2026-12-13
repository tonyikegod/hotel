package edge

import (
	"context"
	"encoding/json"
	"hms/internal/hotel"
	"hms/internal/tuya"
	"net/http"
	"time"
)

const projectLogin = "tuya_setup_project"

func (p *power) ForgetProject(ctx context.Context) error {
	return p.s.Hotel.SetMeta(ctx, projectLogin, "")
}

// ImportProject runs only when an admin requests it. The credentials never
// enter the replicated database, logs, staff responses or daily power loops.
func (p *power) ImportProject(ctx context.Context, project tuya.Project) (int, error) {
	return p.importProject(ctx, project, nil)
}
func (p *power) importProject(ctx context.Context, project tuya.Project, transport http.RoundTripper) (int, error) {
	h := p.s.Hotel
	if project == (tuya.Project{}) {
		raw, err := h.Meta(ctx, projectLogin)
		if err != nil || raw == "" || json.Unmarshal([]byte(raw), &project) != nil {
			return 0, &hotel.Error{Code: "invalid", Msg: "enter the Tuya project login first"}
		}
	}
	list, err := project.ProjectDevices(ctx, transport)
	if err != nil {
		return 0, &hotel.Error{Code: "invalid", Msg: "check the internet, Tuya region, login and linked devices"}
	}
	rooms, err := h.ListRooms(ctx)
	if err != nil {
		return 0, err
	}
	pending := []hotel.PowerDevice{}
	for _, item := range list {
		d := hotel.PowerDevice{DeviceID: item.ID, Name: item.Name, LocalKey: item.LocalKey, RoomID: hotel.MatchPowerRoom(rooms, item.Name), Version: "3.5", SwitchDP: "1"}
		p.discovery.mu.Lock()
		heard, ok := p.discovery.heard[item.ID]
		p.discovery.mu.Unlock()
		if ok && time.Since(heard.at) < 5*time.Minute {
			if heard.Version == "3.1" {
				continue
			}
			d.IP = heard.IP
			d.Version = heard.Version
		}
		pending = append(pending, d)
	}
	if len(pending) == 0 {
		return 0, &hotel.Error{Code: "invalid", Msg: "no supported devices with local keys found in the project"}
	}
	raw, _ := json.Marshal(project)
	if err := h.ImportPowerKeys(ctx, pending, projectLogin, string(raw)); err != nil {
		return 0, &hotel.Error{Code: "invalid", Msg: "could not save Tuya devices"}
	}
	return len(pending), nil
}
