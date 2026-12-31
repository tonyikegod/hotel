package hotel

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// Actions built at run time, with every ending the code can add. A new
// kind of dynamic action fails the test below until it is listed here and
// each result has a plain name.
var dynamicActions = map[string][]string{
	`"folio_" + l.Kind`:                    {"folio_charge", "folio_payment", "folio_discount", "folio_refund"},
	`"guest_help_" + in.Do`:                {"guest_help_wrote", "guest_help_looking", "guest_help_resolved", "guest_help_note", "guest_help_took", "guest_help_gave_back", "guest_help_urgent", "guest_help_not_urgent"}, // T190; the VPS refuses anything else
	`"invoice_" + req.Status`:              {"invoice_paid", "invoice_unpaid", "invoice_void"},
	`p.Kind + "_account"`:                  {"company_account", "supplier_account"},
	`"power_" + state`:                     {"power_on", "power_off"},
	`"stock_count_" + v.Status`:            {"stock_count_approved", "stock_count_refused"},
	`"stock_" + req.Kind`:                  {"stock_receive", "stock_issue", "stock_count"},
	`strings.ReplaceAll(action, "-", "_")`: {"check_in", "check_out", "cancel", "no_show"},
	`"department_" + action.Kind`: {"department_request", "department_approve", "department_cancel",
		"department_dispatch", "department_transfer", "department_count", "department_waste"},
	`action`: nil, // inside record() itself: it passes on what its callers give it
}

