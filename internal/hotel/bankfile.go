package hotel

// Reading a bank's statement (T200): a CSV file with a row of headings. Banks
// name and order their columns differently, so the headings decide. What
// can't be read is said, row by row; nothing is guessed.

import (
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxBankFile = 2 << 20
	maxBankRows = 5000
)

// BankLine is one row of a bank statement. Money in is more than 0.
type BankLine struct {
	ID        int64  `json:"id,omitempty"`
	N         int    `json:"n"`
	Date      string `json:"date"`
	Reference string `json:"reference"`
	Details   string `json:"details"`
	Kobo      int64  `json:"kobo"`
}

// BankRowError is a row that couldn't be read.
type BankRowError struct {
	N       int    `json:"n"`
	Problem string `json:"problem"`
}

// BankFile is what a statement file holds.
type BankFile struct {
	Lines    []BankLine     `json:"lines"`
	Errors   []BankRowError `json:"errors"` // the first 50
	Bad      int            `json:"bad"`    // all of them
	InKobo   int64          `json:"in_kobo"`
	OutKobo  int64          `json:"out_kobo"`
	From     string         `json:"from"` // the first and last day with a row
	Upto     string         `json:"upto"`
	Repeats  int            `json:"repeats"` // rows the same as another: the bank may have sent two alike
	Balances bool           `json:"balances"`
	// With a balance column that adds up, the balances before the first row
	// and after the last.
	OpeningKobo int64 `json:"opening_kobo"`
	ClosingKobo int64 `json:"closing_kobo"`

	digest string
}

type bankColumns struct{ date, ref, details, debit, credit, amount, balance, currency int }

// headings finds the columns of a row of headings, or false.
func headings(row []string) (c bankColumns, ok bool) {
	c = bankColumns{-1, -1, -1, -1, -1, -1, -1, -1}
	ambiguous := false
	valued := -1 // the day interest counts from: only when there is no other date
	set := func(at *int, i int) {
		if *at >= 0 {
			ambiguous = true
		}
		*at = i
	}
	for i, cell := range row {
		k := strings.ToLower(strings.Join(strings.FieldsFunc(cell, func(r rune) bool {
			return r == ' ' || r == '.' || r == '_' || r == '/' || r == '(' || r == ')' || r == '\u00a0'
		}), " "))
		has := func(words ...string) bool {
			for _, w := range words {
				if strings.Contains(k, w) {
					return true
				}
			}
			return false
		}
		switch {
		case has("value date"):
			set(&valued, i)
		case has("date"):
			set(&c.date, i)
		case has("balance"):
			set(&c.balance, i)
		case has("currency"):
			set(&c.currency, i)
		case has("debit", "withdraw", "money out", "paid out") || k == "dr":
			set(&c.debit, i)
		case has("credit", "deposit", "lodg", "money in", "paid in") || k == "cr":
			set(&c.credit, i)
		case has("amount"):
			set(&c.amount, i)
		case has("ref", "session id", "transaction id"):
			set(&c.ref, i)
		case has("narration", "description", "details", "remark", "particular", "memo"):
			set(&c.details, i)
		}
	}
	if c.date < 0 {
		c.date = valued
	}
	signed := c.amount >= 0 && c.debit < 0 && c.credit < 0
	split := c.debit >= 0 && c.credit >= 0 && c.amount < 0
	return c, !ambiguous && c.date >= 0 && (signed || split)
}

// bankDates are the ways a date may be written: the day before the month,
// as banks here do.
var bankDates = []string{"2006-01-02", "2/1/2006", "2-1-2006", "2.1.2006", "2-Jan-2006", "2 Jan 2006", "2-Jan-06", "2 Jan 06", "2 January 2006", "2/1/06", "2006/01/02"}

// A time of day after the date: 31/12/2026 14:05, 2026-12-31T14:05:00.
var afterDate = regexp.MustCompile(`[T ]\d{1,2}:\d{2}.*$`)

func bankDate(s string) (string, bool) {
	s = strings.TrimSpace(afterDate.ReplaceAllString(s, ""))
	for _, layout := range bankDates {
		if d, err := time.Parse(layout, s); err == nil && d.Year() >= 2000 && d.Year() < 2100 {
			return d.Format(dateLayout), true
		}
	}
	return "", false
}

