package hotel

// A month's salaries in the books, by department (T227). The hotel works the
// pay out itself, or its accountant does: this only writes the totals. It
// knows no tax, pension or housing fund rate and checks none, and it keeps no
// person's name or pay.

import (
	"context"
	"database/sql"
	"encoding/csv"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"
)

// PayrollLine is a department's salaries in one month.
type PayrollLine struct {
	Centre       string `json:"centre"`
	Name         string `json:"name"`
	People       int    `json:"people"`
	GrossKobo    int64  `json:"gross_kobo"`
	PayeKobo     int64  `json:"paye_kobo"`
	PensionKobo  int64  `json:"pension_kobo"` // kept back from staff
	NhfKobo      int64  `json:"nhf_kobo"`
	AdvanceKobo  int64  `json:"advance_kobo"`  // salary paid ahead, taken back
	EmployerKobo int64  `json:"employer_kobo"` // the hotel's own pension share
	NetKobo      int64  `json:"net_kobo"`
}

// Payroll is one month.
type Payroll struct {
	Month   string        `json:"month"`
	Lines   []PayrollLine `json:"lines"`
	Total   PayrollLine   `json:"total"`
	Journal *Journal      `json:"journal"`
	// AlreadyKobo is what the books already have as salaries that month from
	// somewhere else: written again, they would count twice.
	AlreadyKobo int64    `json:"already_kobo"`
	Centres     []Centre `json:"centres"`
}

const payGross, payEmployer = "exp:salaries", "exp:employer pension"

func (t *PayrollLine) plus(l PayrollLine) {
	t.People += l.People
	t.GrossKobo += l.GrossKobo
	t.PayeKobo += l.PayeKobo
	t.PensionKobo += l.PensionKobo
	t.NhfKobo += l.NhfKobo
	t.AdvanceKobo += l.AdvanceKobo
	t.EmployerKobo += l.EmployerKobo
	t.NetKobo += l.NetKobo
}

// payrollShares is, for each payroll journal and its reversal, what each
// department has in each account.
func payrollShares(q queryer, from, to string) (map[int64]map[string]map[string]int64, error) {
	rows, err := q.Query(`SELECT j.id, p.centre, p.gross_kobo, p.employer_kobo FROM payroll_lines p
		JOIN journals j ON j.id = p.journal_id OR j.reversal_of = p.journal_id
		WHERE j.status = 'posted' AND j.date >= ? AND j.date < ?`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]map[string]map[string]int64{}
	for rows.Next() {
		var id, gross, employer int64
		var centre string
		if err := rows.Scan(&id, &centre, &gross, &employer); err != nil {
			return nil, err
		}
		if out[id] == nil {
			out[id] = map[string]map[string]int64{payGross: {}, payEmployer: {}}
		}
		out[id][payGross][centre] += gross
		out[id][payEmployer][centre] += employer
	}
	return out, rows.Err()
}

// Payroll reads a month: what was written, or an empty month to fill in.
func (h *Hotel) Payroll(ctx context.Context, month string) (Payroll, error) {
	p := Payroll{Month: month, Lines: []PayrollLine{}}
	first, err := time.Parse("2006-01", month)
	if err != nil {
		return p, invalid("choose a month")
	}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	if p.Centres, err = centres(tx); err != nil {
		return p, err
	}
	var id int64
	if err := tx.QueryRow(`SELECT COALESCE(MAX(j.id), 0) FROM journals j WHERE j.source = ? AND `+liveJournal, "pay:"+month).Scan(&id); err != nil {
		return p, err
	}
	if id != 0 {
		j, err := loadJournal(tx, id)
		if err != nil {
			return p, err
		}
		p.Journal = &j
		rows, err := tx.Query(`SELECT centre, people, gross_kobo, paye_kobo, pension_kobo, nhf_kobo, advance_kobo, employer_kobo FROM payroll_lines WHERE journal_id = ? ORDER BY id`, id)
		if err != nil {
			return p, err
		}
		defer rows.Close()
		for rows.Next() {
			var l PayrollLine
			if err := rows.Scan(&l.Centre, &l.People, &l.GrossKobo, &l.PayeKobo, &l.PensionKobo, &l.NhfKobo, &l.AdvanceKobo, &l.EmployerKobo); err != nil {
				return p, err
			}
			l.NetKobo = l.GrossKobo - l.PayeKobo - l.PensionKobo - l.NhfKobo - l.AdvanceKobo
			for _, c := range p.Centres {
				if c.Key == l.Centre {
					l.Name = c.Name
				}
			}
			p.Lines = append(p.Lines, l)
			p.Total.plus(l)
		}
		if err := rows.Err(); err != nil {
			return p, err
		}
		rows.Close()
	}
	p.AlreadyKobo, err = h.salariesElsewhere(tx, first)
	return p, err
}

