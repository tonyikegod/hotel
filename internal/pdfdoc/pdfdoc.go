// Package pdfdoc writes simple, clean PDF documents with the standard
// library alone (T131): text in Helvetica, lines, filled boxes and JPEG
// pictures, on as many pages as needed. It is enough for printed registers
// and reports, works offline, and needs no fonts on the computer: Helvetica
// is built into every PDF reader.
//
// Positions are in points (1/72 inch) from the top-left corner of the page.
package pdfdoc

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"strings"
)

// Page sizes in points.
const (
	A4W = 595.28
	A4H = 841.89
)

// Color is red, green and blue from 0 to 1.
type Color struct{ R, G, B float64 }

// Hex makes a Color from "#rrggbb".
func Hex(s string) Color {
	var r, g, b int
	fmt.Sscanf(strings.TrimPrefix(s, "#"), "%02x%02x%02x", &r, &g, &b)
	return Color{float64(r) / 255, float64(g) / 255, float64(b) / 255}
}

// Doc is a document being written.
type Doc struct {
	W, H  float64
	pages []*Page
	imgs  []*Image
	Title string

	branded bool
}

// Page is one page; draw on it with its methods.
type Page struct {
	d     *Doc
	buf   bytes.Buffer
	texts []written
}

// Image is a JPEG picture added to the document once and drawn anywhere.
type Image struct {
	id   int
	data []byte
	w, h int
}

// New starts a document whose pages are w by h points.
func New(w, h float64) *Doc { return &Doc{W: w, H: h} }

// AddPage adds an empty page.
func (d *Doc) AddPage() *Page {
	p := &Page{d: d}
	d.pages = append(d.pages, p)
	return p
}

// Pages is how many pages there are so far.
func (d *Doc) Pages() int { return len(d.pages) }

// Page is page i, from 0.
func (d *Doc) Page(i int) *Page { return d.pages[i] }

// AddJPEG adds a JPEG picture of w by h pixels.
func (d *Doc) AddJPEG(data []byte, w, h int) *Image {
	img := &Image{id: len(d.imgs) + 1, data: data, w: w, h: h}
	d.imgs = append(d.imgs, img)
	return img
}

// Fit is the size to draw a picture so that it keeps its shape inside w by h.
func (m *Image) Fit(w, h float64) (float64, float64) {
	k := min(w/float64(max(m.w, 1)), h/float64(max(m.h, 1)))
	return float64(m.w) * k, float64(m.h) * k
}

func num(f float64) string {
	s := fmt.Sprintf("%.2f", f)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	if s == "" || s == "-" {
		return "0"
	}
	return s
}

// Text writes s with its baseline at y.
func (p *Page) Text(x, y, size float64, bold bool, c Color, s string) {
	font := "F1"
	if bold {
		font = "F2"
	}
	fmt.Fprintf(&p.buf, "BT %s %s %s rg /%s %s Tf %s %s Td (%s) Tj ET\n",
		num(c.R), num(c.G), num(c.B), font, num(size), num(x), num(p.d.H-y), escape(encode(s)))
}

// TextRight writes s so that it ends at x.
func (p *Page) TextRight(x, y, size float64, bold bool, c Color, s string) {
	p.Text(x-Width(s, size, bold), y, size, bold, c, s)
}

// Line draws a line.
func (p *Page) Line(x1, y1, x2, y2, width float64, c Color) {
	fmt.Fprintf(&p.buf, "%s %s %s RG %s w %s %s m %s %s l S\n",
		num(c.R), num(c.G), num(c.B), num(width), num(x1), num(p.d.H-y1), num(x2), num(p.d.H-y2))
}

// Rect fills a box whose top-left corner is x, y.
func (p *Page) Rect(x, y, w, h float64, c Color) {
	fmt.Fprintf(&p.buf, "%s %s %s rg %s %s %s %s re f\n",
		num(c.R), num(c.G), num(c.B), num(x), num(p.d.H-y-h), num(w), num(h))
}

// Box draws the outline of a box whose top-left corner is x, y.
func (p *Page) Box(x, y, w, h, width float64, c Color) {
	fmt.Fprintf(&p.buf, "%s %s %s RG %s w %s %s %s %s re S\n",
		num(c.R), num(c.G), num(c.B), num(width), num(x), num(p.d.H-y-h), num(w), num(h))
}

// Picture draws img in a box whose top-left corner is x, y.
func (p *Page) Picture(img *Image, x, y, w, h float64) {
	fmt.Fprintf(&p.buf, "q %s 0 0 %s %s %s cm /Im%d Do Q\n", num(w), num(h), num(x), num(p.d.H-y-h), img.id)
}