// Every action the code records in the Activity log has a plain name
// (T58): nobody should ever read "folio_payment" or "out_of_order".
func TestEveryRecordedActionHasAPlainName(t *testing.T) {
	fset := token.NewFileSet()
	found := 0
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 3 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "record" && sel.Sel.Name != "Audit") {
				return true
			}
			at := fset.Position(call.Pos())
			var names []string
			switch a := call.Args[2].(type) {
			case *ast.BasicLit:
				names = []string{strings.Trim(a.Value, "`\"")}
			default:
				var b strings.Builder
				printer.Fprint(&b, fset, a)
				list, ok := dynamicActions[b.String()]
				if !ok {
					t.Errorf("%s: action %s is built at run time: list its endings in dynamicActions", at, b.String())
				}
				names = list
			}
			for _, name := range names {
				found++
				if _, ok := actionNames[name]; !ok {
					t.Errorf("%s: action %q has no plain name in actionNames (internal/hotel/actions.go)", at, name)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found < 80 {
		t.Fatalf("found only %d recorded actions; is the search looking in the right place?", found)
	}
}

func TestActivityLogReadsPlainly(t *testing.T) {
	for _, c := range []struct {
		action, subject, details string
		what, subj, text         string
	}{
		{"folio_payment", "BK-4K2P", "Card cash 45000", "Cash payment", "BK-4K2P", "Card ₦45,000"},
		{"folio_payment", "BK-4K2P", "Card pos 15000 (approved by Ngozi)", "POS / card payment", "BK-4K2P", "Card ₦15,000 (approved by Ngozi)"},
		{"folio_charge", "BK-4K2P", "Laundry  4500", "Added to the bill", "BK-4K2P", "Laundry ₦4,500"},
		{"housekeeping", "room 204", "out_of_order AC repair", "Room marked out of order", "room 204", "AC repair"},
		{"housekeeping", "room 106", "dirty ", "Room marked as needing cleaning", "room 106", ""},
		{"booking_created", "BK-4K2P", "Ada Obi room 101 2026-12-13→2026-12-14", "Booking made", "BK-4K2P", "Ada Obi room 101 Sun 13 Dec → Mon 14 Dec"},
		{"register_printed", "2025-12-01→2026-12-14", "", "Guest register printed", "Mon 1 Dec 2025 → Mon 14 Dec", ""},
		{"day_closed", "2026-12-13", "1 no-show(s) (BK-1), 0 not arrived left open, 2 overstay(s)", "Day closed", "Sun 13 Dec",
			"1 no-show (BK-1), 0 not arrived left open, 2 overstays"},
		{"day_close_settings", "close the day", "automatic close at 23:00", "Close the day settings changed", "", "automatic close at 11:00 pm"},
		{"checkout_rules", "check-out 12:00", "late fee 500000", "Check-out time and late fee changed", "check-out 12:00 pm", "late fee ₦500,000"},
		{"tax_saved", "VAT", "750bp all in_bar_prices=true from=2026-01-01 active=true", "Tax saved", "VAT",
			"7.5% all already in bar prices: yes from: Thu 1 Jan active: yes"},
		{"expense_added", "Fuel", "2026-12-14 cash 45000 Diesel for generator", "Expense added", "Fuel", "Mon 14 Dec · cash · ₦45,000 · Diesel for generator"},
		{"fault_reported", "Room 204", "high: AC not cooling (room out of order)", "Fault reported", "Room 204", "AC not cooling (room out of order) · high priority"},
		{"fault_reported", "Kitchen", "normal: Gas cooker knob broken", "Fault reported", "Kitchen", "Gas cooker knob broken"},
		{"hk_assigned", "rooms 106, 107", "2026-12-14 to Bisi Ade", "Rooms given to a cleaner", "rooms 106, 107", "to Bisi Ade for Mon 14 Dec"},
		{"order_charged", "OR-1", "room 101 2500", "Order added to a room bill", "OR-1", "room 101 ₦2,500"},
		{"order_paid", "OR-2", "Pool bar pos 2200", "Order paid", "OR-2", "Pool bar POS / card ₦2,200"},
		{"discount_approved", "OR-3", "₦12000 (approved by Ngozi)", "Order discount given", "OR-3", "₦12,000 (approved by Ngozi)"},
		{"kitchen_status", "42", "ready", "Dish ready to serve", "", ""},
		{"online_booking", "", "false", "Online booking switched off", "", ""},
		{"room_dnd", "7", "true", "Do not disturb switched on", "", ""},
		{"department_request", "item 3 request 0", "1 to 2 · 10.000 · Soap For housekeeping", "Asked the store", "", "10 Soap For housekeeping"},
		{"folio_void", "BK-4K2P", "line 12: wrong room (approved by Ngozi)", "Removed from the bill", "BK-4K2P", "wrong room (approved by Ngozi)"},
		{"guests_merged", "guest 5", "guest 9 merged in, 2 booking(s) moved", "Two guests joined into one", "", "2 bookings moved"},
		{"something_new", "x", "a_b", "Something new", "x", "a b"},
	} {
		b, err := json.Marshal(AuditEntry{ID: 1, StaffName: "Amaka", Action: c.action, Subject: c.subject, Details: c.details,
			CreatedAt: "2026-12-14T13:57:00Z"})
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		json.Unmarshal(b, &got)
		if got["what"] != c.what || got["subject_text"] != c.subj || got["text"] != c.text {
			t.Errorf("%s %q %q:\n got  %q | %q | %q\n want %q | %q | %q", c.action, c.subject, c.details,
				got["what"], got["subject_text"], got["text"], c.what, c.subj, c.text)
		}
		// the stored values are still there, unchanged, for anyone who reads them
		if got["action"] != c.action || got["details"] != c.details || got["staff_name"] != "Amaka" {
			t.Errorf("stored fields changed: %s", b)
		}
	}
}

func TestNairaAndPercent(t *testing.T) {
	for k, want := range map[int64]string{0: "₦0", 4500000: "₦45,000", 1234550: "₦12,345.50", -50000: "-₦500", 100000000000: "₦1,000,000,000"} {
		if got := Naira(k); got != want {
			t.Errorf("Naira(%d) = %q, want %q", k, got, want)
		}
	}
	for bp, want := range map[int]string{750: "7.5%", 500: "5%", 1: "0.01%"} {
		if got := Percent(bp); got != want {
			t.Errorf("Percent(%d) = %q, want %q", bp, got, want)
		}
	}
}