// salariesElsewhere is what a month's books have as salaries that no payroll
// wrote.
func (h *Hotel) salariesElsewhere(tx *sql.Tx, first time.Time) (int64, error) {
	from, to := first.Format(dateLayout), first.AddDate(0, 1, 0).Format(dateLayout)
	pay, err := payrollShares(tx, from, to)
	if err != nil {
		return 0, err
	}
	list, err := h.totals(tx, from, to)
	if err != nil {
		return 0, err
	}
	var k int64
	for _, e := range list {
		if e.Kind == "journal" && pay[e.id] != nil {
			continue
		}
		for _, l := range e.Lines {
			if l.Key == payGross || l.Key == payEmployer {
				k += l.Kobo
			}
		}
	}
	return k, nil
}

// WritePayroll writes a month's salaries as one journal. sure says the person
// saw that the books already have salaries for the month.
func (h *Hotel) WritePayroll(ctx context.Context, month string, lines []PayrollLine, sure, post bool, by Actor) (Payroll, error) {
	first, perr := time.Parse("2006-01", month)
	today := h.Today()
	if perr != nil || month > today[:7] {
		return Payroll{}, invalid("choose a month up to this one")
	}
	if len(lines) == 0 || len(lines) > 100 {
		return Payroll{}, invalid("give at least one department's salaries")
	}
	date := min(first.AddDate(0, 1, -1).Format(dateLayout), today)
	err := h.write(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM journals j WHERE j.source = ? AND `+liveJournal, "pay:"+month).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return &Error{"bad_state", "the salaries of " + first.Format("January 2006") + " are already written. Reverse that journal first"}
		}
		known, err := centres(tx)
		if err != nil {
			return err
		}
		var t PayrollLine
		seen := map[string]bool{}
		for i := range lines {
			l := &lines[i]
			at := slices.IndexFunc(known, func(c Centre) bool { return c.Key == l.Centre })
			if at < 0 || seen[l.Centre] {
				return invalid("choose each department once")
			}
			seen[l.Centre] = true
			for _, k := range []int64{l.GrossKobo, l.PayeKobo, l.PensionKobo, l.NhfKobo, l.AdvanceKobo, l.EmployerKobo} {
				if k < 0 || k > maxLineKobo {
					return invalid("check the amounts for %s", known[at].Name)
				}
			}
			l.NetKobo = l.GrossKobo - l.PayeKobo - l.PensionKobo - l.NhfKobo - l.AdvanceKobo
			if l.GrossKobo == 0 || l.People < 0 || l.People > 10000 {
				return invalid("say what %s earned", known[at].Name)
			}
			if l.NetKobo < 0 {
				return invalid("for %s, more is kept back than was earned", known[at].Name)
			}
			t.plus(*l)
		}
		if !sure {
			k, err := h.salariesElsewhere(tx, first)
			if err != nil {
				return err
			}
			if k != 0 {
				return &Error{"needs_confirm", "the books already have " + nairaText(k) + " of salaries in " + first.Format("January 2006") + ". Written again, they would count twice"}
			}
		}
		name := first.Format("January 2006")
		j := Journal{Date: date, Kind: "adjusting", Memo: "Salaries, " + name}
		for _, l := range []JournalLine{
			{Key: payGross, Kobo: t.GrossKobo, Memo: "Earned in " + name},
			{Key: payEmployer, Kobo: t.EmployerKobo, Memo: "The hotel's own share"},
			{Key: "std:wagesowed", Kobo: -t.NetKobo, Memo: "To pay to staff"},
			{Key: "std:paye", Kobo: -t.PayeKobo, Memo: "Kept back"},
			{Key: "std:pension", Kobo: -t.PensionKobo - t.EmployerKobo, Memo: "Staff and hotel"},
			{Key: "std:nhf", Kobo: -t.NhfKobo, Memo: "Kept back"},
			{Key: "std:staffadvance", Kobo: -t.AdvanceKobo, Memo: "Paid ahead, taken back"},
		} {
			if l.Kobo != 0 {
				j.Lines = append(j.Lines, l)
			}
		}
		id, err := h.madeJournal(tx, j, "pay:"+month, post, by)
		if err != nil {
			return err
		}
		for _, l := range lines {
			res, err := tx.Exec(`INSERT INTO payroll_lines (journal_id, month, centre, people, gross_kobo, paye_kobo, pension_kobo, nhf_kobo, advance_kobo, employer_kobo)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, month, l.Centre, l.People, l.GrossKobo, l.PayeKobo, l.PensionKobo, l.NhfKobo, l.AdvanceKobo, l.EmployerKobo)
			if err != nil {
				return err
			}
			line, _ := res.LastInsertId()
			if err := logChange(tx, h.now(), "payroll_lines", line); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Payroll{}, err
	}
	return h.Payroll(ctx, month)
}

