package staffapi

// The financial statements as one printed document (T178): a front page with
// the figures an owner asks for first, a page for each statement, and a last
// page that says how the figures are counted, what they leave out, and where
// to sign. It is made here, so the hotel computer makes it offline.

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"hms/internal/hotel"
	"hms/internal/pdfdoc"
)

var (
	fNight = pdfdoc.Hex("#0c1a36")
	fMist  = pdfdoc.Hex("#b4c2de") // on the night
	fBlue  = pdfdoc.Hex("#1d4ed8")
	fSky   = pdfdoc.Hex("#7fa1f2")
	fInk   = pdfdoc.Hex("#17223b")
	fGrey  = pdfdoc.Hex("#5d6980")
	fHair  = pdfdoc.Hex("#e1e6ef")
	fRule  = pdfdoc.Hex("#9aa6bd")
	fTint  = pdfdoc.Hex("#f1f5fd") // behind this period's figures
	fBrass = pdfdoc.Hex("#c08a2c")
	fUmber = pdfdoc.Hex("#7d5a1c")
	fRed   = pdfdoc.Hex("#b42318")
	fWhite = pdfdoc.Color{R: 1, G: 1, B: 1}
)

const (
	fLeft   = 52.0
	fRight  = pdfdoc.A4W - 52.0
	fBottom = pdfdoc.A4H - 72.0
	fCol    = 96.0 // a column of figures
)

type finDoc struct {
	doc          *pdfdoc.Doc
	p            *pdfdoc.Page
	y            float64
	name, period string
	logo         *pdfdoc.Image
	pages        map[string]int // where each statement starts
}

