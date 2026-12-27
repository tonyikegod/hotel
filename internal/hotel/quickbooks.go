package hotel

// Files QuickBooks can import (T133).
//
// QuickBooks Online takes two spreadsheets: the chart of accounts, then the
// journal entries. It refuses files of 1,000 rows or more, so a long period
// is cut into several, never in the middle of a journal. QuickBooks Desktop
// takes one IIF file (tab-separated) with both.
//
// Guests' names are left out: entries carry the booking code and the room.

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"strings"
)

const (
	qboMaxRows  = 900        // Intuit's limit is under 1,000 rows...
	qboMaxBytes = 300 * 1000 // ...and 350 KB
)

// QuickBooksFile builds an export's file: a zip, with a note on importing it.
func (h *Hotel) QuickBooksFile(ctx context.Context, id int64) (name string, data []byte, err error) {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return "", nil, err
	}
	defer tx.Rollback()
	x, err := h.accountingExport(tx, id)
	if err != nil {
		return "", nil, err
	}
	if x.Undone {
		return "", nil, &Error{"bad_state", "that export was undone: export the days again"}
	}
	accounts, err := chart(tx)
	if err != nil {
		return "", nil, err
	}
	var list []JournalEntry
	switch {
	case x.Correction:
		today := h.localDate(x.CreatedAt)
		for _, d := range x.nets.days() {
			memo := "Correction to " + plainDay(d)
			list = append(list, JournalEntry{No: fmt.Sprintf("C%s-%d", shortDay(d), x.ID), Date: today, Memo: memo,
				Lines: dayLines(x.nets[d], accounts, memo)})
		}
	case x.Detail == "day":
		for _, d := range x.nets.days() {
			memo := "Hotel day " + plainDay(d)
			list = append(list, JournalEntry{No: "HMS-" + shortDay(d), Date: d, Memo: memo, Lines: dayLines(x.nets[d], accounts, memo)})
		}
	default:
		if list, err = h.books(tx, x.From, x.To); err != nil {
			return "", nil, err
		}
		// The entries aren't stored. If one changed, this file would no
		// longer be what the export says was sent.
		if !sameNets(netsOf(list), x.nets) {
			return "", nil, &Error{"bad_state", "Some of these days have changed since this export. If you already imported it, " +
				"export the correction. If not, undo this export and export the days again."}
		}
		named(list, accounts)
	}
	kept := list[:0]
	used := map[string]bool{}
	for _, e := range list {
		if len(e.Lines) == 0 { // accounts sharing a name can cancel out
			continue
		}
		kept = append(kept, e)
		for _, l := range e.Lines {
			used[strings.ToLower(l.Account)] = true
		}
	}
	list = kept
	var mine []LedgerAccount // each name once
	for _, a := range accounts {
		if k := strings.ToLower(a.Name); used[k] {
			used[k] = false
			mine = append(mine, a)
		}
	}

	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	put := func(name string, body []byte) {
		if err != nil {
			return
		}
		w, e := z.Create(name)
		if e == nil {
			_, e = w.Write(body)
		}
		err = e
	}
	if x.Format == "desktop" {
		put("quickbooks-desktop.iif", iifFile(mine, list, x.DateStyle))
		put("READ ME FIRST.txt", []byte(crlfText(desktopHelp)))
	} else {
		put("1 Chart of accounts.csv", qboAccounts(mine))
		parts := qboJournals(list, x.DateStyle)
		for i, p := range parts {
			n := "2 Journal entries.csv"
			if len(parts) > 1 {
				n = fmt.Sprintf("2 Journal entries, part %d of %d.csv", i+1, len(parts))
			}
			put(n, p)
		}
		put("READ ME FIRST.txt", []byte(crlfText(fmt.Sprintf(onlineHelp, map[string]string{"dmy": "day/month/year", "mdy": "month/day/year"}[x.DateStyle]))))
	}
	if err != nil {
		return "", nil, err
	}
	if err := z.Close(); err != nil {
		return "", nil, err
	}
	name = "QuickBooks " + x.From + " to " + addDays(x.To, -1)
	if x.Correction {
		name = fmt.Sprintf("QuickBooks correction %d", x.ID)
	}
	return name + ".zip", buf.Bytes(), nil
}

