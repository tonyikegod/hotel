package cloud

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"strings"

	"hms/internal/qr"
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
	logo  *receiptLogo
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
	if !w.paper.thermal {
		fmt.Fprintf(&w.page.body, "q 0.06 0.20 0.16 rg %.2f %.2f %.2f 5 re f 0.66 0.54 0.31 rg %.2f %.2f %.2f 1 re f Q\n", w.paper.margin, w.y, w.paper.width-2*w.paper.margin, w.paper.margin, w.y+7, w.paper.width-2*w.paper.margin)
		w.y += 19
	}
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
		w.text("Hotel receipt - continued", w.paper.font, true)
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

// receiptLogo is bounded by the existing profile logo limits. Flatten alpha
// onto white for reliable thermal printing; A4 retains the hotel's colors.
type receiptLogo struct {
	width, height, channels int
	compressed              []byte
}

func makeReceiptLogo(data []byte, thermal bool) *receiptLogo {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 400 || cfg.Height > 400 || len(data) > 100<<10 {
		return nil
	}
	im, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	channels := 3
	if thermal {
		channels = 1
	}
	pixels := make([]byte, 0, cfg.Width*cfg.Height*channels)
	for y := im.Bounds().Min.Y; y < im.Bounds().Max.Y; y++ {
		for x := im.Bounds().Min.X; x < im.Bounds().Max.X; x++ {
			r, g, b, a := im.At(x, y).RGBA()
			r, g, b = (r+65535-a)>>8, (g+65535-a)>>8, (b+65535-a)>>8
			if thermal {
				pixels = append(pixels, byte((299*r+587*g+114*b)/1000))
			} else {
				pixels = append(pixels, byte(r), byte(g), byte(b))
			}
		}
	}
	var buf bytes.Buffer
	z := zlib.NewWriter(&buf)
	if _, err := z.Write(pixels); err != nil {
		return nil
	}
	if err := z.Close(); err != nil {
		return nil
	}
	return &receiptLogo{cfg.Width, cfg.Height, channels, buf.Bytes()}
}

func (w *receiptPDFWriter) drawLogo() {
	if w.logo == nil {
		return
	}
	maxWidth, maxHeight := 128.0, 60.0
	if w.paper.thermal {
		maxWidth, maxHeight = 92, 43
	}
	scale := min(maxWidth/float64(w.logo.width), maxHeight/float64(w.logo.height))
	width, height := float64(w.logo.width)*scale, float64(w.logo.height)*scale
	x := (w.paper.width - width) / 2
	w.ensure(height + 8)
	fmt.Fprintf(&w.page.body, "q %.2f 0 0 %.2f %.2f %.2f cm /Logo Do Q\n", width, -height, x, w.y+height)
	w.y += height + 8
}

func (w *receiptPDFWriter) centered(value string, size float64, bold bool) {
	for _, line := range receiptWrap(value, int((w.paper.width-2*w.paper.margin)/(size*0.6))) {
		w.ensure(size * 1.55)
		font := "F1"
		if bold {
			font = "F2"
		}
		x := max(w.paper.margin, (w.paper.width-float64(len(pdfText(line)))*size*0.6)/2)
		fmt.Fprintf(&w.page.body, "BT /%s %.2f Tf 1 0 0 -1 %.2f %.2f Tm (%s) Tj ET\n", font, size, x, w.y+size, pdfText(line))
		w.y += size * 1.55
	}
}

