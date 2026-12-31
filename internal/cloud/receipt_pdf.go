package cloud

import (
	"bytes"
	"fmt"
	"strings"
)

// The PDF uses only built-in PDF fonts and standard-library code. Thermal
// documents have their actual paper width, generous printer-safe margins,
// and a variable page height, so short receipts don't waste a roll.
type receiptPaper struct {
	width, height, margin, font float64
	thermal                     bool
	suffix                      string
}

func receiptPaperFor(value string) (receiptPaper, bool) {
	const mm = 72.0 / 25.4
	switch strings.ToLower(value) {
	case "", "a4":
		return receiptPaper{210 * mm, 297 * mm, 12 * mm, 10.5, false, ""}, true
	case "58":
		return receiptPaper{58 * mm, 297 * mm, 4 * mm, 8.5, true, "-58mm"}, true
	case "80":
		return receiptPaper{80 * mm, 297 * mm, 4 * mm, 9.5, true, "-80mm"}, true
	default:
		return receiptPaper{}, false
	}
}

type receiptPDFPage struct {
	body   bytes.Buffer
	height float64
}

type receiptPDFWriter struct {
	paper receiptPaper
	pages []*receiptPDFPage
	page  *receiptPDFPage
	y     float64
}

// PDF's built-in Courier has a fixed 0.6-em width. Escaped text is longer
// than the visible text, so measuring it is conservative, including NGN
// expansion and accent transliteration. Split long unbroken identifiers too.
func receiptWrap(value string, columns int) []string {
	if columns < 1 {
		columns = 1
	}
	var rows []string
	line := ""
	for _, word := range strings.Fields(value) {
		if line != "" && len(pdfText(line+" "+word)) <= columns {
			line += " " + word
			continue
		}
		if line != "" {
			rows = append(rows, line)
			line = ""
		}
		for len(pdfText(word)) > columns {
			n, used := 0, 0
			for i, r := range word {
				cost := len(pdfText(string(r)))
				if i > 0 && used+cost > columns {
					break
				}
				used += cost
				n = i + len(string(r))
			}
			if n == 0 {
				break
			}
			rows = append(rows, word[:n])
			word = word[n:]
		}
		line = word
	}
	if line != "" {
		rows = append(rows, line)
	}
	if len(rows) == 0 {
		return []string{""}
	}
	return rows
}

func (w *receiptPDFWriter) start() {
	if w.page != nil {
		w.finish()
	}
	w.page = &receiptPDFPage{}
	w.pages = append(w.pages, w.page)
	w.y = w.paper.margin
}

func (w *receiptPDFWriter) finish() {
	w.page.height = w.paper.height
	if w.paper.thermal {
		w.page.height = min(w.paper.height, max(100.0, w.y+w.paper.margin))
	}
}

func (w *receiptPDFWriter) ensure(height float64) {
	if w.y+height+w.paper.margin > w.paper.height {
		w.start()
		w.text("Payment receipt - continued", w.paper.font, true)
		w.rule()
	}
}

func (w *receiptPDFWriter) text(value string, size float64, bold bool) {
	width := w.paper.width - 2*w.paper.margin
	for _, line := range receiptWrap(value, int(width/(size*0.6))) {
		if w.y+size*1.55+w.paper.margin > w.paper.height {
			w.start()
		}
		font := "F1"
		if bold {
			font = "F2"
		}
		// Coordinate transform in the page stream makes y point downward;
		// flip text back upright. All string content is PDF-escaped.
		fmt.Fprintf(&w.page.body, "BT /%s %.2f Tf 1 0 0 -1 %.2f %.2f Tm (%s) Tj ET\n",
			font, size, w.paper.margin, w.y+size, pdfText(line))
		w.y += size * 1.55
	}
}

func (w *receiptPDFWriter) rule() {
	w.ensure(12)
	fmt.Fprintf(&w.page.body, "0.5 w 0.55 G %.2f %.2f m %.2f %.2f l S 0 G\n",
		w.paper.margin, w.y+4, w.paper.width-w.paper.margin, w.y+4)
	w.y += 12
}

// Use actual integer-kobo display formatting. On narrow paper amounts
// get their own line if a combined row would be too wide.
func (w *receiptPDFWriter) row(label, value string) {
	size := w.paper.font
	cols := int((w.paper.width - 2*w.paper.margin) / (size * 0.6))
	labelLen, valueLen := len(pdfText(label)), len(pdfText(value))
	w.ensure(2 * size * 1.55)
	if labelLen+valueLen+2 <= cols {
		fmt.Fprintf(&w.page.body, "BT /F1 %.2f Tf 1 0 0 -1 %.2f %.2f Tm (%s) Tj ET\n", size, w.paper.margin, w.y+size, pdfText(label))
		x := w.paper.width - w.paper.margin - float64(valueLen)*size*0.6
		fmt.Fprintf(&w.page.body, "BT /F2 %.2f Tf 1 0 0 -1 %.2f %.2f Tm (%s) Tj ET\n", size, x, w.y+size, pdfText(value))
		w.y += size * 1.55
		return
	}
	w.text(label, size, false)
	w.text(value, size, true)
}