func crlfText(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }

func qbDate(d, style string) string {
	if style == "mdy" {
		return d[5:7] + "/" + d[8:10] + "/" + d[:4]
	}
	return d[8:10] + "/" + d[5:7] + "/" + d[:4]
}

// plainKobo writes kobo as naira with two decimals, for amounts of 0 or more.
func plainKobo(k int64) string { return fmt.Sprintf("%d.%02d", k/100, k%100) }

// qbText tidies a description for either QuickBooks.
func qbText(s string) string {
	s = strings.NewReplacer("₦", "N", `"`, "'", "–", "-", "—", "-", "’", "'", "‘", "'", "“", "'", "”", "'", "…", "...").Replace(s)
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > 200 {
		r = r[:200]
	}
	return string(r)
}

func csvBytes(rows [][]string) []byte {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	w.UseCRLF = true
	w.WriteAll(rows)
	return b.Bytes()
}

// qboTypes are the account types as QuickBooks Online outside the US names
// them, each with a detail type.
var qboTypes = map[string][2]string{
	AccMoney:     {"Cash and cash equivalents", "Cash on hand"},
	AccAsset:     {"Current assets", "Other current assets"},
	AccLiability: {"Current liabilities", "Other current liabilities"},
	AccIncome:    {"Income", "Service/Fee Income"},
	AccExpense:   {"Expenses", "Other Miscellaneous Service Cost"},

	AccFixed:        {"Fixed assets", "Other fixed assets"},
	AccLoan:         {"Non-current liabilities", "Other non-current liabilities"},
	AccEquity:       {"Owner's equity", "Owner's equity"},
	AccCost:         {"Cost of sales", "Other costs of sales"},
	AccOtherIncome:  {"Other income", "Other miscellaneous income"},
	AccOtherExpense: {"Other expense", "Other expense"},
}

func qboAccounts(accounts []LedgerAccount) []byte {
	rows := [][]string{{"Account Number", "Account Name", "Type", "Detail Type"}}
	for _, a := range accounts {
		t := qboTypes[a.Type]
		rows = append(rows, []string{a.Code, a.Name, t[0], t[1]})
	}
	return csvBytes(rows)
}

func qboJournals(list []JournalEntry, style string) [][]byte {
	head := []string{"Journal No.", "Journal Date", "Account Name", "Debits", "Credits", "Description"}
	var out [][]byte
	rows, size := [][]string{head}, 0
	flush := func() {
		if len(rows) > 1 {
			out = append(out, csvBytes(rows))
		}
		rows, size = [][]string{head}, 0
	}
	for _, e := range list {
		var mine [][]string
		n := 0
		for _, l := range e.Lines {
			row := []string{e.No, qbDate(e.Date, style), l.Account, "", "", sheetText(qbText(l.Memo))}
			if l.Kobo > 0 {
				row[3] = plainKobo(l.Kobo)
			} else {
				row[4] = plainKobo(-l.Kobo)
			}
			for _, c := range row {
				n += len(c) + 3
			}
			mine = append(mine, row)
		}
		if len(rows)+len(mine) > qboMaxRows || size+n > qboMaxBytes {
			flush()
		}
		rows, size = append(rows, mine...), size+n
	}
	flush()
	return out
}

var iifTypes = map[string]string{AccMoney: "BANK", AccAsset: "OCASSET", AccLiability: "OCLIAB", AccIncome: "INC", AccExpense: "EXP",
	AccFixed: "FIXASSET", AccLoan: "LTLIAB", AccEquity: "EQUITY", AccCost: "COGS", AccOtherIncome: "EXINC", AccOtherExpense: "EXEXP"}

// iifNames shortens account names to the 31 letters Desktop allows, keeping
// them apart.
func iifNames(accounts []LedgerAccount) map[string]string {
	out, taken := map[string]string{}, map[string]bool{}
	for _, a := range accounts {
		full := iifText(a.Name)
		name := strings.TrimSpace(full[:min(len(full), 31)])
		for n := 2; taken[strings.ToLower(name)]; n++ {
			end := fmt.Sprintf(" %d", n)
			name = strings.TrimSpace(full[:min(len(full), 31-len(end))]) + end
		}
		taken[strings.ToLower(name)] = true
		out[strings.ToLower(a.Name)] = name
	}
	return out
}

