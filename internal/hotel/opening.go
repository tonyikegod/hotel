package hotel

// Opening balances from another system (T164): the trial balance of
// QuickBooks, Sage or an Excel sheet, saved as CSV. Reading it only shows
// what was understood; nothing is saved until the balances are sent as an
// opening journal, which must balance like any other.

import (
	"context"
	"encoding/csv"
	"strconv"
	"strings"
)

// OpeningRow is one row of the file, as it was understood.
type OpeningRow struct {
	Row     int    `json:"row"` // its place in the file, counting from 1
	Text    string `json:"text"`
	Key     string `json:"key"` // the account, "" when none matches
	Account string `json:"account"`
	Kobo    int64  `json:"kobo"`
	Problem string `json:"problem"`
}

// OpeningFile is what a trial balance file holds.
type OpeningFile struct {
	Rows       []OpeningRow `json:"rows"`
	DebitKobo  int64        `json:"debit_kobo"`
	CreditKobo int64        `json:"credit_kobo"`
	Problems   int          `json:"problems"`
}

const maxOpeningRows = 1000

// ReadOpening reads a trial balance: columns for the account's number or
// name (or both), and Debit and Credit, or one Balance or Amount column
// where credits are negative.
func (h *Hotel) ReadOpening(ctx context.Context, text string) (OpeningFile, error) {
	out := OpeningFile{Rows: []OpeningRow{}}
	text = strings.TrimPrefix(text, "\uFEFF")
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord, r.LazyQuotes, r.TrimLeadingSpace = -1, true, true
	if first, _, _ := strings.Cut(text, "\n"); strings.Count(first, "\t") > strings.Count(first, ",") {
		r.Comma = '\t'
	} else if strings.Count(first, ";") > strings.Count(first, ",") {
		r.Comma = ';'
	}
	rows, err := r.ReadAll()
	if err != nil {
		return out, invalid("that file couldn't be read. In Excel, choose Save As, then CSV")
	}
	if len(rows) > maxOpeningRows {
		return out, invalid("that file has more than %d rows: send the trial balance, not the whole ledger", maxOpeningRows)
	}
	name, code, debit, credit, amount, head := -1, -1, -1, -1, -1, -1
	for i, row := range rows {
		name, code, debit, credit, amount = -1, -1, -1, -1, -1
		for c, cell := range row {
			switch k := strings.ToLower(strings.TrimSpace(cell)); {
			case strings.Contains(k, "number") || strings.Contains(k, "code") || strings.HasSuffix(" "+strings.TrimSuffix(k, "."), " no"):
				code = c
			case strings.HasPrefix(k, "debit") || k == "dr":
				debit = c
			case strings.HasPrefix(k, "credit") || k == "cr":
				credit = c
			case strings.HasPrefix(k, "balance") || strings.HasPrefix(k, "amount"):
				amount = c
			case name < 0 && (strings.Contains(k, "account") || k == "name" || k == "description"):
				name = c
			}
		}
		if (name >= 0 || code >= 0) && (debit >= 0 && credit >= 0 || amount >= 0) {
			head = i
			break
		}
	}
	if head < 0 {
		return out, invalid("the file needs a row of headings: Account, Debit and Credit")
	}
	accounts, err := chart(h.db)
	if err != nil {
		return out, err
	}
	byName, byCode := map[string]LedgerAccount{}, map[string]LedgerAccount{}
	for _, a := range accounts {
		if _, ok := byName[strings.ToLower(a.Name)]; !ok {
			byName[strings.ToLower(a.Name)] = a
		}
		byCode[a.Code] = a
	}
	cell := func(row []string, c int) string {
		if c < 0 || c >= len(row) {
			return ""
		}
		return strings.TrimSpace(row[c])
	}
	at := map[string]int{}
	for i, row := range rows[head+1:] {
		x := OpeningRow{Row: head + 2 + i, Text: strings.TrimSpace(cell(row, code) + " " + cell(row, name))}
		if x.Text == "" || strings.HasPrefix(strings.ToLower(cell(row, name)), "total") {
			continue
		}
		var ok1, ok2 bool
		if debit >= 0 && credit >= 0 {
			var d, c int64
			d, ok1 = koboFrom(cell(row, debit))
			c, ok2 = koboFrom(cell(row, credit))
			x.Kobo = d - c
		} else {
			x.Kobo, ok1 = koboFrom(cell(row, amount))
			ok2 = true
		}
		// The name decides: another system's numbers mean other accounts.
		a, found := byName[strings.ToLower(accountName(cell(row, name)))]
		if !found && cell(row, name) == "" {
			a, found = byCode[cell(row, code)]
		}
		switch {
		case !ok1 || !ok2:
			x.Problem = "The amount isn't a number"
		case x.Kobo == 0:
			continue
		case !found:
			x.Problem = "Choose the account it belongs to"
		case earns(a.Type):
			x.Problem = "Income and costs aren't opening balances: put the profit so far in " + byKeyName(accounts, keyRetained)
		case !a.Active:
			x.Problem = a.Name + " is switched off"
		default:
			if first, twice := at[a.Key]; twice {
				x.Problem = "The same account is on row " + strconv.Itoa(first)
			}
			at[a.Key] = x.Row
			x.Key, x.Account = a.Key, a.Name
		}
		if x.Kobo > 0 {
			out.DebitKobo += x.Kobo
		} else {
			out.CreditKobo -= x.Kobo
		}
		if x.Problem != "" {
			out.Problems++
		}
		out.Rows = append(out.Rows, x)
	}
	if len(out.Rows) == 0 {
		return out, invalid("there are no balances in that file")
	}
	return out, nil
}

func byKeyName(accounts []LedgerAccount, key string) string {
	for _, a := range accounts {
		if a.Key == key {
			return a.Name
		}
	}
	return key
}

// koboFrom reads an amount as people and other systems write it: 1,234.50,
// ₦1234, (1,234.50) or -1234.5. It never goes through a float.
func koboFrom(s string) (int64, bool) {
	s = strings.NewReplacer(",", "", " ", "", "\u00a0", "", "₦", "", "NGN", "", "−", "-").Replace(s)
	if s == "" || s == "-" {
		return 0, true
	}
	neg := false
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		neg, s = true, s[1:len(s)-1]
	}
	if strings.HasPrefix(s, "-") {
		neg, s = !neg, s[1:]
	}
	whole, part, _ := strings.Cut(s, ".")
	if len(part) > 2 {
		if strings.Trim(part[2:], "0") != "" {
			return 0, false
		}
		part = part[:2]
	}
	part += strings.Repeat("0", 2-len(part))
	if whole == "" {
		whole = "0"
	}
	if len(whole) > 13 {
		return 0, false
	}
	var n int64
	for _, c := range whole + part {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int64(c-'0')
	}
	if neg {
		n = -n
	}
	return n, true
}

// OpeningHint is what this system itself says about the day the books are to
// start, to compare with the old books.
type OpeningHint struct {
	Date       string `json:"date"`
	GuestsKobo int64  `json:"guests_kobo"` // what guests owe less what they paid ahead
}

// OpeningHint works out the guest accounts at the start of date.
func (h *Hotel) OpeningHint(ctx context.Context, date string) (OpeningHint, error) {
	out := OpeningHint{Date: date}
	if date > h.Today() || len(date) != 10 || mustDate(date).IsZero() {
		return out, invalid("choose a day up to today")
	}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	p, err := h.positions(tx, []string{date}, "", date, nil)
	out.GuestsKobo = p.at[date].nets["guests"]
	return out, err
}