// display uses a standard PDF serif face on A4 only; thermal keeps its
// fixed-width face for predictable output on small printers.
func (w *receiptPDFWriter) display(value string, size float64) {
	if w.paper.thermal {
		w.centered(value, size, true)
		return
	}
	// Standard Times-Bold ASCII advance widths, in thousandths of an em.
	widths := [...]int{
		250, 333, 555, 500, 500, 1000, 833, 278, 333, 333, 500, 570, 250, 333, 250, 278,
		500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 333, 333, 570, 570, 570, 500,
		930, 722, 667, 722, 722, 667, 611, 778, 778, 389, 500, 778, 667, 944, 722, 778,
		611, 778, 722, 556, 667, 722, 722, 1000, 722, 722, 667, 333, 278, 333, 581, 500,
		333, 500, 556, 444, 556, 444, 333, 500, 556, 278, 333, 556, 278, 833, 556, 500,
		556, 556, 444, 389, 333, 556, 500, 722, 500, 500, 444, 394, 220, 394, 520,
	}
	for _, line := range receiptWrap(value, int((w.paper.width-2*w.paper.margin)/size)) {
		w.ensure(size * 1.35)
		escaped := pdfText(line)
		advance := 0
		for i := 0; i < len(escaped); i++ {
			if escaped[i] == '\\' && i+1 < len(escaped) {
				i++ // the escaped character is printed, not its PDF escape
			}
			if c := escaped[i]; c >= 32 && c <= 126 {
				advance += widths[c-32]
			}
		}
		x := max(w.paper.margin, (w.paper.width-float64(advance)*size/1000)/2)
		fmt.Fprintf(&w.page.body, "BT /F3 %.2f Tf 1 0 0 -1 %.2f %.2f Tm (%s) Tj ET\n", size, x, w.y+size, escaped)
		w.y += size * 1.35
	}
}

func (w *receiptPDFWriter) section(title string) {
	w.ensure(w.paper.font*1.55 + 12)
	width := w.paper.width - 2*w.paper.margin
	fill := "0.93 g"
	if !w.paper.thermal {
		fmt.Fprintf(&w.page.body, "q 0.95 0.96 0.94 rg %.2f %.2f %.2f %.2f re f 0.66 0.54 0.31 rg %.2f %.2f 2 %.2f re f Q\n",
			w.paper.margin, w.y, width, w.paper.font*1.55+3, w.paper.margin, w.y, w.paper.font*1.55+3)
		w.y += 2
		w.page.body.WriteString("0.06 0.20 0.16 rg\n")
		w.centered(title, w.paper.font, true)
		w.page.body.WriteString("0 g\n")
		w.y += 5
		return
	}
	fmt.Fprintf(&w.page.body, "q %s %.2f %.2f %.2f %.2f re f 0 g Q\n", fill, w.paper.margin, w.y, width, w.paper.font*1.55+3)
	w.y += 2
	w.centered(title, w.paper.font, true)
	w.y += 5
}

func (w *receiptPDFWriter) securityBand(rc receipt) {
	if rc.Fingerprint == "" {
		return
	}
	size := 5.5
	if !w.paper.thermal {
		size = 6
	}
	// Fine repeated text is a visual anti-copy cue, not a substitute for
	// comparing the live verification fingerprint and financial totals.
	w.ensure(size*1.55 + 5)
	w.rule()
	w.centered(strings.ToUpper(rc.Tenant.Slug)+" / "+rc.Fingerprint, size, false)
	w.rule()
}

func (w *receiptPDFWriter) verifyQR(value string) {
	matrix, err := qr.Matrix(value)
	if err != nil || len(matrix) == 0 {
		return
	}
	// 33 modules plus a four-module white quiet zone on all sides.
	side := 102.0
	if !w.paper.thermal {
		side = 122
	}
	w.ensure(side + 12)
	x := (w.paper.width - side) / 2
	w.drawQR(matrix, x, w.y, side)
	w.y += side + 6
}

func (w *receiptPDFWriter) drawQR(matrix [][]bool, x, top, side float64) {
	module := side / float64(len(matrix)+8)
	fmt.Fprintf(&w.page.body, "q 1 g %.3f %.3f %.3f %.3f re f 0 g\n", x, top, side, side)
	for y, row := range matrix {
		for col, dark := range row {
			if dark {
				fmt.Fprintf(&w.page.body, "%.3f %.3f %.3f %.3f re f\n", x+float64(col+4)*module, top+float64(y+4)*module, module, module)
			}
		}
	}
	w.page.body.WriteString("Q\n")
}