// payColumns are the only columns a payroll file may have. A file with names
// in it is refused, so nobody's pay lands here by mistake.
var payColumns = []string{"department", "people", "gross", "paye", "pension", "housing fund", "advances", "employer pension"}

// ReadPayroll reads a file of totals by department. It saves nothing.
func (h *Hotel) ReadPayroll(ctx context.Context, file string) ([]PayrollLine, error) {
	if len(file) > 1<<20 {
		return nil, invalid("that file is too large for one month's totals")
	}
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(file, "\ufeff")))
	r.FieldsPerRecord, r.TrimLeadingSpace = -1, true
	rows, err := r.ReadAll()
	if err != nil || len(rows) < 2 {
		return nil, invalid("that isn't a CSV file with a line of headings and a line for each department")
	}
	at := map[string]int{}
	for i, name := range rows[0] {
		name = strings.TrimSpace(strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "(₦)")))
		if !slices.Contains(payColumns, name) {
			return nil, invalid("the file has a column %q. It may only have: %s. Leave out names and other details about people", name, strings.Join(payColumns, ", "))
		}
		if _, twice := at[name]; twice {
			return nil, invalid("the column %q is there twice", name)
		}
		at[name] = i
	}
	if _, ok := at["gross"]; !ok {
		return nil, invalid("the file needs a column called gross")
	}
	if _, ok := at["department"]; !ok {
		return nil, invalid("the file needs a column called department")
	}
	known, err := centres(h.db)
	if err != nil {
		return nil, err
	}
	out := []PayrollLine{}
	for n, row := range rows[1:] {
		get := func(col string) string {
			if i, ok := at[col]; ok && i < len(row) {
				return strings.TrimSpace(row[i])
			}
			return ""
		}
		if strings.Join(row, "") == "" {
			continue
		}
		name := get("department")
		i := slices.IndexFunc(known, func(c Centre) bool { return strings.EqualFold(c.Name, name) || strings.EqualFold(c.Key, name) })
		if i < 0 {
			return nil, invalid("line %d: the hotel has no department called %q", n+2, name)
		}
		if slices.ContainsFunc(out, func(l PayrollLine) bool { return l.Centre == known[i].Key }) {
			return nil, invalid("line %d: %s is there twice", n+2, name)
		}
		l := PayrollLine{Centre: known[i].Key, Name: known[i].Name}
		if s := get("people"); s != "" {
			if l.People, err = strconv.Atoi(s); err != nil {
				return nil, invalid("line %d: people must be a whole number", n+2)
			}
		}
		for col, into := range map[string]*int64{"gross": &l.GrossKobo, "paye": &l.PayeKobo, "pension": &l.PensionKobo,
			"housing fund": &l.NhfKobo, "advances": &l.AdvanceKobo, "employer pension": &l.EmployerKobo} {
			k, ok := nairaIn(get(col))
			if !ok {
				return nil, invalid("line %d: %s must be an amount in naira, such as 150000.50", n+2, col)
			}
			*into = k
		}
		l.NetKobo = l.GrossKobo - l.PayeKobo - l.PensionKobo - l.NhfKobo - l.AdvanceKobo
		out = append(out, l)
	}
	return out, nil
}

// nairaIn reads an amount in naira exactly, to the kobo.
func nairaIn(s string) (int64, bool) {
	s = strings.ReplaceAll(strings.TrimSpace(strings.TrimPrefix(s, "₦")), ",", "")
	if s == "" || s == "-" {
		return 0, true
	}
	if strings.Trim(s, "0123456789.") != "" || len(s) > 20 {
		return 0, false
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return 0, false
	}
	r.Mul(r, big.NewRat(100, 1))
	if !r.IsInt() || !r.Num().IsInt64() {
		return 0, false
	}
	return r.Num().Int64(), true
}