// figure writes kobo the accountant's way: brackets for less than nothing, a
// dash for nothing, and kobo only when the statement has some.
func figure(k int64, kobo bool) string {
	if k == 0 {
		return "–"
	}
	s := strconv.FormatInt(max(k, -k)/100, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if kobo {
		s += fmt.Sprintf(".%02d", max(k, -k)%100)
	}
	if k < 0 {
		return "(" + s + ")"
	}
	return s
}

// money is a figure with its sign, for outside a table.
func money(k int64, kobo bool) string {
	if k == 0 {
		return "₦0"
	}
	if k < 0 {
		return "(₦" + figure(-k, kobo) + ")"
	}
	return "₦" + figure(k, kobo)
}

// put writes a figure so its last digit stands at the same place in every
// row: a closing bracket hangs outside the column.
func (f *finDoc) put(x, y, size float64, face pdfdoc.Face, c pdfdoc.Color, s string) {
	if strings.HasSuffix(s, ")") {
		x += pdfdoc.Measure(")", size, face)
	}
	f.p.WriteRight(x, y, size, face, c, s)
}

func hasKobo(sums ...int64) bool {
	for _, k := range sums {
		if k%100 != 0 {
			return true
		}
	}
	return false
}

// begin starts a page for a statement, or goes on with one.
func (f *finDoc) begin(title, note string) {
	f.p = f.doc.AddPage()
	f.p.Rect(0, 0, f.doc.W, 6, fNight)
	x := fLeft
	if f.logo != nil {
		w, h := f.logo.Fit(90, 26)
		f.p.Picture(f.logo, fLeft, 24, w, h)
		x += w + 10
	}
	f.p.Write(x, 41, 10, pdfdoc.Bold, fInk, f.name)
	f.p.WriteRight(fRight, 41, 10, pdfdoc.Regular, fGrey, f.period)
	f.p.Write(fLeft, 98, 27, pdfdoc.Title, fNight, title)
	f.y = 116
	if note != "" {
		f.p.Write(fLeft, 117, 10.5, pdfdoc.Regular, fGrey, note)
		f.y = 130
	}
}

func (f *finDoc) heading(title, note string) {
	f.p.Write(fLeft, f.y+18, 17, pdfdoc.Title, fNight, title)
	f.y += 26
	if note != "" {
		f.p.Write(fLeft, f.y+8, 10, pdfdoc.Regular, fGrey, note)
		f.y += 14
	}
}

// ---- a statement's table ----

const (
	rowLine = 20.0
	rowHead = 31.0
	rowSum  = 23.0
	rowLast = 31.0
)

func (x stRow) names(cols int) []string {
	face, size := pdfdoc.Regular, 10.5
	if x.sum || x.head {
		face = pdfdoc.Bold
	}
	return pdfdoc.Fold(strings.ReplaceAll(x.name, " - ", " – "), fRight-fLeft-float64(cols)*fCol-24, size, face)
}

func (x stRow) height(cols int) float64 {
	more := float64(len(x.names(cols))-1) * 12.5
	switch {
	case x.head:
		return rowHead + more
	case x.last:
		return rowLast + more
	case x.sum:
		return rowSum + more
	}
	return rowLine + more
}

func (t stTable) cols() int {
	switch {
	case t.change:
		return 3
	case t.then != "":
		return 2
	}
	return 1
}

func (t stTable) height() float64 {
	h := 30.0
	for _, x := range t.rows {
		h += x.height(t.cols())
	}
	return h + 8
}

// table draws a statement. more starts another page and says its title again.
func (f *finDoc) table(t stTable, more func()) {
	cols := t.cols()
	// A statement that is only a little too long is set closer, so it stays
	// on one page.
	k, room := 1.0, fBottom-f.y
	if h := t.height(); h > room {
		if k = (room - 30) / (h - 30); k < 0.76 {
			k = 1
		}
	}
	kobo := false
	for _, x := range t.rows {
		kobo = kobo || hasKobo(x.now, x.then)
	}
	right := func(i int) float64 { return fRight - 12 - float64(cols-1-i)*fCol } // where column i ends
	tint := func(h float64) {
		f.p.Rect(right(0)-fCol+14, f.y, fCol-2, h, fTint)
	}
	head := func() {
		tint(30)
		heads := []string{t.now, t.then, "Change"}
		for i := 0; i < cols; i++ {
			face, c := pdfdoc.Regular, fGrey
			if i == 0 {
				face, c = pdfdoc.Bold, fNight
			}
			two := append(pdfdoc.Fold(heads[i], fCol-10, 9, face), "₦") // long dates take the naira sign's line
			f.p.WriteRight(right(i), f.y+13, 9, face, c, two[0])
			f.p.WriteRight(right(i), f.y+24, 9, face, c, two[1])
		}
		f.y += 30
	}
	head()
	top := true // the row under the headings
	for i, x := range t.rows {
		h := x.height(cols) * k
		keep := h
		if x.head { // a part stays together if a page can hold it
			for _, n := range t.rows[i+1:] {
				if keep += n.height(cols) * k; n.sum {
					break
				}
			}
			if keep > 420 {
				keep = h + 2*rowLine
			}
		}
		if f.y+keep > fBottom+0.5 {
			more()
			head()
			top = true
		}
		lines := x.names(cols)
		if x.last {
			// The answer: a night band under the brass double line.
			mid := f.y + 3 + (h-3)/2 + 4 - float64(len(lines)-1)*6.25
			f.p.Rect(fLeft, f.y+3, fRight-fLeft, h-3, fNight)
			f.p.Rect(fLeft, f.y+3, 4, h-3, fBrass)
			for n, l := range lines {
				f.p.Write(fLeft+14, mid+float64(n)*12.5, 11.5, pdfdoc.Bold, fWhite, l)
			}
			f.put(right(0), mid, 11.5, pdfdoc.Bold, fWhite, figure(x.now, kobo))
			if cols > 1 {
				f.put(right(1), mid, 10.5, pdfdoc.Regular, fMist, figure(x.then, kobo))
			}
			if cols > 2 {
				f.put(right(2), mid, 10.5, pdfdoc.Regular, fMist, figure(x.now-x.then, kobo))
			}
			f.y += h
			top = false
			continue
		}
		tint(h)
		// Lines are drawn after the tint of the row they are above, or the
		// tint would cover them.
		switch {
		case top:
			f.p.Line(fLeft, f.y, fRight, f.y, 1.1, fNight)
		case x.sum:
			f.p.Line(right(0)-fCol+14, f.y, fRight, f.y, 0.8, fRule)
		case !x.head && !t.rows[i-1].sum:
			f.p.Line(fLeft, f.y, fRight, f.y, 0.5, fHair)
		}
		top = false
		base := f.y + h - 6.5*k - float64(len(lines)-1)*12.5
		if x.head {
			for n, l := range lines {
				f.p.Write(fLeft, base+float64(n)*12.5, 11, pdfdoc.Bold, fBlue, l)
			}
			f.y += h
			continue
		}
		face, indent, c := pdfdoc.Regular, 12.0, fInk
		if x.sum {
			face, indent = pdfdoc.Bold, 0
		}
		for n, l := range lines {
			f.p.Write(fLeft+indent, base+float64(n)*12.5, 10.5, face, c, l)
		}
		f.put(right(0), base, 10.5, face, c, figure(x.now, kobo))
		if cols > 1 {
			f.put(right(1), base, 10.5, pdfdoc.Regular, fGrey, figure(x.then, kobo))
		}
		if cols > 2 {
			f.put(right(2), base, 10.5, pdfdoc.Regular, fGrey, figure(x.now-x.then, kobo))
		}
		f.y += h
	}
	f.y += 8
}

// ---- pictures of the figures ----

type slice struct {
	name string
	kobo int64
	c    pdfdoc.Color
}

// beam is one bar shared out among its parts, with their names under it.
func (f *finDoc) beam(title string, total int64, parts []slice) {
	kobo := hasKobo(total)
	f.p.Write(fLeft, f.y+10, 11, pdfdoc.Bold, fInk, title)
	f.p.WriteRight(fRight, f.y+10, 13, pdfdoc.Bold, fInk, money(total, kobo))
	f.y += 18
	var sum float64
	var shown []slice
	for _, s := range parts {
		if s.kobo > 0 {
			sum += float64(s.kobo)
		}
		if s.kobo != 0 {
			shown = append(shown, s)
		}
	}
	x, w := fLeft, fRight-fLeft
	if sum == 0 {
		f.p.Rect(x, f.y, w, 18, fHair)
	}
	for _, s := range shown {
		if s.kobo > 0 {
			part := w * float64(s.kobo) / sum
			f.p.Rect(x, f.y, math.Max(part-2, 1), 18, s.c)
			x += part
		}
	}
	f.y += 31
	x = fLeft
	for _, s := range shown {
		text, amount := s.name, money(s.kobo, kobo)
		need := 12 + pdfdoc.Measure(text, 9.5, pdfdoc.Regular) + 6 + pdfdoc.Measure(amount, 9.5, pdfdoc.Bold)
		if x > fLeft && x+need > fRight {
			x, f.y = fLeft, f.y+14
		}
		f.p.Rect(x, f.y-6.5, 7, 7, s.c)
		f.p.Write(x+12, f.y, 9.5, pdfdoc.Regular, fGrey, text)
		f.p.WriteRight(x+need, f.y, 9.5, pdfdoc.Bold, fInk, amount)
		x += need + 22
	}
	f.y += 26
}

// costBars shows where the money went, if there is room under the table.
func (f *finDoc) costBars(s hotel.Statements) {
	var list []slice
	var total int64
	for _, i := range []int{1, 2, 4} {
		for _, l := range s.Profit[i].Lines {
			if l.Kobo > 0 {
				list = append(list, slice{name: strings.ReplaceAll(l.Name, " - ", " – "), kobo: l.Kobo})
				total += l.Kobo
			}
		}
	}
	if len(list) < 2 {
		return
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].kobo > list[j].kobo })
	if len(list) > 6 {
		rest := slice{name: "Everything else"}
		for _, x := range list[5:] {
			rest.kobo += x.kobo
		}
		list = append(list[:5:5], rest)
	}
	if f.y+66+float64(len(list))*19 > fBottom {
		return
	}
	f.y += 18
	f.heading("Where the money went", "")
	f.y += 6
	const from = fLeft + 138
	most := float64(1)
	for _, x := range list {
		most = math.Max(most, float64(x.kobo))
	}
	for _, x := range list {
		name := pdfdoc.Fold(x.name, 130, 10, pdfdoc.Regular)
		if len(name) > 1 {
			name[0] += "…"
		}
		f.p.Write(fLeft, f.y+11, 10, pdfdoc.Regular, fInk, name[0])
		w := (fRight - from - 120) * float64(x.kobo) / most
		f.p.Rect(from, f.y+2.5, math.Max(w, 1.5), 11, fBrass)
		f.p.Write(from+w+7, f.y+11.5, 9.5, pdfdoc.Bold, fInk, money(x.kobo, false))
		f.p.WriteRight(fRight, f.y+11.5, 9.5, pdfdoc.Regular, fGrey, strconv.FormatInt((200*x.kobo+total)/(2*total), 10)+"%")
		f.y += 19
	}
}

