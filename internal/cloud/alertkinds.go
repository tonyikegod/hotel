package cloud

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"hms/internal/hotel"
)

// Owner alerts by kind (T29): each can be switched off, and alerts that are
// not urgent arrive silently (Telegram's "no sound") during quiet hours.
// Nothing is held back or dropped by quiet hours.

type alertKind struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Urgent bool   `json:"urgent"`
	On     bool   `json:"default_on"`
}

// alertKinds lists every alert, in the order the owner sees them.
var alertKinds = []alertKind{
	{"refund", "Refunds needed (a guest paid but the room was gone)", true, true},
	{"transfer", "Bank transfers from guests to check", true, true},
	{"cancel_request", "A guest asks to cancel a booking", true, true},
	{"guest_help", "A guest needs help with a booking", true, true},
	{"message_failed", "A guest couldn't be reached by SMS or email", false, true},
	{"offline", "Hotel system offline, and back online", true, true},
	{"hotel_pc", "The hotel computer needs care: records not reaching ghms.ng, no backup, disk nearly full", true, true},
	{"power_tamper", "Power on in an empty room", true, true},
	{"power_override", "Staff manual power overrides", true, true},
	{"device_unreachable", "Power devices not answering", true, true},
	{"booking", "New bookings, online and at the desk", false, true},
	{"payment", "Payments taken at the desk", false, true},
	{"check_in", "Check-ins", false, true},
	{"check_out", "Check-outs", false, true},
	{"late_checkout", "Late check-outs charged", false, true},
	{"overstay", "Guests still in after their check-out date (at Close the day)", false, true},
	{"low_stock", "Stock running low", false, true},
	{"housekeeping", "Rooms put out of order", false, true},
	{"staff_login", "Staff logging in", false, false},
	{"summary", "Morning summary: yesterday's sales and today's arrivals", false, true},
}

func findKind(key string) (alertKind, bool) {
	for _, k := range alertKinds {
		if k.Key == key {
			return k, true
		}
	}
	return alertKind{}, false
}

// eventAlertKind maps a hotel event to the switch that controls it.
var eventAlertKind = map[string]string{
	hotel.EventCheckIn:           "check_in",
	hotel.EventCheckOut:          "check_out",
	hotel.EventLateCheckout:      "late_checkout",
	hotel.EventOverstay:          "overstay",
	hotel.EventDeskBooking:       "booking",
	hotel.EventPayment:           "payment",
	hotel.EventLowStock:          "low_stock",
	hotel.EventOutOfOrder:        "housekeeping",
	hotel.EventStaffLogin:        "staff_login",
	hotel.EventPowerTamper:       "power_tamper",
	hotel.EventPowerOverride:     "power_override",
	hotel.EventDeviceUnreachable: "device_unreachable",
}

// AlertPrefs are one hotel owner's alert choices.
type AlertPrefs struct {
	Switches  map[string]bool `json:"switches"` // only kinds the owner changed
	QuietFrom string          `json:"quiet_from"`
	QuietTo   string          `json:"quiet_to"`
}

// on says whether a kind of alert is switched on.
func (p AlertPrefs) on(key string) bool {
	if v, ok := p.Switches[key]; ok {
		return v
	}
	k, _ := findKind(key)
	return k.On
}

var hhmm = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// quiet says whether t (any zone) falls in the quiet hours, in Lagos time.
// A window that crosses midnight (22:00 to 07:00) is handled.
func (p AlertPrefs) quiet(t time.Time) bool {
	if p.QuietFrom == "" || p.QuietTo == "" || p.QuietFrom == p.QuietTo {
		return false
	}
	now := t.In(lagos()).Format("15:04")
	if p.QuietFrom < p.QuietTo {
		return now >= p.QuietFrom && now < p.QuietTo
	}
	return now >= p.QuietFrom || now < p.QuietTo
}

func (c *Control) AlertPrefs(ctx context.Context, tenantID int64) (AlertPrefs, error) {
	var raw string
	p := AlertPrefs{Switches: map[string]bool{}}
	err := c.db.QueryRowContext(ctx, `SELECT switches, quiet_from, quiet_to FROM alert_prefs WHERE tenant_id = ?`, tenantID).
		Scan(&raw, &p.QuietFrom, &p.QuietTo)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	json.Unmarshal([]byte(raw), &p.Switches)
	return p, nil
}

func (c *Control) SetAlertPrefs(ctx context.Context, tenantID int64, p AlertPrefs) error {
	clean := map[string]bool{}
	for k, v := range p.Switches {
		if _, ok := findKind(k); !ok {
			return bad("unknown alert %q", k)
		}
		clean[k] = v
	}
	p.QuietFrom, p.QuietTo = strings.TrimSpace(p.QuietFrom), strings.TrimSpace(p.QuietTo)
	if (p.QuietFrom == "") != (p.QuietTo == "") {
		return bad("give both a start and an end for quiet hours, or neither")
	}
	if p.QuietFrom != "" && (!hhmm.MatchString(p.QuietFrom) || !hhmm.MatchString(p.QuietTo)) {
		return bad("quiet hours look like 22:00 and 07:00")
	}
	raw, _ := json.Marshal(clean)
	_, err := c.db.ExecContext(ctx, `INSERT INTO alert_prefs (tenant_id, switches, quiet_from, quiet_to, updated_at)
		VALUES (?, ?, ?, ?, ?) ON CONFLICT(tenant_id) DO UPDATE SET switches = excluded.switches,
		quiet_from = excluded.quiet_from, quiet_to = excluded.quiet_to, updated_at = excluded.updated_at`,
		tenantID, string(raw), p.QuietFrom, p.QuietTo, c.ts())
	return err
}

// alertKind sends an owner alert of one kind, if the owner has it switched
// on; during quiet hours, alerts that are not urgent arrive silently.
func (s *Server) alertKind(t Tenant, kind, text string) { s.alertOnce(t, kind, "", text) }

// alertOnce is alertKind for something with a name: it is queued once,
// however many times it is asked for.
func (s *Server) alertOnce(t Tenant, kind, name, text string) error {
	ctx := context.Background()
	if cur, err := s.control.TenantByID(ctx, t.ID); err == nil {
		t = cur // the latest Telegram chat
	}
	if billingSuspended(t) {
		return nil // alerts stop while the subscription is unpaid (owner's decision, T04)
	}
	if t.TelegramChatID == "" || !s.bot().enabled() {
		return nil
	}
	prefs, err := s.control.AlertPrefs(ctx, t.ID)
	if err != nil {
		s.log.Error("alert preferences", "hotel", t.Slug, "err", err)
	}
	if !prefs.on(kind) {
		return nil
	}
	k, _ := findKind(kind)
	return s.alerts.put(ownerNote{tenant: t.ID, chat: t.TelegramChatID, dedupe: name, text: t.Name + "\n" + text, silent: !k.Urgent && prefs.quiet(time.Now())})
}
