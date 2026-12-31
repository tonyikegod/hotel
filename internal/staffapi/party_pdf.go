package staffapi

// A company's or a supplier's statement of account to send or keep: the
// hotel's own paper, with every record, a running balance and how late the
// open bills are.

import (
	"net/http"
	"strings"
	"time"

	"hms/internal/hotel"
	"hms/internal/pdfdoc"
)

func (a *API) partyPDF(w http.ResponseWriter, r *http.Request, st hotel.Staff, s hotel.PartyStatement) {
	ctx, h := r.Context(), a.o.Hotel
	var age *hotel.PartyAge
	if s.To <= h.Today() {
		ages, err := h.PartyAges(ctx, s.Party.Kind, s.To)
		if err != nil {
			a.fail(w, err)
			return
		}
		for i := range ages.Rows {
			if ages.Rows[i].ID == s.Party.ID {
				age = &ages.Rows[i]
			}
		}
	}
	prof, _ := h.GetProfile(ctx)
	name, made := a.printed(ctx, st)
	doc := partyDoc(s, age, prof, name, made, func(d *pdfdoc.Doc) *pdfdoc.Image { return pdfLogo(ctx, h, d) })
	a.record(r, st, "account_statement", s.Party.Name, s.From+" to "+s.To+", PDF")
	sendPDF(w, doc, "Statement "+s.Party.Name+" "+s.From+" to "+s.To)
}

// Where the columns of figures end, and where words start.
const (
	pMore = fRight - 176
	pLess = fRight - 90
	pWhat = fLeft + 68
)

