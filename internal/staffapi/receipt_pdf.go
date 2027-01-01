package staffapi

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"hms/internal/hotel"
	"hms/internal/pdfdoc"
	"hms/internal/qr"
)

func (a *API) paymentReceiptPDF(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	a.staffReceiptPDF(w, r, st, "payment", pathID(r, "id"))
}

func (a *API) orderReceiptPDF(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	a.staffReceiptPDF(w, r, st, "pos", 0)
}

func (a *API) staffReceiptPDF(w http.ResponseWriter, r *http.Request, st hotel.Staff, kind string, id int64) {
	h := a.o.Hotel
	paper := r.URL.Query().Get("paper")
	width, margin, size := pdfdoc.A4W, 34.0, 11.0
	switch paper {
	case "A4", "a4":
	case "", "80":
		width, margin, size = 80*72/25.4, 12, 9.5
	case "58":
		width, margin, size = 58*72/25.4, 12, 8.5
	default:
		http.Error(w, "Choose A4, 80 or 58 mm", http.StatusBadRequest)
		return
	}
	v, err := h.ReceiptRecord(r.Context(), kind, r.PathValue("ref"), id)
	if err != nil {
		a.fail(w, err)
		return
	}
	if v.Status == "void" {
		http.Error(w, "This record has been voided", http.StatusConflict)
		return
	}
	settings, err := h.GetInvoiceSettings(r.Context())
	if err != nil {
		a.fail(w, err)
		return
	}
	name := "Hotel"
	if a.o.HotelName != nil {
		name = a.o.HotelName(r.Context())
	}
	code, verifyURL := "", ""
	if v.Status != "open" {
		code, err = h.RecordReceiptEvidence(r.Context(), v, actor(st))
		if err != nil {
			a.fail(w, err)
			return
		}
		if a.o.VerifyURL != nil {
			verifyURL = a.o.VerifyURL(r.Context(), code)
		}
	}
	height := pdfdoc.A4H
	if width < 300 {
		// Short rolls end near their contents; long orders paginate.
		lines := 0
		for _, row := range v.Rows {
			lines += len(pdfdoc.Wrap(row.Label, width-2*margin, size, false)) + 1
		}
		headerFooter := settings.Header + "\n" + settings.Footer
		lines += len(pdfdoc.Wrap(headerFooter, width-2*margin, size, false))
		rollHeight := 365 + float64(lines)*size*1.65
		height = min(pdfdoc.A4H, max(390, rollHeight))
	}
	doc := pdfdoc.New(width, height)
	doc.Title = "Hotel receipt " + v.Ref
	d := &staffReceiptLayout{doc: doc, margin: margin, size: size, name: name, ref: v.Ref, fp: v.Fingerprint}
	d.ink = pdfdoc.Hex("#173c34")
	d.accent = pdfdoc.Hex("#a28a51")
	if width < 300 {
		d.ink, d.accent = pdfdoc.Hex("#111111"), pdfdoc.Hex("#555555")
	}
	d.start()
	if logo := pdfLogo(r.Context(), h, doc); logo != nil {
		lw, lh := logo.Fit(min(width-2*margin, 140), min(58, width/4))
		d.page.Picture(logo, (width-lw)/2, d.y, lw, lh)
		d.y += lh + 9
	}
	d.center(name, size+5, true)
	d.center(settings.Header, size-0.5, false)
	d.rule()
	title := "PAYMENT RECEIPT"
	switch v.Status {
	case "refund":
		title = "REFUND RECEIPT"
	case "open":
		title = "PROVISIONAL BILL - NOT PAID"
	case "charged":
		title = "ROOM CHARGE - NOT CASH PAYMENT"
	}
	d.center(title, size+2, true)
	d.center("Reference: "+v.Ref, size, true)
	amountSize := size + 6
	if width >= 300 {
		amountSize = 27
	}
	if width >= 300 {
		d.amountPanel(staffReceiptMoney(v.Amount), amountSize)
	} else {
		d.center(staffReceiptMoney(v.Amount), amountSize, true)
	}
	d.center("Recorded status: "+strings.ToUpper(v.Status), size, false)
	d.center("Currency: NGN", size-1, false)
	d.rule()
	if v.Guest != "" {
		d.row("Guest", v.Guest)
	}
	if v.Room != "" {
		d.row("Room", v.Room)
	}
	if v.Outlet != "" {
		d.row("Outlet", v.Outlet)
	}
	d.row("Recorded", v.At)
	if v.Method != "" {
		d.row("Method", v.Method)
	}
	for _, row := range v.Rows {
		d.row(row.Label, staffReceiptMoney(row.Kobo))
	}
	if v.Discount > 0 {
		d.row("Discount", staffReceiptMoney(v.Discount))
	}
	if v.Charged > 0 {
		d.row("Charged to room", staffReceiptMoney(v.Charged))
	}
	if kind == "payment" {
		d.row("Current booking balance", staffReceiptMoney(v.Balance))
	}
	d.rule()
	if code != "" {
		d.center("ISSUED RECORD / VERIFICATION", size, true)
		if matrix, err := qr.Matrix(verifyURL); err == nil && verifyURL != "" {
			side := min(116, width-2*margin)
			d.ensure(side + 10)
			mod := side / float64(len(matrix)+8)
			x := (width - side) / 2
			d.page.Rect(x, d.y, side, side, pdfdoc.Hex("#ffffff"))
			for yy, row := range matrix {
				for xx, dark := range row {
					if dark {
						d.page.Rect(x+float64(xx+4)*mod, d.y+float64(yy+4)*mod, mod, mod, pdfdoc.Hex("#000000"))
					}
				}
			}
			d.y += side + 5
		}
		d.center(code, size, true)
		if verifyURL != "" {
			d.center(verifyURL, size-1, false)
			d.center("Scan or open link. Offline issues appear after hotel sync.", size-1, false)
		} else {
			d.center("Not linked to GHMS online. Check at the hotel desk.", size-1, false)
		}
		d.center("Fingerprint: "+v.Fingerprint, size-1, true)
		d.center("Confirms hotel records, not independent bank settlement.", size-1, false)
	}
	d.center(settings.Footer, size-0.5, false)
	d.rule()
	d.center(name+" / "+v.Fingerprint+" / "+name, 5.5, false)
	for i := 0; i < doc.Pages(); i++ {
		doc.Page(i).TextRight(width-margin, height-margin/3, 6, false, d.ink, fmt.Sprintf("Page %d of %d", i+1, doc.Pages()))
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="hotel-receipt.pdf"`)
	if verifyURL != "" {
		w.Header().Set("X-Receipt-Verification", verifyURL)
	}
	w.Write(doc.Bytes())
}

type staffReceiptLayout struct {
	doc             *pdfdoc.Doc
	page            *pdfdoc.Page
	margin, size, y float64
	name, ref, fp   string
	ink, accent     pdfdoc.Color
}

func (d *staffReceiptLayout) start() {
	d.page = d.doc.AddPage()
	d.y = d.margin
	if d.doc.W >= 300 {
		d.page.Rect(d.margin, d.y, d.doc.W-2*d.margin, 5, d.ink)
		d.page.Rect(d.margin, d.y+7, d.doc.W-2*d.margin, 1, d.accent)
		d.y += 18
	} else {
		d.page.Rect(d.margin, d.y, d.doc.W-2*d.margin, 2, d.ink)
		d.y += 8
	}
	if d.doc.Pages() > 1 {
		d.center(d.name+" / "+d.ref, d.size, true)
	}
}

func (d *staffReceiptLayout) ensure(h float64) {
	if d.y+h+d.margin+10 > d.doc.H {
		d.start()
	}
}

func (d *staffReceiptLayout) center(text string, size float64, bold bool) {
	if strings.TrimSpace(text) == "" {
		return
	}
	for _, line := range pdfdoc.Wrap(text, d.doc.W-2*d.margin, size, bold) {
		d.ensure(size * 1.5)
		d.y += size * 1.5
		d.page.Text((d.doc.W-pdfdoc.Width(line, size, bold))/2, d.y, size, bold, d.ink, line)
	}
}

// The A4 amount block is deliberately reserved as a single block. The
// existing status and transaction labels below it remain the source of truth.
func (d *staffReceiptLayout) amountPanel(value string, size float64) {
	available := d.doc.W - 2*d.margin
	for size > d.size && pdfdoc.Width(value, size, true) > available-32 {
		size--
	}
	rows := pdfdoc.Wrap(value, available, size, true)
	height := 18 + float64(len(rows))*size*1.5
	d.ensure(height + 8)
	d.page.Rect(d.margin, d.y, available, height, d.ink)
	d.page.Rect(d.margin, d.y+height-2, available, 2, d.accent)
	d.y += 5
	ink := d.ink
	d.ink = pdfdoc.Hex("#ffffff")
	d.center(value, size, true)
	d.ink = ink
	d.y += 21
}

func (d *staffReceiptLayout) rule() {
	d.ensure(10)
	d.page.Line(d.margin, d.y+4, d.doc.W-d.margin, d.y+4, 0.8, d.accent)
	d.y += 10
}

func (d *staffReceiptLayout) row(label, value string) {
	avail := d.doc.W - 2*d.margin
	if pdfdoc.Width(label, d.size, false)+pdfdoc.Width(value, d.size, true)+8 <= avail {
		d.ensure(d.size * 1.6)
		d.y += d.size * 1.6
		d.page.Text(d.margin, d.y, d.size, false, d.ink, label)
		d.page.TextRight(d.doc.W-d.margin, d.y, d.size, true, d.ink, value)
		return
	}
	for _, text := range []string{label, value} {
		for _, line := range pdfdoc.Wrap(text, avail, d.size, false) {
			d.ensure(d.size * 1.5)
			d.y += d.size * 1.5
			d.page.Text(d.margin, d.y, d.size, false, d.ink, line)
		}
	}
}

func staffReceiptMoney(kobo int64) string {
	// Render exact minor units even for negative refunds/balances.
	raw := strconv.FormatInt(kobo, 10)
	sign := ""
	if strings.HasPrefix(raw, "-") {
		sign, raw = "-", raw[1:]
	}
	for len(raw) < 3 {
		raw = "0" + raw
	}
	whole, minor := raw[:len(raw)-2], raw[len(raw)-2:]
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	return sign + "NGN " + whole + "." + minor
}
