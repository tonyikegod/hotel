package hotel

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Permissions (T15).
//
// Every staff route needs one permission, or none for what any signed-in
// person may do (their own password, notifications, the menu). A role is a
// set of permissions:
//
//   - The six built-in roles get theirs from the code (Permissions below,
//     each with the roles that have it by default). These defaults give
//     each role exactly the access it had before roles became permission
//     sets; internal/e2e/testdata/access_matrix.txt holds that record.
//   - A hotel can add or take away permissions on any built-in role except
//     admin, and make its own roles based on a built-in one. Only the
//     differences from the code are stored, so a permission added by a
//     later release reaches every role that should have it.
//   - One person can also be given extra permissions or have some taken
//     away.
//   - Admin always has every permission, so a hotel can't lock itself out.
//
// Permissions are worked out from the database on every request (rule 11),
// never taken from the login token. Roles and staff are not copied to the
// VPS.
type Perm string

const (
	PermExport Perm = "data.export"
	PermAny    Perm = "" // any signed-in staff member

	PermDND            Perm = "rooms.dnd"
	PermParking        Perm = "parking.manage"
	PermDeskToday      Perm = "desk.today"
	PermBookingView    Perm = "booking.view"
	PermBookingManage  Perm = "booking.manage"
	PermCheckoutOwing  Perm = "booking.checkout_owing"
	PermGuestManage    Perm = "guest.manage"
	PermGuestMerge     Perm = "guest.merge"
	PermGuestRegister  Perm = "guest.register"
	PermFolioPost      Perm = "folio.post"
	PermFolioDiscount  Perm = "folio.discount"
	PermFolioVoid      Perm = "folio.void"
	PermInvoiceManage  Perm = "invoice.manage"
	PermInvoiceVoid    Perm = "invoice.void"
	PermDayClose       Perm = "dayclose.run"
	PermRoomsView      Perm = "rooms.view"
	PermHKWork         Perm = "housekeeping.work"
	PermHKAssign       Perm = "housekeeping.assign"
	PermHKStandards    Perm = "housekeeping.standards"
	PermMaintReport    Perm = "maintenance.report"
	PermMaintManage    Perm = "maintenance.manage"
	PermOutOfOrder     Perm = "maintenance.out_of_order"
	PermPOSSell        Perm = "pos.sell"
	PermPOSVoid        Perm = "pos.void"
	PermPOSSplit       Perm = "pos.split"
	PermPOSDiscount    Perm = "pos.discount"
	PermDispatch       Perm = "roomservice.dispatch"
	PermKitchenReport  Perm = "kitchen.report"
	PermKitchen        Perm = "kitchen.work"
	PermMenuManage     Perm = "menu.manage"
	PermStockRequest   Perm = "stock.request"
	PermStockManage    Perm = "stock.manage"
	PermPowerView      Perm = "power.view"
	PermPowerSwitch    Perm = "power.switch"
	PermPowerOverride  Perm = "power.override"
	PermPowerCleaning  Perm = "power.cleaning"
	PermPowerManage    Perm = "power.manage"
	PermShiftOwn       Perm = "shift.own"
	PermShiftAll       Perm = "shift.all"
	PermExpenseRecord  Perm = "expense.record"
	PermExpenseVoid    Perm = "expense.void"
	PermExpenseAll     Perm = "expense.view_all"
	PermReportView     Perm = "report.view"
	PermReportOps      Perm = "report.operations"
	PermLedgerWrite    Perm = "ledger.write"
	PermLedgerPost     Perm = "ledger.post"
	PermLedgerAccounts Perm = "ledger.accounts"
	PermLedgerClose    Perm = "ledger.close"
	PermPayroll        Perm = "payroll.manage"
	PermCompanyCharge  Perm = "company.charge"
	PermRatesManage    Perm = "rates.manage"
	PermSettingsView   Perm = "settings.view"
	PermSettingsManage Perm = "settings.manage"
	PermContent        Perm = "content.manage" // T63: the booking page's photos and house rules
	PermGuestHelp      Perm = "guest.help"     // T190: guests' requests from their booking page
	PermStaffManage    Perm = "staff.manage"
	PermAuditView      Perm = "audit.view"
	PermBackup         Perm = "backup.manage"
	PermComputer       Perm = "computer.view"
	PermUpdate         Perm = "computer.update"
	PermApprove        Perm = "approve"
)