// ReadBankFile reads a statement. It saves nothing.
func ReadBankFile(text string) (BankFile, error) {
	out := BankFile{Lines: []BankLine{}, Errors: []BankRowError{}}
	if len(text) > maxBankFile {
		return out, invalid("that file is too large. Ask the bank for one month at a time")
	}
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return out, invalid("that file isn't plain text. In Excel, choose Save As, then CSV UTF-8")
	}
	sum := sha256.Sum256([]byte(text))
	out.digest = hex.EncodeToString(sum[:])
	text = strings.TrimPrefix(text, "\uFEFF")
	// Limit the number of fields before encoding/csv allocates its record
	// index. A 2 MB line consisting of separators otherwise expands greatly.
	for line := range strings.SplitSeq(text, "\n") {
		if strings.Count(line, ",")+strings.Count(line, ";")+strings.Count(line, "\t") > 1024 {
			return out, invalid("too many columns on one statement line")
		}
	}
	var reader *csv.Reader
	var col bankColumns
	var width, head int
	for _, sep := range []rune{',', ';', '\t'} {
		r := csv.NewReader(strings.NewReader(text))
		r.Comma, r.FieldsPerRecord, r.TrimLeadingSpace = sep, -1, true
		for i := 0; i < 40; i++ {
			row, err := r.Read()
			if err != nil {
				break
			}
			if c, ok := headings(row); ok {
				if reader != nil {
					return out, invalid("more than one statement format fits the file")
				}
				reader, col, width, head = r, c, len(row), i
				break
			}
		}
	}
	if reader == nil {
		return out, invalid("check the headings: use Date and either Debit and Credit or one Amount column")
	}
	balances := []int64{}
	type identity struct {
		date, ref, details string
		kobo               int64
	}
	seen := map[identity]bool{}
	bad := func(n int, format string, args ...any) {
		if out.Bad++; len(out.Errors) < 50 {
			out.Errors = append(out.Errors, BankRowError{n, fmt.Sprintf(format, args...)})
		}
	}
	for i := 0; ; i++ {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return BankFile{}, invalid("check the quotation marks on statement row %d", head+2+i)
		}
		if i >= maxBankRows {
			return BankFile{}, invalid("that file has more than %d rows. Ask the bank for a shorter period", maxBankRows)
		}
		cell := func(c int) string {
			if c < 0 || c >= len(row) {
				return ""
			}
			return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
				if r < ' ' || r == 0x7f {
					return ' '
				}
				return r
			}, row[c])), " ")
		}
		l := BankLine{N: head + 2 + i, Reference: letterLimit(cell(col.ref), 100), Details: letterLimit(cell(col.details), 300)}
		in, ok1 := bankKobo(cell(col.credit))
		away, ok2 := bankKobo(cell(col.debit))
		if col.debit < 0 || col.credit < 0 {
			away = 0
			in, ok1 = bankKobo(cell(col.amount))
			ok2 = true
		}
		date, dated := bankDate(cell(col.date))
		if !dated {
			// Totals, page numbers and the opening balance carry no date.
			if in != 0 || away != 0 || !ok1 || !ok2 {
				switch strings.ToLower(cell(col.date)) {
				case "total", "totals", "opening balance", "closing balance":
				default:
					bad(l.N, "the date can't be read: write the day first, as in 31/12/2026")
				}
			}
			continue
		}
		if len(row) != width {
			bad(l.N, "the column count differs from the headings. Quote amounts containing commas")
			continue
		}
		if cur := strings.ToUpper(cell(col.currency)); cur != "" && cur != "NGN" && cur != "NAIRA" && cur != "₦" {
			bad(l.N, "this row is in %s: only naira accounts can be checked", letterLimit(cur, 10))
			continue
		}
		if !ok1 || !ok2 {
			bad(l.N, "the amount can't be read")
			continue
		}
		if in != 0 && away != 0 {
			bad(l.N, "money in and money out are both filled in")
			continue
		}
		if col.debit >= 0 && col.credit >= 0 {
			away = abs64(away) // some banks print money out with a minus
			if in < 0 {
				in, away = 0, -in
			}
		}
		l.Date, l.Kobo = date, in-away
		if l.Kobo == 0 {
			continue // an opening balance row
		}
		if abs64(l.Kobo) > maxLineKobo {
			bad(l.N, "the amount is too large; check the number")
			continue
		}
		if col.balance >= 0 {
			value := cell(col.balance)
			b, ok := bankKobo(value)
			if !ok || value == "" || value == "-" {
				bad(l.N, "the balance is missing or cannot be read")
				continue
			}
			balances = append(balances, b)
		}
		key := identity{l.Date, strings.ToLower(l.Reference), strings.ToLower(l.Details), l.Kobo}
		if seen[key] {
			out.Repeats++
		}
		seen[key] = true
		if l.Kobo > 0 {
			out.InKobo += l.Kobo
		} else {
			out.OutKobo -= l.Kobo
		}
		if out.From == "" || date < out.From {
			out.From = date
		}
		out.Upto = max(out.Upto, date)
		out.Lines = append(out.Lines, l)
	}
	if len(out.Lines) == 0 && out.Bad == 0 {
		return out, invalid("the file has no movements in it")
	}
	if n := len(balances); n > 0 && n == len(out.Lines) && out.Bad == 0 {
		runs := func(at func(i int) int) bool { // each balance is the one before it and the movement
			for i := 1; i < n; i++ {
				if balances[at(i)] != balances[at(i-1)]+out.Lines[at(i)].Kobo {
					return false
				}
			}
			return true
		}
		down, up := func(i int) int { return i }, func(i int) int { return n - 1 - i }
		for _, at := range []func(int) int{down, up} { // oldest first, or newest first
			if runs(at) {
				out.Balances = true
				out.OpeningKobo, out.ClosingKobo = balances[at(0)]-out.Lines[at(0)].Kobo, balances[at(n-1)]
				break
			}
		}
		if !out.Balances {
			bad(0, "the balance column doesn't follow from the movements: a row may be missing")
		}
	}
	return out, nil
}

// Thousands may be marked, but only in threes: 1500,00 is ₦1,500 to one bank
// and ₦150,000 to another, so it isn't read at all.
var oddCommas = regexp.MustCompile(`,\d{0,2}(\D|$)|,\d{4}|\.\d*,`)

func bankKobo(s string) (int64, bool) {
	if s != "" && s != "-" && !strings.ContainsAny(s, "0123456789") {
		return 0, false
	}
	if oddCommas.MatchString(s) {
		return 0, false
	}
	return koboFrom(s)
}

// letterLimit keeps at most n letters, never half of one.
func letterLimit(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
