package hotel

// Plain words for the Activity log (T58, T62).
//
// Every action the code records in audit_log has one plain name here, so
// staff and owners read "Cash payment" instead of "folio_payment". The
// details stay stored exactly as they were written; they are only made
// readable on the way out (dates as "Sun 13 Dec", amounts as "₦45,000",
// times as "2:57 pm", codes as words). TestEveryRecordedActionHasAPlainName
// fails if code records an action that has no name here.

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// actionNames is the plain name of each recorded action.
var actionNames = map[string]string{
	// signing in and staff
	"login":                 "Signed in",
	"login_locked":          "Sign-in locked after 5 wrong passwords",
	"login_unlocked":        "Sign-in unlocked",
	"password_changed":      "Password changed",
	"signed_out_everywhere": "Signed out on every device",
	"pin_set":               "Supervisor PIN set",
	"pin_cleared":           "Supervisor PIN removed",
	"staff_created":         "Staff member added",
	"staff_updated":         "Staff member changed",
	"staff_password_set":    "Temporary password set by the owner",
	"staff_permissions":     "Staff member's permissions changed",
	"role_saved":            "Role saved",
	"role_deleted":          "Role deleted",
	"staff_change_refused":  "Tried to give out more access than they have (refused)",
	"approval_limits":       "Supervisor approval limits changed",

	// bookings and guests
	"booking_created":       "Booking made",
	"online_booking":        "Online booking switched",
	"check_in":              "Checked in",
	"check_out":             "Checked out",
	"cancel":                "Booking cancelled",
	"no_show":               "Marked as no-show",
	"stay_changed":          "Dates or room changed",
	"transfer_received":     "Bank transfer received",
	"late_checkout":         "Late check-out allowed",
	"checkout_rules":        "Check-out time and late fee changed",
	"registration_settings": "Check-in form changed",
	"registration_saved":    "Guest ID and address saved",
	"register_printed":      "Guest register printed",
	"room_override":         "Guest let into a room not yet clean",
	"arrived":               "Guest arrived, waiting for the room",
	"group_booking":         "Group booking made",
	"group_updated":         "Group booking changed",
	"group_payment":         "Group payment taken",
	"group_check_in":        "Group checked in",
	"group_check_out":       "Group checked out",
	"guest_updated":         "Guest details changed",
	"guests_merged":         "Two guests joined into one",

	// the bill
	"folio_charge":   "Added to the bill",
	"folio_payment":  "Payment taken",
	"folio_discount": "Discount given",
	"folio_refund":   "Refund given",
	"folio_void":     "Removed from the bill",

	// rooms, cleaning, repairs, parking
	"housekeeping":    "Room status changed",
	"hk_assigned":     "Rooms given to a cleaner",
	"hk_inspected":    "Room checked by a supervisor",
	"room_note":       "Room note added",
	"room_dnd":        "Do not disturb changed",
	"room_saved":      "Room saved",
	"room_type_saved": "Room type saved",
	// T63: the booking page's photos and house rules, from the staff app
	"page_photo_added":    "Booking page photo added",
	"page_photo_labelled": "Booking page photo labelled",
	"page_photo_removed":  "Booking page photo removed",
	"page_rules_changed":  "House rules changed",
	// T190: guests' requests for help, from the staff app
	"guest_help_wrote":      "Guest answered",
	"guest_help_looking":    "Guest told we are looking into it",
	"guest_help_resolved":   "Guest's request sorted out",
	"guest_help_note":       "Private note on a guest's request",
	"guest_help_took":       "Took a guest's request",
	"guest_help_gave_back":  "Gave a guest's request back",
	"guest_help_urgent":     "Marked a guest's request urgent",
	"guest_help_not_urgent": "Guest's request no longer urgent",
	"guest_link_replaced":   "Guest's private link replaced",
	"season_saved":          "Season price saved",
	"tax_saved":             "Tax saved",
	"parking_in":            "Car parked",
	"parking_out":           "Car left",
	"fault_reported":        "Fault reported",
	"fault_assigned":        "Repair given to someone",
	"fault_done":            "Repair done",
	"fault_cancelled":       "Repair cancelled",
	"fault_out_of_order":    "Room out of order changed",

	// bar, restaurant and kitchen
	"outlet_saved":        "Bar or restaurant saved",
	"menu_saved":          "Menu item saved",
	"menu_category_saved": "Menu section saved",
	"table_saved":         "Table saved",
	"order_paid":          "Order paid",
	"order_charged":       "Order added to a room bill",
	"order_void":          "Order cancelled",
	"order_line_void":     "Item taken off an order",
	"discount_approved":   "Order discount given",
	"kitchen_status":      "Dish updated",
	"room_service":        "Room service updated",
	"kitchen_printer":     "Kitchen printer changed",
	"pos_settings":        "Bar & restaurant settings changed",

	// store
	"stock_item_saved":    "Stock item saved",
	"stock_receive":       "Delivery received",
	"stock_issue":         "Stock given out",
	"stock_count":         "Stock counted",
	"department_request":  "Asked the store",
	"department_approve":  "Store request approved",
	"department_cancel":   "Store request cancelled",
	"department_dispatch": "Store request sent out",
	"department_transfer": "Stock moved between departments",
	"department_count":    "Department stock counted",
	"department_waste":    "Stock thrown away",
	"department_receive":  "Department received stock",

	// money
	"expense_added":        "Expense added",
	"expense_voided":       "Expense removed",
	"books_exported":       "Accounts exported",
	"books_undone":         "Accounts export undone",
	"account_renamed":      "Account renamed",
	"ledger_account":       "Account added or changed",
	"ledger_rules":         "Accounting rules changed",
	"bank_added":           "Bank statement added",
	"bank_agreed":          "Bank statement agreed",
	"bank_undone":          "Bank statement undone",
	"company_account":      "Company account added or changed",
	"supplier_account":     "Supplier account added or changed",
	"company_charged":      "Bill charged to a company",
	"party_record":         "Written on a company's or supplier's account",
	"party_approved":       "Company or supplier record approved",
	"party_ended":          "Company or supplier record refused or undone",
	"party_settled":        "Payment put against bills",
	"party_unsettled":      "Payment taken back from a bill",
	"goods_ordered":        "Order to a supplier written",
	"goods_approved":       "Order to a supplier approved",
	"goods_received":       "Delivery received",
	"stock_count_signed":   "Stock count signed with its cost",
	"stock_count_approved": "Signed stock count approved",
	"stock_count_refused":  "Signed stock count refused",
	"stock_cost":           "Cost of a delivery",
	"stock_policy":         "How stock is sorted",
	"share_rule":           "How costs are shared by department",
	"payroll_written":      "Month's salaries written",
	"account_statement":    "Statement of account printed",
	"goods_ended":          "Order refused or closed",
	"equipment_saved":      "Equipment added or changed",
	"equipment_gone":       "Equipment sold or scrapped",
	"depreciation":         "Depreciation written",
	"budget_saved":         "Budget written",
	"budget_approved":      "Budget approved",
	"shift_reviewed":       "Cash difference looked at",
	"party_disputed":       "Bill disputed, or no longer",
	"journal_saved":        "Journal written",
	"journal_posted":       "Journal approved",
	"journal_sent_back":    "Journal sent back",
	"journal_discarded":    "Journal discarded",
	"journal_reversed":     "Journal reversed",
	"month_closed":         "Month closed in Accounts",
	"month_reopened":       "Month reopened in Accounts",
	"statements_printed":   "Financial statements printed",
	"invoice_created":      "Invoice made",
	"invoice_paid":         "Invoice marked paid",
	"invoice_unpaid":       "Invoice marked unpaid",
	"invoice_void":         "Invoice cancelled",
	"invoice_settings":     "Invoice settings changed",
	"day_closed":           "Day closed",
	"day_close_settings":   "Close the day settings changed",

	// room power
	"power_override":         "Power switched by hand",
	"power_automatic":        "Power back to automatic",
	"power_cleaning_done":    "Cleaning power ended",
	"power_device_saved":     "Room power switch saved",
	"power_devices_imported": "Room power switches added",
	"power_room_off":         "Room power switched off",
	"power_on":               "Room power switched on",
	"power_off":              "Room power switched off",
	"power_on_vacant_room":   "Power on in an empty room",
	"power_address_changed":  "Room power switch found at a new address",
	"tuya_login_removed":     "Tuya login removed",
	"tuya_keys_imported":     "Tuya keys added",

	// the hotel and its PC
	"profile_changed": "Hotel details changed",
	"cancel_rules":    "Cancellation rule changed",
	"backup_made":     "Backup made",
	"update":          "Hotel PC updated",
	"imported":        "Brought in from the old system",
	"data_export":     "Records downloaded",
}

