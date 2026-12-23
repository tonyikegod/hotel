package staffapi

// The guest register as a clean PDF (T131): the daily list of lodgers that
// hotels hand to the Nigeria Police Force and the Department of State
// Services, or the arrivals between two dates. Page 1 starts with the hotel's
// name, address and logo and a short summary; then a table of the guests;
// Appendix A has every guest's full details, Appendix B the details still
// missing, and the last page a place for the manager to sign and stamp.
// It is made here, so the hotel computer makes it offline too.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"hms/internal/hotel"
	"hms/internal/pdfdoc"
	"hms/internal/qr"
)

var (
	pNavy  = pdfdoc.Hex("#0c1a36")
	pInk   = pdfdoc.Hex("#1f2937")
	pMuted = pdfdoc.Hex("#6b7280")
	pLine  = pdfdoc.Hex("#d7dde8")
	pZebra = pdfdoc.Hex("#f4f6fa")
	pBrass = pdfdoc.Hex("#b9852a")
	pRed   = pdfdoc.Hex("#b42318")
	pWhite = pdfdoc.Color{R: 1, G: 1, B: 1}
)

const (
	pMargin = 36.0
	pTop    = 96.0 // where the page's content starts, under the heading
)

// registerPDF: GET /api/v1/register.pdf?night=YYYY-MM-DD (the guests lodged
// that night), or ?from=&to= (arrivals between two dates).
func (a *API) registerPDF(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	ctx, q := r.Context(), r.URL.Query()
	h := a.o.Hotel
	var (
		list         []hotel.RegisterEntry
		err          error
		title, when  string
		night        = q.Get("night")
		from, to     = q.Get("from"), q.Get("to")
		arrivals     int
		subject, tag string
	)
	if from == "" && night == "" {
		night = h.Today()
	}
	if night != "" {
		list, err = h.LodgedOn(ctx, night)
		title, when = "Daily guest register", "Guests lodged on the night of "+longDate(night)
		subject, tag = night, night
		for _, e := range list {
			if e.CheckIn == night {
				arrivals++
			}
		}
	} else {
		list, err = h.Register(ctx, from, to)
		title, when = "Guest register: arrivals", "Guests who arrived "+longDate(from)
		if to != from {
			when = "Guests who arrived from " + longDate(from) + " to " + longDate(to)
		}
		subject, tag, arrivals = from+"→"+to, from+" to "+to, len(list)
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	prof, _ := h.GetProfile(ctx)
	name := "Hotel"
	if a.o.HotelName != nil {
		if n := a.o.HotelName(ctx); n != "" {
			name = n
		}
	}
	rooms, _ := h.RoomsInUse(ctx)
	// T132: the record that lets a printed copy be checked.
	kind := "night"
	if night == "" {
		kind = "arrivals"
	}
	people := 0
	for _, e := range list {
		people += max(e.Adults, 1) + e.Children
	}
	rec, err := h.RecordRegisterPrint(ctx, hotel.RegisterPrint{Code: printCode(), Kind: kind, Night: night, From: from, To: to,
		Guests: people, Bookings: len(list), Fingerprint: fingerprint(kind, night+from+to, list), PreparedBy: firstNonEmpty(st.FullName, st.Username)})
	if err != nil {
		a.fail(w, err)
		return
	}
	url := ""
	if a.o.VerifyURL != nil {
		url = a.o.VerifyURL(ctx, rec.Code)
	}
	madeAt, _ := time.Parse(time.RFC3339, rec.CreatedAt)
	doc := pdfdoc.New(pdfdoc.A4H, pdfdoc.A4W) // landscape
	doc.Title = title + " - " + name + " - " + tag
	g := &regDoc{doc: doc, name: name, prof: prof, title: title, when: when, logo: pdfLogo(ctx, h, doc),
		made: "Prepared " + madeAt.In(h.Location).Format("Mon 2 Jan 2006, 3:04 pm") + " by " + rec.PreparedBy,
		code: rec.Code, fp: rec.Fingerprint, url: url}
	g.micro = strings.ToUpper("Original GHMS register " + name + " " + tag + " code " + rec.Code + " ")
	g.summary(list, rooms, arrivals, night != "")
	g.table(list)
	g.appendixA(list)
	g.appendixB(list, prof.Registration)
	g.certify(night != "")
	g.finish()
	a.record(r, st, "register_printed", subject, "PDF")
	file := regexp.MustCompile(`[^A-Za-z0-9 ._-]+`).ReplaceAllString("Guest register "+name+" "+tag, "")
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="`+strings.TrimSpace(file)+`.pdf"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Register-Code", rec.Code) // T132: the code printed on it
	w.Write(doc.Bytes())
}

type regDoc struct {
	doc                     *pdfdoc.Doc
	page                    *pdfdoc.Page
	y                       float64
	name, title, when, made string
	prof                    hotel.Profile
	logo                    *pdfdoc.Image
	code, fp, url, micro    string // T132: what lets a copy be checked
}

func (g *regDoc) right() float64  { return g.doc.W - pMargin }
func (g *regDoc) bottom() float64 { return g.doc.H - 104 } // the check band and footer below

// newPage starts a page with the heading every page carries.
func (g *regDoc) newPage() {
	p := g.doc.AddPage()
	g.page = p
	x := pMargin
	if g.logo != nil {
		p.Picture(g.logo, pMargin, 26, 44, 44)
		x += 54
	}
	p.Text(x, 44, 16, true, pNavy, g.name)
	contact := strings.Join(nonEmpty(g.prof.Address, g.prof.Phone, g.prof.Email), "   ")
	p.Text(x, 60, 8.5, false, pMuted, contact)
	p.TextRight(g.right(), 42, 13, true, pNavy, g.title)
	p.TextRight(g.right(), 57, 9, false, pInk, g.when)
	p.TextRight(g.right(), 70, 8, false, pMuted, g.made)
	p.Rect(pMargin, 80, g.right()-pMargin, 1.6, pNavy)
	p.Rect(pMargin, 81.6, 60, 1.6, pBrass)
	g.microLine(pMargin+64, 84.6, g.right(), pNavy)
	g.y = pTop
}

// need starts a new page if h points don't fit on this one.
func (g *regDoc) need(h float64) {
	if g.page == nil || g.y+h > g.bottom() {
		g.newPage()
	}
}

func (g *regDoc) heading(s, note string) {
	g.need(60)
	g.page.Text(pMargin, g.y+12, 12, true, pNavy, s)
	if note != "" {
		g.page.Text(pMargin, g.y+26, 8.5, false, pMuted, note)
		g.y += 36
	} else {
		g.y += 22
	}
}

func (g *regDoc) summary(list []hotel.RegisterEntry, rooms, arrivals int, night bool) {
	g.newPage()
	adults, children, foreign, missing := 0, 0, 0, 0
	roomSet := map[string]bool{}
	for _, e := range list {
		adults += max(e.Adults, 1)
		children += e.Children
		roomSet[e.RoomNumber] = true
		if n := strings.ToLower(strings.TrimSpace(e.Nationality)); n != "" && n != "nigerian" && n != "nigeria" {
			foreign++
		}
		if e.IDNumber == "" || e.Nationality == "" || e.Address == "" {
			missing++
		}
	}
	type box struct{ v, l string }
	boxes := []box{
		{strconv.Itoa(adults + children), plural(adults, "adult", "adults") + map[bool]string{true: ", " + plural(children, "child", "children"), false: ""}[children > 0]},
		{strconv.Itoa(len(list)), "bookings"},
	}
	if night {
		boxes = append([]box{{fmt.Sprintf("%d of %d", len(roomSet), rooms), "rooms occupied"}}, boxes...)
		boxes = append(boxes, box{strconv.Itoa(arrivals), "arrived that day"})
	}
	boxes = append(boxes, box{strconv.Itoa(foreign), "not Nigerian"}, box{strconv.Itoa(missing), "with details missing"})
	bw := (g.right() - pMargin - float64(len(boxes)-1)*10) / float64(len(boxes))
	for i, b := range boxes {
		x := pMargin + float64(i)*(bw+10)
		g.page.Rect(x, g.y, bw, 46, pZebra)
		c := pNavy
		if b.l == "with details missing" && b.v != "0" {
			c = pRed
		}
		g.page.Text(x+12, g.y+22, 15, true, c, b.v)
		g.page.Text(x+12, g.y+37, 8, false, pMuted, b.l)
	}
	g.y += 62
}

var regCols = []struct {
	head string
	w    float64
}{{"S/N", 24}, {"Room", 38}, {"Guest name", 104}, {"Nationality", 62}, {"ID type and number", 92}, {"Phone", 70},
	{"Home address", 108}, {"From and to", 80}, {"Purpose", 48}, {"Vehicle", 56}, {"Arrived", 44}, {"Leaves", 44}}

func (g *regDoc) tableHead() {
	x := pMargin
	g.page.Rect(pMargin, g.y, g.right()-pMargin, 20, pNavy)
	for _, c := range regCols {
		g.page.Text(x+4, g.y+13, 7.5, true, pWhite, c.head)
		x += c.w
	}
	g.y += 20
}

func (g *regDoc) table(list []hotel.RegisterEntry) {
	g.heading("Guests", "One line per booking, by room. Full details of every guest are in Appendix A.")
	if len(list) == 0 {
		g.page.Text(pMargin, g.y+14, 10, false, pInk, "No guests on these dates.")
		g.y += 30
		return
	}
	g.tableHead()
	const size, lh, pad = 8.0, 10.0, 5.0
	for i, e := range list {
		cells := []string{strconv.Itoa(i + 1), e.RoomNumber, e.GuestName, dash(e.Nationality), idLine(e), dash(e.Phone),
			dash(e.Address), dash(fromTo(e)), dash(e.Purpose), dash(e.VehiclePlate), shortDate(e.CheckIn), shortDate(e.CheckOut)}
		wrapped := make([][]string, len(cells))
		lines := 1
		for j, c := range cells {
			wrapped[j] = pdfdoc.Wrap(c, regCols[j].w-8, size, j == 2)
			lines = max(lines, len(wrapped[j]))
		}
		rh := float64(lines)*lh + 2*pad
		if g.y+rh > g.bottom() {
			g.newPage()
			g.tableHead()
		}
		if i%2 == 1 {
			g.page.Rect(pMargin, g.y, g.right()-pMargin, rh, pZebra)
		}
		x := pMargin
		for j, ls := range wrapped {
			c := pInk
			if cells[j] == "—" {
				c = pMuted
			}
			for k, l := range ls {
				g.page.Text(x+4, g.y+pad+8+float64(k)*lh, size, j == 2, c, l)
			}
			x += regCols[j].w
		}
		g.y += rh
		g.page.Line(pMargin, g.y, g.right(), g.y, 0.4, pLine)
	}
	g.y += 10
}

// appendixA: every guest's details, two to a row.
func (g *regDoc) appendixA(list []hotel.RegisterEntry) {
	if len(list) == 0 {
		return
	}
	g.newPage()
	g.heading("Appendix A: Guest details", "Everything the guest gave at check-in, as recorded by the front desk.")
	colW := (g.right() - pMargin - 16) / 2
	for i := 0; i < len(list); i += 2 {
		var cards [2][][2]string
		for k := 0; k < 2 && i+k < len(list); k++ {
			cards[k] = cardRows(list[i+k])
		}
		hgt := 0.0
		for k := 0; k < 2; k++ {
			hgt = max(hgt, cardHeight(cards[k], colW))
		}
		g.need(hgt + 12)
		for k := 0; k < 2 && i+k < len(list); k++ {
			g.card(pMargin+float64(k)*(colW+16), g.y, colW, hgt, i+k+1, list[i+k], cards[k])
		}
		g.y += hgt + 12
	}
}

func cardRows(e hotel.RegisterEntry) [][2]string {
	in := longDate(e.CheckIn)
	if t, err := time.Parse(time.RFC3339, e.CheckedInAt); err == nil {
		in += ", " + t.In(lagos).Format("3:04 pm")
	}
	return [][2]string{
		{"Phone", dash(e.Phone)}, {"Email", dash(e.Email)}, {"Nationality", dash(e.Nationality)},
		{"ID", idLine(e)}, {"Home address", dash(e.Address)}, {"Company", dash(e.Company)},
		{"Arriving from", dash(e.ArrivingFrom)}, {"Going to", dash(e.GoingTo)}, {"Purpose", dash(e.Purpose)},
		{"Vehicle", dash(e.VehiclePlate)}, {"Party", party(e)}, {"Checked in", in},
		{"Leaves", longDate(e.CheckOut)}, {"Booking", e.Ref + map[bool]string{true: " (checked out)", false: ""}[e.Status == "checked_out"]},
	}
}

const cardLabelW, cardSize, cardLH = 78.0, 8.0, 10.5

func cardHeight(rows [][2]string, w float64) float64 {
	h := 26.0 + 8
	for _, r := range rows {
		h += float64(len(pdfdoc.Wrap(r[1], w-cardLabelW-20, cardSize, false))) * cardLH
	}
	return h
}

func (g *regDoc) card(x, y, w, h float64, n int, e hotel.RegisterEntry, rows [][2]string) {
	p := g.page
	p.Box(x, y, w, h, 0.6, pLine)
	p.Rect(x, y, w, 22, pZebra)
	p.Text(x+10, y+15, 9.5, true, pNavy, fmt.Sprintf("%d. %s", n, e.GuestName))
	p.TextRight(x+w-10, y+15, 9, true, pBrass, "Room "+e.RoomNumber)
	yy := y + 26 + 8
	for _, r := range rows {
		p.Text(x+10, yy+2, cardSize, false, pMuted, r[0])
		ls := pdfdoc.Wrap(r[1], w-cardLabelW-20, cardSize, false)
		for k, l := range ls {
			c := pInk
			if r[1] == "—" {
				c = pMuted
			}
			p.Text(x+10+cardLabelW, yy+2+float64(k)*cardLH, cardSize, false, c, l)
		}
		yy += float64(len(ls)) * cardLH
	}
}

// appendixB: the details the hotel requires that are still missing.
func (g *regDoc) appendixB(list []hotel.RegisterEntry, required []string) {
	labels := map[string]string{}
	for _, f := range hotel.RegistrationFields {
		labels[f.Key] = f.Label
	}
	if len(required) == 0 {
		required = []string{"id_type", "id_number", "nationality", "address"}
	}
	type gap struct {
		n            int
		guest, room  string
		missing, ref string
	}
	var gaps []gap
	for i, e := range list {
		have := map[string]string{"id_type": e.IDType, "id_number": e.IDNumber, "nationality": e.Nationality, "address": e.Address,
			"company": e.Company, "purpose": e.Purpose, "arriving_from": e.ArrivingFrom, "going_to": e.GoingTo, "vehicle_plate": e.VehiclePlate}
		var miss []string
		for _, k := range required {
			if v, ok := have[k]; ok && strings.TrimSpace(v) == "" {
				miss = append(miss, firstNonEmpty(labels[k], k))
			}
		}
		if len(miss) > 0 {
			gaps = append(gaps, gap{i + 1, e.GuestName, e.RoomNumber, strings.Join(miss, ", "), e.Ref})
		}
	}
	g.need(90)
	g.y += 8
	g.heading("Appendix B: Details missing", "Details this hotel asks every guest for, that were not recorded. Complete them in the staff app.")
	if len(gaps) == 0 {
		g.page.Text(pMargin, g.y+12, 9.5, false, pInk, "Every guest's required details were recorded.")
		g.y += 26
		return
	}
	for _, x := range gaps {
		ls := pdfdoc.Wrap(x.missing, 420, 8.5, false)
		hh := float64(len(ls))*11 + 8
		g.need(hh)
		g.page.Text(pMargin, g.y+10, 8.5, true, pInk, fmt.Sprintf("%d. %s", x.n, x.guest))
		g.page.Text(pMargin+200, g.y+10, 8.5, false, pMuted, "Room "+x.room+"   "+x.ref)
		for k, l := range ls {
			g.page.Text(pMargin+330, g.y+10+float64(k)*11, 8.5, false, pRed, l)
		}
		g.y += hh
		g.page.Line(pMargin, g.y, g.right(), g.y, 0.4, pLine)
	}
	g.y += 8
}

// certify: where the manager signs and stamps.
func (g *regDoc) certify(night bool) {
	g.need(130)
	g.y += 14
	what := "the guests who arrived on these dates"
	if night {
		what = "the guests lodged in this hotel on that night"
	}
	g.page.Text(pMargin, g.y+12, 12, true, pNavy, "Certified by the hotel")
	g.page.Text(pMargin, g.y+28, 9, false, pInk, "I confirm that this register is a true record of "+what+", as kept by "+g.name+".")
	y := g.y + 72
	for i, l := range []string{"Name of manager", "Signature", "Date"} {
		x := pMargin + float64(i)*190
		g.page.Line(x, y, x+170, y, 0.6, pInk)
		g.page.Text(x, y+12, 8, false, pMuted, l)
	}
	g.page.Box(g.right()-150, g.y+8, 150, 76, 0.6, pLine)
	g.page.Text(g.right()-142, g.y+22, 8, false, pMuted, "Hotel stamp")
	g.y = y + 24
}

// finish puts the footer on every page, now that the count is known.
func (g *regDoc) finish() {
	n := g.doc.Pages()
	for i := 0; i < n; i++ {
		p := g.doc.Page(i)
		g.page = p
		g.checkBand()
		y := g.doc.H - 24
		p.Line(pMargin, y-12, g.right(), y-12, 0.4, pLine)
		p.Text(pMargin, y, 7.5, false, pMuted, "Confidential: for the Nigeria Police Force and the Department of State Services. Made with ghms.ng")
		p.TextRight(g.right(), y, 7.5, true, pMuted, fmt.Sprintf("Page %d of %d", i+1, n))
	}
}

// ---- T132: what makes a copy hard to fake, and easy to check ----

// checkBand is the box at the foot of every page: a fine engraved pattern,
// a border of micro-text, the QR code and the code and fingerprint in words.
func (g *regDoc) checkBand() {
	p := g.page
	x, y, w, hh := pMargin, g.doc.H-94, g.right()-pMargin, 58.0
	// An engraved pattern of fine waves, like on a cheque: a photocopy or a
	// phone photo turns it into a grey smear.
	p.Rect(x, y, w, hh, pdfdoc.Hex("#fbf8f1"))
	p.Clip(x, y, w, hh)
	for k := 0; k < 14; k++ {
		c := pdfdoc.Hex("#e3cfa2")
		if k%2 == 1 {
			c = pdfdoc.Hex("#c7d2e8")
		}
		var pts []float64
		for xx := x; xx <= x+w+3; xx += 2.5 {
			t := (xx - x) / 38
			yy := y + hh/2 + 22*math.Sin(t+float64(k)*0.45)*math.Cos(t/3.1+float64(k)*0.2)
			pts = append(pts, xx, yy)
		}
		p.Polyline(pts, 0.22, c)
	}
	p.Unclip()
	// A border of micro-text: readable with a magnifier on the original,
	// a broken line on a copy.
	g.microLine(x, y-1.2, x+w, pBrass)
	g.microLine(x, y+hh+3.2, x+w, pBrass)
	qrX := g.right() - 62
	if g.url != "" {
		if m, err := qr.Matrix(g.url); err == nil {
			const mod = 1.55
			side := float64(len(m))*mod + 6
			p.Rect(qrX-3, y+(hh-side)/2, side, side, pWhite)
			for r, row := range m {
				for c, dark := range row {
					if dark {
						p.Rect(qrX+float64(c)*mod, y+(hh-side)/2+3+float64(r)*mod, mod+0.05, mod+0.05, pNavy)
					}
				}
			}
		}
	}
	tx := x + 12
	p.Text(tx, y+14, 9, true, pNavy, "Original document. Check it is genuine")
	if g.url != "" {
		p.Text(tx, y+26, 8, false, pInk, "Scan the code with a phone camera, or open "+g.url)
	} else {
		p.Text(tx, y+26, 8, false, pInk, "This hotel's computer is not linked to ghms.ng yet, so this copy can't be checked online.")
	}
	p.Text(tx, y+38, 8, true, pInk, "Code "+spaced(g.code, 5)+"      Fingerprint "+spaced(g.fp, 4))
	p.Text(tx, y+50, 7.2, false, pMuted, "The check shows the hotel, the night, when it was made, by whom and how many guests. On a photocopy the fine print and the pattern here break up.")
}

// microLine fills a line with tiny repeated text from x1 to x2, baseline y.
func (g *regDoc) microLine(x1, y, x2 float64, c pdfdoc.Color) {
	const size = 2.4
	unit := pdfdoc.Width(g.micro, size, false)
	if unit <= 0 {
		return
	}
	var s strings.Builder
	for i := 0.0; i < (x2-x1)/unit+1; i++ {
		s.WriteString(g.micro)
	}
	text := []rune(s.String())
	for len(text) > 0 && pdfdoc.Width(string(text), size, false) > x2-x1 {
		text = text[:len(text)-1]
	}
	g.page.Text(x1, y, size, false, c, string(text))
}

// printCode is the code printed on a register: ten letters and digits that
// can't be mistaken for each other, about 50 bits: no one guesses one.
func printCode() string {
	const alphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
	b := make([]byte, 10)
	rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

// fingerprint sums up what the register says, so the check page can show
// a value to compare with the paper: change a guest and it changes.
func fingerprint(kind, dates string, list []hotel.RegisterEntry) string {
	sum := sha256.New()
	fmt.Fprintf(sum, "%s|%s\n", kind, dates)
	for _, e := range list {
		fmt.Fprintf(sum, "%s|%s|%s|%s|%s|%s|%s\n", e.Ref, e.RoomNumber, e.GuestName, e.IDNumber, e.Nationality, e.CheckIn, e.CheckOut)
	}
	return strings.ToUpper(hex.EncodeToString(sum.Sum(nil))[:16])
}

func spaced(s string, n int) string {
	var out []string
	for len(s) > n {
		out, s = append(out, s[:n]), s[n:]
	}
	return strings.Join(append(out, s), " ")
}

// pdfLogo adds the hotel's logo, as a JPEG, or nil.
func pdfLogo(ctx context.Context, h *hotel.Hotel, doc *pdfdoc.Doc) *pdfdoc.Image {
	_, data, err := h.LogoImage(ctx)
	if err != nil || len(data) == 0 {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	// A white background for logos with clear parts, then JPEG.
	b := img.Bounds()
	flat := image.NewRGBA(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, gg, bb, a := img.At(x, y).RGBA()
			k := 0xffff - a
			flat.Pix[flat.PixOffset(x, y)+0] = uint8((r + k) >> 8)
			flat.Pix[flat.PixOffset(x, y)+1] = uint8((gg + k) >> 8)
			flat.Pix[flat.PixOffset(x, y)+2] = uint8((bb + k) >> 8)
			flat.Pix[flat.PixOffset(x, y)+3] = 255
		}
	}
	var out bytes.Buffer
	if jpeg.Encode(&out, flat, &jpeg.Options{Quality: 90}) != nil {
		return nil
	}
	return doc.AddJPEG(out.Bytes(), b.Dx(), b.Dy())
}

var lagos = func() *time.Location {
	if l, err := time.LoadLocation("Africa/Lagos"); err == nil {
		return l
	}
	return time.FixedZone("WAT", 3600)
}()

func longDate(d string) string {
	if t, err := time.Parse("2006-01-02", d); err == nil {
		return t.Format("Monday 2 January 2006")
	}
	return d
}

func shortDate(d string) string {
	if t, err := time.Parse("2006-01-02", d); err == nil {
		return t.Format("2 Jan")
	}
	return d
}

func dash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func idLine(e hotel.RegisterEntry) string {
	t := hotel.IDTypes[e.IDType]
	switch {
	case t == "" && e.IDNumber == "":
		return "—"
	case e.IDNumber == "":
		return t
	case t == "":
		return e.IDNumber
	}
	return t + " " + e.IDNumber
}

func fromTo(e hotel.RegisterEntry) string {
	if e.ArrivingFrom == "" && e.GoingTo == "" {
		return ""
	}
	return firstNonEmpty(e.ArrivingFrom, "?") + " to " + firstNonEmpty(e.GoingTo, "?")
}

func party(e hotel.RegisterEntry) string {
	a := max(e.Adults, 1)
	s := plural(a, "adult", "adults")
	if e.Children > 0 {
		s += ", " + plural(e.Children, "child", "children")
	}
	return s
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

func nonEmpty(xs ...string) []string {
	var out []string
	for _, x := range xs {
		if strings.TrimSpace(x) != "" {
			out = append(out, strings.TrimSpace(x))
		}
	}
	return out
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}