func receiptPDF(rc receipt) []byte {
	paper, _ := receiptPaperFor("a4")
	return receiptPDFForPaper(rc, paper)
}

func receiptPDFForPaper(rc receipt, paper receiptPaper) []byte {
	w := &receiptPDFWriter{paper: paper}
	w.start()
	titleSize := paper.font + 4
	w.text(rc.Tenant.Name, titleSize, true)
	for _, value := range []string{rc.Contact.Address, rc.Contact.Phone} {
		if value != "" {
			w.text(value, paper.font, false)
		}
	}
	w.rule()
	title := "PAYMENT RECEIPT"
	if len(rc.Lines) == 0 {
		title = "BOOKING SUMMARY"
	}
	w.text(title, paper.font+2, true)
	w.text("NET AMOUNT RECEIVED", paper.font, false)
	w.text(Naira(rc.Paid), paper.font+3, true)
	w.text("Booking status: "+rc.State().Title, paper.font, false)
	w.rule()
	b := rc.Booking
	w.text("BOOKING DETAILS", paper.font, true)
	w.row("Booking", b.Ref)
	w.row("Guest", b.Guest.Name)
	w.row("Room", b.RoomType)
	w.row("Check-in", prettyDate(b.CheckIn))
	w.row("Check-out", prettyDate(b.CheckOut))
	w.rule()
	w.text("PAYMENT HISTORY", paper.font, true)
	if len(rc.Lines) == 0 {
		w.text("No payment recorded yet", paper.font, false)
	}
	for _, l := range rc.Lines {
		w.ensure(4 * paper.font * 1.55)
		w.row(l.What, Naira(l.Kobo))
		w.text(l.When, paper.font-0.5, false)
		w.y += 3
	}
	w.rule()
	w.text("TOTALS", paper.font, true)
	w.row("Total bill", Naira(rc.Total))
	if rc.Tax != 0 {
		w.row("Taxes included", Naira(rc.Tax))
	}
	if rc.Refunded != 0 {
		w.row("Refunds recorded", Naira(rc.Refunded))
	}
	w.row("Net paid", Naira(rc.Paid))
	switch {
	case rc.Balance > 0:
		w.row("Left to pay", Naira(rc.Balance))
	case rc.Balance < 0:
		w.row("Owed to guest", Naira(rc.Owed()))
	case len(rc.Lines) > 0 && !rc.Ended():
		w.text("PAID IN FULL", paper.font+1, true)
	}
	w.rule()
	w.text("Private receipt link:", paper.font, false)
	w.text(rc.Link, paper.font, false)
	w.text("Updated "+rc.Printed+" WAT", paper.font, false)
	w.text(Brand(), paper.font, true)
	w.finish()

	// PDF objects: catalog, pages, two fonts, info, then page/stream pairs.
	objects := []string{"<</Type/Catalog/Pages 2 0 R>>", "",
		"<</Type/Font/Subtype/Type1/BaseFont/Courier/Encoding/WinAnsiEncoding>>",
		"<</Type/Font/Subtype/Type1/BaseFont/Courier-Bold/Encoding/WinAnsiEncoding>>",
		"<</Title(Receipt " + pdfText(b.Ref) + ")/Producer(" + pdfText(Brand()) + ")>>"}
	var kids strings.Builder
	for i, p := range w.pages {
		id := len(objects) + 1
		fmt.Fprintf(&kids, "%d 0 R ", id)
		stream := fmt.Sprintf("q 1 0 0 -1 0 %.2f cm\n%s", p.height, p.body.String())
		stream += fmt.Sprintf("BT /F1 %.2f Tf 1 0 0 -1 %.2f %.2f Tm (Page %d of %d) Tj ET\nQ\n",
			paper.font-1, paper.margin, p.height-paper.margin/3, i+1, len(w.pages))
		objects = append(objects,
			fmt.Sprintf("<</Type/Page/Parent 2 0 R/MediaBox[0 0 %.2f %.2f]/Contents %d 0 R/Resources<</Font<</F1 3 0 R/F2 4 0 R>>>>>>", paper.width, p.height, id+1),
			fmt.Sprintf("<</Length %d>>\nstream\n%sendstream", len(stream), stream))
	}
	objects[1] = fmt.Sprintf("<</Type/Pages/Kids[%s]/Count %d>>", kids.String(), len(w.pages))
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	at := make([]int, len(objects))
	for i, o := range objects {
		at[i] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, n := range at {
		fmt.Fprintf(&out, "%010d 00000 n \n", n)
	}
	fmt.Fprintf(&out, "trailer\n<</Size %d/Root 1 0 R/Info 5 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return out.Bytes()
}
