package pdfdoc

// Fonts carried inside the document (T178). The PDF's own Helvetica can't
// write ₦ or the dotted letters in Yoruba and Igbo names. A document that
// calls Brand gets three: Text, Bold and Title. They are made by
// tools/pdffonts.py.

import (
	"bytes"
	"compress/zlib"
	"embed"
	"encoding/binary"
	"fmt"
	"strings"
	"sync"
	"unicode/utf16"
)

//go:embed fonts
var fontFiles embed.FS

// Face is one of a branded document's fonts.
type Face int

const (
	Regular Face = iota
	Bold
	Title
)

type font struct {
	name                        string
	data                        []byte
	perEm                       int
	glyph                       map[rune]uint16
	width                       []uint16
	ascent, descent             int
	xMin, yMin, xMax, yMax, cap int
}

var brand = sync.OnceValue(func() [3]*font {
	var out [3]*font
	for i, f := range []struct{ file, name string }{{"text.ttf", "GHMSAA+SourceSans3"}, {"bold.ttf", "GHMSBB+SourceSans3-Semibold"}, {"title.ttf", "GHMSCC+Outfit-SemiBold"}} {
		b, err := fontFiles.ReadFile("fonts/" + f.file)
		if err != nil {
			panic(err)
		}
		out[i] = readFont(f.name, b)
	}
	return out
})

// readFont reads what a PDF needs to know from a TrueType file of our own.
func readFont(name string, b []byte) *font {
	u16 := func(at int) int { return int(binary.BigEndian.Uint16(b[at:])) }
	i16 := func(at int) int { return int(int16(binary.BigEndian.Uint16(b[at:]))) }
	u32 := func(at int) int { return int(binary.BigEndian.Uint32(b[at:])) }
	table := map[string]int{}
	for i := 0; i < u16(4); i++ {
		at := 12 + 16*i
		table[string(b[at:at+4])] = u32(at + 8)
	}
	head, hhea, hmtx, cmap := table["head"], table["hhea"], table["hmtx"], table["cmap"]
	f := &font{name: name, data: b, perEm: u16(head + 18), glyph: map[rune]uint16{}, ascent: i16(hhea + 4), descent: i16(hhea + 6),
		xMin: i16(head + 36), yMin: i16(head + 38), xMax: i16(head + 40), yMax: i16(head + 42)}
	f.cap = f.ascent * 7 / 10
	last := u16(hhea + 34)
	for g := 0; g < u16(table["maxp"]+4); g++ {
		f.width = append(f.width, uint16(u16(hmtx+4*min(g, last-1))))
	}
	for i := 0; i < u16(cmap+2); i++ {
		t := cmap + u32(cmap+4+8*i+4)
		if u16(t) != 4 {
			continue
		}
		n := u16(t+6) / 2
		for s := 0; s < n; s++ {
			end, start := u16(t+14+2*s), u16(t+16+2*n+2*s)
			delta, at := u16(t+16+4*n+2*s), t+16+6*n+2*s
			for c := start; c <= end && c != 0xffff; c++ {
				g := c + delta
				if off := u16(at); off != 0 {
					if g = u16(at + off + 2*(c-start)); g != 0 {
						g += delta
					}
				}
				if g &= 0xffff; g != 0 {
					f.glyph[rune(c)] = uint16(g)
				}
			}
		}
	}
	return f
}

// at is the glyph for r, or the question mark's.
func (f *font) at(r rune) uint16 {
	if r == '\n' || r == '\t' {
		r = ' '
	}
	if g, ok := f.glyph[r]; ok {
		return g
	}
	return f.glyph['?']
}

// Brand puts the document's own fonts in, for Write and its kin.
func (d *Doc) Brand() { d.branded = true }

// Measure is how wide s is in face at this size, in points.
func Measure(s string, size float64, face Face) float64 {
	f, sum := brand()[face], 0
	for _, r := range s {
		sum += int(f.width[f.at(r)])
	}
	return float64(sum) * size / float64(f.perEm)
}

// Write writes s in one of the document's own fonts with its baseline at y.
func (p *Page) Write(x, y, size float64, face Face, c Color, s string) {
	f := brand()[face]
	p.texts = append(p.texts, written{x, y, Measure(s, size, face), size, s})
	var hex strings.Builder
	for _, r := range s {
		fmt.Fprintf(&hex, "%04X", f.at(r))
	}
	fmt.Fprintf(&p.buf, "BT %s %s %s rg /B%d %s Tf %s %s Td <%s> Tj ET\n",
		num(c.R), num(c.G), num(c.B), face, num(size), num(x), num(p.d.H-y), hex.String())
}

// written is where a text went, for Outside.
type written struct {
	x, y, w, size float64
	s             string
}