// ---- the pages ----

func (f *finDoc) front(s hotel.Statements, prof hotel.Profile, state string) *pdfdoc.Page {
	p := f.doc.AddPage()
	f.p = p
	const deep = 262.0
	p.Rect(0, 0, f.doc.W, deep, fNight)
	p.Rect(0, deep, f.doc.W, 1.4, fBrass)
	p.Rect(0, deep+3.4, f.doc.W, 1.4, fBrass)
	x := fLeft
	if f.logo != nil {
		w, h := f.logo.Fit(96, 40)
		p.Round(fLeft, 42, w+12, h+12, 7, fWhite)
		p.Picture(f.logo, fLeft+6, 48, w, h)
		x += w + 26
	}
	p.Write(x, 62, 15, pdfdoc.Bold, fWhite, f.name)
	p.Write(x, 78, 10, pdfdoc.Regular, fMist, strings.Join(nonEmpty(prof.Address, prof.Phone, prof.Email), "   "))
	p.Write(fLeft, 176, 38, pdfdoc.Title, fWhite, "Financial statements")
	p.Write(fLeft, 201, 15, pdfdoc.Regular, fMist, f.period)
	p.Rect(fLeft, 219, 3, 14, fBrass)
	p.Write(fLeft+11, 230, 10.5, pdfdoc.Regular, fWhite, state)

	// What an owner asks first.
	three := []struct {
		name string
		v    hotel.Sum
		then string
	}{{"Profit before tax", s.BeforeTax, "the period before"}, {"Money in hand and at the bank", s.MoneyInHand, "at the start"}, {"The owner's money", s.Equity, "at the start"}}
	if s.BeforeTax.Kobo < 0 {
		three[0].name = "Loss before tax"
	}
	w := (fRight - fLeft) / 3
	for i, k := range three {
		x := fLeft + float64(i)*w
		if i > 0 {
			p.Line(x-1, 300, x-1, 362, 0.7, fHair)
			x += 14
		}
		p.Write(x, 308, 10, pdfdoc.Regular, fGrey, k.name)
		big, size := money(k.v.Kobo-k.v.Kobo%100, false), 21.0
		for size > 12 && pdfdoc.Measure(big, size, pdfdoc.Bold) > w-22 {
			size--
		}
		c := fNight
		if k.v.Kobo < 0 {
			c = fRed
		}
		p.Write(x, 335, size, pdfdoc.Bold, c, big)
		p.Write(x, 356, 9.5, pdfdoc.Regular, fGrey, money(k.v.BeforeKobo-k.v.BeforeKobo%100, false)+" "+k.then)
	}

	f.y = 396
	b := s.Balance
	f.heading("What the hotel has, and who paid for it", "Both bars are always the same length. That is what makes it a balance sheet.")
	f.y += 14
	f.beam("What it has", s.Assets.Kobo, []slice{{"Cash and bank", b[0].Kobo, fBlue}, {"Owed to it, and stock", b[1].Kobo, fSky}, {"Property and equipment", b[2].Kobo, fNight}})
	f.beam("Who paid for it", s.Liabilities.Kobo+s.Equity.Kobo, []slice{{"The owner", b[5].Kobo, fBlue}, {"To pay within a year", b[3].Kobo, fBrass}, {"To pay later", b[4].Kobo, fUmber}})
	return p
}