// The document-sized verification panel keeps the QR and the information it
// authenticates together. Narrow rolls retain the vertical layout.
func (w *receiptPDFWriter) verificationPanel(rc receipt) bool {
	if w.paper.thermal {
		return false
	}
	matrix, err := qr.Matrix(rc.VerifyURL)
	if err != nil || len(matrix) == 0 {
		return false
	}
	const side, inset, size = 122.0, 10.0, 9.0
	width := w.paper.width - 2*w.paper.margin
	textWidth := width - side - inset*3
	type line struct {
		value string
		bold  bool
	}
	content := []line{
		{"SECURITY FINGERPRINT", false},
		{rc.Fingerprint, true},
		{"Scan or open the verification link:", false},
		{rc.VerifyURL, true},
		{"Compare current amounts and fingerprint. This confirms hotel records, not bank settlement.", false},
	}
	rows := 0
	for _, item := range content {
		rows += len(receiptWrap(item.value, int(textWidth/(size*0.6))))
	}
	height := max(side, float64(rows)*size*1.55+float64(len(content))*3) + 2*inset
	// Keep the panel atomic, even if a nonstandard link becomes unusually long.
	if height+60 > w.paper.height-2*w.paper.margin {
		return false
	}
	w.ensure(height + 32)
	w.section("VERIFY THIS RECEIPT")
	fmt.Fprintf(&w.page.body, "q 0.97 0.97 0.95 rg %.2f %.2f %.2f %.2f re f 0.66 0.54 0.31 RG 0.6 w %.2f %.2f %.2f %.2f re S Q\n",
		w.paper.margin, w.y, width, height, w.paper.margin, w.y, width, height)
	w.drawQR(matrix, w.paper.margin+inset, w.y+inset, side)
	x, y := w.paper.margin+side+inset*2, w.y+inset
	for _, item := range content {
		font := "F1"
		if item.bold {
			font = "F2"
		}
		for _, row := range receiptWrap(item.value, int(textWidth/(size*0.6))) {
			fmt.Fprintf(&w.page.body, "BT /%s %.2f Tf 1 0 0 -1 %.2f %.2f Tm (%s) Tj ET\n", font, size, x, y+size, pdfText(row))
			y += size * 1.55
		}
		y += 3
	}
	w.y += height + 6
	return true
}

func receiptPDF(rc receipt) []byte {
	paper, _ := receiptPaperFor("a4")
	return receiptPDFForPaper(rc, paper)
}