// Outside lists the texts closer than margin to an edge of the page, and
// those that run into another on the same line: what a test looks for.
func (p *Page) Outside(margin float64) (bad []string) {
	for i, a := range p.texts {
		if a.x < margin || a.x+a.w > p.d.W-margin || a.y-a.size < margin || a.y > p.d.H-margin {
			bad = append(bad, fmt.Sprintf("%q is off the page", a.s))
		}
		for _, b := range p.texts[i+1:] {
			if a.y-a.size*0.7 < b.y && b.y-b.size*0.7 < a.y && a.x < b.x+b.w+2 && b.x < a.x+a.w+2 {
				bad = append(bad, fmt.Sprintf("%q runs into %q", a.s, b.s))
			}
		}
	}
	return bad
}

// WriteRight writes s so that it ends at x.
func (p *Page) WriteRight(x, y, size float64, face Face, c Color, s string) {
	p.Write(x-Measure(s, size, face), y, size, face, c, s)
}

// Fold breaks s into lines no wider than width in face. A word too long for
// a line is cut.
func Fold(s string, width, size float64, face Face) []string {
	return fold(s, width, func(s string) float64 { return Measure(s, size, face) })
}

// Round fills a box with round corners.
func (p *Page) Round(x, y, w, h, r float64, c Color) {
	r = min(r, w/2, h/2)
	k, t, b := r*0.5523, p.d.H-y, p.d.H-y-h
	fmt.Fprintf(&p.buf, "%s %s %s rg %s %s m %s %s l %s %s %s %s %s %s c %s %s l %s %s %s %s %s %s c %s %s l %s %s %s %s %s %s c %s %s l %s %s %s %s %s %s c f\n",
		num(c.R), num(c.G), num(c.B),
		num(x+r), num(b), num(x+w-r), num(b), num(x+w-r+k), num(b), num(x+w), num(b+r-k), num(x+w), num(b+r),
		num(x+w), num(t-r), num(x+w), num(t-r+k), num(x+w-r+k), num(t), num(x+w-r), num(t),
		num(x+r), num(t), num(x+r-k), num(t), num(x), num(t-r+k), num(x), num(t-r),
		num(x), num(b+r), num(x), num(b+r-k), num(x+r-k), num(b), num(x+r), num(b))
}

// objects are a font's five objects, the first of which is number at.
func (f *font) objects(at int) [5]string {
	k := func(v int) int { return v * 1000 / f.perEm }
	var w, uni strings.Builder
	for _, x := range f.width {
		fmt.Fprintf(&w, "%d ", k(int(x)))
	}
	// Which letter each glyph is, so the text can be searched and copied.
	letters := make([]rune, len(f.width))
	for r, g := range f.glyph {
		if letters[g] == 0 || r < letters[g] {
			letters[g] = r
		}
	}
	var pairs []string
	for g, r := range letters {
		if r != 0 {
			hex := ""
			for _, u := range utf16.Encode([]rune{r}) {
				hex += fmt.Sprintf("%04X", u)
			}
			pairs = append(pairs, fmt.Sprintf("<%04X> <%s>", g, hex))
		}
	}
	uni.WriteString("/CIDInit /ProcSet findresource begin 12 dict begin begincmap /CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def " +
		"/CMapName /Adobe-Identity-UCS def /CMapType 2 def 1 begincodespacerange <0000> <FFFF> endcodespacerange\n")
	for len(pairs) > 0 {
		n := min(100, len(pairs))
		fmt.Fprintf(&uni, "%d beginbfchar\n%s\nendbfchar\n", n, strings.Join(pairs[:n], "\n"))
		pairs = pairs[n:]
	}
	uni.WriteString("endcmap CMapName currentdict /CMap defineresource pop end end")
	pack := func(more string, b []byte) string {
		var z bytes.Buffer
		zw := zlib.NewWriter(&z)
		zw.Write(b)
		zw.Close()
		return fmt.Sprintf("<< /Filter /FlateDecode %s/Length %d >>\nstream\n%s\nendstream", more, z.Len(), z.String())
	}
	return [5]string{
		fmt.Sprintf("<< /Type /Font /Subtype /Type0 /BaseFont /%s /Encoding /Identity-H /DescendantFonts [%d 0 R] /ToUnicode %d 0 R >>", f.name, at+1, at+4),
		fmt.Sprintf("<< /Type /Font /Subtype /CIDFontType2 /BaseFont /%s /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor %d 0 R /CIDToGIDMap /Identity /W [0 [%s]] >>",
			f.name, at+2, strings.TrimSpace(w.String())),
		fmt.Sprintf("<< /Type /FontDescriptor /FontName /%s /Flags 4 /FontBBox [%d %d %d %d] /ItalicAngle 0 /Ascent %d /Descent %d /CapHeight %d /StemV 80 /FontFile2 %d 0 R >>",
			f.name, k(f.xMin), k(f.yMin), k(f.xMax), k(f.yMax), k(f.ascent), k(f.descent), k(f.cap), at+3),
		pack(fmt.Sprintf("/Length1 %d ", len(f.data)), f.data),
		pack("", []byte(uni.String())),
	}
}