// PermInfo describes a permission for the roles screen.
type PermInfo struct {
	Key   Perm   `json:"key"`
	Area  string `json:"area"`
	Label string `json:"label"`
	roles []string
}

// Built-in roles, in the order the app lists them.
var BuiltinRoles = []struct{ Code, Name string }{
	{"admin", "Admin"}, {"frontdesk", "Front desk"}, {"housekeeping", "Housekeeping"},
	{"pos", "Bar & restaurant"}, {"kitchen", "Kitchen"}, {"store", "Store"},
}

// The role groups used before T15, for the defaults below.
var (
	everyone  = []string{"admin", "frontdesk", "housekeeping", "pos", "kitchen", "store"}
	roomsTeam = []string{"admin", "frontdesk", "housekeeping"}
	deskTeam  = []string{"admin", "frontdesk"}
	adminOnly = []string{"admin"}
	sellTeam  = []string{"admin", "frontdesk", "pos"}
	cookTeam  = []string{"admin", "frontdesk", "pos", "kitchen"}
	storeTeam = []string{"admin", "store"}
)

// Permissions lists every permission, grouped by area, with the built-in
// roles that have it by default.
var Permissions = []PermInfo{
	{PermDND, "Rooms", "Set or clear do not disturb", deskTeam},
	{PermParking, "Front desk", "Search the parking register and log arrivals and departures", deskTeam},
	{PermDeskToday, "Front desk", "See the front desk's day: arrivals, departures and who is in", deskTeam},
	{PermBookingView, "Front desk", "See bookings, availability, prices, groups and the calendar", deskTeam},
	{PermBookingManage, "Front desk", "Make and change bookings and groups; check guests in and out", deskTeam},
	{PermCheckoutOwing, "Front desk", "Check out guests and groups who still owe money", adminOnly},
	{PermGuestManage, "Front desk", "See and edit guest records", deskTeam},
	{PermGuestHelp, "Front desk", "Answer guests who ask for help from their booking page, and replace a guest's private link", deskTeam},
	{PermGuestMerge, "Front desk", "Merge two guest records", adminOnly},
	{PermGuestRegister, "Front desk", "See the guest register for the police", deskTeam},
	{PermDayClose, "Front desk", "Close the day (night audit)", deskTeam},

	{PermFolioPost, "Bills", "Add charges and payments to guests' bills", deskTeam},
	{PermFolioDiscount, "Bills", "Give discounts and refunds on bills", adminOnly},
	{PermFolioVoid, "Bills", "Void bill lines", adminOnly},
	{PermCompanyCharge, "Bills", "Charge a guest's bill to a company that pays later, up to its limit", adminOnly},
	{PermInvoiceManage, "Bills", "Make, send and mark invoices", deskTeam},
	{PermInvoiceVoid, "Bills", "Void invoices", adminOnly},

	{PermRoomsView, "Rooms", "See rooms and the room board", roomsTeam},
	{PermHKWork, "Rooms", "Clean rooms and change their cleaning status", roomsTeam},
	{PermHKAssign, "Rooms", "Give rooms to housekeepers and inspect them", deskTeam},
	{PermHKStandards, "Rooms", "Set the standard supplies for each room type", adminOnly},
	{PermMaintReport, "Rooms", "Report faults and work on maintenance jobs", everyone},
	{PermMaintManage, "Rooms", "Give out and cancel maintenance jobs", deskTeam},
	{PermOutOfOrder, "Rooms", "Take rooms out of order", roomsTeam},

	{PermPOSSell, "Bar & restaurant", "Take orders and payments, and charge them to rooms", sellTeam},
	{PermPOSSplit, "Bar & restaurant", "Split bills by item or by amount", sellTeam},
	{PermPOSDiscount, "Bar & restaurant", "Give discounts on orders", adminOnly},
	{PermPOSVoid, "Bar & restaurant", "Void whole orders", adminOnly},
	{PermDispatch, "Bar & restaurant", "Dispatch and deliver room service", sellTeam},
	{PermKitchenReport, "Bar & restaurant", "View kitchen preparation times and counts", adminOnly},
	{PermKitchen, "Bar & restaurant", "Use the kitchen screen", cookTeam},
	{PermMenuManage, "Bar & restaurant", "Change outlets, the menu, categories, tables and bar settings", adminOnly},
	{PermStockRequest, "Store", "Ask the main store for supplies", everyone},
	{PermStockManage, "Bar & restaurant", "Receive, issue and count stock", storeTeam},

	{PermPowerView, "Power", "See room power and schedules", deskTeam},
	{PermPowerSwitch, "Power", "Check devices and acknowledge power incidents", deskTeam},
	{PermPowerOverride, "Power", "Manually override power (reason required; reported to owner)", adminOnly},
	{PermPowerCleaning, "Power", "Turn power on for cleaning and see power alerts", roomsTeam},
	{PermPowerManage, "Power", "Set up power devices, schedules and power settings", adminOnly},

	{PermShiftOwn, "Money and reports", "Open and close their own cash shift", sellTeam},
	{PermShiftAll, "Money and reports", "See everyone's cash shifts and close anyone's", adminOnly},
	{PermExpenseRecord, "Money and reports", "Record expenses", deskTeam},
	{PermExpenseVoid, "Money and reports", "Void expenses", adminOnly},
	{PermExpenseAll, "Money and reports", "See everyone's expenses, not only your own from today and yesterday", adminOnly},
	{PermReportView, "Money and reports", "See reports, takings and profit", adminOnly},
	{PermReportOps, "Money and reports", "See housekeeping and maintenance reports", deskTeam},
	{PermLedgerWrite, "Money and reports", "Write journals, supplier bills, payments and opening balances for someone to approve", adminOnly},
	{PermLedgerPost, "Money and reports", "Approve and reverse journals, supplier bills and payments; decide how much a company may owe", adminOnly},
	{PermLedgerAccounts, "Money and reports", "Add, move and switch off accounts", adminOnly},
	{PermLedgerClose, "Money and reports", "Close and reopen months in Accounts", adminOnly},
	{PermPayroll, "Money and reports", "See and write a month's salaries by department", adminOnly},

	{PermRatesManage, "Setup", "Change room types, rooms, prices, seasons and taxes", adminOnly},
	{PermSettingsView, "Setup", "See hotel settings", deskTeam},
	{PermSettingsManage, "Setup", "Change hotel settings and the hotel's profile", adminOnly},
	{PermContent, "Setup", "Change the booking page's photos and house rules", adminOnly},
	{PermExport, "Setup", "Download guest records and hotel data", adminOnly},
	{PermStaffManage, "Setup", "Manage staff, roles and permissions", adminOnly},
	{PermAuditView, "Setup", "See the activity log", adminOnly},
	{PermBackup, "Setup", "Make and download backups", adminOnly},
	{PermComputer, "Setup", "View the hotel computer and connection details", deskTeam},
	{PermUpdate, "Setup", "Install a signed release now, even during a shift", adminOnly},
	{PermApprove, "Setup", "Approve voids, discounts and check-ins to rooms not yet clean", adminOnly},
}