// partyDoc lays a statement of account out.
func partyDoc(s hotel.PartyStatement, age *hotel.PartyAge, prof hotel.Profile, name, made string, logo func(*pdfdoc.Doc) *pdfdoc.Image) *pdfdoc.Doc {
	short := pdfdoc.Fold(s.Party.Name, fRight-fLeft-20, 10.5, pdfdoc.Regular)[0]
	doc := pdfdoc.New(pdfdoc.A4W, pdfdoc.A4H)
	doc.Brand()
	doc.Title = "Statement of account - " + s.Party.Name + " - " + longPeriod(s.From, s.To)
	f := &finDoc{doc: doc, name: name, period: longPeriod(s.From, s.To), logo: logo(doc)}
	f.begin("Statement of account", strings.Join(nonEmpty(prof.Address, prof.Phone, prof.Email), "   "))

	// Who it is for, and the answer.
	f.y += 14
	top := f.y
	for i, l := range pdfdoc.Fold(s.Party.Name, 270, 14, pdfdoc.Bold) {
		if i < 3 {
			f.y += 17
			f.p.Write(fLeft, f.y, 14, pdfdoc.Bold, fInk, l)
		}
	}
	for _, t := range nonEmpty(s.Party.Address, s.Party.Phone, s.Party.Email, s.Party.TaxNo) {
		if t == s.Party.TaxNo {
			t = "Tax number " + t
		}
		for i, l := range pdfdoc.Fold(t, 270, 10, pdfdoc.Regular) {
			if i < 3 {
				f.y += 14
				f.p.Write(fLeft, f.y, 10, pdfdoc.Regular, fGrey, l)
			}
		}
	}
	const box = 190.0
	what := "Owed to " + name
	if s.Party.Kind == "supplier" {
		what = "Owed by " + name
	}
	closing := s.ClosingKobo
	if closing < 0 {
		closing = -closing
		what = "Paid ahead"
	}
	f.p.Rect(fRight-box, top+4, box, 58, fNight)
	f.p.Rect(fRight-box, top+4, 4, 58, fBrass)
	f.p.Write(fRight-box+16, top+22, 9.5, pdfdoc.Regular, fMist, pdfdoc.Fold(what, box-26, 9.5, pdfdoc.Regular)[0])
	sum, size := money(closing, true), 18.0
	for size > 9 && pdfdoc.Measure(sum, size, pdfdoc.Bold) > box-28 {
		size -= 0.5
	}
	f.p.Write(fRight-box+16, top+42, size, pdfdoc.Bold, fWhite, sum)
	f.p.Write(fRight-box+16, top+55, 8.5, pdfdoc.Regular, fMist, "on "+longPeriod(s.To, s.To))
	f.y = max(f.y, top+62) + 20

	head := func() {
		for _, c := range []struct {
			x    float64
			name string
			r    bool
		}{{fLeft, "Date", false}, {pWhat, "What", false}, {pMore, "Bills (₦)", true}, {pLess, "Paid, credits (₦)", true}, {fRight, "Balance (₦)", true}} {
			if c.r {
				f.p.WriteRight(c.x, f.y+10, 9, pdfdoc.Bold, fNight, c.name)
			} else {
				f.p.Write(c.x, f.y+10, 9, pdfdoc.Bold, fNight, c.name)
			}
		}
		f.y += 16
		f.p.Line(fLeft, f.y, fRight, f.y, 1.1, fNight)
	}
	// A line of the statement; figures get smaller before they touch.
	line := func(date, words, more, less string, balance int64, face pdfdoc.Face) {
		lines := pdfdoc.Fold(words, pMore-pWhat-88, 9.5, face)
		h := 7 + 13*float64(len(lines))
		if f.y+h > fBottom {
			f.begin("Statement of account, continued", short)
			f.y += 8
			head()
		}
		f.p.Write(fLeft, f.y+14, 9.5, face, fInk, date)
		for i, l := range lines {
			f.p.Write(pWhat, f.y+14+13*float64(i), 9.5, face, fInk, l)
		}
		for _, c := range []struct {
			x float64
			s string
		}{{pMore, more}, {pLess, less}, {fRight, figure(balance, true)}} {
			size := 9.5
			for size > 6 && pdfdoc.Measure(c.s, size, face) > 82 {
				size -= 0.25
			}
			f.put(c.x, f.y+14, size, face, fInk, c.s)
		}
		f.y += h
		f.p.Line(fLeft, f.y, fRight, f.y, 0.5, fHair)
	}
	head()
	line(shortDay(s.From), "At the start", "", "", s.OpeningKobo, pdfdoc.Regular)
	for _, x := range s.Rows {
		words := partyKinds[x.Kind] + " " + x.Number
		if x.Details != "" {
			words += ": " + x.Details
		}
		if x.DueDate != "" {
			words += ". Pay by " + shortDay(x.DueDate)
		}
		more, less := "", ""
		if x.Kobo > 0 {
			more = figure(x.Kobo, true)
		} else {
			less = figure(-x.Kobo, true)
		}
		line(shortDay(x.Date), words, more, less, x.BalanceKobo, pdfdoc.Regular)
	}
	more, less := s.Sums()
	line(shortDay(s.To), "At the end", figure(more, true), figure(less, true), s.ClosingKobo, pdfdoc.Bold)

	if age != nil {
		if f.y+92 > fBottom {
			f.begin("Statement of account, continued", short)
		}
		f.y += 16
		f.heading("How late the open bills are", "")
		parts := []struct {
			name string
			kobo int64
		}{{"Not due yet", age.NotDue}, {"1 to 30 days", age.Days30}, {"31 to 60 days", age.Days60}, {"61 to 90 days", age.Days90}, {"Over 90 days", age.Older}, {"In dispute", age.Disputed}, {"Not used yet", -age.Unused}}
		w := (fRight - fLeft) / float64(len(parts))
		for i, p := range parts {
			x := fLeft + float64(i)*w
			f.p.Write(x, f.y+14, 8.5, pdfdoc.Regular, fGrey, p.name)
			t, size := figure(p.kobo, true), 10.0
			for size > 6 && pdfdoc.Measure(t, size, pdfdoc.Bold) > w-6 {
				size -= 0.25
			}
			f.p.Write(x, f.y+29, size, pdfdoc.Bold, fInk, t)
		}
		f.y += 40
	}
	feet(doc, made)
	return doc
}

// shortDay writes a day the way a narrow column holds it: 3 Dec 2026.
func shortDay(date string) string {
	if d, err := time.Parse("2006-01-02", date); err == nil {
		return d.Format("2 Jan 2006")
	}
	return date
}