// ActionName is the plain name of an action, made more exact by its details
// where that helps ("Cash payment", "Room marked out of order").
func ActionName(action, details string) string {
	switch action {
	case "folio_payment", "folio_refund", "group_payment":
		kind := map[string]string{"folio_payment": "payment", "folio_refund": "refund", "group_payment": "group payment"}[action]
		for _, w := range strings.Fields(details) {
			if m, ok := methodWords[w]; ok {
				return upperFirst(m + " " + kind)
			}
		}
	case "housekeeping":
		f := strings.Fields(details)
		if len(f) > 0 {
			if s, ok := roomStatusNames[f[0]]; ok {
				return s
			}
		}
	case "kitchen_status", "room_service":
		if s, ok := dishNames[strings.TrimSpace(details)]; ok {
			if action == "room_service" {
				return "Room service: " + strings.ToLower(s[:1]) + s[1:]
			}
			return s
		}
	case "online_booking", "room_dnd":
		on := strings.TrimSpace(details) == "true"
		name := map[string]string{"online_booking": "Online booking", "room_dnd": "Do not disturb"}[action]
		return name + map[bool]string{true: " switched on", false: " switched off"}[on]
	}
	if n, ok := actionNames[action]; ok {
		return n
	}
	// Not in the list (an old record, or a new action someone forgot to
	// name): never show the code itself.
	return upperFirst(strings.ReplaceAll(action, "_", " "))
}