// contents goes on the front page once the page numbers are known.
func (f *finDoc) contents(p *pdfdoc.Page, titles []string) {
	y := pdfdoc.A4H - 92 - float64(len(titles))*21
	p.Write(fLeft, y, 13, pdfdoc.Title, fNight, "Inside")
	y += 9
	for _, t := range titles {
		p.Line(fLeft, y, fRight, y, 0.5, fHair)
		p.Write(fLeft, y+14.5, 10.5, pdfdoc.Regular, fInk, t)
		p.WriteRight(fRight, y+14.5, 10.5, pdfdoc.Bold, fInk, strconv.Itoa(f.pages[t]))
		y += 21
	}
}

func (f *finDoc) bullets(list []string, c pdfdoc.Color, more func()) {
	for _, n := range list {
		lines := pdfdoc.Fold(n, fRight-fLeft-16, 10.5, pdfdoc.Regular)
		if f.y+float64(len(lines))*14+8 > fBottom {
			more()
		}
		f.p.Rect(fLeft, f.y+7, 4, 4, c)
		for _, l := range lines {
			f.y += 14
			f.p.Write(fLeft+16, f.y-1.5, 10.5, pdfdoc.Regular, fInk, l)
		}
		f.y += 6
	}
}

func (f *finDoc) signatures() {
	const h = 150.0
	if f.y+h > fBottom {
		f.begin("Signatures", "")
	} else {
		f.y += 20
		f.heading("Signatures", "")
		f.y += 4
	}
	w := (fRight - fLeft - 40) / 3
	for i, who := range []string{"Prepared by", "Checked by the accountant", "Approved by the owner"} {
		x := fLeft + float64(i)*(w+20)
		f.p.Write(x, f.y+12, 10, pdfdoc.Bold, fInk, who)
		for n, l := range []string{"Name", "Signature", "Date"} {
			y := f.y + 46 + float64(n)*36
			f.p.Line(x, y, x+w, y, 0.6, fRule)
			f.p.Write(x, y+10, 8.5, pdfdoc.Regular, fGrey, l)
		}
	}
	f.y += h
}