var permByKey = func() map[Perm]PermInfo {
	m := map[Perm]PermInfo{}
	for _, p := range Permissions {
		m[p.Key] = p
	}
	return m
}()

// KnownPerm says whether p is a permission (not PermAny).
func KnownPerm(p Perm) bool { _, ok := permByKey[p]; return ok }

// IsBuiltinRole says whether code is one of the six built-in roles.
func IsBuiltinRole(code string) bool {
	for _, r := range BuiltinRoles {
		if r.Code == code {
			return true
		}
	}
	return false
}

// DefaultPerms are a built-in role's permissions before any hotel changes.
func DefaultPerms(base string) map[Perm]bool {
	out := map[Perm]bool{}
	for _, p := range Permissions {
		for _, r := range p.roles {
			if r == base {
				out[p.Key] = true
			}
		}
	}
	return out
}

// applyDiff adds and removes space-separated permission keys. Unknown keys
// (from a newer or older release) are ignored.
func applyDiff(set map[Perm]bool, add, remove string) {
	for _, k := range strings.Fields(add) {
		if KnownPerm(Perm(k)) {
			set[Perm(k)] = true
		}
	}
	for _, k := range strings.Fields(remove) {
		delete(set, Perm(k))
	}
}

// effectivePerms works out a person's permissions from their role's base,
// the hotel's changes to that role, and their own changes.
func effectivePerms(base, roleAdd, roleRemove, staffAdd, staffRemove string) map[Perm]bool {
	if base == "admin" {
		return DefaultPerms("admin") // admin always has everything
	}
	set := DefaultPerms(base)
	applyDiff(set, roleAdd, roleRemove)
	applyDiff(set, staffAdd, staffRemove)
	return set
}