// the same words as the staff app's METHODS
var methodWords = map[string]string{"cash": "cash", "pos": "POS / card", "card": "card", "transfer": "bank transfer",
	"online": "online", "paystack": "Paystack (online)", "other": "other", "room": "charged to room"}

var roomStatusNames = map[string]string{
	"clean": "Room marked ready", "dirty": "Room marked as needing cleaning", "cleaning": "Room being cleaned",
	"inspected": "Room checked by a supervisor", "out_of_order": "Room marked out of order",
}

var dishNames = map[string]string{"new": "Dish waiting", "preparing": "Dish started", "ready": "Dish ready to serve",
	"served": "Dish served", "cancelled": "Dish cancelled", "out": "Room service sent", "delivered": "Room service delivered"}

// Subjects that are only an internal number mean nothing to people, and
// some repeat what the action name already says: those are left out.
var hideSubject = map[string]bool{
	"kitchen_status": true, "room_service": true, "kitchen_printer": true, "room_note": true, "room_dnd": true,
	"parking_out": true, "staff_updated": true, "login_unlocked": true, "pin_cleared": true, "guest_updated": true,
	"guests_merged": true, "power_room_off": true, "pos_settings": true, "approval_limits": true,
	"day_close_settings": true, "invoice_settings": true, "profile_changed": true, "registration_settings": true, "cancel_rules": true,
	"tuya_login_removed": true, "tuya_keys_imported": true, "update": true, "data_export": true, "online_booking": true,
	"department_request": true, "department_approve": true, "department_cancel": true, "department_dispatch": true,
	"department_transfer": true, "department_count": true, "department_waste": true, "department_receive": true,
}

// Where a whole naira amount sits in each action's details (the number is
// in naira: the code writes kobo/100). Group 1 is the amount.
var trailingAmount = regexp.MustCompile(`(-?\d+)((?: \(approved by [^)]*\))?)$`)
var amountAt = map[string]*regexp.Regexp{
	"folio_charge": trailingAmount, "folio_payment": trailingAmount, "folio_discount": trailingAmount,
	"folio_refund": trailingAmount, "order_paid": trailingAmount, "group_payment": trailingAmount,
	"season_saved":    trailingAmount,
	"order_charged":   regexp.MustCompile(`^room \S+ (\d+)$`),
	"menu_saved":      regexp.MustCompile(`^price (\d+)`),
	"room_type_saved": regexp.MustCompile(`^rate (\d+)`),
	"fault_done":      regexp.MustCompile(`, cost (\d+)$`),
	"checkout_rules":  regexp.MustCompile(`^late fee (\d+)$`),
	"group_check_out": regexp.MustCompile(`forced with (\d+) owing`),
	"expense_added":   regexp.MustCompile(`^\S+ · \S+ · (\d+)`),
	"expense_voided":  regexp.MustCompile(`^\S+ (\d+):`),
}