func (a *API) statementsPDF(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	ctx, h := r.Context(), a.o.Hotel
	from, to := monthRange(h, r)
	s, err := h.Statements(ctx, from, to)
	if err != nil {
		a.fail(w, err)
		return
	}
	prof, _ := h.GetProfile(ctx)
	name, made := a.printed(ctx, st)
	made += ". Not audited."
	doc := statementsDoc(s, prof, name, made, func(d *pdfdoc.Doc) *pdfdoc.Image { return pdfLogo(ctx, h, d) })
	a.record(r, st, "statements_printed", periodName(from, to), "PDF")
	sendPDF(w, doc, "Financial statements "+name+" "+periodName(from, to))
}

// printed is the hotel's name, and when and by whom a paper was made.
func (a *API) printed(ctx context.Context, st hotel.Staff) (name, made string) {
	name = "Hotel"
	if a.o.HotelName != nil {
		if n := a.o.HotelName(ctx); n != "" {
			name = n
		}
	}
	h := a.o.Hotel
	return name, "Prepared " + h.Now().In(h.Location).Format("2 January 2006, 3:04 pm") + " by " + firstNonEmpty(st.FullName, st.Username)
}

func sendPDF(w http.ResponseWriter, doc *pdfdoc.Doc, title string) {
	file := regexp.MustCompile(`[^A-Za-z0-9 ._-]+`).ReplaceAllString(title, "")
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="`+strings.TrimSpace(file)+`.pdf"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Write(doc.Bytes())
}