func sortedPerms(set map[Perm]bool) []Perm {
	out := make([]Perm, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// diff returns what to add to and remove from base to get want.
func diff(base, want map[Perm]bool) (add, remove string) {
	var a, r []string
	for _, p := range sortedPerms(want) {
		if !base[p] {
			a = append(a, string(p))
		}
	}
	for _, p := range sortedPerms(base) {
		if !want[p] {
			r = append(r, string(p))
		}
	}
	return strings.Join(a, " "), strings.Join(r, " ")
}

func permSet(list []Perm) (map[Perm]bool, error) {
	set := map[Perm]bool{}
	for _, p := range list {
		if !KnownPerm(p) {
			return nil, invalid("unknown permission %q", string(p))
		}
		set[p] = true
	}
	return set, nil
}

// Can says whether the person has permission p. PermAny is always allowed.
func (s Staff) Can(p Perm) bool { return p == PermAny || s.perms[p] }

// BaseRole is the built-in role the person's role is based on. It decides
// which screens the app shows first and which role-wide notifications they
// get.
func (s Staff) BaseRole() string {
	if s.Base != "" {
		return s.Base
	}
	return s.Role
}

// Role is a built-in or hotel-made role.
type Role struct {
	ID      int64  `json:"id"`
	Code    string `json:"code"`
	Name    string `json:"name"`
	Base    string `json:"base"`
	Builtin bool   `json:"builtin"`
	Perms   []Perm `json:"perms"`   // what the role can do
	Added   []Perm `json:"added"`   // compared with the built-in base role
	Removed []Perm `json:"removed"` // compared with the built-in base role
	Staff   int    `json:"staff"`   // people with this role
}

// ListRoles lists the built-in roles first, then the hotel's own.
func (h *Hotel) ListRoles(ctx context.Context) ([]Role, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT r.id, r.code, r.name, r.base, r.builtin, r.perms_add, r.perms_remove,
		(SELECT COUNT(*) FROM staff s WHERE s.role = r.code AND s.active = 1)
		FROM roles r ORDER BY r.builtin DESC, r.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Role{}
	for rows.Next() {
		var r Role
		var add, remove string
		if err := rows.Scan(&r.ID, &r.Code, &r.Name, &r.Base, &r.Builtin, &add, &remove, &r.Staff); err != nil {
			return nil, err
		}
		set := effectivePerms(r.Base, add, remove, "", "")
		r.Perms = sortedPerms(set)
		a, rm := diff(DefaultPerms(r.Base), set)
		r.Added, r.Removed = fields(a), fields(rm)
		out = append(out, r)
	}
	return out, rows.Err()
}

func fields(s string) []Perm {
	out := []Perm{}
	for _, f := range strings.Fields(s) {
		out = append(out, Perm(f))
	}
	return out
}

var notCode = regexp.MustCompile(`[^a-z0-9]+`)

// SaveRole creates a hotel role (ID 0) or changes a role's name and
// permissions. Built-in roles keep their name and base; admin can't be
// changed at all.
func (h *Hotel) SaveRole(ctx context.Context, r Role) (Role, error) {
	r.Name = strings.TrimSpace(r.Name)
	want, err := permSet(r.Perms)
	if err != nil {
		return r, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	now := ts(h.now())
	if r.ID == 0 {
		if r.Name == "" || len(r.Name) > 40 {
			return r, invalid("give the role a name (up to 40 characters)")
		}
		if !IsBuiltinRole(r.Base) || r.Base == "admin" {
			return r, invalid("base the role on front desk, housekeeping, bar & restaurant, kitchen or store")
		}
		var clash int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM roles WHERE lower(name) = lower(?)`, r.Name).Scan(&clash); err != nil {
			return r, err
		}
		if clash > 0 {
			return r, invalid("there is already a role called %s", r.Name)
		}
		base := strings.Trim(notCode.ReplaceAllString(strings.ToLower(r.Name), "-"), "-")
		if base == "" {
			base = "role"
		}
		code := base
		for i := 2; ; i++ {
			taken, err := roleExists(tx, code)
			if err != nil {
				return r, err
			}
			if !taken && !IsBuiltinRole(code) {
				break
			}
			code = base + "-" + strconv.Itoa(i)
		}
		add, remove := diff(DefaultPerms(r.Base), want)
		res, err := tx.Exec(`INSERT INTO roles (code, name, base, perms_add, perms_remove, builtin, updated_at)
			VALUES (?, ?, ?, ?, ?, 0, ?)`, code, r.Name, r.Base, add, remove, now)
		if err != nil {
			return r, err
		}
		r.ID, _ = res.LastInsertId()
	} else {
		var old Role
		if err := tx.QueryRow(`SELECT code, name, base, builtin FROM roles WHERE id = ?`, r.ID).
			Scan(&old.Code, &old.Name, &old.Base, &old.Builtin); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return r, ErrNotFound
			}
			return r, err
		}
		if old.Code == "admin" {
			return r, invalid("admin always has every permission and can't be changed")
		}
		if old.Builtin || r.Name == "" {
			r.Name = old.Name
		}
		if len(r.Name) > 40 {
			return r, invalid("role names are up to 40 characters")
		}
		var clash int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM roles WHERE lower(name) = lower(?) AND id != ?`, r.Name, r.ID).Scan(&clash); err != nil {
			return r, err
		}
		if clash > 0 {
			return r, invalid("there is already a role called %s", r.Name)
		}
		add, remove := diff(DefaultPerms(old.Base), want)
		if _, err := tx.Exec(`UPDATE roles SET name = ?, perms_add = ?, perms_remove = ?, updated_at = ? WHERE id = ?`,
			r.Name, add, remove, now, r.ID); err != nil {
			return r, err
		}
	}
	if err := tx.Commit(); err != nil {
		return r, err
	}
	roles, err := h.ListRoles(ctx)
	if err != nil {
		return r, err
	}
	for _, x := range roles {
		if x.ID == r.ID {
			return x, nil
		}
	}
	return r, ErrNotFound
}

// DeleteRole removes a hotel-made role nobody has.
func (h *Hotel) DeleteRole(ctx context.Context, id int64) (Role, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var r Role
	err := h.db.QueryRowContext(ctx, `SELECT id, code, name, builtin FROM roles WHERE id = ?`, id).Scan(&r.ID, &r.Code, &r.Name, &r.Builtin)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	if r.Builtin {
		return r, invalid("built-in roles can't be deleted")
	}
	var n int
	if err := h.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM staff WHERE role = ?`, r.Code).Scan(&n); err != nil {
		return r, err
	}
	if n > 0 {
		return r, &Error{"bad_state", "move the " + strconv.Itoa(n) + " staff with this role to another role first"}
	}
	_, err = h.db.ExecContext(ctx, `DELETE FROM roles WHERE id = ?`, id)
	return r, err
}

// roleExists checks a role code for staff create and update.
func roleExists(q queryer, code string) (bool, error) {
	var n int
	err := q.QueryRow(`SELECT COUNT(*) FROM roles WHERE code = ?`, code).Scan(&n)
	return n > 0, err
}

// SetStaffPerms gives one person exactly the permissions in perms, stored as
// changes from their role, or (perms nil) puts them back to their role's.
func (h *Hotel) SetStaffPerms(ctx context.Context, id int64, perms []Perm) (Staff, error) {
	s, err := h.GetStaff(ctx, id)
	if err != nil {
		return s, err
	}
	if s.BaseRole() == "admin" {
		return s, invalid("admins always have every permission")
	}
	add, remove := "", ""
	if perms != nil {
		want, err := permSet(perms)
		if err != nil {
			return s, err
		}
		role := effectivePerms(s.Base, s.roleAdd, s.roleRemove, "", "")
		add, remove = diff(role, want)
	}
	h.mu.Lock()
	_, err = h.db.ExecContext(ctx, `UPDATE staff SET perms_add = ?, perms_remove = ?, updated_at = ? WHERE id = ?`,
		add, remove, ts(h.now()), id)
	h.mu.Unlock()
	if err != nil {
		return s, err
	}
	return h.GetStaff(ctx, id)
}

// PermLabel is a permission's description, for messages.
func PermLabel(p Perm) string {
	if i, ok := permByKey[p]; ok {
		return i.Label
	}
	return string(p)
}