func receiptPDFForPaper(rc receipt, paper receiptPaper) []byte {
	w := &receiptPDFWriter{paper: paper, logo: makeReceiptLogo(rc.Logo, paper.thermal)}
	w.start()
	w.drawLogo()
	titleSize := paper.font + 5
	if !paper.thermal {
		titleSize = 21
	}
	w.display(rc.Tenant.Name, titleSize)
	for _, value := range []string{rc.Contact.Address, rc.Contact.Phone} {
		if value != "" {
			w.centered(value, paper.font, false)
		}
	}
	if paper.thermal {
		w.securityBand(rc)
	}
	title := "PAYMENT RECEIPT"
	if len(rc.Lines) == 0 {
		title = "BOOKING SUMMARY"
	}
	w.centered(title, paper.font+2, true)
	w.y += 4
	if paper.thermal {
		w.centered("NET AMOUNT RECEIVED", paper.font, false)
		w.centered(Naira(rc.Paid), paper.font+5, true)
	} else {
		amount := Naira(rc.Paid)
		amountSize := min(28.0, (paper.width-2*paper.margin-12)/float64(max(1, len(pdfText(amount)))))
		amountRows := len(receiptWrap(amount, int((paper.width-2*paper.margin)/amountSize)))
		panelHeight := 26 + float64(amountRows)*amountSize*1.35
		w.ensure(panelHeight + 8)
		fmt.Fprintf(&w.page.body, "q 0.06 0.20 0.16 rg %.2f %.2f %.2f %.2f re f 0.66 0.54 0.31 rg %.2f %.2f %.2f 2 re f Q\n", paper.margin, w.y, paper.width-2*paper.margin, panelHeight, paper.margin, w.y+panelHeight-2, paper.width-2*paper.margin)
		w.y += 5
		w.page.body.WriteString("1 g\n")
		w.centered("NET AMOUNT RECEIVED", 9, false)
		w.display(amount, amountSize)
		w.page.body.WriteString("0 g\n")
		w.y += 13
	}
	w.text("Booking status: "+rc.State().Title, paper.font, false)
	w.rule()
	b := rc.Booking
	w.section("BOOKING DETAILS")
	w.row("Booking", b.Ref)
	w.row("Guest", b.Guest.Name)
	w.row("Room", b.RoomType)
	w.row("Check-in", prettyDate(b.CheckIn))
	w.row("Check-out", prettyDate(b.CheckOut))
	w.rule()
	w.section("PAYMENT AND CHARGE HISTORY")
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
	w.section("TOTALS")
	w.row("Total bill", Naira(rc.Total))
	if rc.Tax != 0 {
		w.row("Taxes included", Naira(rc.Tax))
	}
	if rc.Refunded != 0 {
		w.row("Refunds recorded", Naira(rc.Refunded))
	}
	w.row("Net paid", Naira(rc.Paid))
	if rc.Company != 0 {
		w.row("Charged to company", Naira(rc.Company))
	}
	switch {
	case rc.Balance > 0:
		w.row("Left to pay", Naira(rc.Balance))
	case rc.Balance < 0:
		w.row("Owed to guest", Naira(rc.Owed()))
	case rc.Company != 0 && !rc.Ended():
		w.text("NO GUEST BALANCE DUE", paper.font+1, true)
	case len(rc.Lines) > 0 && !rc.Ended():
		w.text("PAID IN FULL", paper.font+1, true)
	}
	w.rule()
	if rc.VerifyURL != "" && !w.verificationPanel(rc) {
		w.section("VERIFY THIS RECEIPT")
		w.verifyQR(rc.VerifyURL)
		w.centered("SECURITY FINGERPRINT", paper.font-1, false)
		w.centered(rc.Fingerprint, paper.font, true)
		w.text(rc.VerifyURL, paper.font-1, false)
		w.text("Compare current amounts and fingerprint. This confirms hotel records, not bank settlement.", paper.font-1, false)
	}
	w.securityBand(rc)
	w.centered("Updated "+rc.Printed+" WAT", paper.font-1, false)
	w.centered(Brand(), paper.font-1, true)
	w.finish()

	// PDF objects: catalog, pages, two mono fonts, info, display font, optional logo, then page/stream pairs.
	objects := []string{"<</Type/Catalog/Pages 2 0 R>>", "",
		"<</Type/Font/Subtype/Type1/BaseFont/Courier/Encoding/WinAnsiEncoding>>",
		"<</Type/Font/Subtype/Type1/BaseFont/Courier-Bold/Encoding/WinAnsiEncoding>>",
		"<</Title(Receipt " + pdfText(b.Ref) + ")/Producer(" + pdfText(Brand()) + ")>>",
		"<</Type/Font/Subtype/Type1/BaseFont/Times-Bold/Encoding/WinAnsiEncoding>>"}
	logoResource := ""
	if w.logo != nil {
		colorSpace := "/DeviceRGB"
		if w.logo.channels == 1 {
			colorSpace = "/DeviceGray"
		}
		logoResource = "/XObject<</Logo 7 0 R>>"
		objects = append(objects, fmt.Sprintf("<</Type/XObject/Subtype/Image/Width %d/Height %d/ColorSpace%s/BitsPerComponent 8/Filter/FlateDecode/Length %d>>\nstream\n%sendstream",
			w.logo.width, w.logo.height, colorSpace, len(w.logo.compressed), string(w.logo.compressed)+"\n"))
	}
	var kids strings.Builder
	for i, p := range w.pages {
		id := len(objects) + 1
		fmt.Fprintf(&kids, "%d 0 R ", id)
		stream := fmt.Sprintf("q 1 0 0 -1 0 %.2f cm\n%s", p.height, p.body.String())
		stream += fmt.Sprintf("BT /F1 %.2f Tf 1 0 0 -1 %.2f %.2f Tm (Page %d of %d) Tj ET\nQ\n",
			paper.font-1, paper.margin, p.height-paper.margin/3, i+1, len(w.pages))
		objects = append(objects,
			fmt.Sprintf("<</Type/Page/Parent 2 0 R/MediaBox[0 0 %.2f %.2f]/Contents %d 0 R/Resources<</Font<</F1 3 0 R/F2 4 0 R/F3 6 0 R>>%s>>>>", paper.width, p.height, id+1, logoResource),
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