var (
	isoDate   = regexp.MustCompile(`\b(\d{4}-\d{2}-\d{2})(?:T(\d{2}:\d{2})(?::\d{2}(?:\.\d+)?)?Z?)?\b`)
	clock24   = regexp.MustCompile(`\b([01]?\d|2[0-3]):([0-5]\d)\b`)
	pluralS   = regexp.MustCompile(`\b(\d+) ([A-Za-z-]+)\(s\)`)
	nairaSign = regexp.MustCompile(`₦(\d{4,})`)
	basisPts  = regexp.MustCompile(`\b(\d+)bp\b`)
	keyValue  = regexp.MustCompile(`\b([a-z]+(?:_[a-z]+)*)=(\S+)`)
	snake     = regexp.MustCompile(`\b[a-z]+(?:_[a-z]+)+\b`)
)

// words for codes that can appear in details
var codeWords = map[string]string{
	"out_of_order": "out of order", "checked_in": "in the hotel", "checked_out": "left", "no_show": "no-show",
	"in_bar_prices": "already in bar prices", "walk_in": "walk-in", "id_type": "ID type", "id_number": "ID number",
	"all_rooms": "all rooms", "room_only": "rooms only",
}

// Readable turns a details or subject text into plain words. year is the
// year the entry was written: a date in another year keeps its year.
func Readable(action, s string, year int) string {
	if s == "" {
		return ""
	}
	if re := amountAt[action]; re != nil {
		if m := re.FindStringSubmatchIndex(s); m != nil {
			n, _ := strconv.ParseInt(s[m[2]:m[3]], 10, 64)
			s = s[:m[2]] + Naira(n*100) + s[m[3]:]
		}
	}
	s = nairaSign.ReplaceAllStringFunc(s, func(m string) string {
		n, _ := strconv.ParseInt(m[len("₦"):], 10, 64)
		return Naira(n * 100)
	})
	s = isoDate.ReplaceAllStringFunc(s, func(m string) string {
		p := isoDate.FindStringSubmatch(m)
		d, err := time.Parse("2006-01-02", p[1])
		if err != nil {
			return m
		}
		out := d.Format("Mon 2 Jan")
		if d.Year() != year {
			out += d.Format(" 2006")
		}
		if p[2] != "" { // a stored moment is UTC: show it in Lagos time
			if t, err := time.Parse(time.RFC3339, p[1]+"T"+p[2]+":00Z"); err == nil {
				t = t.In(lagosLoc)
				out = t.Format("Mon 2 Jan")
				if t.Year() != year {
					out += t.Format(" 2006")
				}
				out += ", " + clock12(t)
			}
		}
		return out
	})
	s = strings.ReplaceAll(s, "→", " → ")
	s = strings.ReplaceAll(s, "  →  ", " → ")
	s = to12Hour(s)
	s = pluralS.ReplaceAllStringFunc(s, func(m string) string {
		p := pluralS.FindStringSubmatch(m)
		if p[1] == "1" {
			return m[:len(m)-len("(s)")]
		}
		return p[1] + " " + p[2] + "s"
	})
	s = basisPts.ReplaceAllStringFunc(s, func(m string) string {
		bp, _ := strconv.Atoi(strings.TrimSuffix(m, "bp"))
		return Percent(bp)
	})
	s = keyValue.ReplaceAllStringFunc(s, func(m string) string {
		p := keyValue.FindStringSubmatch(m)
		v := map[string]string{"true": "yes", "false": "no"}[p[2]]
		if v == "" {
			v = p[2]
		}
		return codeWord(p[1]) + ": " + v
	})
	s = snake.ReplaceAllStringFunc(s, codeWord)
	if action == "order_paid" || action == "expense_added" {
		f := strings.Split(s, " ")
		for i, w := range f {
			if m, ok := methodWords[w]; ok {
				f[i] = m
			}
		}
		s = strings.Join(f, " ")
	}
	return strings.Join(strings.Fields(s), " ")
}

// to12Hour turns "18:00" into "6:00 pm", leaving "2:57 pm" alone.
func to12Hour(s string) string {
	var b strings.Builder
	last := 0
	for _, m := range clock24.FindAllStringSubmatchIndex(s, -1) {
		hStart, mEnd := m[0], m[1]
		rest := strings.ToLower(strings.TrimLeft(s[mEnd:], " "))
		if strings.HasPrefix(rest, "am") || strings.HasPrefix(rest, "pm") || strings.HasPrefix(s[mEnd:], ":") ||
			hStart > 0 && (s[hStart-1] == ':' || s[hStart-1] == '.') {
			continue // already 12-hour, or part of a longer number
		}
		t, err := time.Parse("15:04", s[hStart:mEnd])
		if err != nil {
			continue
		}
		b.WriteString(s[last:hStart])
		b.WriteString(clock12(t))
		last = mEnd
	}
	return b.String() + s[last:]
}