// Bytes is the finished document.
func (d *Doc) Bytes() []byte {
	var out bytes.Buffer
	var offs []int
	obj := func(body string) {
		offs = append(offs, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", len(offs), body)
	}
	stream := func(dict string, data []byte) {
		offs = append(offs, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n<< %s /Length %d >>\nstream\n", len(offs), dict, len(data))
		out.Write(data)
		out.WriteString("\nendstream\nendobj\n")
	}
	out.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	// 1 catalog, 2 pages, 3 and 4 fonts, 5 info, then pictures, then pages.
	firstImg := 6
	firstFont := firstImg + len(d.imgs)
	firstPage := firstFont
	if d.branded {
		firstPage += 15
	}
	kids := make([]string, len(d.pages))
	for i := range d.pages {
		kids[i] = fmt.Sprintf("%d 0 R", firstPage+2*i)
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(d.pages)))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>")
	obj(fmt.Sprintf("<< /Title (%s) /Producer (ghms.ng) >>", escape(encode(d.Title))))
	var xobj []string
	for _, img := range d.imgs {
		xobj = append(xobj, fmt.Sprintf("/Im%d %d 0 R", img.id, firstImg+img.id-1))
		stream(fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode", img.w, img.h), img.data)
	}
	res := "/Font << /F1 3 0 R /F2 4 0 R"
	if d.branded {
		for i, f := range brand() {
			res += fmt.Sprintf(" /B%d %d 0 R", i, firstFont+5*i)
			for _, o := range f.objects(firstFont + 5*i) {
				obj(o)
			}
		}
	}
	res += " >>"
	if len(xobj) > 0 {
		res += " /XObject << " + strings.Join(xobj, " ") + " >>"
	}
	for i, p := range d.pages {
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %s %s] /Resources << %s >> /Contents %d 0 R >>",
			num(d.W), num(d.H), res, firstPage+2*i+1))
		var z bytes.Buffer
		w := zlib.NewWriter(&z)
		w.Write(p.buf.Bytes())
		w.Close()
		stream("/Filter /FlateDecode", z.Bytes())
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R /Info 5 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, xref)
	return out.Bytes()
}

// ---- text ----

// winAnsi are the characters above Latin-1 that WinAnsiEncoding has.
var winAnsi = map[rune]byte{'€': 0x80, '‚': 0x82, '„': 0x84, '…': 0x85, '†': 0x86, '‡': 0x87, '‰': 0x89, '‹': 0x8b,
	'‘': 0x91, '’': 0x92, '“': 0x93, '”': 0x94, '•': 0x95, '–': 0x96, '—': 0x97, '™': 0x99, '›': 0x9b}

// encode turns text into the font's bytes; what it can't show becomes
// something close (₦ is N, → is ->), or "?".
func encode(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			out = append(out, ' ')
		case r >= 32 && r < 127, r >= 0xa0 && r <= 0xff:
			out = append(out, byte(r))
		case r == '₦':
			out = append(out, 'N')
		case r == '→':
			out = append(out, '-', '>')
		case winAnsi[r] != 0:
			out = append(out, winAnsi[r])
		default:
			out = append(out, '?')
		}
	}
	return out
}

func escape(b []byte) string {
	var s strings.Builder
	for _, c := range b {
		if c == '(' || c == ')' || c == '\\' {
			s.WriteByte('\\')
		}
		s.WriteByte(c)
	}
	return s.String()
}

// Widths of the printable ASCII characters, 32 to 126, in thousandths of
// the font size (from the fonts' Adobe metrics).
var helv = [95]int{278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556, 1015,
	667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778, 667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611,
	278, 278, 278, 469, 556, 333,
	556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556, 556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500,
	334, 260, 334, 584}

var helvBold = [95]int{278, 333, 474, 556, 556, 889, 722, 238, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 333, 333, 584, 584, 584, 611, 975,
	722, 722, 722, 722, 667, 611, 778, 722, 278, 556, 722, 611, 833, 722, 778, 667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611,
	333, 278, 333, 584, 556, 333,
	556, 611, 556, 611, 556, 333, 611, 611, 278, 278, 556, 278, 889, 611, 611, 611, 611, 389, 556, 333, 611, 556, 778, 556, 556, 500,
	389, 280, 389, 584}

// Width is how wide s is at this size, in points.
func Width(s string, size float64, bold bool) float64 {
	t := &helv
	if bold {
		t = &helvBold
	}
	sum := 0
	for _, c := range encode(s) {
		if c >= 32 && c <= 126 {
			sum += t[c-32]
		} else {
			sum += 556
		}
	}
	return float64(sum) * size / 1000
}

// Wrap breaks s into lines no wider than width; a word too long for a line
// is cut.
func Wrap(s string, width, size float64, bold bool) []string {
	return fold(s, width, func(s string) float64 { return Width(s, size, bold) })
}

func fold(s string, width float64, measure func(string) float64) []string {
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		line := ""
		for _, w := range strings.Fields(para) {
			for rs := []rune(w); measure(w) > width && len(rs) > 1; rs = []rune(w) { // a very long word
				n := len(rs)
				for n > 1 && measure(string(rs[:n])) > width {
					n--
				}
				if line != "" {
					lines, line = append(lines, line), ""
				}
				lines, w = append(lines, string(rs[:n])), string(rs[n:])
			}
			if line == "" {
				line = w
			} else if measure(line+" "+w) <= width {
				line += " " + w
			} else {
				lines, line = append(lines, line), w
			}
		}
		if line != "" || len(lines) == 0 {
			lines = append(lines, line)
		}
	}
	return lines
}

// Polyline draws a line through the points (x1, y1, x2, y2, ...).
func (p *Page) Polyline(pts []float64, width float64, c Color) {
	if len(pts) < 4 {
		return
	}
	fmt.Fprintf(&p.buf, "%s %s %s RG %s w %s %s m", num(c.R), num(c.G), num(c.B), num(width), num(pts[0]), num(p.d.H-pts[1]))
	for i := 2; i+1 < len(pts); i += 2 {
		fmt.Fprintf(&p.buf, " %s %s l", num(pts[i]), num(p.d.H-pts[i+1]))
	}
	p.buf.WriteString(" S\n")
}

// Clip limits what is drawn next to a box, until Unclip.
func (p *Page) Clip(x, y, w, h float64) {
	fmt.Fprintf(&p.buf, "q %s %s %s %s re W n\n", num(x), num(p.d.H-y-h), num(w), num(h))
}

// Unclip ends the last Clip.
func (p *Page) Unclip() { p.buf.WriteString("Q\n") }