// iifText is qbText in plain English letters, all an IIF file is sure to hold.
func iifText(s string) string {
	return strings.Map(func(r rune) rune {
		if r > 126 {
			return '?'
		}
		return r
	}, qbText(s))
}

// iifFile writes the accounts, then each journal: its first line is TRNS,
// the others SPL, debits positive and credits negative.
func iifFile(accounts []LedgerAccount, list []JournalEntry, style string) []byte {
	var b strings.Builder
	line := func(cells ...string) { b.WriteString(strings.Join(cells, "\t") + "\r\n") }
	names := iifNames(accounts)
	line("!ACCNT", "NAME", "ACCNTTYPE", "DESC", "ACCNUM")
	for _, a := range accounts {
		line("ACCNT", names[strings.ToLower(a.Name)], iifTypes[a.Type], iifText(a.Use), a.Code)
	}
	line("!TRNS", "TRNSTYPE", "DATE", "ACCNT", "AMOUNT", "DOCNUM", "MEMO")
	line("!SPL", "TRNSTYPE", "DATE", "ACCNT", "AMOUNT", "DOCNUM", "MEMO")
	line("!ENDTRNS")
	for _, e := range list {
		for i, l := range e.Lines {
			tag := "SPL"
			if i == 0 {
				tag = "TRNS"
			}
			amount := plainKobo(abs64(l.Kobo))
			if l.Kobo < 0 {
				amount = "-" + amount
			}
			line(tag, "GENERAL JOURNAL", qbDate(e.Date, style), names[strings.ToLower(l.Account)], amount, e.No, iifText(l.Memo))
		}
		line("ENDTRNS")
	}
	return []byte(b.String())
}

const onlineHelp = `HOW TO IMPORT THESE FILES INTO QUICKBOOKS ONLINE

Try it on a copy or a test company first, and have your accountant check the
first import.

1. Turn account numbers off while you import (Settings, Account and settings,
   Advanced, Chart of accounts). You can turn them on again afterwards.
2. Settings, Import data, Chart of accounts: choose "1 Chart of accounts.csv".
   Leave out accounts you already have. If QuickBooks marks a type or detail
   type, pick the nearest one from its list. The name must stay the same.
3. + New, Journal entry, Import: choose "2 Journal entries.csv". If there are
   several parts, import every one of them, once each.
   The dates are %s: choose the same in QuickBooks.
4. Compare QuickBooks' trial balance for these days with the hotel's
   (Accounts, Trial balance).

Already have your own account names? In the hotel system, Accounts, Account
names, type the names exactly as they are in QuickBooks, then export.

Import each file only once. The hotel system won't export the same days twice.
If a bill or an expense changes later, it offers a correction file.

Journals posted in the hotel system (money moved, equipment, loans) are in
these files. Opening balances are not: enter them in QuickBooks once. Stock
counts as a cost when it is recorded as an expense.
`

const desktopHelp = `HOW TO IMPORT THIS FILE INTO QUICKBOOKS DESKTOP

1. Back up your company file first (File, Back Up Company). An import can't be
   undone in one step. Have your accountant check the first import.
2. File, Utilities, Import, IIF Files: choose "quickbooks-desktop.iif". It adds
   the accounts it needs and one journal entry for each entry in the file.
3. Compare QuickBooks' trial balance for these days with the hotel's
   (Accounts, Trial balance).

The dates must be written the way this computer writes them. If they come out
wrong, restore the backup, undo the export in the hotel system and choose the
other way of writing dates.

Already have your own account names? In the hotel system, Accounts, Account
names, type the names exactly as they are in QuickBooks, then export.

Import this file only once. The hotel system won't export the same days twice.
If a bill or an expense changes later, it offers a correction file.

Journals posted in the hotel system (money moved, equipment, loans) are in
this file. Opening balances are not: enter them in QuickBooks once. Stock
counts as a cost when it is recorded as an expense.
`