func codeWord(c string) string {
	if w, ok := codeWords[c]; ok {
		return w
	}
	return strings.ReplaceAll(c, "_", " ")
}

func clock12(t time.Time) string { return strings.ToLower(t.Format("3:04 pm")) }

// Naira formats kobo for people: ₦45,000, or ₦12,345.50 when there are kobo.
func Naira(kobo int64) string {
	sign := ""
	if kobo < 0 {
		sign, kobo = "-", -kobo
	}
	whole := strconv.FormatInt(kobo/100, 10)
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	if k := kobo % 100; k != 0 {
		whole += "." + strconv.FormatInt(100+k, 10)[1:]
	}
	return sign + "₦" + whole
}

// Percent formats basis points: 750 → "7.5%".
func Percent(bp int) string {
	s := strconv.FormatFloat(float64(bp)/100, 'f', -1, 64)
	return s + "%"
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// MarshalJSON adds the plain words to every Activity log entry the staff
// app, owner dashboard and admin console receive, next to the stored
// values (which stay as they are, for anyone who reads them already).
func (e AuditEntry) MarshalJSON() ([]byte, error) {
	type stored AuditEntry
	year := 0 // unknown: every date keeps its year
	if t, err := time.Parse(time.RFC3339, e.CreatedAt); err == nil {
		year = t.In(lagosLoc).Year()
	}
	subject := ""
	if !hideSubject[e.Action] {
		subject = Readable("", e.Subject, year) // amounts are only ever in the details
	}
	return json.Marshal(struct {
		stored
		What        string `json:"what"`
		SubjectText string `json:"subject_text"`
		Text        string `json:"text"`
	}{stored(e), ActionName(e.Action, e.Details), subject, Readable(e.Action, plainDetails(e.Action, e.Details), year)})
}

// plainDetails drops what the plain name already says, and parts that are
// only internal numbers.
func plainDetails(action, d string) string {
	switch action {
	case "housekeeping":
		if f := strings.Fields(d); len(f) > 0 {
			if _, ok := roomStatusNames[f[0]]; ok {
				return strings.TrimSpace(strings.TrimPrefix(d, f[0]))
			}
		}
	case "kitchen_status", "room_service", "online_booking", "room_dnd":
		return ""
	case "folio_payment", "folio_refund", "group_payment":
		// the method is in the name ("Cash payment"): take the last method word out
		f := strings.Split(d, " ")
		for i := len(f) - 1; i >= 0; i-- {
			if _, ok := methodWords[f[i]]; ok {
				return strings.Join(append(f[:i:i], f[i+1:]...), " ")
			}
		}
	case "folio_void":
		// "line 12: reason" → "reason"
		if i := strings.Index(d, ": "); strings.HasPrefix(d, "line ") && i > 0 {
			return d[i+2:]
		}
	case "fault_reported":
		// "high: AC not cooling (room out of order)" → "AC not cooling (room out of order) · urgent"
		if i := strings.Index(d, ": "); i > 0 {
			if _, ok := priorities[d[:i]]; ok {
				if d[:i] == "urgent" || d[:i] == "high" {
					return d[i+2:] + " · " + d[:i] + " priority"
				}
				return d[i+2:]
			}
		}
	case "hk_assigned":
		// "2026-12-14 to Bisi Ade" → "to Bisi Ade for 2026-12-14"
		if i := strings.Index(d, " to "); i == len("2006-01-02") {
			return "to " + d[i+4:] + " for " + d[:i]
		}
	case "expense_added":
		// "2026-12-14 cash 45000 Diesel" → "2026-12-14 · cash · 45000 · Diesel"
		if f := strings.SplitN(d, " ", 4); len(f) >= 3 {
			return strings.Join(f, " · ")
		}
	case "guests_merged":
		// "guest 5 merged in, 2 booking(s) moved" → "2 booking(s) moved"
		if i := strings.Index(d, " merged in, "); strings.HasPrefix(d, "guest ") && i > 0 {
			return d[i+len(" merged in, "):]
		}
	}
	if strings.HasPrefix(action, "department_") {
		// "1 to 2 · 10.000 · Soap note" → "10 Soap note"
		if p := strings.SplitN(d, " · ", 3); len(p) == 3 {
			q, err := strconv.ParseFloat(p[1], 64)
			if err == nil {
				return strconv.FormatFloat(q, 'f', -1, 64) + " " + p[2]
			}
		}
	}
	return d
}