// feet writes who made it and the page number under every page.
func feet(doc *pdfdoc.Doc, made string) {
	for i := 0; i < doc.Pages(); i++ {
		p := doc.Page(i)
		p.Line(fLeft, pdfdoc.A4H-46, fRight, pdfdoc.A4H-46, 0.5, fHair)
		p.Write(fLeft, pdfdoc.A4H-32, 8.5, pdfdoc.Regular, fGrey, made)
		p.WriteRight(fRight, pdfdoc.A4H-32, 8.5, pdfdoc.Regular, fGrey, "Page "+strconv.Itoa(i+1)+" of "+strconv.Itoa(doc.Pages()))
	}
}

// statementsDoc lays the document out.
func statementsDoc(s hotel.Statements, prof hotel.Profile, name, made string, logo func(*pdfdoc.Doc) *pdfdoc.Image) *pdfdoc.Doc {
	doc := pdfdoc.New(pdfdoc.A4W, pdfdoc.A4H)
	doc.Brand()
	doc.Title = "Financial statements - " + name + " - " + periodName(s.From, s.To)
	f := &finDoc{doc: doc, name: name, period: longPeriod(s.From, s.Upto), logo: logo(doc), pages: map[string]int{}}
	state := map[string]string{"closed": "These accounts are closed.", "open": "Not closed yet: these figures may still change.",
		"running": "So far: the period isn’t over, and these figures will change."}[s.State]
	front := f.front(s, prof, state)

	all := statementTables(s)
	var titles []string
	page := func(title, note string) func() {
		f.begin(title, note)
		titles, f.pages[title] = append(titles, title), doc.Pages()
		return func() { f.begin(title+", continued", "") }
	}
	more := page("Profit and loss", "What the hotel earned, less what it cost to run. "+state)
	f.table(all["profit-and-loss"], more)
	f.costBars(s)
	more = page("Balance sheet", "What the hotel has and owes, beside how it stood when the period began.")
	f.table(all["balance-sheet"], more)
	more = page("Cash flow", "Why the money in hand and at the bank went up or down.")
	f.table(all["cash-flow"], more)
	// The owner's money is short: it joins the cash flow when there is room.
	own := all["owners-money"]
	if f.y+60+own.height() <= fBottom {
		f.y += 26
		f.heading("The owner’s money", "What it was, what the hotel made, what was put in or taken out.")
		titles, f.pages["The owner’s money"] = append(titles, "The owner’s money"), doc.Pages()
	} else {
		more = page("The owner’s money", "What it was, what the hotel made, what was put in or taken out.")
	}
	f.table(own, more)

	more = page("About these figures", "")
	f.y += 4
	f.heading("How they are counted", "")
	f.y += 4
	f.bullets([]string{
		"A room counts as income for each night stayed, not when the guest pays. What guests owe and what they paid ahead are on the balance sheet.",
		"Taxes charged to guests are not income. They are owed to the government until they are paid over.",
		"Card and online payments count as money in hand from the day the guest pays, also while the bank has not paid them in yet.",
		"Figures in brackets are less than nothing: money that went out, or a loss.",
	}, fBlue, more)
	if len(s.Notes) > 0 {
		f.y += 14
		if f.y+70 > fBottom {
			more()
		}
		f.heading("What they leave out", "")
		f.y += 4
		f.bullets(s.Notes, fBrass, more)
	}
	f.signatures()
	f.contents(front, titles)

	feet(doc, made)
	return doc
}

// longPeriod writes the days from one to another: 1 to 27 December 2026.
func longPeriod(from, last string) string {
	a, _ := time.Parse("2006-01-02", from)
	b, _ := time.Parse("2006-01-02", last)
	end := b.Format("2 January 2006")
	switch {
	case !a.Before(b):
		return a.Format("2 January 2006")
	case from[:7] == last[:7]:
		return a.Format("2") + " to " + end
	case from[:4] == last[:4]:
		return a.Format("2 January") + " to " + end
	}
	return a.Format("2 January 2006") + " to " + end
}
